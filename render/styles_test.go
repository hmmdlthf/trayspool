package render

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/hmmdlthf/trayspool/receipt"
)

func TestInvertStrikeAndImageLimits(t *testing.T) {
	s, err := NewShaper()
	if err != nil {
		t.Fatal(err)
	}
	black := func(b receipt.Block) (int, image.Rectangle) {
		p, err := s.Render(receipt.Doc{MarginMM: 2, Blocks: []receipt.Block{b}}, 576)
		if err != nil {
			t.Fatal(err)
		}
		n, box := 0, image.Rectangle{}
		for y := 0; y < p.Img.Rect.Dy(); y++ {
			for x := 0; x < p.Img.Rect.Dx(); x++ {
				if p.Img.GrayAt(x, y).Y < 0x80 {
					n++
					box = box.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		return n, box
	}
	text := receipt.Block{Type: "text", Text: "VOID", Size: 2, Align: "center"}
	plain, _ := black(text)
	inv := text
	inv.Invert = true
	if n, box := black(inv); n != 48*(576-2*8)-plain || box.Dx() != 576-2*8 {
		t.Errorf("inverted: %d black dots in %v, plain has %d", n, box, plain)
	}
	str := text
	str.Strike = true
	if n, _ := black(str); n <= plain {
		t.Errorf("crossed out has %d black dots, plain %d", n, plain)
	}

	logo := image.NewGray(image.Rect(0, 0, 1000, 500))
	logo.Set(0, 0, color.Black)
	for i := range logo.Pix {
		logo.Pix[i] = 0
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, logo)
	if _, box := black(receipt.Block{Type: "image", Image: buf.Bytes(), Align: "center", MaxWidthMM: 40, MaxHeightMM: 10}); box.Dx() != 160 || box.Dy() != 80 {
		t.Errorf("a 2:1 logo in 40 x 10 mm is %v", box)
	}
}
