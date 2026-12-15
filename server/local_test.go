package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/queue"
	"github.com/hmmdlthf/trayspool/store"
)

const site = "https://shop.example"

// fakeApprover answers with decision, or waits for release (or ctx) when block is set.
type fakeApprover struct {
	decision store.Decision
	block    bool
	release  chan struct{}
	calls    atomic.Int32
}

func (a *fakeApprover) Ask(ctx context.Context, origin string) (store.Decision, error) {
	a.calls.Add(1)
	if a.block {
		select {
		case <-ctx.Done():
			return store.Unknown, ctx.Err()
		case <-a.release:
		}
	}
	return a.decision, nil
}

type rig struct {
	dir     string
	store   *store.Store
	spooler *job.FakeSpooler
	disp    *job.Dispatcher
	local   *Local
	srv     *httptest.Server
	url     string
}

func newRig(t *testing.T, ap Approver) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetRolePrinter("receipt", "Till"); err != nil {
		t.Fatal(err)
	}
	sp := &job.FakeSpooler{Names: []string{"Till"}}
	d := &job.Dispatcher{Spooler: sp, Store: st}
	l := &Local{Store: st, Printers: d.Printers, Approver: ap, BridgeVersion: "test"}
	q, err := queue.New(filepath.Join(dir, "queue"), d.Run, l.Notify)
	if err != nil {
		t.Fatal(err)
	}
	l.Queue = q
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Start(ctx); close(done) }()
	srv := httptest.NewServer(l.Handler())
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		cancel()
		<-done
	})
	return &rig{dir: dir, store: st, spooler: sp, disp: d, local: l, srv: srv, url: "ws" + strings.TrimPrefix(srv.URL, "http")}
}

func (r *rig) dial(t *testing.T, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	c, resp, err := websocket.DefaultDialer.Dial(r.url, h)
	if c != nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, resp, err
}

func (r *rig) connect(t *testing.T, origin string) *websocket.Conn {
	t.Helper()
	c, _, err := r.dial(t, origin)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	var h protocol.Hello
	readJSON(t, c, &h)
	if h.Type != protocol.TypeHello {
		t.Fatalf("first message type = %q, want hello", h.Type)
	}
	return c
}

func readJSON(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := c.ReadJSON(v); err != nil {
		t.Fatalf("read: %v", err)
	}
}

func expectRefused(t *testing.T, r *rig, origin string) {
	t.Helper()
	_, resp, err := r.dial(t, origin)
	if err == nil {
		t.Fatal("connection accepted, want refused")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("response = %v (err %v), want 403", resp, err)
	}
}

func TestNoOriginRefused(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	expectRefused(t, r, "")
	if ap.calls.Load() != 0 {
		t.Fatal("approver asked for a request without an origin")
	}
}

func TestUnparseableOriginRefused(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	expectRefused(t, r, "null")
	if ap.calls.Load() != 0 {
		t.Fatal("approver asked for an origin the store cannot parse")
	}
}

func TestBlockedOriginRefused(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	if err := r.store.SetSite(site, store.Blocked); err != nil {
		t.Fatal(err)
	}
	expectRefused(t, r, site)
	if ap.calls.Load() != 0 {
		t.Fatal("approver asked about a blocked site")
	}
}

func TestUnknownOriginAskedThenRemembered(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)

	c, _, err := r.dial(t, site)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	var h protocol.Hello
	readJSON(t, c, &h)
	if h.Type != protocol.TypeHello || h.Version != "1" || h.Bridge != "test" {
		t.Fatalf("hello = %+v", h)
	}
	if got := r.store.Site(site).Decision; got != store.Allowed {
		t.Fatalf("stored decision = %q, want allowed", got)
	}

	r.connect(t, site+"/") // same origin, different spelling
	if n := ap.calls.Load(); n != 1 {
		t.Fatalf("approver called %d times, want 1", n)
	}
}

func TestUnknownOriginBlockedIsRemembered(t *testing.T) {
	ap := &fakeApprover{decision: store.Blocked}
	r := newRig(t, ap)
	expectRefused(t, r, site)
	expectRefused(t, r, site)
	if n := ap.calls.Load(); n != 1 {
		t.Fatalf("approver called %d times, want 1", n)
	}
	if got := r.store.Site(site).Decision; got != store.Blocked {
		t.Fatalf("stored decision = %q, want blocked", got)
	}
}

