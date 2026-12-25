package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hmmdlthf/trayspool/store"
)

func TestWriteSettingsInStoreFormat(t *testing.T) {
	root := t.TempDir()
	if err := writeSettings(root, "https://smoke.test", "receipt", "TraySpool Test Raw", 80); err != nil {
		t.Fatal(err)
	}
	// The app reads <data-dir>\data\settings.json.
	st, err := store.Open(filepath.Join(root, "data", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d := st.Site("https://smoke.test").Decision; d != store.Allowed {
		t.Errorf("smoke.test decision %q, want allowed", d)
	}
	if p, ok := st.RolePrinter("receipt"); !ok || p != "TraySpool Test Raw" {
		t.Errorf("role receipt = %q, %v", p, ok)
	}
	if r, ok := st.Receipt("TraySpool Test Raw"); !ok || r.RollMM != 80 {
		t.Errorf("receipt printer = %+v, %v", r, ok)
	}
}

// The receipt the smoke test sends is PROTOCOL.md's example, unchanged.
func TestReceiptJobIsProtocolExample(t *testing.T) {
	doc, err := os.ReadFile("../../docs/PROTOCOL.md")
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
	var want, got any
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(exampleReceipt), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("exampleReceipt differs from the example in docs/PROTOCOL.md")
	}
}

func TestHTMLJob(t *testing.T) {
	b, err := htmlJob("smoke-html", "TraySpool Test Raw", map[string]string{"url": "https://other.test/"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"type":    "print",
		"id":      "smoke-html",
		"kind":    "html",
		"printer": map[string]any{"name": "TraySpool Test Raw"},
		"data":    map[string]any{"url": "https://other.test/"},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("html job = %v, want %v", m, want)
	}
}

func TestCheckESCPOS(t *testing.T) {
	good := []byte{0x1B, 0x40, 1, 2, 3, 0x1D, 0x56, 0x42, 0x00}
	if err := checkESCPOS(good); err != nil {
		t.Errorf("good output: %v", err)
	}
	for name, b := range map[string][]byte{
		"empty":     nil,
		"no init":   {0x00, 0x40, 0x1D, 0x56, 0x42, 0x00},
		"no cut":    {0x1B, 0x40, 1, 2, 3},
		"too short": {0x1B, 0x40},
	} {
		if err := checkESCPOS(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// script returns a read function that hands out msgs, then an error.
func script(msgs ...string) func() (map[string]any, error) {
	return func() (map[string]any, error) {
		if len(msgs) == 0 {
			return nil, errors.New("connection closed")
		}
		var m map[string]any
		err := json.Unmarshal([]byte(msgs[0]), &m)
		msgs = msgs[1:]
		return m, err
	}
}

func TestAwaitDone(t *testing.T) {
	read := script(
		`{"type":"job.status","id":"other","state":"failed","error":"x"}`,
		`{"type":"job.status","id":"a","state":"queued"}`,
		`{"type":"job.status","id":"a","state":"printing"}`,
		`{"type":"job.status","id":"a","state":"done"}`,
	)
	if err := awaitDone(read, "a"); err != nil {
		t.Errorf("awaitDone: %v", err)
	}

	err := awaitDone(script(`{"type":"job.status","id":"a","state":"failed","error":"the printer is offline"}`), "a")
	if err == nil || !strings.Contains(err.Error(), "the printer is offline") {
		t.Errorf("failed job: %v", err)
	}
	err = awaitDone(script(`{"type":"error","code":"bad_request","message":"nope"}`), "a")
	if err == nil || !strings.Contains(err.Error(), "bad_request") {
		t.Errorf("error message: %v", err)
	}
	if err := awaitDone(script(), "a"); err == nil {
		t.Error("closed connection: no error")
	}
}

func TestAwaitError(t *testing.T) {
	if err := awaitError(script(`{"type":"error","code":"bad_request","message":"html url must be on the site's origin"}`), "a", "bad_request"); err != nil {
		t.Errorf("awaitError: %v", err)
	}
	if err := awaitError(script(`{"type":"error","code":"queue_error","message":"queue full"}`), "a", "bad_request"); err == nil {
		t.Error("wrong code accepted")
	}
	if err := awaitError(script(`{"type":"job.status","id":"a","state":"queued"}`), "a", "bad_request"); err == nil {
		t.Error("a queued job accepted")
	}
}
