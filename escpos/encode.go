// Package escpos encodes a rendered receipt page as ESC/POS raster bytes.
package escpos

import (
	"image"

	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/render"
)

const bandRows = 256 // most rows sent in one raster command

// Encode is EncodeFor a printer that takes GS v 0 and cuts partially.
func Encode(p render.Page) []byte {
	return EncodeFor(p, models.Receipt{Raster: models.RasterGSv0, Cut: models.CutPartial})
}

// EncodeFor turns a page into the bytes the printer understands: an initialise, the image as
// raster bands, a feed past the content, then the optional drawer kick and cut.
func EncodeFor(p render.Page, to models.Receipt) []byte {
	out := []byte{0x1B, 0x40} // initialise
	img := p.Img
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rowBytes := (w + 7) / 8 // a partial last byte is padded with white bits

	for y0 := 0; y0 < h; y0 += bandRows {
		rows := min(bandRows, h-y0)
		if to.Raster == models.RasterGraphics {
			n := 10 + rowBytes*rows
			out = append(out,
				0x1D, 0x38, 0x4C, // GS 8 L: store raster graphics
				byte(n), byte(n>>8), byte(n>>16), byte(n>>24),
				48, 112, 48, 1, 1, 49, // function 112, one colour, normal size
				byte(rowBytes*8), byte(rowBytes*8>>8), byte(rows), byte(rows>>8),
			)
			out = appendBand(out, img, b, y0, rows, rowBytes)
			out = append(out, 0x1D, 0x28, 0x4C, 2, 0, 48, 50) // GS ( L: print what was stored
			continue
		}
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
		switch to.Cut {
		case models.CutNone:
		case models.CutFull:
			out = append(out, 0x1D, 0x56, 0x41, 0x00) // GS V A 0: feed and full cut
		default:
			out = append(out, 0x1D, 0x56, 0x42, 0x00) // GS V B 0: feed and partial cut
		}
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
