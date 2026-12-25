package simulate

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/boombuler/barcode/code128"
	"github.com/hmmdlthf/trayspool/escpos"
	"github.com/hmmdlthf/trayspool/label"
	"github.com/hmmdlthf/trayspool/labelcmd"
	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/receipt"
	"github.com/hmmdlthf/trayspool/render"
)

const sample = `{"version":"1","blocks":[
 {"type":"text","text":"Corner Shop","align":"center","bold":true,"size":2},
 {"type":"row","columns":[{"text":"කිරි පැකට්","width":3},{"text":"560.00","align":"right","width":2}]},
 {"type":"divider"},{"type":"barcode","symbology":"ean13","value":"4006381333931"},
 {"type":"drawer"},{"type":"cut"}]}`

func shaper(t *testing.T) *render.Shaper {
	t.Helper()
	s, err := render.NewShaper()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// same reports whether a is found in b with its top-left at (x, y).
func same(a, b *image.Gray, x, y int) bool {
	for j := 0; j < a.Bounds().Dy(); j++ {
		for i := 0; i < a.Bounds().Dx(); i++ {
			if (a.GrayAt(i, j).Y < 128) != (b.GrayAt(x+i, y+j).Y < 128) {
				return false
			}
		}
	}
	return true
}

// Every receipt model, on every roll it takes: what comes out is the picture, whole, and centred
// on paper of the roll's width.
func TestEveryReceiptModel(t *testing.T) {
	sh := shaper(t)
	doc, err := receipt.Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models.All() {
		for _, roll := range m.RollMMs() {
			to, err := models.ReceiptSetup(m.ID, roll, 0)
			if err != nil {
				t.Fatal(err)
			}
			p, err := sh.RenderDPI(doc, to.Dots, to.DPI)
			if err != nil {
				t.Fatalf("%s: %v", m.ID, err)
			}
			r, err := ESCPOS(escpos.EncodeFor(p, to), to)
			if err != nil || len(r.Sheets) != 1 || !r.Drawer {
				t.Fatalf("%s %d: %d sheets, drawer %v, %v", m.ID, roll, len(r.Sheets), r.Drawer, err)
			}
			s := r.Sheets[0]
			if math.Abs(s.WidthMM-float64(roll)) > 0.5 {
				t.Errorf("%s: paper %v mm, want %d", m.ID, s.WidthMM, roll)
			}
			if len(r.Warnings) > 0 {
				t.Errorf("%s: warnings %v", m.ID, r.Warnings)
			}
			if !same(p.Img, s.Img, (s.Img.Bounds().Dx()-to.Dots)/2, toDots(cutterMM, to.DPI)) {
				t.Errorf("%s %d mm: the paper does not show the picture", m.ID, roll)
			}
		}
	}
}

// A receipt drawn for another printer shows what that printer would do to it.
func TestTooWideIsCutOff(t *testing.T) {
	doc, _ := receipt.Parse([]byte(sample))
	p, err := shaper(t).Render(doc, 576)
	if err != nil {
		t.Fatal(err)
	}
	to, _ := models.ReceiptSetup("", 58, 0)
	r, err := ESCPOS(escpos.EncodeFor(p, to), to)
	if err != nil || len(r.Warnings) != 1 || r.Warnings[0] != tooWide {
		t.Fatalf("%v %v", r.Warnings, err)
	}
}

func TestReceiptHasTheSameSizeOnEveryResolution(t *testing.T) {
	sh := shaper(t)
	doc, _ := receipt.Parse([]byte(sample))
	a, _ := sh.RenderDPI(doc, 576, 203)
	b, _ := sh.RenderDPI(doc, 512, 180)
	ha, hb := toMM(a.Img.Bounds().Dy(), 203), toMM(b.Img.Bounds().Dy(), 180)
	if math.Abs(ha-hb) > 1 {
		t.Errorf("%v mm at 203 dpi, %v mm at 180 dpi", ha, hb)
	}
}

func TestESCPOSCuts(t *testing.T) {
	to, _ := models.ReceiptSetup("", 80, 0)
	dot := []byte("\x1dv0\x00\x01\x00\x01\x00\x80")
	// A cut without a feed leaves the last centimetre on the next receipt.
	r, err := ESCPOS(append(bytes.Repeat(dot, 200), "\x1dV\x00\x1bd\x04\x1dVB\x00"...), to)
	if err != nil || len(r.Sheets) != 2 {
		t.Fatalf("%d sheets, %v", len(r.Sheets), err)
	}
	if got := r.Sheets[0].Img.Bounds().Dy(); got != 200 {
		t.Errorf("first sheet %d dots, want 200", got)
	}
	for _, bad := range []string{"\x1dv0\x00\x48\x00\xff\x00", "\x1b", "\x1bp\x00", "\x1d8L\xff\xff\xff\xff", "\x1c!"[1:] + "\x1b\xff"} {
		if _, err := ESCPOS([]byte(bad), to); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

const labels = `{"version":"1","widthMM":38,"heightMM":25,"across":2,"gapXMM":2,"gapMM":3,"edgeMM":1,"labels":[
 {"copies":3,"blocks":[{"type":"text","text":"Milk packet with a long name 1 l","bold":true},
  {"type":"barcode","symbology":"code128","value":"MILK-1"},{"type":"text","text":"MILK-1","maxLines":1},
  {"type":"text","text":"LKR 1,250.00","bold":true}]},
 {"copies":4,"blocks":[{"type":"qr","value":"https://shop.example/p/2"},{"type":"text","text":"රතු කැට"}]}]}`

func TestLabelsOnEveryLabelModel(t *testing.T) {
	d, err := label.Parse([]byte(labels))
	if err != nil {
		t.Fatal(err)
	}
	sh := shaper(t)
	for _, m := range models.All() {
		if m.Kind != models.KindLabel {
			continue
		}
		to, err := models.LabelModel(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		rows, _, err := sh.RenderLabels(d, to.DPI)
		if err != nil {
			t.Fatal(err)
		}
		// 3 + 4 labels, two across: aa ab bb b_
		if len(rows) != 4 {
			t.Fatalf("%s: %d rows, want 4", m.ID, len(rows))
		}
		to.Density, to.Speed, to.Upside = 10, 4, true
		b, err := labelcmd.Encode(d, rows, to)
		if m.Dots < 79*8 {
			if err == nil || !strings.Contains(err.Error(), "80 mm wide") {
				t.Errorf("%s: labels wider than the head: %v", m.ID, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		r, err := Label(b, to)
		if err != nil || len(r.Sheets) != 4 || len(r.Warnings) != 0 {
			t.Fatalf("%s: %d sheets, %v, %v", m.ID, len(r.Sheets), r.Warnings, err)
		}
		for i, s := range r.Sheets {
			if math.Abs(s.WidthMM-80) > 0.2 || math.Abs(s.HeightMM-25) > 0.2 || !same(rows[i].Img, s.Img, 0, 0) {
				t.Errorf("%s: sheet %d is %v x %v mm or not the picture", m.ID, i, s.WidthMM, s.HeightMM)
			}
		}
	}
}

func TestRepeatedRowsPrintAsCopies(t *testing.T) {
	d, err := label.Parse([]byte(`{"version":"1","widthMM":50,"heightMM":25,"gapMM":2,"labels":[{"copies":500,"blocks":[{"type":"text","text":"A"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, _, err := shaper(t).RenderLabels(d, 203)
	if err != nil || len(rows) != 1 || rows[0].Copies != 500 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for _, id := range []string{"generic-label-tspl", "generic-label-zpl"} {
		to, _ := models.LabelModel(id)
		b, _ := labelcmd.Encode(d, rows, to)
		if r, err := Label(b, to); err != nil || r.Sheets[0].Copies != 500 {
			t.Errorf("%s: %+v %v", id, r, err)
		}
	}
}

func TestOffsetMovesThePrint(t *testing.T) {
	d, _ := label.Parse([]byte(`{"version":"1","widthMM":50,"heightMM":25,"labels":[{"blocks":[{"type":"text","text":"A"}]}]}`))
	rows, _, _ := shaper(t).RenderLabels(d, 203)
	for _, id := range []string{"generic-label-tspl", "generic-label-zpl"} {
		to, _ := models.LabelModel(id)
		to.OffsetX, to.OffsetY = 2, -1
		b, _ := labelcmd.Encode(d, rows, to)
		r, err := Label(b, to)
		if err != nil {
			t.Fatal(err)
		}
		in := rows[0].Img.SubImage(image.Rect(0, 8, 380, 190)).(*image.Gray)
		moved := image.NewGray(image.Rect(0, 0, 380, 182))
		for y := 0; y < 182; y++ {
			copy(moved.Pix[y*moved.Stride:][:380], in.Pix[y*in.Stride:][:380])
		}
		if !same(moved, r.Sheets[0].Img, 16, 0) {
			t.Errorf("%s: the print did not move 2 mm right and 1 mm up", id)
		}
	}
}

// The bars on the label are the code's, at a whole number of dots, with the space scanners need.
func TestLabelBarcodeIsReadable(t *testing.T) {
	d, err := label.Parse([]byte(`{"version":"1","widthMM":50,"heightMM":25,"labels":[{"blocks":[{"type":"barcode","symbology":"code128","value":"MILK-1"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, warn, err := shaper(t).RenderLabels(d, 203)
	if err != nil || len(warn) != 0 {
		t.Fatal(warn, err)
	}
	img := rows[0].Img
	y, w := img.Bounds().Dy()/2, img.Bounds().Dx()
	lo, hi := -1, -1
	for x := 0; x < w; x++ {
		if img.GrayAt(x, y).Y < 128 {
			if lo < 0 {
				lo = x
			}
			hi = x
		}
	}
	code, _ := code128.Encode("MILK-1")
	n := code.Bounds().Dx()
	mod := (hi - lo + 1) / n
	if mod < 2 || (hi-lo+1)%n != 0 || lo < 10*mod || w-hi-1 < 10*mod {
		t.Fatalf("bars from %d to %d of %d dots, %d modules", lo, hi, w, n)
	}
	for i := 0; i < n; i++ {
		r, _, _, _ := code.At(i, 0).RGBA()
		if (r < 0x8000) != (img.GrayAt(lo+i*mod+mod/2, y).Y < 128) {
			t.Fatalf("module %d is wrong", i)
		}
	}
}

func TestLabelErrorsAndWarnings(t *testing.T) {
	sh := shaper(t)
	parse := func(s string) label.Doc {
		d, err := label.Parse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if _, w, err := sh.RenderLabels(parse(`{"version":"1","widthMM":25,"heightMM":15,"labels":[{"blocks":[{"type":"barcode","symbology":"code128","value":"ABCDEFGHIJ"}]}]}`), 203); err != nil || len(w) != 1 {
		t.Errorf("thin bars: %v %v", w, err)
	}
	if _, _, err := sh.RenderLabels(parse(`{"version":"1","widthMM":15,"heightMM":15,"labels":[{"blocks":[{"type":"barcode","symbology":"code128","value":"ABCDEFGHIJKLMNOPQRST"}]}]}`), 203); err == nil {
		t.Error("a barcode too long for its label was drawn")
	}
	for _, bad := range []string{
		`{}`, `{"version":"1","widthMM":50,"heightMM":25}`,
		`{"version":"1","widthMM":500,"heightMM":25,"labels":[{"blocks":[{"type":"space"}]}]}`,
		`{"version":"1","widthMM":50,"heightMM":25,"labels":[{"copies":5001,"blocks":[{"type":"space"}]}]}`,
		`{"version":"1","widthMM":50,"heightMM":25,"labels":[{"blocks":[{"type":"nope"}]}]}`,
		`{"version":"1","widthMM":50,"heightMM":25,"labels":[{"blocks":[{"type":"barcode","value":"1"}]}]}`,
	} {
		if _, err := label.Parse([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
