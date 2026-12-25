package render

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/hmmdlthf/trayspool/receipt"
)

const rollDots = 576

func doc(blocks ...receipt.Block) receipt.Doc {
	return receipt.Doc{Version: "1", RollMM: 80, MarginMM: 2, Copies: 1, Blocks: blocks}
}

func text(s string) receipt.Block {
	return receipt.Block{Type: "text", Text: s, Align: "left", Size: 1}
}

func render(t *testing.T, d receipt.Doc) Page {
	t.Helper()
	p, err := newShaper(t).Render(d, rollDots)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// blackSpan returns the left-most and right-most black x in rows [y0,y1), or -1,-1.
func blackSpan(img *image.Gray, y0, y1 int) (int, int) {
	lo, hi := -1, -1
	for y := y0; y < y1 && y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.GrayAt(x, y).Y < 0x80 {
				if lo < 0 || x < lo {
					lo = x
				}
				if x > hi {
					hi = x
				}
			}
		}
	}
	return lo, hi
}

func TestDotsFor(t *testing.T) {
	if DotsFor(58) != 384 || DotsFor(80) != 576 {
		t.Errorf("DotsFor(58)=%d DotsFor(80)=%d", DotsFor(58), DotsFor(80))
	}
}

func TestRenderWidthAndGrowth(t *testing.T) {
	one := render(t, doc(text("Hello")))
	if one.Img.Bounds().Dx() != 576 {
		t.Errorf("width = %d, want 576", one.Img.Bounds().Dx())
	}
	var many []receipt.Block
	for range 10 {
		many = append(many, text("Hello"))
	}
	ten := render(t, doc(many...))
	if ten.Img.Bounds().Dy() <= one.Img.Bounds().Dy() {
		t.Errorf("ten blocks %d dots, one block %d dots", ten.Img.Bounds().Dy(), one.Img.Bounds().Dy())
	}
	// 16 dots margin at the bottom, 24 per line: height is exact.
	if got, want := one.Img.Bounds().Dy(), 24+16; got != want {
		t.Errorf("one line height = %d, want %d", got, want)
	}
}

func TestRowRightAlignedPrice(t *testing.T) {
	row := receipt.Block{Type: "row", Size: 1, Align: "left", Columns: []receipt.Column{
		{Text: "Tea", Width: 3, Align: "left"},
		{Text: "120.00", Width: 1, Align: "right"},
	}}
	p := render(t, doc(row))
	_, hi := blackSpan(p.Img, 0, 24)
	if want := rollDots - 16; hi < want-2 || hi > want {
		t.Errorf("right-most black pixel at %d, want within 2 of %d", hi, want)
	}
}

func TestLongLineWraps(t *testing.T) {
	p := render(t, doc(text(strings.Repeat("word ", 60))))
	if p.Img.Bounds().Dy() < 5*24 {
		t.Errorf("height %d, want at least %d", p.Img.Bounds().Dy(), 5*24)
	}
	for _, x := range []int{0, 15, 561, 575} {
		for y := 0; y < p.Img.Bounds().Dy(); y++ {
			if p.Img.GrayAt(x, y).Y < 0x80 {
				t.Fatalf("black pixel in margin at (%d,%d)", x, y)
			}
		}
	}
}

func TestMultilineAndAlign(t *testing.T) {
	b := text("a\n\nb")
	if got := render(t, doc(b)).Img.Bounds().Dy(); got != 3*24+16 {
		t.Errorf("height %d, want %d", got, 3*24+16)
	}
	c := text("X")
	c.Align = "center"
	lo, hi := blackSpan(render(t, doc(c)).Img, 0, 24)
	if mid := (lo + hi) / 2; mid < 280 || mid > 296 {
		t.Errorf("centered glyph middle at %d", mid)
	}
}

func TestSizeScalesLine(t *testing.T) {
	b := text("Big")
	b.Size = 2
	if got := render(t, doc(b)).Img.Bounds().Dy(); got != 48+16 {
		t.Errorf("height %d, want %d", got, 48+16)
	}
}

