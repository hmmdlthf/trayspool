// Package printbridge assembles the print bridge: the settings store, the job queue, the
// dispatcher and the loopback WebSocket route, behind interfaces the host application supplies.
package printbridge

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/hmmdlthf/printbridge/job"
	"github.com/hmmdlthf/printbridge/protocol"
	"github.com/hmmdlthf/printbridge/queue"
	"github.com/hmmdlthf/printbridge/render"
	"github.com/hmmdlthf/printbridge/server"
	"github.com/hmmdlthf/printbridge/store"
)

// The route listens on the loopback address only, never on 0.0.0.0.
const (
	PlainAddr = "127.0.0.1:17890" // ws://
	TLSAddr   = "127.0.0.1:17891" // wss://, only when a certificate is configured
)

// Config is everything a host application supplies.
type Config struct {
	DataDir  string // settings.json and jobs/ live here
	Spooler  job.Spooler
	HTML     job.HTMLRenderer // may be nil: html jobs then fail
	Approver server.Approver
	Pick     job.PickPrinter // may be nil: a job for an unmapped role then fails
	Version  string          // reported to connected sites in hello
	// CertFile and KeyFile enable the wss:// listener when both are set.
	CertFile, KeyFile string
}

// Bridge is the assembled bridge.
type Bridge struct {
	store *store.Store
	disp  *job.Dispatcher
	queue *queue.Queue
	local *server.Local
	tls   *tls.Config // nil: no wss listener

	mu    sync.Mutex
	ran   bool     // Run was called
	bound []string // addresses of the listeners opened by Run
}

// New opens the settings and the queue in c.DataDir and wires the parts together.
func New(c Config) (*Bridge, error) {
	if c.DataDir == "" || c.Spooler == nil {
		return nil, errors.New("printbridge: DataDir and Spooler are required")
	}
	var tlsConf *tls.Config
	if c.CertFile != "" || c.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("printbridge: certificate: %w", err)
		}
		tlsConf = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	st, err := store.Open(filepath.Join(c.DataDir, "settings.json"))
	if err != nil {
		return nil, err
	}
	shaper, err := render.NewShaper()
	if err != nil {
		return nil, err
	}
	disp := &job.Dispatcher{Spooler: c.Spooler, HTML: c.HTML, Store: st, Shaper: shaper, Pick: c.Pick}
	// The queue reports through local.Notify and local submits to the queue, so local is made
	// first and gets its Queue before anything is served.
	local := &server.Local{Store: st, Printers: disp.Printers, Approver: c.Approver, BridgeVersion: c.Version}
	q, err := queue.New(filepath.Join(c.DataDir, "jobs"), disp.Run, local.Notify)
	if err != nil {
		return nil, err
	}
	local.Queue = q
	return &Bridge{store: st, disp: disp, queue: q, local: local, tls: tlsConf}, nil
}

// Store is the bridge's settings: sites, roles and receipt printers.
func (b *Bridge) Store() *store.Store { return b.store }

// Printers is the spooler's printers with receipt and role settings filled in.
func (b *Bridge) Printers() ([]protocol.PrinterInfo, error) { return b.disp.Printers() }

// Addrs returns the addresses Run is listening on; empty before Run has bound them.
func (b *Bridge) Addrs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.bound...)
}

// Run serves until ctx is cancelled, then returns nil. It returns an error at once if a port
// cannot be bound. A Bridge runs once: a second call returns an error.
func (b *Bridge) Run(ctx context.Context) error {
	b.mu.Lock()
	ran := b.ran
	b.ran = true
	b.mu.Unlock()
	if ran {
		return errors.New("printbridge: Run was already called")
	}
	plain, err := net.Listen("tcp", PlainAddr)
	if err != nil {
		return err
	}
	listeners := []net.Listener{plain}
	b.record(plain)
	if b.tls != nil {
		secure, err := net.Listen("tcp", TLSAddr)
		if err != nil {
			plain.Close()
			return err
		}
		b.record(secure)
		listeners = append(listeners, tls.NewListener(secure, b.tls))
	}

	queueDone := make(chan struct{})
	go func() { b.queue.Start(ctx); close(queueDone) }()

	var servers []*http.Server
	var tracked []*trackingListener
	var wg sync.WaitGroup
	for _, ln := range listeners {
		tl := &trackingListener{Listener: ln, conns: map[net.Conn]struct{}{}}
		tracked = append(tracked, tl)
		s := &http.Server{Handler: b.local.Handler(), ReadHeaderTimeout: 10 * time.Second}
		servers = append(servers, s)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Serve(tl); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("printbridge: serving %s: %v", tl.Addr(), err)
			}
		}()
	}

	<-ctx.Done()
	for i, s := range servers {
		s.Close()
		tracked[i].closeConns() // http.Server.Close leaves hijacked (WebSocket) connections open
	}
	wg.Wait()
	<-queueDone
	return nil
}

func (b *Bridge) record(ln net.Listener) {
	b.mu.Lock()
	b.bound = append(b.bound, ln.Addr().String())
	b.mu.Unlock()
}

// trackingListener remembers the connections it accepted so they can all be closed at shutdown.
type trackingListener struct {
	net.Listener
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
}

func (t *trackingListener) Accept() (net.Conn, error) {
	c, err := t.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tc := &trackedConn{Conn: c, owner: t}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		c.Close()
		return nil, net.ErrClosed
	}
	t.conns[tc] = struct{}{}
	t.mu.Unlock()
	return tc, nil
}

func (t *trackingListener) closeConns() {
	t.mu.Lock()
	t.closed = true
	conns := t.conns
	t.conns = map[net.Conn]struct{}{}
	t.mu.Unlock()
	for c := range conns {
		c.Close()
	}
}

type trackedConn struct {
	net.Conn
	owner *trackingListener
}

func (c *trackedConn) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.conns, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}
