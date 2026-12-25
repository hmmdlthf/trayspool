package job

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/queue"
	"github.com/hmmdlthf/trayspool/render"
	"github.com/hmmdlthf/trayspool/store"
)

const receiptJSON = `{"version":"1","rollMM":80,"marginMM":2,"copies":1,"blocks":[{"type":"text","text":"Hello","align":"left","size":1}]}`

type fakeHTML struct {
	origin, html, url string
	err               error
}

func (f *fakeHTML) RenderPDF(_ context.Context, origin, html, url string, _ protocol.Options) ([]byte, error) {
	f.origin, f.html, f.url = origin, html, url
	return []byte("%PDF-fake"), f.err
}

func setup(t *testing.T, names ...string) (*Dispatcher, *FakeSpooler) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := render.NewShaper()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSite("https://shop.example", store.Allowed); err != nil {
		t.Fatal(err)
	}
	sp := &FakeSpooler{Names: names}
	return &Dispatcher{Spooler: sp, Store: st, Shaper: sh}, sp
}

func b64(b []byte) json.RawMessage {
	s, _ := json.Marshal(base64.StdEncoding.EncodeToString(b))
	return s
}

func job(kind string, target protocol.Target, data json.RawMessage, o protocol.Options) queue.Job {
	return queue.Job{Origin: "https://shop.example", Msg: protocol.Print{ID: "j1", Kind: kind, Printer: target, Data: data, Options: o}}
}

func byName(n string) protocol.Target { return protocol.Target{Name: n} }

func TestReceiptOnThermalIsRaw(t *testing.T) {
	d, sp := setup(t, "EPSON")
	d.Store.SetReceipt(store.ReceiptPrinter{Name: "EPSON", RollMM: 58})
	d.Store.SetRolePrinter("receipt", "EPSON")

	// the document says 80 mm; the stored 58 mm roll wins
	err := d.Run(context.Background(), job("receipt", protocol.Target{Role: "receipt"}, json.RawMessage(receiptJSON), protocol.Options{}))
	if err != nil {
		t.Fatal(err)
	}
	calls := sp.Calls()
	if len(calls) != 1 || calls[0].Method != "PrintRaw" || calls[0].Printer != "EPSON" {
		t.Fatalf("calls = %+v", calls)
	}
	want := []byte{0x1B, 0x40, 0x1D, 0x76, 0x30, 0x00, 0x30, 0x00}
	if !bytes.HasPrefix(calls[0].Bytes, want) {
		t.Errorf("starts % X, want % X", calls[0].Bytes[:8], want)
	}
	if calls[0].Doc != "trayspool https://shop.example j1" {
		t.Errorf("doc = %q", calls[0].Doc)
	}
}

