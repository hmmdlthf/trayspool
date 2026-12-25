package trayspool

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"image"
	"image/png"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/queue"
	"github.com/hmmdlthf/trayspool/receipt"
	"github.com/hmmdlthf/trayspool/render"
	"github.com/hmmdlthf/trayspool/store"
)

const allowedOrigin = "http://localhost:8080"

type refuse struct{}

func (refuse) Ask(context.Context, string) (store.Decision, error) {
	return store.Unknown, errors.New("no prompt in tests")
}

func skipIfPortsBusy(t *testing.T, addrs ...string) {
	t.Helper()
	for _, a := range addrs {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			t.Skipf("%s is in use: %v", a, err)
		}
		ln.Close()
	}
}

// newBridge makes a bridge over a FileSpooler with Receipt58 as a 58 mm receipt printer serving
// the role "receipt", Office as an ordinary printer, and allowedOrigin allowed.
func newBridge(t *testing.T, mutate func(*Config)) (*Bridge, string) {
	t.Helper()
	out := t.TempDir()
	c := Config{
		DataDir:  t.TempDir(),
		Spooler:  &job.FileSpooler{Dir: out, Names: []string{"Receipt58", "Office"}},
		Approver: refuse{},
		Version:  "test",
	}
	if mutate != nil {
		mutate(&c)
	}
	b, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	st := b.Store()
	for _, err := range []error{
		st.SetSite(allowedOrigin, store.Allowed),
		st.SetReceipt(store.ReceiptPrinter{Name: "Receipt58", RollMM: 58}),
		st.SetRolePrinter("receipt", "Receipt58"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return b, out
}

// runBridge starts b and returns a stop function that cancels it and waits for Run to return.
func runBridge(t *testing.T, b *Bridge) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	want := 1
	if b.tls != nil {
		want = 2
	}
	for len(b.Addrs()) < want {
		select {
		case err := <-done:
			t.Fatalf("Run returned early: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("bridge did not start listening")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var once bool
	stop = func() {
		if once {
			return
		}
		once = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after cancel")
		}
	}
	t.Cleanup(stop)
	return stop
}

func readStatuses(t *testing.T, c *websocket.Conn, id string) []string {
	t.Helper()
	var states []string
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var m protocol.JobStatus
		if err := c.ReadJSON(&m); err != nil {
			t.Fatalf("reading status of %s: %v (got %v)", id, err, states)
		}
		if m.Type == protocol.TypeJobStatus && m.ID == id {
			states = append(states, m.State)
			if m.State == protocol.StateDone || m.State == protocol.StateFailed {
				return states
			}
		}
	}
}

func assertLoopback(t *testing.T, addrs []string) {
	t.Helper()
	for _, a := range addrs {
		host, _, err := net.SplitHostPort(a)
		if err != nil {
			t.Fatalf("address %q: %v", a, err)
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			t.Errorf("listening on %q, which is not a loopback address", a)
		}
	}
}

func TestListenAddressesAreLoopback(t *testing.T) {
	assertLoopback(t, []string{PlainAddr, TLSAddr})
	if PlainAddr != "127.0.0.1:17890" || TLSAddr != "127.0.0.1:17891" {
		t.Errorf("addresses are %s and %s", PlainAddr, TLSAddr)
	}
}

func TestBridgeEndToEnd(t *testing.T) {
	skipIfPortsBusy(t, PlainAddr)
	b, out := newBridge(t, nil)
	stop := runBridge(t, b)
	assertLoopback(t, b.Addrs())
	if len(b.Addrs()) != 1 {
		t.Errorf("without a certificate the bridge listens on %v, want only the plain port", b.Addrs())
	}

	h := http.Header{"Origin": {allowedOrigin}}
	c, _, err := websocket.DefaultDialer.Dial("ws://"+PlainAddr, h)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var hello protocol.Hello
	if err := c.ReadJSON(&hello); err != nil || hello.Type != protocol.TypeHello || hello.Bridge != "test" {
		t.Fatalf("hello = %+v, %v", hello, err)
	}

	msg := `{"type":"print","id":"j1","kind":"receipt","printer":{"role":"receipt"},"data":{
		"version":"1","rollMM":58,"blocks":[
		{"type":"text","text":"Corner Shop","align":"center","bold":true},
		{"type":"row","columns":[{"text":"Milk","width":3},{"text":"2.00","width":1,"align":"right"}]},
		{"type":"cut"}]}}`
	if err := c.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	got := readStatuses(t, c, "j1")
	if len(got) == 0 || got[len(got)-1] != protocol.StateDone {
		t.Fatalf("statuses = %v, want to end in done", got)
	}

	files, _ := filepath.Glob(filepath.Join(out, "*-Receipt58.bin"))
	if len(files) != 1 {
		t.Fatalf("files = %v, want one .bin", files)
	}
	bin, _ := os.ReadFile(files[0])
	if !bytes.HasPrefix(bin, []byte{0x1B, 0x40}) || !bytes.HasSuffix(bin, []byte{0x1D, 0x56, 0x42, 0x00}) {
		t.Errorf("bytes start % X and end % X, want 1B 40 ... 1D 56 42 00", bin[:min(4, len(bin))], bin[max(0, len(bin)-4):])
	}

	// A site that is not allowed gets a 403 and no prompt answer.
	_, resp, err := websocket.DefaultDialer.Dial("ws://"+PlainAddr, http.Header{"Origin": {"http://evil.example"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("unknown origin: err=%v resp=%v, want 403", err, resp)
	}

	// Stopping the bridge drops the open connection and frees the port.
	stop()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := c.ReadMessage(); err == nil {
		t.Error("connection still open after the bridge stopped")
	}
	ln, err := net.Listen("tcp", PlainAddr)
	if err != nil {
		t.Errorf("port not freed: %v", err)
	} else {
		ln.Close()
	}
}

func selfSigned(t *testing.T, dir string) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
	cert, _ := x509.ParseCertificate(der)
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return
}

func TestBridgeTLSPortOnlyWithCertificate(t *testing.T) {
	skipIfPortsBusy(t, PlainAddr, TLSAddr)
	certFile, keyFile, pool := selfSigned(t, t.TempDir())
	b, _ := newBridge(t, func(c *Config) { c.CertFile, c.KeyFile = certFile, keyFile })
	runBridge(t, b)
	assertLoopback(t, b.Addrs())
	if len(b.Addrs()) != 2 {
		t.Fatalf("addresses = %v, want plain and TLS", b.Addrs())
	}
	d := websocket.Dialer{TLSClientConfig: &tls.Config{RootCAs: pool}, HandshakeTimeout: 5 * time.Second}
	c, _, err := d.Dial("wss://"+TLSAddr, http.Header{"Origin": {allowedOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var hello protocol.Hello
	if err := c.ReadJSON(&hello); err != nil || hello.Type != protocol.TypeHello {
		t.Fatalf("hello = %+v, %v", hello, err)
	}
}

func TestNewRejectsHalfACertificate(t *testing.T) {
	_, err := New(Config{DataDir: t.TempDir(), Spooler: &job.FakeSpooler{}, CertFile: "only-cert.pem"})
	if err == nil {
		t.Error("New accepted a certificate without a key")
	}
}

// protocolExample reads the print message marked "example:print" in docs/PROTOCOL.md.
func protocolExample(t *testing.T) (msg protocol.Print, raw []byte) {
	t.Helper()
	doc, err := os.ReadFile("docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may have CRLF line ends.
	text := strings.ReplaceAll(string(doc), "\r\n", "\n")
	_, after, ok := strings.Cut(text, "<!-- example:print -->")
	if !ok {
		t.Fatal("docs/PROTOCOL.md has no <!-- example:print --> marker")
	}
	_, after, _ = strings.Cut(after, "```json\n")
	body, _, _ := strings.Cut(after, "\n```")
	if err := json.Unmarshal([]byte(body), &msg); err != nil {
		t.Fatalf("example is not valid JSON: %v", err)
	}
	return msg, []byte(body)
}

func TestProtocolExampleReceiptPrintsAndHasInkOnEveryTextLine(t *testing.T) {
	ex, _ := protocolExample(t)
	if ex.Type != protocol.TypePrint || ex.Kind != protocol.KindReceipt || ex.ID == "" {
		t.Fatalf("example is %+v", ex)
	}
	doc, err := receipt.Parse(ex.Data)
	if err != nil {
		t.Fatalf("example receipt is not valid: %v", err)
	}
	b, out := newBridge(t, nil)

	// By role: the 58 mm receipt printer, ESC/POS bytes.
	run := func(id string, p protocol.Target) {
		m := ex
		m.ID, m.Printer = id, p
		if err := b.disp.Run(context.Background(), queue.Job{Origin: allowedOrigin, Msg: m}); err != nil {
			t.Fatalf("print %s: %v", id, err)
		}
	}
	run("role", protocol.Target{Role: "receipt"})
	// By name to an ordinary printer: the same receipt as a PNG image (the FileSpooler image path).
	run("office", protocol.Target{Name: "Office"})

	if bins, _ := filepath.Glob(filepath.Join(out, "*-Receipt58.bin")); len(bins) != 1 {
		t.Fatalf("receipt printer files = %v, want one .bin", bins)
	}
	pngs, _ := filepath.Glob(filepath.Join(out, "*-Office.png"))
	if len(pngs) != 1 {
		t.Fatalf("office files = %v, want one .png", pngs)
	}
	if dest := os.Getenv("PRINTBRIDGE_EXAMPLE_PNG"); dest != "" { // for looking at it by hand
		data, _ := os.ReadFile(pngs[0])
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(pngs[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}

	// Locate each block's band by drawing growing prefixes of the document: the height added by
	// block i is its band. Every text line and every row cell must have black pixels in it.
	shaper, err := render.NewShaper()
	if err != nil {
		t.Fatal(err)
	}
	width := render.DotsFor(80)
	if img.Bounds().Dx() != width {
		t.Fatalf("png is %d wide, want %d", img.Bounds().Dx(), width)
	}
	margin := int(doc.MarginMM * 8)
	heightOf := func(n int) int {
		p := doc
		p.Blocks = doc.Blocks[:n]
		page, err := shaper.Render(p, width)
		if err != nil {
			t.Fatal(err)
		}
		return page.Img.Bounds().Dy()
	}
	hasInk := func(r image.Rectangle) bool {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if r, _, _, _ := img.At(x, y).RGBA(); r < 0x8000 {
					return true
				}
			}
		}
		return false
	}
	inner := width - 2*margin
	checked := 0
	for i, blk := range doc.Blocks {
		top, bottom := heightOf(i)-margin, heightOf(i+1)-margin
		switch blk.Type {
		case "text":
			if bottom <= top || !hasInk(image.Rect(margin, top, margin+inner, bottom)) {
				t.Errorf("block %d (text %q) has no ink in rows %d-%d", i, blk.Text, top, bottom)
			}
			checked++
		case "row":
			total, share := 0, 0
			for _, c := range blk.Columns {
				total += c.Width
			}
			for j, c := range blk.Columns {
				x0 := margin + inner*share/total
				share += c.Width
				x1 := margin + inner*share/total
				if bottom <= top || !hasInk(image.Rect(x0, top, x1, bottom)) {
					t.Errorf("block %d column %d (%q) has no ink in rows %d-%d", i, j, c.Text, top, bottom)
				}
			}
			checked++
		}
	}
	if checked < 8 {
		t.Errorf("only %d text and row blocks checked; the example should hold more", checked)
	}
	for _, script := range []string{"ආයුබෝවන්", "வணக்கம்", "مرحبا"} {
		if !strings.Contains(string(ex.Data), script) {
			t.Errorf("example has no %q", script)
		}
	}
}

func TestRunIsSingleUse(t *testing.T) {
	skipIfPortsBusy(t, PlainAddr)
	b, _ := newBridge(t, nil)
	stop := runBridge(t, b)
	if err := b.Run(context.Background()); err == nil {
		t.Error("second Run while running: want an error")
	}
	stop()
	if err := b.Run(context.Background()); err == nil {
		t.Error("Run after stopping: want an error")
	}
}

func TestOnStatusSeesEveryStatus(t *testing.T) {
	var mu sync.Mutex
	var states []string
	done := make(chan struct{})
	b, _ := newBridge(t, func(c *Config) {
		c.PlainAddr = "127.0.0.1:0"
		c.OnStatus = func(origin string, s protocol.JobStatus) {
			if origin != allowedOrigin || s.ID != "os1" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			states = append(states, s.State)
			if s.State == protocol.StateDone {
				close(done)
			}
		}
	})
	runBridge(t, b)
	c, _, err := websocket.DefaultDialer.Dial("ws://"+b.Addrs()[0], http.Header{"Origin": {allowedOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	msg := protocol.Print{Type: protocol.TypePrint, ID: "os1", Kind: protocol.KindRaw,
		Printer: protocol.Target{Name: "Office"}, Data: json.RawMessage(`"eA=="`)}
	if err := c.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("no done status")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(states, ",") != "queued,printing,done" {
		t.Fatalf("states = %v", states)
	}
}

func TestBridgeRevokeClosesConnection(t *testing.T) {
	b, _ := newBridge(t, func(c *Config) { c.PlainAddr = "127.0.0.1:0" })
	runBridge(t, b)
	c, _, err := websocket.DefaultDialer.Dial("ws://"+b.Addrs()[0], http.Header{"Origin": {allowedOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := c.ReadMessage(); err != nil { // hello: the connection is registered
		t.Fatal(err)
	}
	b.Store().SetSite(allowedOrigin, store.Blocked)
	b.Revoke(allowedOrigin)
	for {
		_, _, err := c.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != websocket.ClosePolicyViolation {
			t.Fatalf("read error = %v, want close 1008", err)
		}
		return
	}
}

func TestTestPrintSkipsSiteCheck(t *testing.T) {
	sp := &job.FakeSpooler{Names: []string{"Receipt58", "Office"}}
	b, err := New(Config{DataDir: t.TempDir(), Spooler: sp, Approver: refuse{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Store().SetReceipt(store.ReceiptPrinter{Name: "Receipt58", RollMM: 58}); err != nil {
		t.Fatal(err)
	}
	if len(b.Store().Sites()) != 0 {
		t.Fatal("test needs no stored site")
	}
	if err := b.TestPrint(context.Background(), "Receipt58"); err != nil {
		t.Fatal(err)
	}
	calls := sp.Calls()
	if len(calls) != 1 || calls[0].Method != "PrintRaw" || calls[0].Printer != "Receipt58" || len(calls[0].Bytes) == 0 {
		t.Fatalf("receipt printer calls = %+v", calls)
	}
	if err := b.TestPrint(context.Background(), "Office"); err != nil {
		t.Fatal(err)
	}
	calls = sp.Calls()
	if len(calls) != 2 || calls[1].Method != "PrintImage" || calls[1].Printer != "Office" {
		t.Fatalf("office printer calls = %+v", calls)
	}
	if err := b.TestPrint(context.Background(), "Nope"); err == nil {
		t.Fatal("unknown printer must fail")
	}
}

func TestPreviewReceipt(t *testing.T) {
	b, _ := newBridge(t, nil)
	for roll, width := range map[int]int{58: 384, 80: 576} {
		data, err := b.PreviewReceipt(roll)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("roll %d: not a PNG: %v", roll, err)
		}
		if cfg.Width != width || cfg.Height < 100 {
			t.Errorf("roll %d: %dx%d, want width %d", roll, cfg.Width, cfg.Height, width)
		}
	}
}

func TestNewRejectsNonLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", "192.168.1.5:0", ":0", "localhost:0", "nonsense"} {
		for _, field := range []string{"plain", "tls"} {
			_, err := New(Config{DataDir: t.TempDir(), Spooler: &job.FakeSpooler{},
				PlainAddr: map[bool]string{field == "plain": addr}[true],
				TLSAddr:   map[bool]string{field == "tls": addr}[true]})
			if err == nil {
				t.Errorf("%s %q accepted", field, addr)
			}
		}
	}
	if _, err := New(Config{DataDir: t.TempDir(), Spooler: &job.FakeSpooler{}, PlainAddr: "127.0.0.1:0", TLSAddr: "[::1]:0"}); err != nil {
		t.Fatalf("loopback rejected: %v", err)
	}
}

// A website lists the models, sets a printer up, previews on it and prints labels on it.
func TestModelsSetupPreviewAndLabels(t *testing.T) {
	b, out := newBridge(t, func(c *Config) {
		c.PlainAddr = "127.0.0.1:0"
		c.Spooler.(*job.FileSpooler).Names = []string{"Receipt58", "Office", "TSC TE200"}
		c.Drivers = func() (map[string]string, error) {
			return map[string]string{"Office": "EPSON TM-T88V Receipt"}, nil
		}
	})
	runBridge(t, b)
	c, _, err := websocket.DefaultDialer.Dial("ws://"+b.Addrs()[0], map[string][]string{"Origin": {allowedOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(20 * time.Second))
	ask := func(msg string, into any) {
		t.Helper()
		if msg != "" {
			if err := c.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.ReadJSON(into); err != nil {
			t.Fatal(err)
		}
	}
	var hello protocol.Hello
	if ask("", &hello); len(hello.Features) != 3 {
		t.Errorf("features %v", hello.Features)
	}
	var ms struct{ Models []models.Model }
	if ask(`{"type":"models.list"}`, &ms); len(ms.Models) != len(models.All()) {
		t.Errorf("%d models", len(ms.Models))
	}
	var ps protocol.Printers
	ask(`{"type":"printers.list"}`, &ps)
	if ps.Printers[1].SuggestModel != "epson-tm-t88v" || ps.Printers[2].SuggestModel != "tsc-te200" {
		t.Errorf("suggestions: %+v", ps.Printers)
	}
	ps = protocol.Printers{}
	ask(`{"type":"printer.setup","name":"TSC TE200","model":"tsc-te200","density":9,"offsetXMM":1.5,"roles":["label"]}`, &ps)
	if p := ps.Printers[2]; !p.Label || p.Model != "tsc-te200" || p.Density != 9 || p.OffsetXMM != 1.5 || p.SuggestModel != "" || len(p.Roles) != 1 {
		t.Errorf("after setup: %+v", p)
	}
	ps = protocol.Printers{}
	ask(`{"type":"printer.setup","name":"Office","model":"epson-tm-t88v","roles":["receipt"]}`, &ps)
	if p := ps.Printers[1]; !p.Receipt || p.RollMM != 80 || p.Roles[0] != "receipt" || len(ps.Printers[0].Roles) != 0 {
		t.Errorf("after setup: %+v", ps.Printers)
	}
	for _, bad := range []string{`"name":"Gone","model":"tsc-te200"`, `"name":"Office","model":"nope"`,
		`"name":"Office","model":"epson-tm-t88v","rollMM":58`, `"name":"TSC TE200","model":"tsc-te200","density":99`,
		`"name":"Office","model":"epson-tm-t88v","roles":["boss"]`} {
		var e protocol.Error
		if ask(`{"type":"printer.setup",`+bad+`}`, &e); e.Code != "setup_error" {
			t.Errorf("%s: %+v", bad, e)
		}
	}
	var pr protocol.PreviewResult
	ask(`{"type":"preview","id":"p1","kind":"receipt","printer":{"role":"receipt"},"data":`+string(sampleReceipt)+`}`, &pr)
	if pr.ID != "p1" || pr.Error != "" || len(pr.Sheets) != 1 || pr.Sheets[0].WidthMM < 79.5 || len(pr.Sheets[0].PNG) == 0 {
		t.Errorf("receipt preview: %q %d sheets", pr.Error, len(pr.Sheets))
	}
	pr = protocol.PreviewResult{}
	ask(`{"type":"preview","id":"p2","kind":"label","model":"zebra-zd220","data":`+string(sampleLabel)+`}`, &pr)
	if pr.ID != "p2" || pr.Error != "" || len(pr.Sheets) != 1 || pr.Sheets[0].HeightMM != 25 {
		t.Errorf("label preview: %+v", pr)
	}
	pr = protocol.PreviewResult{}
	if ask(`{"type":"preview","id":"p3","kind":"label","data":{}}`, &pr); pr.Error == "" || pr.ID != "p3" {
		t.Errorf("bad preview: %+v", pr)
	}

	print := func(id, printer string) []string {
		t.Helper()
		if err := c.WriteJSON(protocol.Print{Type: "print", ID: id, Kind: "label", Printer: protocol.Target{Name: printer}, Data: sampleLabel}); err != nil {
			t.Fatal(err)
		}
		return readStatuses(t, c, id)
	}
	if s := print("l1", "TSC TE200"); s[len(s)-1] != "done" {
		t.Errorf("label print: %v", s)
	}
	if s := print("l2", "Receipt58"); s[len(s)-1] != "failed" {
		t.Errorf("labels on a receipt printer: %v", s)
	}
	raw, err := os.ReadFile(filepath.Join(out, "1-TSC_TE200.bin"))
	if err != nil || !bytes.HasPrefix(raw, []byte("SIZE 50 mm,25 mm\r\nGAP 2 mm,0 mm\r\n")) || !bytes.Contains(raw, []byte("DENSITY 9\r\n")) {
		t.Errorf("label bytes: %.80q %v", raw, err)
	}
	if err := b.TestPrint(context.Background(), "TSC TE200"); err != nil {
		t.Error(err)
	}
}
