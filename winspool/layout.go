package winspool

import (
	"image"
	"math"

	"github.com/hmmdlthf/trayspool/protocol"
)

// imageDPI is the resolution an image's pixels are taken to have: one pixel is one dot of a
// 203 dpi thermal printer, so a receipt drawn for a roll prints at the same size on paper.
const imageDPI = 203

// DEVMODEW dmFields bits, and dmOrientation and dmPaperSize values, from wingdi.h.
const (
	dmOrientation = 0x00000001 // DM_ORIENTATION
	dmPaperSize   = 0x00000002 // DM_PAPERSIZE
	dmPaperLength = 0x00000004 // DM_PAPERLENGTH
	dmPaperWidth  = 0x00000008 // DM_PAPERWIDTH

	dmOrientPortrait  = 1 // DMORIENT_PORTRAIT
	dmOrientLandscape = 2 // DMORIENT_LANDSCAPE

	dmPaperUser = 256 // DMPAPER_USER: the size is in dmPaperWidth and dmPaperLength
)

// Rect is a rectangle in device pixels.
type Rect struct {
	X, Y, W, H int
}

// Slice is the part of an image that goes on one page: rows SrcY to SrcY+SrcH of the image,
// stretched into Dst.
type Slice struct {
	SrcY, SrcH int
	Dst        Rect
}

// devmodeSettings are the DEVMODEW fields TraySpool sets, and the dmFields bits that mark them.
type devmodeSettings struct {
	Fields                                          uint32
	Orientation, PaperSize, PaperLength, PaperWidth int16
}

// devmodeFields turns a job's options into DEVMODEW fields. Paper sides are in tenths of a mm;
// when either is given, the paper size is DMPAPER_USER, since many drivers otherwise keep their
// default size and ignore the sides.
// Copies are never set: TraySpool repeats the pages itself, since drivers differ on dmCopies.
func devmodeFields(o protocol.Options) devmodeSettings {
	var d devmodeSettings
	if w := o.PaperMM[0]; w > 0 {
		d.Fields |= dmPaperWidth
		d.PaperWidth = int16(w * 10)
	}
	if h := o.PaperMM[1]; h > 0 {
		d.Fields |= dmPaperLength
		d.PaperLength = int16(h * 10)
	}
	if d.Fields != 0 {
		d.Fields |= dmPaperSize
		d.PaperSize = dmPaperUser
	}
	switch o.Orientation {
	case "portrait":
		d.Fields |= dmOrientation
		d.Orientation = dmOrientPortrait
	case "landscape":
		d.Fields |= dmOrientation
		d.Orientation = dmOrientLandscape
	}
	return d
}

// pdfOptions are the options a PDF prints with: with no orientation given, it follows the first
// page, which is wPt by hPt points (landscape when wider than tall).
func pdfOptions(o protocol.Options, wPt, hPt float64) protocol.Options {
	if o.Orientation == "" {
		o.Orientation = "portrait"
		if wPt > hPt {
			o.Orientation = "landscape"
		}
	}
	return o
}

// imagePlacement lays an imgW by imgH image out on pages whose printable area is area, at dpiX by
// dpiY. Each image pixel is a 203 dpi dot. The image is shrunk to fit the width inside marginMM
// margins, never enlarged, and drawn at the top left of the margin box; what is taller than a
// page continues on the next pages, one slice per page. It returns nil when there is nothing to
// draw or no room to draw it.
func imagePlacement(imgW, imgH int, area Rect, dpiX, dpiY int, marginMM float64) []Slice {
	if imgW <= 0 || imgH <= 0 || dpiX <= 0 || dpiY <= 0 {
		return nil
	}
	mx := int(math.Round(marginMM / 25.4 * float64(dpiX)))
	my := int(math.Round(marginMM / 25.4 * float64(dpiY)))
	box := Rect{X: area.X + mx, Y: area.Y + my, W: area.W - 2*mx, H: area.H - 2*my}
	if box.W <= 0 || box.H <= 0 {
		return nil
	}

	natW := float64(imgW) * float64(dpiX) / imageDPI
	natH := float64(imgH) * float64(dpiY) / imageDPI
	scale := min(1, float64(box.W)/natW)
	drawW := min(max(int(math.Round(natW*scale)), 1), box.W)
	drawH := max(int(math.Round(natH*scale)), 1)

	// Whole image rows go on each page, so no row is split between two pages. dstY maps an image
	// row to its drawn y; rowsPerPage rows always fit in box.H.
	dstY := func(row int) int { return int(int64(row) * int64(drawH) / int64(imgH)) }
	rowsPerPage := max(int(int64(box.H)*int64(imgH)/int64(drawH)), 1)

	var out []Slice
	for r0 := 0; r0 < imgH; r0 += rowsPerPage {
		r1 := min(r0+rowsPerPage, imgH)
		h := dstY(r1) - dstY(r0)
		if h <= 0 { // a row shrunk below one pixel: skip rather than draw nothing on a page
			continue
		}
		out = append(out, Slice{SrcY: r0, SrcH: r1 - r0, Dst: Rect{X: box.X, Y: box.Y, W: drawW, H: h}})
	}
	return out
}

// fitPage fits a wPt by hPt point PDF page into area, keeping its shape: as large as fits,
// centred across and starting at the top. It returns an empty Rect for an empty page.
func fitPage(wPt, hPt float64, area Rect) Rect {
	if wPt <= 0 || hPt <= 0 || area.W <= 0 || area.H <= 0 {
		return Rect{}
	}
	scale := min(float64(area.W)/wPt, float64(area.H)/hPt)
	w := min(max(int(math.Round(wPt*scale)), 1), area.W)
	h := min(max(int(math.Round(hPt*scale)), 1), area.H)
	return Rect{X: area.X + (area.W-w)/2, Y: area.Y, W: w, H: h}
}

// grayDIB converts img to the rows of an 8-bit gray device-independent bitmap, top row first,
// each row padded to stride bytes (a multiple of 4). Transparent pixels are laid over white
// paper.
func grayDIB(img image.Image) (pix []byte, stride int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	stride = (w + 3) &^ 3
	pix = make([]byte, stride*h)
	if g, ok := img.(*image.Gray); ok {
		for y := range h {
			copy(pix[y*stride:y*stride+w], g.Pix[g.PixOffset(b.Min.X, b.Min.Y+y):])
		}
		return pix, stride
	}
	for y := range h {
		row := pix[y*stride:]
		for x := range w {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA() // alpha-premultiplied, 16-bit
			// ITU-R BT.601 luma, as image/color uses, plus the white that shows through.
			lum := (19595*r + 38470*g + 7471*bl + 1<<15) >> 16
			row[x] = byte(min(lum+(0xffff-a), 0xffff) >> 8)
		}
	}
	return pix, stride
}
