// Package escpos encodes a rendered receipt page as ESC/POS raster bytes.
package escpos

import (
	"image"

	"github.com/hmmdlthf/printbridge/render"
)

const bandRows = 256 // most rows sent in one raster command

// Encode turns a page into the bytes a thermal printer understands: an
// initialise, the image as raster bands, a feed past the content, then the
// optional drawer kick and cut.
func Encode(p render.Page) []byte {
	out := []byte{0x1B, 0x40} // initialise
	img := p.Img
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rowBytes := (w + 7) / 8 // a partial last byte is padded with white bits

	for y0 := 0; y0 < h; y0 += bandRows {
		rows := min(bandRows, h-y0)
		out = append(out,
			0x1D, 0x76, 0x30, 0x00, // GS v 0: raster image, normal density
			byte(rowBytes), byte(rowBytes>>8),
			byte(rows), byte(rows>>8),
		)
		out = appendBand(out, img, b, y0, rows, rowBytes)
	}

	out = append(out, 0x1B, 0x64, 0x04) // feed 4 lines so the cut clears the content
	if p.Drawer {
		out = append(out, 0x1B, 0x70, 0x00, 0x19, 0xFA) // ESC p: kick drawer
	}
	if p.Cut {
		out = append(out, 0x1D, 0x56, 0x42, 0x00) // GS V B 0: feed and partial cut
	}
	return out
}

// appendBand packs rows of pixels, MSB first, black (gray < 128) as 1 bits.
func appendBand(out []byte, img *image.Gray, b image.Rectangle, y0, rows, rowBytes int) []byte {
	for y := 0; y < rows; y++ {
		for x := 0; x < rowBytes; x++ {
			var v byte
			for bit := 0; bit < 8; bit++ {
				px := x*8 + bit
				if px < b.Dx() && img.GrayAt(b.Min.X+px, b.Min.Y+y0+y).Y < 128 {
					v |= 0x80 >> bit
				}
			}
			out = append(out, v)
		}
	}
	return out
}