func TestReceiptCopiesComeFromDocument(t *testing.T) {
	d, sp := setup(t, "EPSON")
	d.Store.SetReceipt(store.ReceiptPrinter{Name: "EPSON", RollMM: 80})
	doc := strings.Replace(receiptJSON, `"copies":1`, `"copies":3`, 1)
	// Options.Copies is ignored for receipts
	err := d.Run(context.Background(), job("receipt", byName("EPSON"), json.RawMessage(doc), protocol.Options{Copies: 5}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(sp.Calls()); n != 3 {
		t.Errorf("PrintRaw calls = %d, want 3", n)
	}
}

func TestReceiptOnOfficePrinterIsImage(t *testing.T) {
	d, sp := setup(t, "HP")
	doc := strings.Replace(receiptJSON, `"copies":1`, `"copies":2`, 1)
	err := d.Run(context.Background(), job("receipt", byName("HP"), json.RawMessage(doc), protocol.Options{}))
	if err != nil {
		t.Fatal(err)
	}
	calls := sp.Calls()
	if len(calls) != 1 || calls[0].Method != "PrintImage" {
		t.Fatalf("calls = %+v", calls)
	}
	if w := calls[0].Image.Bounds().Dx(); w != 576 {
		t.Errorf("image width = %d, want 576", w)
	}
	if calls[0].Options.Copies != 2 {
		t.Errorf("copies = %d, want 2", calls[0].Options.Copies)
	}
}

func TestUnmappedRoleAsksOnce(t *testing.T) {
	d, sp := setup(t, "HP", "Zebra")
	asked := 0
	d.Pick = func(_ context.Context, role string, ps []protocol.PrinterInfo) (string, error) {
		asked++
		if role != "kitchen" || len(ps) != 2 {
			t.Errorf("Pick(%q, %d printers)", role, len(ps))
		}
		return "Zebra", nil
	}
	for range 2 {
		err := d.Run(context.Background(), job("raw", protocol.Target{Role: "kitchen"}, b64([]byte("x")), protocol.Options{}))
		if err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Errorf("Pick called %d times, want 1", asked)
	}
	if got, _ := d.Store.RolePrinter("kitchen"); got != "Zebra" {
		t.Errorf("stored = %q", got)
	}
	for _, c := range sp.Calls() {
		if c.Printer != "Zebra" {
			t.Errorf("printed on %q", c.Printer)
		}
	}
}

func TestPickAnswersAreChecked(t *testing.T) {
	for name, pick := range map[string]PickPrinter{
		"empty":   func(context.Context, string, []protocol.PrinterInfo) (string, error) { return "", nil },
		"unknown": func(context.Context, string, []protocol.PrinterInfo) (string, error) { return "Ghost", nil },
		"error": func(context.Context, string, []protocol.PrinterInfo) (string, error) {
			return "", errors.New("dismissed")
		},
	} {
		t.Run(name, func(t *testing.T) {
			d, sp := setup(t, "HP")
			d.Pick = pick
			err := d.Run(context.Background(), job("raw", protocol.Target{Role: "bar"}, b64([]byte("x")), protocol.Options{}))
			if err == nil {
				t.Fatal("want an error")
			}
			if _, ok := d.Store.RolePrinter("bar"); ok {
				t.Error("a bad answer was stored")
			}
			if len(sp.Calls()) != 0 {
				t.Error("something was printed")
			}
		})
	}
}

func TestHTMLWithoutRenderer(t *testing.T) {
	d, _ := setup(t, "HP")
	err := d.Run(context.Background(), job("html", byName("HP"), json.RawMessage(`{"html":"<p>x</p>"}`), protocol.Options{}))
	if err == nil || err.Error() != "html printing is not available" {
		t.Fatalf("err = %v", err)
	}
}

func TestHTMLRendersThenPrintsPDF(t *testing.T) {
	d, sp := setup(t, "HP")
	h := &fakeHTML{}
	d.HTML = h
	err := d.Run(context.Background(), job("html", byName("HP"), json.RawMessage(`{"url":"https://shop.example/r/1"}`), protocol.Options{Copies: 2}))
	if err != nil {
		t.Fatal(err)
	}
	c := sp.Calls()
	if h.origin != "https://shop.example" || h.html != "" || h.url != "https://shop.example/r/1" || len(c) != 1 || c[0].Method != "PrintPDF" || string(c[0].Bytes) != "%PDF-fake" || c[0].Options.Copies != 2 {
		t.Errorf("html=%+v calls=%+v", h, c)
	}
}

func TestUnknownPrinterName(t *testing.T) {
	d, sp := setup(t, "HP")
	err := d.Run(context.Background(), job("raw", byName("Ghost"), b64([]byte("x")), protocol.Options{}))
	if err == nil || !strings.Contains(err.Error(), "Ghost") {
		t.Fatalf("err = %v", err)
	}
	if len(sp.Calls()) != 0 {
		t.Error("something was printed")
	}
}

func TestKinds(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	d, sp := setup(t, "HP")
	ctx := context.Background()
	opts := protocol.Options{Copies: 2, Orientation: "landscape"}

	if err := d.Run(ctx, job("pdf", byName("HP"), b64([]byte("%PDF-1")), opts)); err != nil {
		t.Fatal(err)
	}
	if err := d.Run(ctx, job("image", byName("HP"), b64(buf.Bytes()), opts)); err != nil {
		t.Fatal(err)
	}
	if err := d.Run(ctx, job("raw", byName("HP"), b64([]byte{1, 2, 3}), opts)); err != nil {
		t.Fatal(err)
	}
	c := sp.Calls()
	// pdf once, image once (spooler handles copies), raw twice
	if len(c) != 4 {
		t.Fatalf("calls = %d, want 4: %+v", len(c), c)
	}
	if c[0].Method != "PrintPDF" || string(c[0].Bytes) != "%PDF-1" || c[0].Options != opts {
		t.Errorf("pdf call = %+v", c[0])
	}
	if c[1].Method != "PrintImage" || c[1].Image.Bounds().Dx() != 4 || c[1].Options != opts {
		t.Errorf("image call = %+v", c[1])
	}
	if c[2].Method != "PrintRaw" || c[3].Method != "PrintRaw" || !bytes.Equal(c[3].Bytes, []byte{1, 2, 3}) {
		t.Errorf("raw calls = %+v %+v", c[2], c[3])
	}
}

func TestBadData(t *testing.T) {
	d, sp := setup(t, "HP")
	ctx := context.Background()
	for name, j := range map[string]queue.Job{
		"not a string":  job("pdf", byName("HP"), json.RawMessage(`{"x":1}`), protocol.Options{}),
		"bad base64":    job("pdf", byName("HP"), json.RawMessage(`"!!!"`), protocol.Options{}),
		"not an image":  job("image", byName("HP"), b64([]byte("nope")), protocol.Options{}),
		"bad receipt":   job("receipt", byName("HP"), json.RawMessage(`{"version":"9"}`), protocol.Options{}),
		"unknown kind":  job("fax", byName("HP"), b64(nil), protocol.Options{}),
		"role no store": job("raw", protocol.Target{Role: "x"}, b64([]byte("x")), protocol.Options{}),
	} {
		if err := d.Run(ctx, j); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if len(sp.Calls()) != 0 {
		t.Error("something was printed")
	}
}

func TestSpoolerErrorFailsJob(t *testing.T) {
	d, sp := setup(t, "HP")
	sp.Err = errors.New("printer offline")
	err := d.Run(context.Background(), job("raw", byName("HP"), b64([]byte("x")), protocol.Options{}))
	if err == nil || !strings.Contains(err.Error(), "printer offline") {
		t.Fatalf("err = %v", err)
	}
}

func TestPrintersFilledFromStore(t *testing.T) {
	d, _ := setup(t, "EPSON", "HP")
	d.Store.SetReceipt(store.ReceiptPrinter{Name: "EPSON", RollMM: 58})
	d.Store.SetRolePrinter("receipt", "EPSON")
	d.Store.SetRolePrinter("bill", "EPSON")
	d.Store.SetRolePrinter("a4", "HP")
	got, err := d.Printers()
	if err != nil {
		t.Fatal(err)
	}
	e, h := got[0], got[1]
	if !e.Receipt || e.RollMM != 58 || strings.Join(e.Roles, ",") != "bill,receipt" {
		t.Errorf("EPSON = %+v", e)
	}
	if h.Receipt || h.RollMM != 0 || strings.Join(h.Roles, ",") != "a4" {
		t.Errorf("HP = %+v", h)
	}
}

func TestImageOverSizeLimitFails(t *testing.T) {
	d, sp := setup(t, "HP")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4097, 1))); err != nil {
		t.Fatal(err)
	}
	err := d.Run(context.Background(), job("image", byName("HP"), b64(buf.Bytes()), protocol.Options{}))
	if err == nil || !strings.Contains(err.Error(), "4096") {
		t.Errorf("err = %v, want a size refusal", err)
	}
	if len(sp.Calls()) != 0 {
		t.Error("something was printed")
	}
}

