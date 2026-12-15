package render

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/go-text/typesetting/font"
)

func newShaper(t *testing.T) *Shaper {
	t.Helper()
	s, err := NewShaper()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestShapeMixedScripts(t *testing.T) {
	s := newShaper(t)
	for _, bold := range []bool{false, true} {
		runs := s.Shape("Rice ශ්‍රී சோறு خبز", 24, bold)
		faces := map[*font.Face]bool{}
		for _, r := range runs {
			faces[r.out.Face] = true
			for _, g := range r.out.Glyphs {
				if g.GlyphID == 0 {
					t.Errorf("bold=%v: .notdef glyph in run %q", bold, r.text)
				}
			}
		}
		if len(faces) < 4 {
			t.Errorf("bold=%v: runs use %d fonts, want at least 4", bold, len(faces))
		}
	}
}

func lineText(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.text)
	}
	return b.String()
}

func TestWrapNeverOverflows(t *testing.T) {
	s := newShaper(t)
	sentence := strings.Repeat("Fresh bread and milk from the corner shop ", 5)[:200]
	if len([]rune(sentence)) != 200 {
		t.Fatalf("test sentence is %d characters", len([]rune(sentence)))
	}
	lines := s.Wrap(sentence, 24, false, 384)
	if len(lines) < 2 {
		t.Fatalf("got %d lines, want several", len(lines))
	}
	var texts []string
	for i, l := range lines {
		if w := Width(l); w > 384 {
			t.Errorf("line %d is %d px wide: %q", i, w, lineText(l))
		}
		texts = append(texts, lineText(l))
	}
	if got := strings.Join(texts, " "); got != sentence {
		t.Errorf("joined lines differ from input:\n got %q\nwant %q", got, sentence)
	}
}

func TestWrapLongWord(t *testing.T) {
	s := newShaper(t)
	word := strings.Repeat("X", 80)
	lines := s.Wrap(word, 24, false, 100)
	if len(lines) < 2 {
		t.Fatalf("got %d lines, want several", len(lines))
	}
	var texts []string
	for i, l := range lines {
		if w := Width(l); w > 100 {
			t.Errorf("line %d is %d px wide", i, w)
		}
		texts = append(texts, lineText(l))
	}
	if got := strings.Join(texts, ""); got != word {
		t.Errorf("joined lines = %q, want %q", got, word)
	}
}

func TestDrawInksEveryScript(t *testing.T) {
	s := newShaper(t)
	const text = "Rice ශ්‍රී சோறு خبز"
	runs := s.Shape(text, 24, false)
	w := Width(runs)
	img := image.NewGray(image.Rect(0, 0, w+20, 40))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	s.Draw(img, runs, 10, 30)
	// Every pixel is pure black or pure white (thresholded).
	// Each quarter of the text's width has ink.
	quarters := make([]int, 4)
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			v := img.GrayAt(x, y).Y
			if v != 0 && v != 0xff {
				t.Fatalf("pixel (%d,%d) = %d, want 0 or 255", x, y, v)
			}
			if v == 0 && x >= 10 && x < 10+w {
				quarters[(x-10)*4/w]++
			}
		}
	}
	for i, n := range quarters {
		if n == 0 {
			t.Errorf("quarter %d of the line has no ink", i)
		}
	}
	if img.GrayAt(0, 0) != (color.Gray{Y: 0xff}) {
		t.Error("background was painted")
	}
}

func TestArabicDrawnRightToLeft(t *testing.T) {
	s := newShaper(t)
	runs := s.Shape("خبز", 24, false)
	if len(runs) != 1 || !runs[0].rtl() {
		t.Fatalf("want one right-to-left run, got %d", len(runs))
	}
	// In visual order the first glyph drawn is the last letter (ز).
	gs := runs[0].out.Glyphs
	if gs[0].ClusterIndex < gs[len(gs)-1].ClusterIndex {
		t.Error("Arabic glyphs are in logical, not visual, order")
	}
}

func TestWrapVeryLongWordIsFast(t *testing.T) {
	s := newShaper(t)
	word := strings.Repeat("Xශ", 10000) // 20,000 characters, no space
	start := time.Now()
	lines := s.Wrap(word, 24, false, 384)
	// The race detector slows shaping about tenfold; the old quadratic wrap took minutes.
	limit := time.Second
	if raceEnabled {
		limit *= 10
	}
	if d := time.Since(start); d > limit {
		t.Errorf("wrapping took %v, want under %v", d, limit)
	}
	var texts []string
	for i, l := range lines {
		if w := Width(l); w > 384 {
			t.Errorf("line %d is %d px wide", i, w)
		}
		texts = append(texts, lineText(l))
	}
	if got := strings.Join(texts, ""); got != word {
		t.Error("joined lines differ from the word")
	}
}
