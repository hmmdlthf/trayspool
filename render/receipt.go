package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // image blocks may carry any of these formats
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/code128"
	"github.com/boombuler/barcode/ean"
	"github.com/hmmdlthf/trayspool/receipt"
	"github.com/skip2/go-qrcode"
	xdraw "golang.org/x/image/draw"
)

// units are the sizes of a receipt in dots. They follow the printer's resolution, so the same
// receipt has the same size in millimetres on every printer.
type units struct {
	perMM    float64
	line     int // height of a size-1 text line
	font     int // font size of a size-1 line: ascent and descent fit in line
	baseline int // baseline of a size-1 line, measured from its top
	divider  int
	barMod   int // widest bar module
	barH     int // barcode height when the block gives none
	scale    float64
}

// BaseDPI is the resolution of most receipt printers, and of every size given in dots.
const BaseDPI = 203

func unitsFor(dpi int) units {
	if dpi <= 0 || dpi == BaseDPI {
		return units{perMM: 8, line: 24, font: 20, baseline: 18, divider: 2, barMod: 3, barH: 64, scale: 1}
	}
	f := float64(dpi) / BaseDPI
	n := func(v float64) int { return max(1, int(math.Round(v*f))) }
	return units{perMM: float64(dpi) / 25.4, line: n(24), font: n(20), baseline: n(18), divider: n(2),
		barMod: n(3), barH: n(64), scale: f}
}

// Limits that keep a receipt from making the bridge use unbounded memory.
const (
	MaxImageSide = 4096  // widest or tallest image accepted, in pixels
	MaxPageDots  = 20000 // tallest page Render draws, in dots (2.5 m of paper)
)

