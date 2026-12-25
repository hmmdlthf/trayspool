// Package host is the core behind the TraySpool app: it runs the bridge, keeps the job history,
// answers the UI's calls and turns the bridge's prompts and HTML renders into events for the UI.
// It has no Windows code, so it is tested on any OS; the DLL wraps it.
package host

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hmmdlthf/trayspool"
	"github.com/hmmdlthf/trayspool/history"
	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/store"
	"github.com/hmmdlthf/trayspool/update"
)

const (
	// DefaultRenderTimeout is how long an HTML page has to load and print to PDF.
	DefaultRenderTimeout = 30 * time.Second
	historyMax           = 500
	startWait            = 5 * time.Second  // how long Start waits for the ports to be bound
	stopWait             = 10 * time.Second // how long Stop waits for the bridge to finish
)

// Config is what the app supplies to the host.
type Config struct {
	DataDir, TLSDir, Version string
	// PlainAddr and TLSAddr override the listen addresses; empty means the bridge's defaults.
	PlainAddr, TLSAddr string
	Spooler            job.Spooler
	// Drivers maps printer name to driver name. It may be nil.
	Drivers func() (map[string]string, error)
	// Emit sends one event, as JSON, to the UI. It is called from one goroutine, in order.
	Emit      func(event []byte)
	AutoStart AutoStart // may be nil
	Updates   Updates   // may be nil
	// AskTimeout and PickTimeout bound the prompts (zero: the bridge's defaults). RenderTimeout
	// bounds an HTML render (zero: DefaultRenderTimeout).
	AskTimeout, PickTimeout, RenderTimeout time.Duration
}

// AutoStart turns starting with Windows on and off.
type AutoStart interface {
	Enabled() (bool, error)
	Set(on bool) error
}

// Updates is the app's updater.
type Updates interface {
	Status() UpdateStatus
	Check(ctx context.Context) error
	Apply() error
}

// UpdateStatus is the updater's state: off, idle, checking, downloading, ready or error. It is
// defined in package update, which the small launcher uses without the rest of the host.
type UpdateStatus = update.Status

// Host owns the bridge, the history and the event channel to the UI.
type Host struct {
	c    Config
	hist *history.Log

	events   chan []byte   // to the emitter goroutine
	quit     chan struct{} // closed by Stop
	quitOnce sync.Once
	loops    sync.WaitGroup // the emitter, the update watcher and the update schedule
	// updCtx is passed to every update check; Stop cancels it.
	updCtx    context.Context
	updCancel context.CancelFunc

	nextID  atomic.Int64
	pmu     sync.Mutex
	pending map[int64]chan []byte // requests waiting for the UI's Reply

	startMu sync.Mutex // serialises Start, retryStart and Stop

	mu       sync.Mutex
	bridge   *trayspool.Bridge // the latest bridge built; its store answers calls even if Run failed
	secure   bool              // bridge has a wss:// listener
	cancel   context.CancelFunc
	runDone  chan struct{} // closed when the running bridge's Run returns
	startErr string
	// settings answers settings calls when no bridge could be built at all.
	settings *store.Store
}

// New checks c and starts the event channel. It does not start the bridge: call Start.
func New(c Config) (*Host, error) {
	if c.DataDir == "" || c.Spooler == nil {
		return nil, errors.New("host: DataDir and Spooler are required")
	}
	if c.RenderTimeout <= 0 {
		c.RenderTimeout = DefaultRenderTimeout
	}
	if c.Emit == nil {
		c.Emit = func([]byte) {}
	}
	hist, err := history.Open(filepath.Join(c.DataDir, "history.json"), historyMax)
	if err != nil {
		return nil, err
	}
	// A render cut short by a crash or a forced quit leaves its PDF behind; none is in use yet.
	if os.Getenv("TRAYSPOOL_KEEP_RENDER") != "1" {
		if err := os.RemoveAll(filepath.Join(c.DataDir, "render")); err != nil {
			log.Printf("host: clearing old renders: %v", err)
		}
	}
	h := &Host{
		c:       c,
		hist:    hist,
		events:  make(chan []byte, eventBuffer),
		quit:    make(chan struct{}),
		pending: map[int64]chan []byte{},
	}
	h.updCtx, h.updCancel = context.WithCancel(context.Background())
	h.loops.Add(1)
	go h.emitLoop()
	if c.Updates != nil {
		h.loops.Add(2)
		go h.watchUpdates(c.Updates.Status())
		go h.scheduleUpdates()
	}
	return h, nil
}

// Start builds the bridge, with wss:// when cert.pem and key.pem are in TLSDir, and runs it. It
// returns an error if a port can't be bound; status then reports it, and every other call still
// works. A host that is already running is left alone.
func (h *Host) Start() error {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	return h.start()
}