func TestAskTimeoutNotRemembered(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed, block: true, release: make(chan struct{})}
	r := newRig(t, ap)
	r.local.AskTimeout = 50 * time.Millisecond
	expectRefused(t, r, site)
	if got := r.store.Site(site).Decision; got != store.Unknown {
		t.Fatalf("stored decision = %q, want unknown", got)
	}
}

func TestConcurrentConnectionsShareOneAsk(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed, block: true, release: make(chan struct{})}
	r := newRig(t, ap)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, _, err := websocket.DefaultDialer.Dial(r.url, http.Header{"Origin": {site}})
			if err != nil {
				errs <- err
				return
			}
			c.Close()
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for ap.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let the second connection arrive at the pending ask
	close(ap.release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("dial: %v", err)
	}
	if n := ap.calls.Load(); n != 1 {
		t.Fatalf("approver called %d times, want 1", n)
	}
}

func allow(t *testing.T, r *rig) {
	t.Helper()
	if err := r.store.SetSite(site, store.Allowed); err != nil {
		t.Fatal(err)
	}
}

func TestPrintersList(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)
	if err := c.WriteJSON(protocol.PrintersList{Type: protocol.TypePrintersList}); err != nil {
		t.Fatal(err)
	}
	var p protocol.Printers
	readJSON(t, c, &p)
	if p.Type != protocol.TypePrinters || len(p.Printers) != 1 || p.Printers[0].Name != "Till" ||
		len(p.Printers[0].Roles) != 1 || p.Printers[0].Roles[0] != "receipt" {
		t.Fatalf("printers = %+v", p)
	}
}

func printMsg(id string, data []byte) protocol.Print {
	raw, _ := json.Marshal(base64.StdEncoding.EncodeToString(data))
	return protocol.Print{
		Type:    protocol.TypePrint,
		ID:      id,
		Kind:    protocol.KindRaw,
		Printer: protocol.Target{Role: "receipt"},
		Data:    raw,
	}
}

// readStatusUntil reads job.status messages for id until state, returning the states seen.
func readStatusUntil(t *testing.T, c *websocket.Conn, id, state string) []string {
	t.Helper()
	var seen []string
	for {
		var s protocol.JobStatus
		readJSON(t, c, &s)
		if s.Type != protocol.TypeJobStatus || s.ID != id {
			t.Fatalf("unexpected message %+v", s)
		}
		seen = append(seen, s.State)
		if s.State == state {
			return seen
		}
		if s.State == protocol.StateFailed {
			t.Fatalf("job failed: %s", s.Error)
		}
	}
}

func TestPrintFlow(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)
	body := []byte("\x1b@hello")

	if err := c.WriteJSON(printMsg("job-1", body)); err != nil {
		t.Fatal(err)
	}
	seen := readStatusUntil(t, c, "job-1", protocol.StateDone)
	if seen[0] != protocol.StateQueued {
		t.Fatalf("first status = %q, want queued (all: %v)", seen[0], seen)
	}
	calls := r.spooler.Calls()
	if len(calls) != 1 || calls[0].Printer != "Till" || string(calls[0].Bytes) != string(body) {
		t.Fatalf("spooler calls = %+v", calls)
	}
	if r.store.Site(site).LastUsedAt.IsZero() {
		t.Fatal("site was not touched on print")
	}

	if err := c.WriteJSON(printMsg("job-1", body)); err != nil {
		t.Fatal(err)
	}
	var s protocol.JobStatus
	readJSON(t, c, &s)
	if s.Type != protocol.TypeJobStatus || s.ID != "job-1" || s.State != protocol.StateDone {
		t.Fatalf("resend status = %+v, want done", s)
	}
	if n := len(r.spooler.Calls()); n != 1 {
		t.Fatalf("spooler called %d times, want 1", n)
	}
}

func TestStatusReachesEveryConnectionOfTheSite(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	a := r.connect(t, site)
	b := r.connect(t, site)
	if err := a.WriteJSON(printMsg("job-2", []byte("x"))); err != nil {
		t.Fatal(err)
	}
	readStatusUntil(t, a, "job-2", protocol.StateDone)
	readStatusUntil(t, b, "job-2", protocol.StateDone)
}

