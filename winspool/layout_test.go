package winspool

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/hmmdlthf/trayspool/protocol"
)

func TestDevmodeFields(t *testing.T) {
	tests := []struct {
		name string
		o    protocol.Options
		want devmodeSettings
	}{
		{"nothing set", protocol.Options{}, devmodeSettings{}},
		{"paper size in tenths of a mm", protocol.Options{PaperMM: [2]int{80, 200}},
			devmodeSettings{Fields: dmPaperSize | dmPaperWidth | dmPaperLength, PaperSize: dmPaperUser,
				PaperWidth: 800, PaperLength: 2000}},
		{"paper width only", protocol.Options{PaperMM: [2]int{58, 0}},
			devmodeSettings{Fields: dmPaperSize | dmPaperWidth, PaperSize: dmPaperUser, PaperWidth: 580}},
		{"paper length only", protocol.Options{PaperMM: [2]int{0, 1000}},
			devmodeSettings{Fields: dmPaperSize | dmPaperLength, PaperSize: dmPaperUser, PaperLength: 10000}},
		{"portrait", protocol.Options{Orientation: "portrait"},
			devmodeSettings{Fields: dmOrientation, Orientation: dmOrientPortrait}},
		{"landscape", protocol.Options{Orientation: "landscape"},
			devmodeSettings{Fields: dmOrientation, Orientation: dmOrientLandscape}},
		{"copies are never set", protocol.Options{Copies: 3}, devmodeSettings{}},
		{"margin is not a DEVMODE field", protocol.Options{MarginMM: 10}, devmodeSettings{}},
		{"everything", protocol.Options{Copies: 2, PaperMM: [2]int{210, 297}, Orientation: "landscape"},
			devmodeSettings{Fields: dmPaperSize | dmPaperWidth | dmPaperLength | dmOrientation,
				PaperSize: dmPaperUser, PaperWidth: 2100, PaperLength: 2970, Orientation: dmOrientLandscape}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := devmodeFields(tc.o); got != tc.want {
				t.Errorf("devmodeFields(%+v) = %+v, want %+v", tc.o, got, tc.want)
			}
		})
	}
	if dmOrientPortrait != 1 || dmOrientLandscape != 2 || dmPaperUser != 256 || dmPaperSize != 2 {
		t.Errorf("DMORIENT_PORTRAIT, DMORIENT_LANDSCAPE, DMPAPER_USER, DM_PAPERSIZE = %d, %d, %d, %d, want 1, 2, 256, 2",
			dmOrientPortrait, dmOrientLandscape, dmPaperUser, dmPaperSize)
	}
}

// a4At600 is the printable area of a typical A4 laser printer at 600 dpi.
var a4At600 = Rect{X: 0, Y: 0, W: 4760, H: 6814}

