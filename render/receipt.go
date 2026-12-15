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
	"github.com/hmmdlthf/printbridge/receipt"
	"github.com/skip2/go-qrcode"
	xdraw "golang.org/x/image/draw"
)

const (
	dotsPerMM = 8  // 203 dpi
	lineDots  = 24 // height of a size-1 text line
	fontPx    = 20 // font size of a size-1 line: ascent and descent fit in lineDots
	baseline  = 18 // baseline of a size-1 line, measured from its top
	dividerH  = 2
	maxBarMod = 3  // widest bar module, in dots
	defBarH   = 64 // barcode height when the block gives none
)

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
func (s *Shaper) Render(d receipt.Doc, widthDots int) (Page, error) {
	margin := int(math.Round(d.MarginMM * dotsPerMM))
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
			it = s.layoutText(b, margin, inner)
		case "row":
			it = s.layoutRow(b, margin, inner)
		case "divider":
			it = layoutDivider(margin, inner)
		case "space":
			it = layoutItem{h: b.Lines * lineDots}
		case "image":
			it, err = layoutImage(b, margin, inner)
		case "barcode":
			it, err = layoutBarcode(b, margin, inner)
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

// drawLines paints lines of text (each lineH tall) into the box at x0,
// top y, width avail.
func (s *Shaper) drawLines(dst *image.Gray, lines [][]Run, align string, x0, y, avail, size int) {
	for i, l := range lines {
		x := alignedX(align, x0, avail, Width(l))
		s.draw(dst, l, x, y+i*lineDots*size+baseline*size)
	}
}

func (s *Shaper) layoutText(b receipt.Block, margin, inner int) layoutItem {
	size := max(b.Size, 1)
	lines := s.wrapLines(b.Text, fontPx*size, b.Bold, inner)
	return layoutItem{
		h: len(lines) * lineDots * size,
		draw: func(dst *image.Gray, y int) {
			s.drawLines(dst, lines, b.Align, margin, y, inner, size)
		},
	}
}

func (s *Shaper) layoutRow(b receipt.Block, margin, inner int) layoutItem {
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
		cells[i].lines = s.wrapLines(c.Text, fontPx*size, b.Bold || c.Bold, end-start)
		rows = max(rows, len(cells[i].lines))
	}
	return layoutItem{
		h: rows * lineDots * size,
		draw: func(dst *image.Gray, y int) {
			for _, c := range cells {
				s.drawLines(dst, c.lines, c.align, c.x, y, c.width, size)
			}
		},
	}
}

func layoutDivider(margin, inner int) layoutItem {
	return layoutItem{h: dividerH, draw: func(dst *image.Gray, y int) {
		fillBlack(dst, image.Rect(margin, y, margin+inner, y+dividerH))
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
func layoutImage(b receipt.Block, margin, inner int) (layoutItem, error) {
	src, err := DecodeImage(b.Image)
	if err != nil {
		return layoutItem{}, fmt.Errorf("image: %w", err)
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w == 0 || h == 0 {
		return layoutItem{}, fmt.Errorf("image is empty")
	}
	if w > inner {
		h = max(1, h*inner/w)
		w = inner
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

func layoutBarcode(b receipt.Block, margin, inner int) (layoutItem, error) {
	var code barcode.Barcode
	var err error
	switch b.Symbology {
	case "code128":
		code, err = code128.Encode(b.Value)
	case "ean13":
		code, err = ean.Encode(b.Value)
	default:
		err = fmt.Errorf("symbology %q", b.Symbology)
	}
	if err != nil {
		return layoutItem{}, fmt.Errorf("barcode: %w", err)
	}
	modules := code.Bounds().Dx()
	mod := min(inner/modules, maxBarMod)
	if mod < 1 {
		return layoutItem{}, fmt.Errorf("barcode: %d modules do not fit %d dots", modules, inner)
	}
	h := b.Height
	if h <= 0 {
		h = defBarH
	}
	scaled, err := barcode.Scale(code, modules*mod, h)
	if err != nil {
		return layoutItem{}, fmt.Errorf("barcode: %w", err)
	}
	w := scaled.Bounds().Dx()
	return layoutItem{h: h, draw: func(dst *image.Gray, y int) {
		x0 := margin + (inner-w)/2
		for sy := 0; sy < h; sy++ {
			for sx := 0; sx < w; sx++ {
				r, _, _, _ := scaled.At(sx, sy).RGBA()
				if r < 0x8000 {
					dst.SetGray(x0+sx, y+sy, color.Gray{0})
				}
			}
		}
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