func TestDividerAndSpace(t *testing.T) {
	p := render(t, doc(receipt.Block{Type: "divider"}))
	if got := p.Img.Bounds().Dy(); got != 2+2*6+16 {
		t.Errorf("divider height %d, want %d", got, 30)
	}
	lo, hi := blackSpan(p.Img, 6, 8)
	if lo != 16 || hi != rollDots-17 {
		t.Errorf("divider spans %d..%d", lo, hi)
	}
	if got := render(t, doc(receipt.Block{Type: "space", Lines: 3})).Img.Bounds().Dy(); got != 72+16 {
		t.Errorf("space height %d, want %d", got, 72+16)
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), 0x40, uint8(y % 256), 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImageScaledDown(t *testing.T) {
	p := render(t, doc(receipt.Block{Type: "image", Image: pngBytes(t, 2000, 500), Align: "left"}))
	lo, hi := blackSpan(p.Img, 0, p.Img.Bounds().Dy())
	if lo < 16 || hi > rollDots-17 || hi-lo < 400 {
		t.Errorf("image spans %d..%d", lo, hi)
	}
	// 2000x500 scaled to 544 wide is 136 high.
	if got := p.Img.Bounds().Dy(); got != 136+16 {
		t.Errorf("height %d, want %d", got, 136+16)
	}
}

func TestImageNotScaledUp(t *testing.T) {
	p := render(t, doc(receipt.Block{Type: "image", Image: pngBytes(t, 100, 40), Align: "left"}))
	if got := p.Img.Bounds().Dy(); got != 40+16 {
		t.Errorf("height %d, want %d", got, 56)
	}
}

func TestBadImage(t *testing.T) {
	_, err := newShaper(t).Render(doc(receipt.Block{Type: "image", Image: []byte("nope")}), rollDots)
	if err == nil {
		t.Error("want error for undecodable image")
	}
}

func TestBarcodeAndQRCentred(t *testing.T) {
	for _, b := range []receipt.Block{
		{Type: "barcode", Symbology: "code128", Value: "INV-0001", Height: 50},
		{Type: "barcode", Symbology: "ean13", Value: "5901234123457"},
		{Type: "qr", Value: "https://example.com/r/1"},
	} {
		p := render(t, doc(b))
		lo, hi := blackSpan(p.Img, 0, p.Img.Bounds().Dy())
		if lo < 16 || hi > rollDots-17 || lo == -1 {
			t.Errorf("%s: spans %d..%d", b.Type, lo, hi)
		}
		if d := (lo + hi) - (rollDots - 1); d < -8 || d > 8 {
			t.Errorf("%s: not centred, spans %d..%d", b.Type, lo, hi)
		}
	}
	p := render(t, doc(receipt.Block{Type: "qr", Value: "https://example.com/r/1"}))
	lo, hi := blackSpan(p.Img, 0, p.Img.Bounds().Dy())
	if hi-lo+1 > (rollDots-32)/2 {
		t.Errorf("qr is %d wide, more than half the inner width", hi-lo+1)
	}
}

func TestBadBarcode(t *testing.T) {
	_, err := newShaper(t).Render(doc(receipt.Block{Type: "barcode", Symbology: "ean13", Value: "12"}), rollDots)
	if err == nil {
		t.Error("want error for invalid EAN-13")
	}
}

func TestCutDrawerFlags(t *testing.T) {
	p := render(t, doc(text("x"), receipt.Block{Type: "cut"}, receipt.Block{Type: "drawer"}))
	if !p.Cut || !p.Drawer {
		t.Errorf("Cut=%v Drawer=%v", p.Cut, p.Drawer)
	}
	if p := render(t, doc(text("x"))); p.Cut || p.Drawer {
		t.Error("flags set without blocks")
	}
	// A mid-document cut still prints what follows.
	p = render(t, doc(receipt.Block{Type: "cut"}, text("after")))
	if !p.Cut || p.Img.Bounds().Dy() != 24+16 {
		t.Errorf("Cut=%v height=%d", p.Cut, p.Img.Bounds().Dy())
	}
}

func TestNarrowWidthIsError(t *testing.T) {
	if _, err := newShaper(t).Render(doc(text("x")), 20); err == nil {
		t.Error("want error when margins leave no room")
	}
}

func TestImageOverSizeLimitRefusedBeforeDecoding(t *testing.T) {
	for _, wh := range [][2]int{{4097, 1}, {1, 4097}} {
		_, err := newShaper(t).Render(doc(receipt.Block{Type: "image", Image: pngBytes(t, wh[0], wh[1])}), rollDots)
		if err == nil || !strings.Contains(err.Error(), "4096") {
			t.Errorf("%dx%d: err = %v, want a size refusal", wh[0], wh[1], err)
		}
	}
	if _, err := newShaper(t).Render(doc(receipt.Block{Type: "image", Image: pngBytes(t, 4096, 1)}), rollDots); err != nil {
		t.Errorf("4096x1: %v", err)
	}
}

func TestPageTallerThanLimitRefused(t *testing.T) {
	space := receipt.Block{Type: "space", Lines: 50} // 1200 dots
	blocks := make([]receipt.Block, 16)              // 19200 dots plus the margin: fits
	for i := range blocks {
		blocks[i] = space
	}
	if _, err := newShaper(t).Render(doc(blocks...), rollDots); err != nil {
		t.Fatalf("16 blocks: %v", err)
	}
	_, err := newShaper(t).Render(doc(append(blocks, space)...), rollDots)
	if err == nil || !strings.Contains(err.Error(), "20000") {
		t.Errorf("17 blocks: err = %v, want a height refusal", err)
	}
}