// DecodeImage decodes a PNG, JPEG or GIF. It reads the size from the header first and refuses an
// image wider or taller than MaxImageSide pixels without decoding its pixels.
func DecodeImage(b []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width > MaxImageSide || cfg.Height > MaxImageSide {
		return nil, fmt.Errorf("image is %dx%d pixels, more than %dx%d", cfg.Width, cfg.Height, MaxImageSide, MaxImageSide)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

// DotsFor is the printable width in dots of a roll: 384 for 58 mm, 576
// for 80 mm.
func DotsFor(rollMM int) int {
	if rollMM == 58 {
		return 384
	}
	return 576
}

// Page is a rendered receipt: a black-and-white image (black is 0, white
// 255) and what the printer should do after it.
type Page struct {
	Img    *image.Gray
	Cut    bool
	Drawer bool
}

// layoutItem is one block laid out: its height and how to paint it with
// its top edge at y.
type layoutItem struct {
	h    int
	draw func(dst *image.Gray, y int)
}

// Render lays the receipt out at widthDots wide and draws it. The image is
// exactly as tall as the content plus the bottom margin. A receipt taller than
// MaxPageDots is an error, found during layout, before anything is drawn.
//
// It draws for a printer of BaseDPI; RenderDPI draws for any other.
func (s *Shaper) Render(d receipt.Doc, widthDots int) (Page, error) {
	return s.RenderDPI(d, widthDots, BaseDPI)
}

// RenderDPI is Render for a printer of the given resolution.
func (s *Shaper) RenderDPI(d receipt.Doc, widthDots, dpi int) (Page, error) {
	u := unitsFor(dpi)
	margin := int(math.Round(d.MarginMM * u.perMM))
	inner := widthDots - 2*margin
	if inner < 1 {
		return Page{}, fmt.Errorf("render: margins of %d dots leave no room on a %d dot roll", margin, widthDots)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		page  Page
		items []layoutItem
		total = margin // bottom margin
	)
	for i, b := range d.Blocks {
		var it layoutItem
		var err error
		switch b.Type {
		case "text":
			it = marked(b, u, margin, inner, s.layoutText(b, u, margin, inner))
		case "row":
			it = marked(b, u, margin, inner, s.layoutRow(b, u, margin, inner))
		case "divider":
			it = layoutDivider(u, margin, inner)
		case "space":
			it = layoutItem{h: b.Lines * u.line}
		case "image":
			it, err = layoutImage(b, u, margin, inner)
		case "barcode":
			it, err = layoutBarcode(b, u, margin, inner)
		case "qr":
			it, err = layoutQR(b, margin, inner)
		case "cut":
			page.Cut = true
		case "drawer":
			page.Drawer = true
		default:
			err = fmt.Errorf("unknown type %q", b.Type)
		}
		if err != nil {
			return Page{}, fmt.Errorf("render: block %d (%s): %w", i, b.Type, err)
		}
		if it.h > 0 {
			items = append(items, it)
			total += it.h
		}
		if total > MaxPageDots {
			return Page{}, fmt.Errorf("render: receipt is taller than %d dots at block %d", MaxPageDots, i)
		}
	}

	img := image.NewGray(image.Rect(0, 0, widthDots, total))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	y := 0
	for _, it := range items {
		if it.draw != nil {
			it.draw(img, y)
		}
		y += it.h
	}
	page.Img = img
	return page, nil
}

// wrapLines wraps text into lines of at most width pixels, honouring "\n"
// as a paragraph break (an empty paragraph is one blank line).
func (s *Shaper) wrapLines(text string, px int, bold bool, width int) [][]Run {
	var lines [][]Run
	for _, para := range strings.Split(text, "\n") {
		if para == "" {
			lines = append(lines, nil)
			continue
		}
		lines = append(lines, s.wrap(para, px, bold, width)...)
	}
	return lines
}

// alignedX is the x of a line of width w inside [x0, x0+avail).
func alignedX(align string, x0, avail, w int) int {
	switch align {
	case "center":
		return x0 + (avail-w)/2
	case "right":
		return x0 + avail - w
	}
	return x0
}

// drawLines paints lines of text (each lineH tall, its baseline base below its top) into the box
// at x0, top y, width avail.
func (s *Shaper) drawLines(dst *image.Gray, lines [][]Run, align string, x0, y, avail, lineH, base int, strike bool) {
	for i, l := range lines {
		w := Width(l)
		x := alignedX(align, x0, avail, w)
		s.draw(dst, l, x, y+i*lineH+base)
		if strike && w > 0 {
			mid := y + i*lineH + base*2/3
			fillBlack(dst, image.Rect(x, mid, x+w, mid+max(2, lineH/12)))
		}
	}
}

// marked turns a text or row into white on a black bar when the block asks for it.
func marked(b receipt.Block, u units, margin, inner int, it layoutItem) layoutItem {
	if !b.Invert || it.h == 0 {
		return it
	}
	draw := it.draw
	it.draw = func(dst *image.Gray, y int) {
		draw(dst, y)
		pad := min(margin, int(u.perMM)) // the bar is a little wider than the text
		r := image.Rect(margin-pad, y, margin+inner+pad, y+it.h).Intersect(dst.Bounds())
		for yy := r.Min.Y; yy < r.Max.Y; yy++ {
			row := dst.Pix[dst.PixOffset(r.Min.X, yy):dst.PixOffset(r.Max.X, yy)]
			for i := range row {
				row[i] = 0xff - row[i]
			}
		}
	}
	return it
}

func (s *Shaper) layoutText(b receipt.Block, u units, margin, inner int) layoutItem {
	size := max(b.Size, 1)
	lines := s.wrapLines(b.Text, u.font*size, b.Bold, inner)
	return layoutItem{
		h: len(lines) * u.line * size,
		draw: func(dst *image.Gray, y int) {
			s.drawLines(dst, lines, b.Align, margin, y, inner, u.line*size, u.baseline*size, b.Strike)
		},
	}
}

func (s *Shaper) layoutRow(b receipt.Block, u units, margin, inner int) layoutItem {
	size := max(b.Size, 1)
	total := 0
	for _, c := range b.Columns {
		total += max(c.Width, 1)
	}
	type cell struct {
		lines    [][]Run
		x, width int
		align    string
	}
	cells := make([]cell, len(b.Columns))
	rows, share := 0, 0
	for i, c := range b.Columns {
		// Cumulative rounding so the cells tile the inner width exactly.
		start := inner * share / total
		share += max(c.Width, 1)
		end := inner * share / total
		cells[i] = cell{x: margin + start, width: end - start, align: c.Align}
		cells[i].lines = s.wrapLines(c.Text, u.font*size, b.Bold || c.Bold, end-start)
		rows = max(rows, len(cells[i].lines))
	}
	return layoutItem{
		h: rows * u.line * size,
		draw: func(dst *image.Gray, y int) {
			for _, c := range cells {
				s.drawLines(dst, c.lines, c.align, c.x, y, c.width, u.line*size, u.baseline*size, b.Strike)
			}
		},
	}
}

func layoutDivider(u units, margin, inner int) layoutItem {
	pad := u.line / 4 // so the line does not touch the text above and below it
	return layoutItem{h: u.divider + 2*pad, draw: func(dst *image.Gray, y int) {
		fillBlack(dst, image.Rect(margin, y+pad, margin+inner, y+pad+u.divider))
	}}
}

func fillBlack(dst *image.Gray, r image.Rectangle) {
	r = r.Intersect(dst.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			dst.SetGray(x, y, color.Gray{0})
		}
	}
}

// layoutImage scales the picture down to the inner width (never up) and
// dithers it to black and white.
func layoutImage(b receipt.Block, u units, margin, inner int) (layoutItem, error) {
	src, err := DecodeImage(b.Image)
	if err != nil {
		return layoutItem{}, fmt.Errorf("image: %w", err)
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w == 0 || h == 0 {
		return layoutItem{}, fmt.Errorf("image is empty")
	}
	// Scaled down to the roll and to the block's own limits, whichever is smallest.
	fit := min(1, float64(inner)/float64(w))
	if b.MaxWidthMM > 0 {
		fit = min(fit, b.MaxWidthMM*u.perMM/float64(w))
	}
	if b.MaxHeightMM > 0 {
		fit = min(fit, b.MaxHeightMM*u.perMM/float64(h))
	}
	if fit < 1 {
		w, h = max(1, int(math.Round(float64(w)*fit))), max(1, int(math.Round(float64(h)*fit)))
	}
	// Flatten onto white (transparent pixels print as paper), scaling.
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.Draw(rgba, rgba.Bounds(), image.NewUniform(color.White), image.Point{}, xdraw.Src)
	xdraw.CatmullRom.Scale(rgba, rgba.Bounds(), src, src.Bounds(), xdraw.Over, nil)
	bw := ditherFS(rgba)
	return layoutItem{h: h, draw: func(dst *image.Gray, y int) {
		blit(dst, bw, alignedX(b.Align, margin, inner, w), y)
	}}, nil
}

// ditherFS converts to black and white with Floyd-Steinberg error diffusion.
func ditherFS(src *image.RGBA) *image.Gray {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	lum := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			lum[y*w+x] = float32(color.GrayModel.Convert(src.At(x, y)).(color.Gray).Y)
		}
	}
	out := image.NewGray(bounds)
	spread := func(x, y int, e float32) {
		if x >= 0 && x < w && y < h {
			lum[y*w+x] += e
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			old := lum[y*w+x]
			v := float32(0)
			if old >= 128 {
				v = 255
			}
			out.Pix[y*out.Stride+x] = uint8(v)
			e := old - v
			spread(x+1, y, e*7/16)
			spread(x-1, y+1, e*3/16)
			spread(x, y+1, e*5/16)
			spread(x+1, y+1, e*1/16)
		}
	}
	return out
}

