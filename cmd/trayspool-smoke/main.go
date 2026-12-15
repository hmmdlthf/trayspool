// Command trayspool-smoke checks a built TraySpool app end to end on Windows: it starts the app
// with a temporary data folder, prints PROTOCOL.md's example receipt by role and an html page, and
// checks that an html URL on another site is refused. It exits non-zero on any failure.
//
//	trayspool-smoke -app <trayspool.exe> -printer "TraySpool Test Raw" -port-file C:\trayspool-test\raw.prn
//
// The printer must be a file-backed test printer (scripts\test-printers.ps1 makes one), and no
// other TraySpool may be running in this Windows session: the app runs one instance per session.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hmmdlthf/trayspool/store"
)

// smokeOrigin is the site the smoke test connects as; its settings allow it.
const smokeOrigin = "https://smoke.test"

// exampleReceipt is the print message marked "example:print" in docs/PROTOCOL.md (a test keeps
// them the same). It prints by the role "receipt".
const exampleReceipt = `{
  "type": "print",
  "id": "order-1042-receipt",
  "kind": "receipt",
  "printer": {"role": "receipt"},
  "data": {
    "version": "1",
    "rollMM": 58,
    "blocks": [
      {"type": "text", "text": "Corner Shop", "align": "center", "bold": true, "size": 2},
      {"type": "text", "text": "12 Main Street", "align": "center"},
      {"type": "divider"},
      {"type": "text", "text": "ආයුබෝවන් / வணக்கம் / مرحبا"},
      {"type": "row", "columns": [
        {"text": "කිරි පැකට්", "width": 3},
        {"text": "2", "width": 1, "align": "right"},
        {"text": "560.00", "width": 2, "align": "right"}
      ]},
      {"type": "row", "columns": [
        {"text": "பால்", "width": 3},
        {"text": "1", "width": 1, "align": "right"},
        {"text": "310.00", "width": 2, "align": "right"}
      ]},
      {"type": "row", "columns": [
        {"text": "حليب", "width": 3},
        {"text": "3", "width": 1, "align": "right"},
        {"text": "1250.00", "width": 2, "align": "right"}
      ]},
      {"type": "divider"},
      {"type": "row", "bold": true, "columns": [
        {"text": "Total", "width": 3},
        {"text": "2120.00", "width": 3, "align": "right"}
      ]},
      {"type": "space"},
      {"type": "text", "text": "ස්තූතියි / நன்றி / شكراً", "align": "center"},
      {"type": "qr", "value": "https://shop.example/orders/1042"},
      {"type": "space", "lines": 2},
      {"type": "cut"}
    ]
  }
}`

// exampleReceiptID is exampleReceipt's id.
const exampleReceiptID = "order-1042-receipt"

func main() {
	app := flag.String("app", "", "the trayspool.exe to test")
	printer := flag.String("printer", "TraySpool Test Raw", "a file-backed test printer")
	portFile := flag.String("port-file", `C:\trayspool-test\raw.prn`, "the file the printer's port writes to")
	addr := flag.String("addr", "127.0.0.1:17890", "the app's ws address")
	flag.Parse()
	if *app == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, `usage: trayspool-smoke -app <trayspool.exe> [-printer NAME] [-port-file FILE] [-addr 127.0.0.1:17890]`)
		os.Exit(2)
	}
	if err := run(*app, *printer, *portFile, *addr); err != nil {
		fmt.Fprintln(os.Stderr, "trayspool-smoke: FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("trayspool-smoke: PASS")
}

func run(app, printer, portFile, addr string) error {
	if listening(addr) {
		return fmt.Errorf("something already listens on %s: quit TraySpool and run again", addr)
	}
	root, err := os.MkdirTemp("", "trayspool-smoke-")
	if err != nil {
		return err
	}
	defer removeAll(root)
	if err := writeSettings(root, smokeOrigin, "receipt", printer, 80); err != nil {
		return fmt.Errorf("writing the settings: %w", err)
	}

	// 2. Start the app and wait for its port.
	cmd := exec.Command(app, "--background", "--data-dir", root)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", app, err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer stopApp(cmd, exited)
	if err := waitForPort(addr, 60*time.Second, exited); err != nil {
		return err
	}
	step("the app is listening on " + addr)

	conn, _, err := websocket.DefaultDialer.Dial("ws://"+addr, http.Header{"Origin": {smokeOrigin}})
	if err != nil {
		return fmt.Errorf("connecting as %s: %w", smokeOrigin, err)
	}
	defer conn.Close()
	read := func() (map[string]any, error) {
		var m map[string]any
		err := conn.ReadJSON(&m)
		return m, err
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if m, err := read(); err != nil || m["type"] != "hello" {
		return fmt.Errorf("first message %v, %v: want hello", m, err)
	}

	// 3. The example receipt, by role: ESC/POS in the port file.
	if err := os.Remove(portFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clearing %s: %w", portFile, err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(exampleReceipt)); err != nil {
		return err
	}
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	if err := awaitDone(read, exampleReceiptID); err != nil {
		return err
	}
	if err := waitForFile(portFile, 30*time.Second, checkESCPOS); err != nil {
		return err
	}
	step("the example receipt printed by role as ESC/POS")

	// 4. An html markup job.
	b, err := htmlJob("smoke-html", printer, map[string]string{"html": "<h1>TraySpool</h1><p>smoke test page</p>"})
	if err != nil {
		return err
	}
	if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
		return err
	}
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	if err := awaitDone(read, "smoke-html"); err != nil {
		return err
	}
	step("the html markup job printed")

	// 5. An html URL on another site is refused.
	b, err = htmlJob("smoke-html-other-site", printer, map[string]string{"url": "https://other.test/receipt"})
	if err != nil {
		return err
	}
	if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
		return err
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := awaitError(read, "smoke-html-other-site", "bad_request"); err != nil {
		return err
	}
	step("an html URL on another site was refused")
	return nil
}

func step(s string) { fmt.Println("ok:", s) }

// writeSettings writes <root>\data\settings.json, the app's settings under --data-dir root:
// origin allowed, role served by printer, and printer a receipt printer rollMM wide.
func writeSettings(root, origin, role, printer string, rollMM int) error {
	st, err := store.Open(filepath.Join(root, "data", "settings.json"))
	if err != nil {
		return err
	}
	if err := st.SetSite(origin, store.Allowed); err != nil {
		return err
	}
	if err := st.SetRolePrinter(role, printer); err != nil {
		return err
	}
	return st.SetReceipt(store.ReceiptPrinter{Name: printer, RollMM: rollMM})
}

// htmlJob is an html print message to the named printer.
func htmlJob(id, printer string, data map[string]string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"type":    "print",
		"id":      id,
		"kind":    "html",
		"printer": map[string]string{"name": printer},
		"data":    data,
	})
}

