package render

import (
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/boombuler/barcode"
	"github.com/hmmdlthf/trayspool/label"
	"github.com/skip2/go-qrcode"
)

// LabelRow is one row of labels across the liner, and how many times in a row it prints.
type LabelRow struct {
	Img    *image.Gray
	Copies int
}

const (
	minBarsMM   = 4.0  // shortest barcode before the text is made smaller
	maxModuleMM = 0.5  // a wide label gets a normal barcode, not a stretched one
	thinMM      = 0.19 // bars thinner than this often do not scan
)

// RenderLabels draws the document for a printer of the given resolution. Rows that repeat one
// after the other are drawn once. The warnings are for the person printing.
func (s *Shaper) RenderLabels(d label.Doc, dpi int) ([]LabelRow, []string, error) {
	perMM := float64(dpi) / 25.4
	dots := func(mm float64) int { return int(math.Round(mm * perMM)) }
	w, h := dots(d.WidthMM), dots(d.HeightMM)

	s.mu.Lock()
	defer s.mu.Unlock()
	var warnings []string
	designs := make([]*image.Gray, len(d.Labels))
	draw := func(i int) (*image.Gray, error) {
		if designs[i] == nil {
			img, warn, err := s.drawLabel(d, d.Labels[i], w, h, perMM)
			if err != nil {
				return nil, fmt.Errorf("render: label %d: %w", i, err)
			}
			if warn != "" && !slices.Contains(warnings, warn) {
				warnings = append(warnings, warn)
			}
			designs[i] = img
		}
		return designs[i], nil
	}

	var run []int
	for i, l := range d.Labels {
		for range l.Copies {
			run = append(run, i)
		}
	}
	var rows []LabelRow
	var last []int
	for at := 0; at < len(run); at += d.Across {
		row := run[at:min(at+d.Across, len(run))]
		if slices.Equal(row, last) {
			rows[len(rows)-1].Copies++
			continue
		}
		last = row
		img := whitePage(dots(d.RowWidthMM()), h)
		for c, i := range row {
			one, err := draw(i)
			if err != nil {
				return nil, nil, err
			}
			blit(img, one, dots(d.EdgeMM+float64(c)*(d.WidthMM+d.GapXMM)), 0)
		}
		rows = append(rows, LabelRow{Img: img, Copies: 1})
	}
	return rows, warnings, nil
}

func whitePage(w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	return img
}

// labelItem is one block of a label laid out. A stretching item (h < 0) takes the room left over.
type labelItem struct {
	h    int
	draw func(dst *image.Gray, y, h int)
}

func (s *Shaper) drawLabel(d label.Doc, l label.Label, w, h int, perMM float64) (*image.Gray, string, error) {
	pad := math.Max(0.8, math.Min(d.WidthMM, d.HeightMM)*0.06)
	padX, padY := int(math.Round(pad*perMM)), int(math.Round(pad*0.6*perMM))
	inner, room := w-2*padX, h-2*padY
	base := math.Max(1.3, math.Min(math.Min(d.HeightMM*0.1, d.WidthMM*0.075), 3.4))

	var items []labelItem
	var fixed, stretch int
	var warn string
	// Text that leaves no room for the bars is made smaller, down to half its size.
	for shrink := 1.0; ; shrink *= 0.9 {
		items, fixed, stretch, warn = nil, 0, 0, ""
		for i, b := range l.Blocks {
			it, thin, err := s.labelBlock(b, base*shrink, shrink, padX, inner, perMM)
			if err != nil {
				return nil, "", fmt.Errorf("block %d (%s): %w", i, b.Type, err)
			}
			if thin {
				warn = "the bars are very thin for this label and may not scan: use a wider label or a shorter code"
			}
			if it.h < 0 {
				stretch++
			} else {
				fixed += it.h
			}
			items = append(items, it)
		}
		if fixed+int(float64(stretch)*minBarsMM*perMM) <= room {
			break
		}
		if shrink < 0.55 {
			return nil, "", fmt.Errorf("the content does not fit a label %v mm tall", d.HeightMM)
		}
	}

	img := whitePage(w, h)
	each, y := 0, padY
	if stretch > 0 {
		each = (room - fixed) / stretch
	} else {
		y += (room - fixed) / 2
	}
	for _, it := range items {
		ih := it.h
		if ih < 0 {
			ih = each
		}
		if it.draw != nil {
			it.draw(img, y, ih)
		}
		y += ih
	}
	return img, warn, nil
}

func (s *Shaper) labelBlock(b label.Block, base, shrink float64, x0, inner int, perMM float64) (it labelItem, thin bool, err error) {
	it.h = -1
	if b.HeightMM > 0 {
		it.h = max(1, int(math.Round(b.HeightMM*perMM)))
	}
	switch b.Type {
	case "space":
		it.h = max(it.h, 0)
	case "text":
		size := base
		if b.SizeMM > 0 {
			size = b.SizeMM * shrink
		}
		px := max(6, int(math.Round(size*perMM)))
		lines := s.wrapLines(b.Text, px, b.Bold, inner)
		// A little smaller is better than losing the end of a name or a number.
		for small := px * 7 / 10; len(lines) > b.MaxLines && px > max(small, 6); {
			px--
			lines = s.wrapLines(b.Text, px, b.Bold, inner)
		}
		if len(lines) > b.MaxLines {
			lines = lines[:b.MaxLines]
		}
		lineH, baseline := (px*6+4)/5, px*9/10
		it.h = lineH * len(lines)
		it.draw = func(dst *image.Gray, y, _ int) {
			s.drawLines(dst, lines, b.Align, x0, y, inner, lineH, baseline, false)
		}
	case "barcode":
		var code barcode.Barcode
		var quiet int
		if code, quiet, err = encodeBars(b.Symbology, b.Value); err != nil {
			return it, false, err
		}
		modules := code.Bounds().Dx()
		mod := min((inner+2*x0)/(modules+2*quiet), inner/modules, max(1, int(maxModuleMM*perMM)))
		if mod < 1 {
			return it, false, fmt.Errorf("the barcode %q is too long for this label", b.Value)
		}
		w, gap := modules*mod, max(1, int(0.4*perMM))
		it.draw = func(dst *image.Gray, y, h int) {
			drawBars(dst, code, mod, max(1, h-2*gap), alignedX(b.Align, x0, inner, w), y+gap)
		}
		thin = float64(mod)/perMM < thinMM
	case "qr":
		q, err := qrcode.New(b.Value, qrcode.Medium)
		if err != nil {
			return it, false, err
		}
		cells := q.Bitmap() // includes the quiet zone
		it.draw = func(dst *image.Gray, y, h int) {
			scale := max(1, min(inner, h)/len(cells))
			size := scale * len(cells)
			x := alignedX(b.Align, x0, inner, size)
			y += max(0, (h-size)/2)
			for my, row := range cells {
				for mx, on := range row {
					if on {
						fillBlack(dst, image.Rect(x+mx*scale, y+my*scale, x+(mx+1)*scale, y+(my+1)*scale))
					}
				}
			}
		}
	}
	return it, thin, nil
}