// blit copies the black pixels of src onto dst with src's top-left at (x, y).
func blit(dst *image.Gray, src *image.Gray, x, y int) {
	b := src.Bounds()
	for sy := b.Min.Y; sy < b.Max.Y; sy++ {
		for sx := b.Min.X; sx < b.Max.X; sx++ {
			if src.GrayAt(sx, sy).Y < 0x80 {
				dst.SetGray(x+sx-b.Min.X, y+sy-b.Min.Y, color.Gray{0})
			}
		}
	}
}

// encodeBars encodes a barcode; quiet is the empty space a scanner needs on each side, in modules.
func encodeBars(symbology, value string) (code barcode.Barcode, quiet int, err error) {
	switch symbology {
	case "code128":
		code, err = code128.Encode(value)
		return code, 10, err
	case "ean13":
		code, err = ean.Encode(value)
		if err == nil && len(value) != 12 && len(value) != 13 {
			err = fmt.Errorf("%q is not 13 digits", value)
		}
		return code, 11, err
	case "ean8":
		code, err = ean.Encode(value)
		if err == nil && len(value) != 7 && len(value) != 8 {
			err = fmt.Errorf("%q is not 8 digits", value)
		}
		return code, 7, err
	case "upca":
		if len(value) != 11 && len(value) != 12 {
			return nil, 0, fmt.Errorf("%q is not 12 digits", value)
		}
		code, err = ean.Encode("0" + value) // the same bars
		return code, 11, err
	}
	return nil, 0, fmt.Errorf("symbology %q", symbology)
}