func TestImagePlacement(t *testing.T) {
	t.Run("receipt is drawn at 203 dpi on one page", func(t *testing.T) {
		got := imagePlacement(576, 1200, a4At600, 600, 600, 0)
		want := []Slice{{SrcY: 0, SrcH: 1200, Dst: Rect{X: 0, Y: 0, W: 1702, H: 3547}}}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("margins move the image into the margin box", func(t *testing.T) {
		area := Rect{X: 10, Y: 20, W: 4760, H: 6814}
		got := imagePlacement(576, 1200, area, 600, 600, 5) // 5 mm at 600 dpi is 118 px
		want := []Slice{{SrcY: 0, SrcH: 1200, Dst: Rect{X: 128, Y: 138, W: 1702, H: 3547}}}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("uneven dpi scales each axis on its own", func(t *testing.T) {
		got := imagePlacement(406, 203, a4At600, 300, 600, 0)
		want := []Slice{{SrcY: 0, SrcH: 203, Dst: Rect{W: 600, H: 600}}}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("a wide photo is shrunk to the printable width", func(t *testing.T) {
		got := imagePlacement(3000, 2000, a4At600, 600, 600, 0)
		want := []Slice{{SrcY: 0, SrcH: 2000, Dst: Rect{W: 4760, H: 3173}}}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("a wide photo is shrunk to the width less the margins", func(t *testing.T) {
		got := imagePlacement(3000, 2000, a4At600, 600, 600, 10) // 10 mm is 236 px
		if len(got) != 1 || got[0].Dst.X != 236 || got[0].Dst.W != 4760-2*236 {
			t.Errorf("got %+v, want one slice at x 236, %d wide", got, 4760-2*236)
		}
	})
	t.Run("a small image is never enlarged", func(t *testing.T) {
		got := imagePlacement(203, 203, a4At600, 203, 203, 0)
		want := []Slice{{SrcY: 0, SrcH: 203, Dst: Rect{W: 203, H: 203}}}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("an image 3 pages tall gives 3 slices", func(t *testing.T) {
		// 6000 rows at 203 dpi are 17734 px at 600 dpi: 2.6 pages of 6814 px.
		got := imagePlacement(576, 6000, a4At600, 600, 600, 0)
		if len(got) != 3 {
			t.Fatalf("got %d slices, want 3: %+v", len(got), got)
		}
		next := 0
		for i, s := range got {
			if s.SrcY != next || s.SrcH <= 0 {
				t.Errorf("slice %d starts at row %d with %d rows, want it to start at %d", i, s.SrcY, s.SrcH, next)
			}
			next = s.SrcY + s.SrcH
			if s.Dst.X != 0 || s.Dst.Y != 0 || s.Dst.W != 1702 {
				t.Errorf("slice %d is drawn at %+v, want the top left, 1702 wide", i, s.Dst)
			}
			if s.Dst.H <= 0 || s.Dst.H > a4At600.H {
				t.Errorf("slice %d is %d px tall, want 1 to %d", i, s.Dst.H, a4At600.H)
			}
		}
		if next != 6000 {
			t.Errorf("slices end at row %d, want 6000", next)
		}
		if got[0].Dst.H < a4At600.H-3 {
			t.Errorf("first slice is %d px tall, want a full page (%d)", got[0].Dst.H, a4At600.H)
		}
	})
	t.Run("nothing to place", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			w, h       int
			area       Rect
			marginMM   float64
			dpiX, dpiY int
		}{
			{"empty image", 0, 10, a4At600, 0, 600, 600},
			{"no area", 576, 10, Rect{}, 0, 600, 600},
			{"margins eat the page", 576, 10, Rect{W: 400, H: 400}, 50, 203, 203},
			{"no dpi", 576, 10, a4At600, 0, 0, 0},
		} {
			if got := imagePlacement(tc.w, tc.h, tc.area, tc.dpiX, tc.dpiY, tc.marginMM); len(got) != 0 {
				t.Errorf("%s: got %+v, want no slices", tc.name, got)
			}
		}
	})
}

func TestFitPage(t *testing.T) {
	tests := []struct {
		name     string
		wPt, hPt float64
		area     Rect
		want     Rect
	}{
		{"A4 portrait fills the width", 595, 842, a4At600, Rect{W: 4760, H: 6736}},
		{"A4 landscape on a portrait sheet keeps its shape", 842, 595, a4At600, Rect{W: 4760, H: 3364}},
		{"a tall narrow page is centred across", 200, 842, a4At600, Rect{X: 1570, W: 1619, H: 6814}},
		{"the area's offset is kept", 595, 842, Rect{X: 10, Y: 20, W: 4760, H: 6814},
			Rect{X: 10, Y: 20, W: 4760, H: 6736}},
		{"a small page is enlarged to fit", 100, 100, Rect{W: 1000, H: 2000}, Rect{W: 1000, H: 1000}},
		{"an empty page gives nothing", 0, 842, a4At600, Rect{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := fitPage(tc.wPt, tc.hPt, tc.area); got != tc.want {
				t.Errorf("fitPage(%v, %v, %+v) = %+v, want %+v", tc.wPt, tc.hPt, tc.area, got, tc.want)
			}
		})
	}
}

func TestPDFOrientation(t *testing.T) {
	tests := []struct {
		name     string
		given    string
		wPt, hPt float64
		want     string
	}{
		{"wide first page", "", 842, 595, "landscape"},
		{"tall first page", "", 595, 842, "portrait"},
		{"square first page", "", 500, 500, "portrait"},
		{"given orientation wins", "portrait", 842, 595, "portrait"},
		{"given landscape wins", "landscape", 595, 842, "landscape"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := protocol.Options{Orientation: tc.given, Copies: 2, MarginMM: 3}
			got := pdfOptions(o, tc.wPt, tc.hPt)
			if got.Orientation != tc.want || got.Copies != 2 || got.MarginMM != 3 {
				t.Errorf("pdfOptions(%+v, %v, %v) = %+v, want orientation %q and the rest unchanged",
					o, tc.wPt, tc.hPt, got, tc.want)
			}
		})
	}
}

func TestGrayDIB(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 5, 2))
	img.Set(0, 0, color.NRGBA{0, 0, 0, 255})       // black
	img.Set(1, 0, color.NRGBA{255, 255, 255, 255}) // white
	img.Set(2, 0, color.NRGBA{0, 0, 0, 0})         // transparent: paper shows
	img.Set(3, 0, color.NRGBA{0, 0, 0, 128})       // half-transparent black: mid gray
	img.Set(4, 1, color.NRGBA{255, 0, 0, 255})     // red
	pix, stride := grayDIB(img)
	if stride != 8 {
		t.Fatalf("stride = %d, want 8 (5 rounded up to 4 bytes)", stride)
	}
	if len(pix) != 16 {
		t.Fatalf("len(pix) = %d, want 16", len(pix))
	}
	row0 := pix[:5]
	if row0[0] != 0 || row0[1] != 255 || row0[2] != 255 || row0[3] < 125 || row0[3] > 129 {
		t.Errorf("row 0 = %v, want black, white, white, mid gray", row0)
	}
	if red := pix[stride+4]; red < 70 || red > 80 {
		t.Errorf("red = %d, want about 76", red)
	}

	gray := image.NewGray(image.Rect(0, 0, 10, 10))
	gray.SetGray(3, 4, color.Gray{Y: 42})
	sub := gray.SubImage(image.Rect(2, 4, 5, 6)).(*image.Gray)
	pix, stride = grayDIB(sub)
	if stride != 4 || len(pix) != 8 || pix[1] != 42 || pix[0] != 0 {
		t.Errorf("gray sub-image: stride %d, pix %v, want stride 4 with 42 at [1]", stride, pix)
	}
}
