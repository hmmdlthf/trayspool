// Package trayspool assembles TraySpool: the settings store, the job queue, the
// dispatcher and the loopback WebSocket route, behind interfaces the host application supplies.
package trayspool

import (
	"bytes"
	"context"
	"crypto/tls"
	_ "embed"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/queue"
	"github.com/hmmdlthf/trayspool/receipt"
	"github.com/hmmdlthf/trayspool/render"
	"github.com/hmmdlthf/trayspool/server"
	"github.com/hmmdlthf/trayspool/store"
)

// The route listens on the loopback address only, never on 0.0.0.0.
const (
	PlainAddr = "127.0.0.1:17890" // ws://
	TLSAddr   = "127.0.0.1:17891" // wss://, only when a certificate is configured
)

// sampleReceipt is the receipt a test print and the preview draw.
//
//go:embed sample-receipt.json
var sampleReceipt []byte

// sampleLabel is the label a test print and the preview draw on a label printer.
//
//go:embed sample-label.json
var sampleLabel []byte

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
	// Drivers gives each printer's driver name, which helps to recognise its model; may be nil.
	Drivers func() (map[string]string, error)
	// OnStatus, when set, is called with every job status after it has been sent to the site's
	// connections. It must not block.
	OnStatus func(origin string, s protocol.JobStatus)
	// AskTimeout and PickTimeout bound the "Allow this site?" and "Which printer?" prompts; zero
	// means the defaults.
	AskTimeout, PickTimeout time.Duration
	// PlainAddr and TLSAddr override the listen addresses; empty means the constants. Each must
	// be a loopback IP address with a port.
	PlainAddr, TLSAddr string
}

// Bridge is the assembled bridge.
type Bridge struct {
	store  *store.Store
	disp   *job.Dispatcher
	queue  *queue.Queue
	local  *server.Local
	tls    *tls.Config // nil: no wss listener
	shaper *render.Shaper

	plainAddr, tlsAddr string

	mu    sync.Mutex
	ran   bool     // Run was called
	bound []string // addresses of the listeners opened by Run
}

// New opens the settings and the queue in c.DataDir and wires the parts together.
func New(c Config) (*Bridge, error) {
	if c.DataDir == "" || c.Spooler == nil {
		return nil, errors.New("trayspool: DataDir and Spooler are required")
	}
	plainAddr, tlsAddr := c.PlainAddr, c.TLSAddr
	if plainAddr == "" {
		plainAddr = PlainAddr
	}
	if tlsAddr == "" {
		tlsAddr = TLSAddr
	}
	for _, a := range []string{plainAddr, tlsAddr} {
		if err := checkLoopback(a); err != nil {
			return nil, err
		}
	}
	var tlsConf *tls.Config
	if c.CertFile != "" || c.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("trayspool: certificate: %w", err)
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
	disp := &job.Dispatcher{Spooler: c.Spooler, HTML: c.HTML, Store: st, Shaper: shaper, Pick: c.Pick, PickTimeout: c.PickTimeout, Drivers: c.Drivers}
	// The queue reports through local.Notify and local submits to the queue, so local is made
	// first and gets its Queue before anything is served.
	local := &server.Local{Store: st, Printers: disp.Printers, Setup: disp.Setup, Preview: disp.Preview, Approver: c.Approver, BridgeVersion: c.Version, AskTimeout: c.AskTimeout}
	notify := local.Notify
	if c.OnStatus != nil {
		notify = func(origin string, s protocol.JobStatus) {
			local.Notify(origin, s)
			c.OnStatus(origin, s)
		}
	}
	q, err := queue.New(filepath.Join(c.DataDir, "jobs"), disp.Run, notify)
	if err != nil {
		return nil, err
	}
	local.Queue = q
	return &Bridge{store: st, disp: disp, queue: q, local: local, tls: tlsConf,
		shaper: shaper, plainAddr: plainAddr, tlsAddr: tlsAddr}, nil
}

// checkLoopback reports an error unless addr is host:port with host a loopback IP address.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("trayspool: address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("trayspool: address %q is not a loopback IP address", addr)
	}
	return nil
}

// Store is the bridge's settings: sites, roles and receipt printers.
func (b *Bridge) Store() *store.Store { return b.store }

// Printers is the spooler's printers with receipt and role settings filled in.
func (b *Bridge) Printers() ([]protocol.PrinterInfo, error) { return b.disp.Printers() }

// Revoke closes every open connection of origin. Call it after blocking or removing the site in
// the store.
func (b *Bridge) Revoke(origin string) { b.local.Revoke(origin) }

// TestPrint prints the sample receipt to the named printer. It skips the site check and the
// queue. A receipt printer gets ESC/POS, a label printer a sample label; any other printer gets an
// image.
func (b *Bridge) TestPrint(ctx context.Context, printer string) error {
	if _, ok := b.store.Label(printer); ok {
		return b.disp.Print(ctx, "TraySpool", protocol.Print{Type: protocol.TypePrint, ID: "test-print",
			Kind: protocol.KindLabel, Printer: protocol.Target{Name: printer}, Data: sampleLabel})
	}
	m := protocol.Print{
		Type:    protocol.TypePrint,
		ID:      "test-print",
		Kind:    protocol.KindReceipt,
		Printer: protocol.Target{Name: printer},
		Data:    sampleReceipt,
	}
	return b.disp.Print(ctx, "TraySpool", m)
}

// Setup sets a printer up: its model, roll and roles.
func (b *Bridge) Setup(p protocol.PrinterSetup) error { return b.disp.Setup(p) }

// Preview draws what a print would look like on paper. Without data it draws the sample.
func (b *Bridge) Preview(p protocol.Preview) (protocol.PreviewResult, error) {
	if len(p.Data) == 0 || string(p.Data) == "null" {
		p.Data = sampleReceipt
		if p.Kind == protocol.KindLabel {
			p.Data = sampleLabel
		}
	}
	return b.disp.Preview(p)
}

// PreviewReceipt draws the sample receipt for a roll of rollMM (58 or 80) and returns it as a
// PNG, the same picture a receipt printer is sent.
func (b *Bridge) PreviewReceipt(rollMM int) ([]byte, error) {
	doc, err := receipt.Parse(sampleReceipt)
	if err != nil {
		return nil, err
	}
	page, err := b.shaper.Render(doc, render.DotsFor(rollMM))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, page.Img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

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
		return errors.New("trayspool: Run was already called")
	}
	plain, err := net.Listen("tcp", b.plainAddr)
	if err != nil {
		return err
	}
	listeners := []net.Listener{plain}
	b.record(plain)
	if b.tls != nil {
		secure, err := net.Listen("tcp", b.tlsAddr)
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
				log.Printf("trayspool: serving %s: %v", tl.Addr(), err)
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
