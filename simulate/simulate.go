// Package simulate reads printer commands back and draws the paper they would print, so a preview
// shows what the printer was really told: its line width, what it would cut off, and where it cuts.
package simulate

import (
	"image"
	"math"
	"slices"
)

// Sheet is one piece of paper: a receipt between two cuts, or a row of labels.
type Sheet struct {
	Img      *image.Gray
	WidthMM  float64
	HeightMM float64
	Copies   int
}

// Result is what came out of the printer.
type Result struct {
	Sheets   []Sheet
	Drawer   bool     // the cash drawer was opened
	Warnings []string // what would go wrong on paper
}

func (r *Result) warn(s string) {
	if !slices.Contains(r.Warnings, s) {
		r.Warnings = append(r.Warnings, s)
	}
}

const maxRows = 60000 // longest paper drawn, in dots

// strip is paper of a fixed width in dots that grows as it is fed.
type strip struct {
	w    int
	rows [][]byte // each w bytes, 1 is black; nil is blank
}

func (s *strip) set(x, y int) {
	if x < 0 || x >= s.w || y < 0 || y >= maxRows {
		return
	}
	for len(s.rows) <= y {
		s.rows = append(s.rows, nil)
	}
	if s.rows[y] == nil {
		s.rows[y] = make([]byte, s.w)
	}
	s.rows[y][x] = 1
}

// sheet cuts out the rows from y0 to y1.
func (s *strip) sheet(y0, y1, dpi int) Sheet {
	y1 = max(min(y1, maxRows), y0+1)
	img := image.NewGray(image.Rect(0, 0, s.w, y1-y0))
	for y := y0; y < y1; y++ {
		line := img.Pix[(y-y0)*img.Stride:][:s.w]
		for x := range line {
			line[x] = 0xff
			if y < len(s.rows) && s.rows[y] != nil && s.rows[y][x] == 1 {
				line[x] = 0
			}
		}
	}
	return Sheet{Img: img, WidthMM: toMM(s.w, dpi), HeightMM: toMM(y1-y0, dpi), Copies: 1}
}

func toMM(dots, dpi int) float64 { return math.Round(float64(dots)/float64(dpi)*254) / 10 }

func toDots(mm float64, dpi int) int { return int(math.Round(mm * float64(dpi) / 25.4)) }

// bits calls black for every 1 bit of a raster rowBytes wide.
func bits(data []byte, rowBytes int, black func(x, y int)) {
	for i, v := range data {
		for bit := 0; v != 0; bit, v = bit+1, v<<1 {
			if v&0x80 != 0 {
				black(i%rowBytes*8+bit, i/rowBytes)
			}
		}
	}
}
