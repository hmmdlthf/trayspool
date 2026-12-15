package host

import (
	"encoding/json"
	"io"
	"log"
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
	"github.com/hmmdlthf/trayspool/protocol"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard) // the host logs details the tests provoke on purpose
	os.Exit(m.Run())
}

const shopOrigin = "http://shop.localhost:8080"

// recorder collects the events a Host emits.
type recorder struct {
	mu     sync.Mutex
	events []map[string]any
	used   map[int]bool
}

func (r *recorder) emit(b []byte) {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		panic("event is not JSON: " + string(b))
	}
	r.mu.Lock()
	r.events = append(r.events, m)
	r.mu.Unlock()
}

// next returns the first event of kind not returned before, waiting up to 5 s.
func (r *recorder) next(t *testing.T, kind string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for i, e := range r.events {
			if e["event"] == kind && !r.used[i] {
				if r.used == nil {
					r.used = map[int]bool{}
				}
				r.used[i] = true
				r.mu.Unlock()
				return e
			}
		}
		r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %q event within 5s", kind)
	return nil
}

// count returns how many events of kind were emitted.
func (r *recorder) count(kind string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e["event"] == kind {
			n++
		}
	}
	return n
}

func eventID(t *testing.T, e map[string]any) int64 {
	t.Helper()
	id, ok := e["id"].(float64)
	if !ok {
		t.Fatalf("event has no id: %v", e)
	}
	return int64(id)
}

// newHost makes a Host over a FakeSpooler with the printers Office, Kitchen and
// "EPSON TM-T20II Receipt", listening on free loopback ports. It is not started.
func newHost(t *testing.T, mutate func(*Config)) (*Host, *recorder, *job.FakeSpooler) {
	t.Helper()
	rec := &recorder{}
	sp := &job.FakeSpooler{Names: []string{"Office", "Kitchen", "EPSON TM-T20II Receipt"}}
	c := Config{
		DataDir:   t.TempDir(),
		TLSDir:    t.TempDir(),
		Version:   "test",
		PlainAddr: "127.0.0.1:0",
		TLSAddr:   "127.0.0.1:0",
		Spooler:   sp,
		Emit:      rec.emit,
	}
	if mutate != nil {
		mutate(&c)
	}
	h, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Stop)
	return h, rec, sp
}

// startHost is newHost followed by a successful Start.
func startHost(t *testing.T, mutate func(*Config)) (*Host, *recorder, *job.FakeSpooler) {
	t.Helper()
	h, rec, sp := newHost(t, mutate)
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	return h, rec, sp
}

// call runs a Call and returns its result, failing the test on an error answer.
func call(t *testing.T, h *Host, method string, params any) json.RawMessage {
	t.Helper()
	res, errText := callRaw(t, h, method, params)
	if errText != "" {
		t.Fatalf("%s: %s", method, errText)
	}
	return res
}

func callRaw(t *testing.T, h *Host, method string, params any) (json.RawMessage, string) {
	t.Helper()
	req := map[string]any{"method": method}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var ans struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	out := h.Call(b)
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatalf("%s: answer %s is not JSON: %v", method, out, err)
	}
	return ans.Result, ans.Error
}

type statusResult struct {
	Version    string   `json:"version"`
	Addrs      []string `json:"addrs"`
	Secure     bool     `json:"secure"`
	StartError string   `json:"startError"`
}