func TestBadRequestsKeepConnectionOpen(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)

	both := printMsg("job-3", []byte("x"))
	both.Printer = protocol.Target{Role: "receipt", Name: "Till"}
	noID := printMsg("", []byte("x"))
	withOptions := func(o protocol.Options) protocol.Print {
		m := printMsg("job-o", []byte("x"))
		m.Options = o
		return m
	}
	badRole := printMsg("job-r", []byte("x"))
	badRole.Printer = protocol.Target{Role: "report"}
	for _, msg := range []any{
		"not json",
		map[string]string{"type": "launch.missiles"},
		map[string]string{"nothing": "here"},
		both,
		noID,
		badRole,
		withOptions(protocol.Options{Copies: 101}),
		withOptions(protocol.Options{Orientation: "sideways"}),
		withOptions(protocol.Options{PaperMM: [2]int{5, 100}}),
		withOptions(protocol.Options{MarginMM: 51}),
	} {
		var err error
		if s, ok := msg.(string); ok {
			err = c.WriteMessage(websocket.TextMessage, []byte(s))
		} else {
			err = c.WriteJSON(msg)
		}
		if err != nil {
			t.Fatal(err)
		}
		var e protocol.Error
		readJSON(t, c, &e)
		if e.Type != protocol.TypeError || e.Code != "bad_request" || e.Message == "" {
			t.Fatalf("reply to %v = %+v, want bad_request", msg, e)
		}
	}
	if err := c.WriteJSON(protocol.PrintersList{Type: protocol.TypePrintersList}); err != nil {
		t.Fatal(err)
	}
	var p protocol.Printers
	readJSON(t, c, &p)
	if p.Type != protocol.TypePrinters {
		t.Fatalf("after errors got %+v, want printers", p)
	}
	if n := len(r.spooler.Calls()); n != 0 {
		t.Fatalf("spooler called %d times, want 0", n)
	}
}

func TestOversizedMessageClosed(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)

	go c.WriteMessage(websocket.TextMessage, make([]byte, 11<<20)) // may fail once the server closes
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, _, err := c.ReadMessage()
	var ce *websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.CloseMessageTooBig {
		t.Fatalf("read error = %v, want close 1009", err)
	}
}

func TestSiteBlockedAfterConnectIsClosed(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)
	if err := r.store.SetSite(site, store.Blocked); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteJSON(printMsg("job-4", []byte("x"))); err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := c.ReadMessage()
	var ce *websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.ClosePolicyViolation {
		t.Fatalf("read error = %v, want close 1008", err)
	}
	time.Sleep(50 * time.Millisecond) // a wrongly queued job would have printed by now
	if n := len(r.spooler.Calls()); n != 0 {
		t.Fatalf("spooler called %d times, want 0", n)
	}
}

func TestSiteRemovedAfterConnectIsClosed(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)
	if err := r.store.RemoveSite(site); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteJSON(protocol.PrintersList{Type: protocol.TypePrintersList}); err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := c.ReadMessage()
	var ce *websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.ClosePolicyViolation {
		t.Fatalf("read error = %v, want close 1008", err)
	}
}

func TestPlainHTTPRequestNotAsked(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	req, err := http.NewRequest(http.MethodGet, r.srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", site)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if n := ap.calls.Load(); n != 0 {
		t.Fatalf("approver called %d times, want 0", n)
	}
	if got := r.store.Site(site).Decision; got != store.Unknown {
		t.Fatalf("stored decision = %q, want unknown", got)
	}
}

// readError reads messages until an error message, skipping job statuses.
func readError(t *testing.T, c *websocket.Conn) protocol.Error {
	t.Helper()
	for {
		var e protocol.Error
		readJSON(t, c, &e)
		if e.Type == protocol.TypeError {
			return e
		}
	}
}

func TestQueueErrorHidesDetails(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)
	if err := os.RemoveAll(filepath.Join(r.dir, "queue")); err != nil { // the job file cannot be written
		t.Fatal(err)
	}
	if err := c.WriteJSON(printMsg("job-q", []byte("x"))); err != nil {
		t.Fatal(err)
	}
	e := readError(t, c)
	if e.Code != CodeQueueError || e.Message != "could not queue the job" {
		t.Fatalf("error = %+v, want queue_error could not queue the job", e)
	}
	if !strings.Contains(buf.String(), r.dir) {
		t.Errorf("log = %q, want the detail", buf.String())
	}
}

