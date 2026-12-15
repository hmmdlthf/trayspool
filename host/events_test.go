package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hmmdlthf/trayspool/history"
	"github.com/hmmdlthf/trayspool/protocol"
)

func TestAskRoundTrip(t *testing.T) {
	h, rec, _ := startHost(t, nil)
	go func() {
		e := rec.next(t, "ask")
		if e["origin"] != shopOrigin {
			t.Errorf("ask origin = %v", e["origin"])
		}
		h.Reply(eventID(t, e), []byte(`{"decision":"allowed"}`))
	}()
	c, _, err := dial(t, h, shopOrigin)
	if err != nil {
		t.Fatal(err)
	}
	var hello protocol.Hello
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := c.ReadJSON(&hello); err != nil || hello.Type != protocol.TypeHello {
		t.Fatalf("hello: %+v %v", hello, err)
	}
	rec.next(t, "sites")
	if !strings.Contains(string(call(t, h, "sites", nil)), `"decision":"allowed"`) {
		t.Fatal("the allowed site is not listed")
	}
}

func TestAskCancelThenLateReplyIgnored(t *testing.T) {
	h, rec, _ := startHost(t, func(c *Config) { c.AskTimeout = 100 * time.Millisecond })
	_, resp, err := dial(t, h, shopOrigin)
	if err == nil {
		t.Fatal("an unanswered site was let in")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("response = %v", resp)
	}
	ask := rec.next(t, "ask")
	cancel := rec.next(t, "cancel")
	if eventID(t, cancel) != eventID(t, ask) {
		t.Fatalf("cancel %v does not match ask %v", cancel, ask)
	}
	h.Reply(eventID(t, ask), []byte(`{"decision":"allowed"}`))
	time.Sleep(50 * time.Millisecond)
	if got := string(call(t, h, "sites", nil)); got != "[]" {
		t.Fatalf("a late reply stored the site: %s", got)
	}
	if n := rec.count("sites"); n != 0 {
		t.Fatalf("%d sites events after a late reply", n)
	}
}

func TestReplyUnknownIDIgnored(t *testing.T) {
	h, _, _ := startHost(t, nil)
	h.Reply(12345, []byte(`{"decision":"allowed"}`))
	h.Reply(-1, nil)
}

func kitchenJob(id string) protocol.Print {
	return protocol.Print{ID: id, Kind: protocol.KindRaw,
		Printer: protocol.Target{Role: "kitchen"}, Data: json.RawMessage(`"aGk="`)}
}

func TestPickRoundTrip(t *testing.T) {
	h, rec, sp := startHost(t, nil)
	c := connectAllowed(t, h)
	send(t, c, kitchenJob("k1"))
	e := rec.next(t, "pick")
	if e["role"] != "kitchen" {
		t.Fatalf("pick role = %v", e["role"])
	}
	if ps, _ := e["printers"].([]any); len(ps) != 3 {
		t.Fatalf("pick printers = %v", e["printers"])
	}
	h.Reply(eventID(t, e), []byte(`{"printer":"Kitchen"}`))
	if s := finalStatus(t, c, "k1"); s.State != protocol.StateDone {
		t.Fatalf("status = %+v", s)
	}
	calls := sp.Calls()
	if len(calls) != 1 || calls[0].Printer != "Kitchen" || string(calls[0].Bytes) != "hi" {
		t.Fatalf("spooler calls = %+v", calls)
	}
	var roles map[string]string
	json.Unmarshal(call(t, h, "roles", nil), &roles)
	if roles["kitchen"] != "Kitchen" {
		t.Fatalf("roles = %v", roles)
	}
}

func TestPickEmptyReplyFails(t *testing.T) {
	h, rec, sp := startHost(t, nil)
	c := connectAllowed(t, h)
	send(t, c, kitchenJob("k2"))
	e := rec.next(t, "pick")
	h.Reply(eventID(t, e), []byte(`{}`))
	s := finalStatus(t, c, "k2")
	if s.State != protocol.StateFailed || !strings.Contains(s.Error, "no printer was chosen for kitchen jobs") {
		t.Fatalf("status = %+v", s)
	}
	if len(sp.Calls()) != 0 {
		t.Fatal("something printed")
	}
}

func htmlJob(id string) protocol.Print {
	return protocol.Print{ID: id, Kind: protocol.KindHTML, Printer: protocol.Target{Name: "Office"},
		Data: json.RawMessage(`{"html":"<p>hello</p>"}`)}
}