func hostStatus(t *testing.T, h *Host) statusResult {
	t.Helper()
	var s statusResult
	if err := json.Unmarshal(call(t, h, "status", nil), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func dial(t *testing.T, h *Host, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	s := hostStatus(t, h)
	if len(s.Addrs) == 0 {
		t.Fatal("host is not listening")
	}
	hdr := http.Header{"Origin": {origin}}
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	c, resp, err := d.Dial("ws://"+s.Addrs[0]+"/", hdr)
	if c != nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, resp, err
}

// connectAllowed allows shopOrigin and connects, reading the hello.
func connectAllowed(t *testing.T, h *Host) *websocket.Conn {
	t.Helper()
	call(t, h, "setSite", map[string]any{"origin": shopOrigin, "decision": "allowed"})
	c, _, err := dial(t, h, shopOrigin)
	if err != nil {
		t.Fatal(err)
	}
	var hello protocol.Hello
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := c.ReadJSON(&hello); err != nil || hello.Type != protocol.TypeHello {
		t.Fatalf("hello: %+v %v", hello, err)
	}
	return c
}

// finalStatus reads job statuses for id until done or failed.
func finalStatus(t *testing.T, c *websocket.Conn, id string) protocol.JobStatus {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var s protocol.JobStatus
		if err := c.ReadJSON(&s); err != nil {
			t.Fatalf("reading status of %s: %v", id, err)
		}
		if s.Type == protocol.TypeJobStatus && s.ID == id &&
			(s.State == protocol.StateDone || s.State == protocol.StateFailed) {
			return s
		}
	}
}

func send(t *testing.T, c *websocket.Conn, m protocol.Print) {
	t.Helper()
	m.Type = protocol.TypePrint
	if err := c.WriteJSON(m); err != nil {
		t.Fatal(err)
	}
}

func TestStartReportsPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	busy := ln.Addr().String()
	h, _, _ := newHost(t, func(c *Config) { c.PlainAddr = busy })
	if err := h.Start(); err == nil {
		t.Fatal("Start succeeded on a busy port")
	}
	s := hostStatus(t, h)
	if want := busy + " is in use by another program"; s.StartError != want {
		t.Fatalf("startError = %q, want %q", s.StartError, want)
	}
	if len(s.Addrs) != 0 {
		t.Fatalf("addrs = %v after a failed start", s.Addrs)
	}
	if got := string(call(t, h, "sites", nil)); got != "[]" {
		t.Fatalf("sites after a failed start = %s", got)
	}
	call(t, h, "setSite", map[string]any{"origin": shopOrigin, "decision": "allowed"})

	ln.Close()
	call(t, h, "retryStart", nil)
	s = hostStatus(t, h)
	if s.StartError != "" || len(s.Addrs) == 0 {
		t.Fatalf("after retry: %+v", s)
	}
	if !strings.Contains(string(call(t, h, "sites", nil)), shopOrigin) {
		t.Fatal("the site set before the retry was lost")
	}
}

func TestStopIsPrompt(t *testing.T) {
	h, _, _ := startHost(t, nil)
	connectAllowed(t, h)
	start := time.Now()
	h.Stop()
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("Stop took %v", d)
	}
	h.Stop() // a second Stop is harmless
}

func TestBadCertificateRunsPlainOnly(t *testing.T) {
	h, _, _ := newHost(t, func(c *Config) {
		for _, f := range []string{"cert.pem", "key.pem"} {
			if err := os.WriteFile(filepath.Join(c.TLSDir, f), []byte("garbage"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	})
	if err := h.Start(); err != nil {
		t.Fatalf("Start with a bad certificate: %v", err)
	}
	s := hostStatus(t, h)
	if s.Secure || len(s.Addrs) != 1 || s.StartError != certWarning {
		t.Fatalf("status = %+v", s)
	}
	connectAllowed(t, h) // ws:// works and sites can be managed
	if !strings.Contains(string(call(t, h, "sites", nil)), shopOrigin) {
		t.Fatal("the site is not listed")
	}
	call(t, h, "printers", nil)
}

func TestSettingsCallsWorkWhenTheBridgeCannotBeBuilt(t *testing.T) {
	h, _, _ := newHost(t, func(c *Config) {
		// The queue folder is a file, so the bridge can't be built.
		if err := os.WriteFile(filepath.Join(c.DataDir, "jobs"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if err := h.Start(); err == nil {
		t.Fatal("Start succeeded")
	}
	if s := hostStatus(t, h); s.StartError == "" || len(s.Addrs) != 0 {
		t.Fatalf("status = %+v", s)
	}
	call(t, h, "setSite", map[string]any{"origin": shopOrigin, "decision": "allowed"})
	if !strings.Contains(string(call(t, h, "sites", nil)), shopOrigin) {
		t.Fatal("the site is not listed")
	}
	call(t, h, "setRole", map[string]any{"role": "kitchen", "printer": "Kitchen"})
	if !strings.Contains(string(call(t, h, "roles", nil)), `"kitchen":"Kitchen"`) {
		t.Fatal("the role was not set")
	}
	call(t, h, "setReceipt", map[string]any{"name": "Kitchen", "rollMM": 80})
	call(t, h, "removeSite", map[string]any{"origin": shopOrigin})
	call(t, h, "history", nil)
	call(t, h, "clearHistory", nil)
	if _, e := callRaw(t, h, "printers", nil); e == "" {
		t.Fatal("printers worked without a bridge")
	}
}