func TestQueueFullReported(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // runs before the rig's cleanup
	r.disp.Pick = func(context.Context, string, []protocol.PrinterInfo) (string, error) {
		<-release // the first job waits here, so the others stay queued
		return "", errors.New("released")
	}
	c := r.connect(t, site)
	for i := range queue.MaxPendingPerOrigin {
		m := printMsg(fmt.Sprint("k", i), []byte("x"))
		m.Printer = protocol.Target{Role: "kitchen"} // not mapped: asks
		if err := c.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	m := printMsg("one-more", []byte("x"))
	if err := c.WriteJSON(m); err != nil {
		t.Fatal(err)
	}
	if e := readError(t, c); e.Code != CodeQueueError || e.Message != "queue full" {
		t.Fatalf("error = %+v, want queue_error queue full", e)
	}
}

func expectClosed1008(t *testing.T, c *websocket.Conn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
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

func TestRevokeClosesTheSitesConnections(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	const other = "https://other.example"
	if err := r.store.SetSite(other, store.Allowed); err != nil {
		t.Fatal(err)
	}
	a := r.connect(t, site)
	b := r.connect(t, site)
	o := r.connect(t, other)
	r.local.Revoke("HTTPS://Shop.Example:443") // normalised like the store
	expectClosed1008(t, a)
	expectClosed1008(t, b)
	// The other site is untouched.
	if err := o.WriteJSON(protocol.PrintersList{Type: protocol.TypePrintersList}); err != nil {
		t.Fatal(err)
	}
	var p protocol.Printers
	readJSON(t, o, &p)
	if p.Type != protocol.TypePrinters {
		t.Fatalf("other site got %+v", p)
	}
}

func TestOnePromptAtATime(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed, block: true, release: make(chan struct{})}
	r := newRig(t, ap)
	first := make(chan error, 1)
	go func() {
		c, _, err := websocket.DefaultDialer.Dial(r.url, http.Header{"Origin": {site}})
		if c != nil {
			c.Close()
		}
		first <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for ap.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	// Another unknown site is refused at once while the first prompt is open.
	start := time.Now()
	expectRefused(t, r, "https://other.example")
	if el := time.Since(start); el > time.Second {
		t.Errorf("refusal took %v, want immediate", el)
	}
	if n := ap.calls.Load(); n != 1 {
		t.Fatalf("approver called %d times, want 1", n)
	}
	close(ap.release)
	if err := <-first; err != nil {
		t.Fatalf("first site: %v", err)
	}
}

func TestCooldownAfterUnansweredPrompt(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed, block: true, release: make(chan struct{})}
	r := newRig(t, ap)
	r.local.AskTimeout = 50 * time.Millisecond
	r.local.AskCooldown = 300 * time.Millisecond
	expectRefused(t, r, site) // times out
	expectRefused(t, r, site) // cooling down: no prompt
	if n := ap.calls.Load(); n != 1 {
		t.Fatalf("approver called %d times, want 1", n)
	}
	time.Sleep(350 * time.Millisecond)
	close(ap.release) // the next prompt is answered
	r.connect(t, site)
	if n := ap.calls.Load(); n != 2 {
		t.Fatalf("approver called %d times, want 2", n)
	}
}

func TestAskCooldownDefault(t *testing.T) {
	if DefaultAskCooldown != 30*time.Second {
		t.Errorf("DefaultAskCooldown = %v", DefaultAskCooldown)
	}
}

func TestPrintHTMLOtherOriginRejected(t *testing.T) {
	r := newRig(t, &fakeApprover{})
	allow(t, r)
	c := r.connect(t, site)
	for _, data := range []string{
		`{"url":"https://other.example/x"}`,
		`{"url":"file:///c:/x"}`,
		`{"html":"<p>","url":"` + site + `/r"}`,
		`{}`,
	} {
		m := printMsg("h1", nil)
		m.Kind = protocol.KindHTML
		m.Data = json.RawMessage(data)
		if err := c.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
		if e := readError(t, c); e.Code != CodeBadRequest || e.Message == "" {
			t.Fatalf("%s: error = %+v", data, e)
		}
	}
	// Nothing was queued: the next message is the printer list, not a job status.
	if err := c.WriteJSON(protocol.PrintersList{Type: protocol.TypePrintersList}); err != nil {
		t.Fatal(err)
	}
	var p protocol.Printers
	readJSON(t, c, &p)
	if p.Type != protocol.TypePrinters {
		t.Fatalf("next message = %+v", p)
	}
	if n := len(r.spooler.Calls()); n != 0 {
		t.Fatalf("spooler got %d calls", n)
	}
}

// dialWith dials the rig with Origin site and the extra headers h (Host goes in req.Host).
func (r *rig) dialWith(t *testing.T, host, userAgent string) (*http.Response, error) {
	t.Helper()
	h := http.Header{"Origin": {site}}
	if host != "" {
		h.Set("Host", host)
	}
	if userAgent != "" {
		h.Set("User-Agent", userAgent)
	}
	c, resp, err := websocket.DefaultDialer.Dial(r.url, h)
	if c != nil {
		c.Close()
		return resp, nil
	}
	return resp, err
}

func TestHostMustBeLoopbackWithThePort(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	if err := r.store.SetSite(site, store.Allowed); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(r.srv.URL, "http://"))
	for _, host := range []string{
		"localtest.me:" + port,
		"127.0.0.1.nip.io:" + port,
		"evil.example:" + port,
		"evil.example",
		"127.0.0.1:1",
		"127.0.0.1",
		"localhost.:" + port,
		"127.0.0.2:" + port,
	} {
		resp, err := r.dialWith(t, host, "")
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("Host %q: response %v, err %v; want 403", host, resp, err)
		}
	}
	for _, host := range []string{"127.0.0.1:" + port, "localhost:" + port, "LOCALHOST:" + port} {
		if resp, err := r.dialWith(t, host, ""); err != nil {
			t.Errorf("Host %q refused: %v %v", host, resp, err)
		}
	}
	if n := ap.calls.Load(); n != 0 {
		t.Fatalf("approver called %d times, want 0", n)
	}
}