var (
	escposInit = []byte{0x1B, 0x40}             // ESC @
	escposCut  = []byte{0x1D, 0x56, 0x42, 0x00} // GS V B 0
)

// checkESCPOS reports whether b is a whole ESC/POS receipt with a cut: it starts with ESC @
// and ends with GS V B 0.
func checkESCPOS(b []byte) error {
	if len(b) < len(escposInit)+len(escposCut) || !bytes.HasPrefix(b, escposInit) || !bytes.HasSuffix(b, escposCut) {
		head := b[:min(len(b), 4)]
		tail := b[max(0, len(b)-4):]
		return fmt.Errorf("the printer got %d bytes starting % X and ending % X; want them to start 1B 40 and end 1D 56 42 00", len(b), head, tail)
	}
	return nil
}

// awaitDone reads messages until job id is done. It fails when the job fails, the bridge sends
// an error, or read fails (a read deadline ends the wait).
func awaitDone(read func() (map[string]any, error), id string) error {
	for {
		m, err := read()
		if err != nil {
			return fmt.Errorf("waiting for job %s: %w", id, err)
		}
		switch m["type"] {
		case "error":
			return fmt.Errorf("job %s: the bridge answered %v: %v", id, m["code"], m["message"])
		case "job.status":
			if m["id"] != id {
				continue
			}
			switch m["state"] {
			case "done":
				return nil
			case "failed":
				return fmt.Errorf("job %s failed: %v", id, m["error"])
			}
		}
	}
}

// awaitError reads messages until the bridge sends an error with code. It fails on another
// error, on any status for job id (the job was accepted), or when read fails.
func awaitError(read func() (map[string]any, error), id, code string) error {
	for {
		m, err := read()
		if err != nil {
			return fmt.Errorf("waiting for a %s error for job %s: %w", code, id, err)
		}
		switch m["type"] {
		case "error":
			if m["code"] != code {
				return fmt.Errorf("job %s: the bridge answered %v (%v), want %s", id, m["code"], m["message"], code)
			}
			return nil
		case "job.status":
			if m["id"] == id {
				return fmt.Errorf("job %s was accepted (%v), want a %s error", id, m["state"], code)
			}
		}
	}
}

// listening reports whether something accepts connections on addr.
func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// waitForPort waits until addr accepts connections. It fails when the app exits first.
func waitForPort(addr string, timeout time.Duration, exited <-chan error) error {
	deadline := time.Now().Add(timeout)
	for !listening(addr) {
		select {
		case err := <-exited:
			return fmt.Errorf("the app exited before listening on %s: %v", addr, err)
		case <-time.After(250 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the app did not listen on %s within %s", addr, timeout)
		}
	}
	return nil
}

// waitForFile waits until ok accepts the file's contents: the spooler writes a file port after
// it has accepted the job.
func waitForFile(path string, timeout time.Duration, ok func([]byte) error) error {
	deadline := time.Now().Add(timeout)
	for {
		b, err := os.ReadFile(path)
		if err == nil {
			err = ok(b)
		}
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: %w", path, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// stopApp ends the app and waits for it to exit.
func stopApp(cmd *exec.Cmd, exited <-chan error) {
	cmd.Process.Kill()
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		fmt.Fprintln(os.Stderr, "trayspool-smoke: the app did not exit")
	}
}

// removeAll removes the temporary data folder, retrying while the app's helper processes
// (WebView2) still hold files in it.
func removeAll(dir string) {
	var err error
	for range 20 {
		if err = os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Fprintf(os.Stderr, "trayspool-smoke: could not remove %s: %v\n", dir, err)
}