func TestRenderTimeout(t *testing.T) {
	h, rec, sp := startHost(t, func(c *Config) { c.RenderTimeout = 100 * time.Millisecond })
	c := connectAllowed(t, h)
	send(t, c, htmlJob("h1"))
	e := rec.next(t, "render")
	s := finalStatus(t, c, "h1")
	if s.State != protocol.StateFailed || !strings.Contains(s.Error, "the page took too long to load") {
		t.Fatalf("status = %+v", s)
	}
	if cancel := rec.next(t, "cancel"); eventID(t, cancel) != eventID(t, e) {
		t.Fatalf("cancel %v does not match render %v", cancel, e)
	}
	h.Reply(eventID(t, e), []byte(`{"ok":true}`)) // late: ignored
	if len(sp.Calls()) != 0 {
		t.Fatal("something printed")
	}
}

func TestRenderReadsAndDeletesPDF(t *testing.T) {
	h, rec, sp := startHost(t, nil)
	c := connectAllowed(t, h)
	send(t, c, htmlJob("h2"))
	e := rec.next(t, "render")
	if e["origin"] != shopOrigin || e["html"] != "<p>hello</p>" || e["url"] != "" {
		t.Fatalf("render event = %v", e)
	}
	if _, ok := e["options"].(map[string]any); !ok {
		t.Fatalf("render options = %v", e["options"])
	}
	path, _ := e["pdfPath"].(string)
	if want := filepath.Join("render", fmt.Sprintf("%d.pdf", eventID(t, e))); !strings.HasSuffix(path, want) {
		t.Fatalf("pdfPath = %q", path)
	}
	pdf := []byte("%PDF-1.4 test")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	h.Reply(eventID(t, e), []byte(`{"ok":true}`))
	if s := finalStatus(t, c, "h2"); s.State != protocol.StateDone {
		t.Fatalf("status = %+v", s)
	}
	calls := sp.Calls()
	if len(calls) != 1 || calls[0].Method != "PrintPDF" || string(calls[0].Bytes) != string(pdf) {
		t.Fatalf("spooler calls = %+v", calls)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the PDF was not deleted: %v", err)
	}
}

func TestRenderErrorHidesDetail(t *testing.T) {
	h, rec, _ := startHost(t, nil)
	c := connectAllowed(t, h)
	send(t, c, htmlJob("h3"))
	e := rec.next(t, "render")
	h.Reply(eventID(t, e), []byte(`{"error":"WebView2 said E_SECRET"}`))
	s := finalStatus(t, c, "h3")
	if s.State != protocol.StateFailed || !strings.Contains(s.Error, "the page could not be rendered") ||
		strings.Contains(s.Error, "E_SECRET") {
		t.Fatalf("status = %+v", s)
	}
}

func TestRenderPassesPlainReasons(t *testing.T) {
	h, rec, _ := startHost(t, nil)
	c := connectAllowed(t, h)
	for i, reason := range []string{
		"the page could not be loaded",
		"the page took too long to load",
		"html printing needs the Microsoft Edge WebView2 Runtime",
		"html printing is not available on this system",
		"another page is still being rendered",
	} {
		id := fmt.Sprintf("p%d", i)
		send(t, c, htmlJob(id))
		e := rec.next(t, "render")
		b, _ := json.Marshal(map[string]string{"error": reason})
		h.Reply(eventID(t, e), b)
		if s := finalStatus(t, c, id); s.State != protocol.StateFailed || !strings.HasSuffix(s.Error, reason) {
			t.Fatalf("reply %q: status = %+v", reason, s)
		}
	}
}

func TestRenderKeepsPDFWhenAsked(t *testing.T) {
	t.Setenv("TRAYSPOOL_KEEP_RENDER", "1")
	h, rec, _ := startHost(t, nil)
	c := connectAllowed(t, h)
	send(t, c, htmlJob("h4"))
	e := rec.next(t, "render")
	path := e["pdfPath"].(string)
	os.WriteFile(path, []byte("%PDF-1.4"), 0o600)
	h.Reply(eventID(t, e), []byte(`{"ok":true}`))
	finalStatus(t, c, "h4")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the PDF was deleted: %v", err)
	}
}

func TestRemoveSiteRevokes(t *testing.T) {
	h, rec, _ := startHost(t, nil)
	c := connectAllowed(t, h)
	rec.next(t, "sites") // from setSite
	call(t, h, "removeSite", map[string]any{"origin": shopOrigin})
	rec.next(t, "sites")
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
		break
	}
	if got := string(call(t, h, "sites", nil)); got != "[]" {
		t.Fatalf("sites = %s", got)
	}
}

func TestBlockSiteRevokes(t *testing.T) {
	h, _, _ := startHost(t, nil)
	c := connectAllowed(t, h)
	call(t, h, "setSite", map[string]any{"origin": shopOrigin, "decision": "blocked"})
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := c.ReadMessage()
	var ce *websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.ClosePolicyViolation {
		t.Fatalf("read error = %v, want close 1008", err)
	}
}