func TestIPv6LoopbackHostAccepted(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback:", err)
	}
	r := newRig(t, &fakeApprover{decision: store.Allowed})
	if err := r.store.SetSite(site, store.Allowed); err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: r.local.Handler()}}
	srv.Start()
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	c, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {site}})
	if err != nil {
		t.Fatalf("[::1] refused: %v %v", resp, err)
	}
	c.Close()
}

func TestRendererUserAgentRefused(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	if err := r.store.SetSite(site, store.Allowed); err != nil {
		t.Fatal(err)
	}
	ua := "Mozilla/5.0 (Windows NT 10.0) Chrome/131.0 Edg/131.0 " + RendererUserAgentToken
	resp, err := r.dialWith(t, "", ua)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("renderer: response %v, err %v; want 403", resp, err)
	}
	if n := ap.calls.Load(); n != 0 {
		t.Fatalf("approver called %d times, want 0", n)
	}
}

func TestRendererOriginRefusedWithoutPrompt(t *testing.T) {
	ap := &fakeApprover{decision: store.Allowed}
	r := newRig(t, ap)
	for _, o := range []string{"https://trayspool-page.invalid", "HTTPS://TraySpool-Page.Invalid:443", "https://x.invalid"} {
		expectRefused(t, r, o)
	}
	if n := ap.calls.Load(); n != 0 {
		t.Fatalf("approver called %d times, want 0", n)
	}
	// Even if it was somehow stored as allowed.
	if err := r.store.SetSite("https://trayspool-page.invalid", store.Allowed); err != nil {
		t.Fatal(err)
	}
	expectRefused(t, r, "https://trayspool-page.invalid")
}

func TestPlainHTTPWithBadHostOrRendererRefused(t *testing.T) {
	r := newRig(t, &fakeApprover{decision: store.Allowed})
	for _, tc := range []struct{ host, ua string }{{"evil.example", ""}, {"", "x " + RendererUserAgentToken}} {
		req, _ := http.NewRequest(http.MethodGet, r.srv.URL, nil)
		if tc.host != "" {
			req.Host = tc.host
		}
		if tc.ua != "" {
			req.Header.Set("User-Agent", tc.ua)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || strings.Contains(string(body), "version") {
			t.Fatalf("%+v: status %d body %q, want 403", tc, resp.StatusCode, body)
		}
	}
}