func TestSiteNoLongerAllowedFails(t *testing.T) {
	for name, change := range map[string]func(*store.Store) error{
		"blocked": func(st *store.Store) error { return st.SetSite("https://shop.example", store.Blocked) },
		"removed": func(st *store.Store) error { return st.RemoveSite("https://shop.example") },
	} {
		t.Run(name, func(t *testing.T) {
			d, sp := setup(t, "HP")
			if err := change(d.Store); err != nil {
				t.Fatal(err)
			}
			err := d.Run(context.Background(), job("raw", byName("HP"), b64([]byte("x")), protocol.Options{}))
			if err == nil || err.Error() != "site is not allowed" {
				t.Errorf("err = %v, want site is not allowed", err)
			}
			if len(sp.Calls()) != 0 {
				t.Error("something was printed")
			}
		})
	}
}

func TestPickTimesOut(t *testing.T) {
	d, sp := setup(t, "HP")
	d.PickTimeout = 50 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	d.Pick = func(context.Context, string, []protocol.PrinterInfo) (string, error) {
		<-release // ignores ctx: the dispatcher must not wait for it
		return "HP", nil
	}
	start := time.Now()
	err := d.Run(context.Background(), job("raw", protocol.Target{Role: "kitchen"}, b64([]byte("x")), protocol.Options{}))
	if err == nil {
		t.Fatal("want an error")
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Errorf("Run took %v", el)
	}
	if _, ok := d.Store.RolePrinter("kitchen"); ok {
		t.Error("something was stored")
	}
	if len(sp.Calls()) != 0 {
		t.Error("something was printed")
	}
}

func TestPickTimeoutDefault(t *testing.T) {
	if DefaultPickTimeout != 60*time.Second {
		t.Errorf("DefaultPickTimeout = %v", DefaultPickTimeout)
	}
}

func TestHTMLOtherOriginURLFailsWithoutRendering(t *testing.T) {
	d, sp := setup(t, "HP")
	h := &fakeHTML{}
	d.HTML = h
	err := d.Run(context.Background(), job("html", byName("HP"), json.RawMessage(`{"url":"https://other.example/x"}`), protocol.Options{}))
	if err == nil || h.url != "" || len(sp.Calls()) != 0 {
		t.Fatalf("err=%v renderer=%+v calls=%d", err, h, len(sp.Calls()))
	}
}

func TestPrintSkipsSiteCheck(t *testing.T) {
	d, sp := setup(t, "HP")
	if err := d.Store.RemoveSite("https://shop.example"); err != nil {
		t.Fatal(err)
	}
	m := protocol.Print{ID: "t1", Kind: protocol.KindRaw, Printer: byName("HP"), Data: b64([]byte("x"))}
	if err := d.Print(context.Background(), "https://shop.example", m); err != nil {
		t.Fatal(err)
	}
	if c := sp.Calls(); len(c) != 1 || c[0].Method != "PrintRaw" {
		t.Fatalf("calls = %+v", c)
	}
	if err := d.Run(context.Background(), job("raw", byName("HP"), b64([]byte("x")), protocol.Options{})); err == nil {
		t.Fatal("Run must still check the site")
	}
}
