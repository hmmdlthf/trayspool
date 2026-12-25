// Package labelcmd encodes rows of labels as the commands label printers understand: TSPL
// (Xprinter, TSC and many others) and ZPL (Zebra).
package labelcmd

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"strconv"

	"github.com/hmmdlthf/trayspool/label"
	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/render"
)

// Encode turns rows into bytes for the printer. A row wider than the print head is an error: the
// printer would cut it off.
func Encode(d label.Doc, rows []render.LabelRow, to models.Label) ([]byte, error) {
	if err := to.Validate(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, r := range rows {
		if w := r.Img.Bounds().Dx(); w > to.Dots {
			return nil, fmt.Errorf("the labels are %s mm wide and the printer prints at most %s mm",
				mm(d.RowWidthMM()), mm(math.Floor(float64(to.Dots)/float64(to.DPI)*25.4)))
		}
	}
	perMM := float64(to.DPI) / 25.4
	dx, dy := int(math.Round(to.OffsetX*perMM)), int(math.Round(to.OffsetY*perMM))
	switch to.Language {
	case models.TSPL:
		tspl(&out, d, rows, to, dx, dy)
	case models.ZPL:
		zpl(&out, d, rows, to, dx, dy)
	default:
		return nil, fmt.Errorf("%q is not a label printer language", to.Language)
	}
	return out.Bytes(), nil
}

func mm(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64) }

func tspl(out *bytes.Buffer, d label.Doc, rows []render.LabelRow, to models.Label, dx, dy int) {
	fmt.Fprintf(out, "SIZE %s mm,%s mm\r\n", mm(d.RowWidthMM()), mm(d.HeightMM))
	fmt.Fprintf(out, "GAP %s mm,0 mm\r\n", mm(d.GapMM))
	dir := 0
	if to.Upside {
		dir = 1
	}
	fmt.Fprintf(out, "DIRECTION %d\r\nREFERENCE 0,0\r\n", dir)
	if to.Density > 0 {
		fmt.Fprintf(out, "DENSITY %d\r\n", to.Density)
	}
	if to.Speed > 0 {
		fmt.Fprintf(out, "SPEED %d\r\n", to.Speed)
	}
	for _, r := range rows {
		b := r.Img.Bounds()
		fmt.Fprintf(out, "CLS\r\nBITMAP 0,0,%d,%d,0,", (b.Dx()+7)/8, b.Dy())
		for _, v := range pack(r.Img, dx, dy) {
			out.WriteByte(^v) // in TSPL a 0 bit is a black dot
		}
		fmt.Fprintf(out, "\r\nPRINT 1,%d\r\n", r.Copies)
	}
}

func zpl(out *bytes.Buffer, d label.Doc, rows []render.LabelRow, to models.Label, dx, dy int) {
	for _, r := range rows {
		b := r.Img.Bounds()
		fmt.Fprintf(out, "^XA^PW%d^LL%d^LH0,0^LS0", b.Dx(), b.Dy())
		if d.GapMM > 0 {
			out.WriteString("^MNY")
		} else {
			out.WriteString("^MNN")
		}
		if to.Upside {
			out.WriteString("^POI")
		} else {
			out.WriteString("^PON")
		}
		if to.Density > 0 {
			fmt.Fprintf(out, "~SD%02d", to.Density*2) // ZPL counts to 30
		}
		if to.Speed > 0 {
			fmt.Fprintf(out, "^PR%d", to.Speed)
		}
		bits := pack(r.Img, dx, dy)
		// Hexadecimal, because a driver or a serial line may eat binary bytes.
		fmt.Fprintf(out, "^FO0,0^GFA,%d,%d,%d,%X^FS^PQ%d^XZ\r\n", len(bits), len(bits), (b.Dx()+7)/8, bits, r.Copies)
	}
}

// pack packs the picture, moved by dx and dy dots, most significant bit first with black as 1.
func pack(img *image.Gray, dx, dy int) []byte {
	b := img.Bounds()
	rowBytes := (b.Dx() + 7) / 8
	out := make([]byte, rowBytes*b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			p := image.Pt(b.Min.X+x-dx, b.Min.Y+y-dy)
			if p.In(b) && img.GrayAt(p.X, p.Y).Y < 128 {
				out[y*rowBytes+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	return out
}