func (h *Host) start() error {
	h.mu.Lock()
	running := h.cancel != nil
	h.mu.Unlock()
	if running {
		return nil
	}

	cfg := trayspool.Config{
		DataDir:     h.c.DataDir,
		Spooler:     h.c.Spooler,
		HTML:        renderer{h},
		Approver:    approver{h},
		Pick:        h.pick,
		Version:     h.c.Version,
		OnStatus:    h.onStatus,
		AskTimeout:  h.c.AskTimeout,
		PickTimeout: h.c.PickTimeout,
		Drivers:     h.c.Drivers,
		PlainAddr:   h.c.PlainAddr,
		TLSAddr:     h.c.TLSAddr,
	}
	if h.c.TLSDir != "" {
		cert, key := filepath.Join(h.c.TLSDir, "cert.pem"), filepath.Join(h.c.TLSDir, "key.pem")
		if exists(cert) && exists(key) {
			cfg.CertFile, cfg.KeyFile = cert, key
		}
	}
	secure := cfg.CertFile != ""
	warning := "" // shown as startError even when the start succeeds
	b, err := trayspool.New(cfg)
	if err != nil && secure {
		// A bad certificate must not take the whole app down: run ws:// only.
		log.Printf("host: certificate in %s: %v; starting without wss", h.c.TLSDir, err)
		cfg.CertFile, cfg.KeyFile, secure = "", "", false
		warning = certWarning
		b, err = trayspool.New(cfg)
	}
	if err != nil {
		return h.failStart(nil, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var runErr error
	go func() {
		runErr = b.Run(ctx)
		if runErr != nil {
			log.Printf("host: bridge stopped: %v", runErr)
		}
		close(done)
	}()
	want := 1
	if secure {
		want = 2
	}
	// Run binds its ports and then serves; it returns at once if a port is taken.
	deadline := time.After(startWait)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for len(b.Addrs()) < want {
		select {
		case <-done:
			cancel()
			if runErr == nil {
				runErr = errors.New("the bridge stopped as it started")
			}
			return h.failStart(b, runErr)
		case <-deadline:
			cancel()
			<-done
			return h.failStart(b, errors.New("the bridge did not start in time"))
		case <-tick.C:
		}
	}

	h.mu.Lock()
	h.bridge, h.secure, h.cancel, h.runDone, h.startErr = b, secure, cancel, done, warning
	h.mu.Unlock()
	return nil
}

// failStart records a failed start. b, when not nil, becomes the bridge whose store answers calls.
func (h *Host) failStart(b *trayspool.Bridge, err error) error {
	se := &StartError{Text: startErrorText(err), Err: err}
	log.Printf("host: start failed: %v", err)
	h.mu.Lock()
	if b != nil {
		h.bridge = b
	}
	h.startErr = se.Text
	h.mu.Unlock()
	return se
}

// certWarning is the startError when the certificate can't be loaded and only ws:// runs.
const certWarning = "TraySpool could not load its certificate, so secure connections (wss) are off. " +
	"Run the TraySpool setup again to fix this."

// StartError is why Start failed. Text is the plain sentence shown in Settings.
type StartError struct {
	Text string
	Err  error
}

func (e *StartError) Error() string { return e.Text }
func (e *StartError) Unwrap() error { return e.Err }

// startErrorText turns a start error into a sentence for Settings.
func startErrorText(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "listen" && addrInUse(err) {
		addr := ""
		if op.Addr != nil {
			addr = op.Addr.String()
		}
		return addr + " is in use by another program"
	}
	return "TraySpool could not start: " + err.Error()
}

// Stop stops the bridge, waiting at most 10 s, cancels an update check and closes the event
// channel. A second Stop does nothing.
func (h *Host) Stop() {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	cancel, done := h.cancel, h.runDone
	h.cancel, h.runDone = nil, nil
	h.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-done:
		case <-time.After(stopWait):
			log.Printf("host: the bridge did not stop within %v", stopWait)
		}
	}
	h.quitOnce.Do(func() {
		h.updCancel()
		close(h.quit)
	})
	h.loops.Wait()
}

// retryStart tries to start again after a failed start. Run is single use, so it builds a new
// bridge over the same data.
func (h *Host) retryStart() error {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	return h.start()
}

// current returns the latest bridge, or an error when none could be built.
func (h *Host) current() (*trayspool.Bridge, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bridge == nil {
		if h.startErr != "" {
			return nil, errors.New(h.startErr)
		}
		return nil, errors.New("TraySpool has not started")
	}
	return h.bridge, nil
}

// store returns the settings: the bridge's store, or, when no bridge could be built, the
// settings file opened on its own so sites, roles and receipts can still be managed.
func (h *Host) store() (*store.Store, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bridge != nil {
		return h.bridge.Store(), nil
	}
	if h.settings == nil {
		st, err := store.Open(filepath.Join(h.c.DataDir, "settings.json"))
		if err != nil {
			return nil, err
		}
		h.settings = st
	}
	return h.settings, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
