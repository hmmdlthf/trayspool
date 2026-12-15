package escpos

import (
	"bytes"
	"image"
	"testing"

	"github.com/hmmdlthf/printbridge/render"
)

func page(w, h int) render.Page {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	return render.Page{Img: img}
}

func mustBytes(t *testing.T, got []byte, want ...byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Fatalf("bytes mismatch\n got % X\nwant % X", got, want)
	}
}

func TestEncodeHeaderAndBand(t *testing.T) {
	p := page(8, 2)
	p.Img.Pix[0] = 0 // first pixel black
	mustBytes(t, Encode(p),
		0x1B, 0x40,
		0x1D, 0x76, 0x30, 0x00, 0x01, 0x00, 0x02, 0x00, 0x80, 0x00,
		0x1B, 0x64, 0x04,
	)
}

func TestEncodeBands(t *testing.T) {
	out := Encode(page(576, 600))
	var headers [][]byte
	hdr := []byte{0x1D, 0x76, 0x30, 0x00}
	for i := 0; i+len(hdr) <= len(out); i++ {
		if bytes.Equal(out[i:i+len(hdr)], hdr) {
			headers = append(headers, out[i:i+8])
		}
	}
	if len(headers) != 3 {
		t.Fatalf("got %d bands, want 3", len(headers))
	}
	wantY := []int{256, 256, 88}
	for i, h := range headers {
		if got := int(h[4]) | int(h[5])<<8; got != 72 {
			t.Errorf("band %d: bytes per row = %d, want 72", i, got)
		}
		if got := int(h[6]) | int(h[7])<<8; got != wantY[i] {
			t.Errorf("band %d: rows = %d, want %d", i, got, wantY[i])
		}
	}
}

func TestEncodeCutDrawer(t *testing.T) {
	p := page(8, 1)
	p.Cut = true
	p.Drawer = true
	out := Encode(p)
	tail := []byte{0x1B, 0x70, 0x00, 0x19, 0xFA, 0x1D, 0x56, 0x42, 0x00}
	if !bytes.HasSuffix(out, tail) {
		t.Fatalf("output does not end with drawer+cut\n got % X", out)
	}
}

func TestEncodeNonZeroOrigin(t *testing.T) {
	img := image.NewGray(image.Rect(100, 50, 108, 52))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Pix[0] = 0 // pixel at (100,50) is the first black pixel
	mustBytes(t, Encode(render.Page{Img: img}),
		0x1B, 0x40,
		0x1D, 0x76, 0x30, 0x00, 0x01, 0x00, 0x02, 0x00, 0x80, 0x00,
		0x1B, 0x64, 0x04,
	)
}

func TestEncodePadsWidth(t *testing.T) {
	// Width 10: two bytes per row, the last 6 bits of the second byte are white.
	img := image.NewGray(image.Rect(0, 0, 10, 1))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Pix[9] = 0 // last real pixel, black
	mustBytes(t, Encode(render.Page{Img: img}),
		0x1B, 0x40,
		0x1D, 0x76, 0x30, 0x00, 0x02, 0x00, 0x01, 0x00, 0x00, 0x40,
		0x1B, 0x64, 0x04,
	)
}