func TestJobEventsAndHistory(t *testing.T) {
	var hp atomic.Pointer[Host]
	var mu sync.Mutex
	var seenInHistory []bool
	rec := &recorder{}
	h, _, _ := newHost(t, func(c *Config) {
		c.Emit = func(b []byte) {
			rec.emit(b)
			var e struct {
				Event  string             `json:"event"`
				Status protocol.JobStatus `json:"status"`
			}
			json.Unmarshal(b, &e)
			if e.Event != "job" {
				return
			}
			// The job must already be in the history when the event goes out. The history keeps
			// the latest state only, and it may have moved on by the time the event is sent.
			found := false
			for _, en := range hp.Load().hist.List(500) {
				if en.ID == e.Status.ID {
					found = true
				}
			}
			mu.Lock()
			seenInHistory = append(seenInHistory, found)
			mu.Unlock()
		}
	})
	hp.Store(h)
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	c := connectAllowed(t, h)
	send(t, c, protocol.Print{ID: "j1", Kind: protocol.KindRaw,
		Printer: protocol.Target{Name: "Office"}, Data: json.RawMessage(`"aGk="`)})
	if s := finalStatus(t, c, "j1"); s.State != protocol.StateDone {
		t.Fatalf("status = %+v", s)
	}
	var states []string
	for {
		e := rec.next(t, "job")
		if e["origin"] != shopOrigin {
			t.Fatalf("job event origin = %v", e["origin"])
		}
		st := e["status"].(map[string]any)
		states = append(states, st["state"].(string))
		if st["state"] == protocol.StateDone {
			break
		}
	}
	if states[0] != protocol.StateQueued {
		t.Fatalf("job states = %v", states)
	}
	mu.Lock()
	for i, ok := range seenInHistory {
		if !ok {
			t.Fatalf("job event %d went out before history recorded it", i)
		}
	}
	mu.Unlock()

	var entries []history.Entry
	json.Unmarshal(call(t, h, "history", map[string]any{"limit": 10}), &entries)
	if len(entries) != 1 || entries[0].ID != "j1" || entries[0].State != protocol.StateDone || entries[0].Origin != shopOrigin {
		t.Fatalf("history = %+v", entries)
	}
	call(t, h, "clearHistory", nil)
	if got := string(call(t, h, "history", map[string]any{"limit": 10})); got != "[]" {
		t.Fatalf("history after clear = %s", got)
	}
}

func TestEventsInOrderAndDroppedWhenFull(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var got []string
	h, _, _ := newHost(t, func(c *Config) {
		c.Emit = func(b []byte) {
			<-release
			var e struct {
				Event string `json:"event"`
				ID    int64  `json:"id"`
			}
			json.Unmarshal(b, &e)
			mu.Lock()
			got = append(got, e.Event)
			mu.Unlock()
		}
	})
	// The emitter takes one event and blocks in Emit; the buffer then fills.
	h.emit(cancelEvent{Event: "cancel", ID: 1}, false)
	time.Sleep(20 * time.Millisecond)
	for range eventBuffer {
		h.emit(cancelEvent{Event: "cancel", ID: 2}, false)
	}
	h.emit(sitesEvent{Event: "sites"}, true) // full: dropped
	waited := make(chan struct{})
	go func() {
		h.emit(cancelEvent{Event: "cancel", ID: 3}, false) // full: waits
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("a cancel event did not wait for room")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-waited
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == eventBuffer+2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d events, want %d", n, eventBuffer+2)
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, e := range got {
		if e != "cancel" {
			t.Fatalf("a %q event was delivered from a full buffer", e)
		}
	}
}

func TestNewSweepsStrayRenders(t *testing.T) {
	dir := t.TempDir()
	stray := filepath.Join(dir, "render", "7.pdf")
	if err := os.MkdirAll(filepath.Dir(stray), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(stray, []byte("%PDF-1.4"), 0o600)
	newHost(t, func(c *Config) { c.DataDir = dir })
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Fatalf("a PDF left by an earlier run is still there: %v", err)
	}
}

func TestNewKeepsRendersWhenAsked(t *testing.T) {
	t.Setenv("TRAYSPOOL_KEEP_RENDER", "1")
	dir := t.TempDir()
	kept := filepath.Join(dir, "render", "7.pdf")
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(kept, []byte("%PDF-1.4"), 0o600)
	newHost(t, func(c *Config) { c.DataDir = dir })
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a kept PDF was deleted: %v", err)
	}
}