// drawBars paints a barcode mod dots a module and h dots tall with its top-left at (x, y).
func drawBars(dst *image.Gray, code barcode.Barcode, mod, h, x, y int) {
	b := code.Bounds()
	for i := 0; i < b.Dx(); i++ {
		if r, _, _, _ := code.At(b.Min.X+i, b.Min.Y).RGBA(); r < 0x8000 {
			fillBlack(dst, image.Rect(x+i*mod, y, x+(i+1)*mod, y+h))
		}
	}
}

func layoutBarcode(b receipt.Block, u units, margin, inner int) (layoutItem, error) {
	code, quiet, err := encodeBars(b.Symbology, b.Value)
	if err != nil {
		return layoutItem{}, fmt.Errorf("barcode: %w", err)
	}
	modules := code.Bounds().Dx()
	// The margins count towards the quiet space, so a long code keeps bars as wide as they can be.
	mod := min(inner/modules, (inner+2*margin)/(modules+2*quiet), u.barMod)
	if mod < 1 {
		return layoutItem{}, fmt.Errorf("barcode: %d modules do not fit %d dots", modules, inner)
	}
	h := u.barH
	if b.Height > 0 {
		h = max(1, int(math.Round(float64(b.Height)*u.scale)))
	}
	w := modules * mod
	return layoutItem{h: h, draw: func(dst *image.Gray, y int) {
		drawBars(dst, code, mod, h, margin+(inner-w)/2, y)
	}}, nil
}

func layoutQR(b receipt.Block, margin, inner int) (layoutItem, error) {
	q, err := qrcode.New(b.Value, qrcode.Medium)
	if err != nil {
		return layoutItem{}, fmt.Errorf("qr: %w", err)
	}
	modules := q.Bitmap() // includes the quiet zone
	n := len(modules)
	scale := max(1, inner/2/n)
	if n*scale > inner {
		return layoutItem{}, fmt.Errorf("qr: %d modules do not fit %d dots", n, inner)
	}
	size := n * scale
	return layoutItem{h: size, draw: func(dst *image.Gray, y int) {
		x0 := margin + (inner-size)/2
		for my, row := range modules {
			for mx, on := range row {
				if on {
					fillBlack(dst, image.Rect(x0+mx*scale, y+my*scale, x0+(mx+1)*scale, y+(my+1)*scale))
				}
			}
		}
	}}, nil
}
