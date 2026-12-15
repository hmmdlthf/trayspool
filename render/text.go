// Package render draws receipts into 1-bit raster images.
package render

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"strings"
	"sync"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

//go:embed fonts/*.ttf
var fontFiles embed.FS

// fontNames is the fallback order: a run uses the first font that covers it.
var fontNames = []string{"NotoSans", "NotoSansSinhala", "NotoSansTamil", "NotoNaskhArabic"}

// Shaper turns text into positioned glyphs and draws them, using the
// bundled fonts. It is safe for concurrent use.
type Shaper struct {
	mu      sync.Mutex // font faces and the shaper keep caches
	regular fontList
	bold    fontList
	hb      shaping.HarfbuzzShaper
	seg     shaping.Segmenter
}

// Run is a piece of shaped text in one font and one direction.
type Run struct {
	out  shaping.Output
	text string
}

func (r Run) rtl() bool { return r.out.Direction.Progression() == di.TowardTopLeft }

// fontList picks, for each rune, the first font that has a glyph for it.
type fontList []*font.Face

func (l fontList) ResolveFace(r rune) *font.Face {
	for _, f := range l {
		if _, ok := f.NominalGlyph(r); ok {
			return f
		}
	}
	return l[0]
}

// NewShaper loads the embedded fonts.
func NewShaper() (*Shaper, error) {
	s := &Shaper{}
	for _, name := range fontNames {
		for _, weight := range []string{"Regular", "Bold"} {
			face, err := loadFace(name + "-" + weight + ".ttf")
			if err != nil {
				return nil, err
			}
			if weight == "Bold" {
				s.bold = append(s.bold, face)
			} else {
				s.regular = append(s.regular, face)
			}
		}
	}
	return s, nil
}

func loadFace(file string) (*font.Face, error) {
	data, err := fontFiles.ReadFile("fonts/" + file)
	if err != nil {
		return nil, fmt.Errorf("font %s: %w", file, err)
	}
	face, err := font.ParseTTF(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("font %s: %w", file, err)
	}
	return face, nil
}

// Shape splits text into runs by direction, script and font, and shapes
// each run at px pixels per em. Runs are in logical (reading) order.
func (s *Shaper) Shape(text string, px int, bold bool) []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shape(text, px, bold)
}

func (s *Shaper) shape(text string, px int, bold bool) []Run {
	if text == "" {
		return nil
	}
	faces := s.regular
	if bold {
		faces = s.bold
	}
	runes := []rune(text)
	in := shaping.Input{
		Text:      runes,
		RunStart:  0,
		RunEnd:    len(runes),
		Direction: di.DirectionLTR,
		Size:      fixed.I(px),
		Language:  language.NewLanguage("en"),
	}
	var runs []Run
	for _, part := range s.seg.Split(in, faces) {
		runs = append(runs, Run{
			out:  s.hb.Shape(part),
			text: string(runes[part.RunStart:part.RunEnd]),
		})
	}
	return runs
}

// Width is the advance of the runs in pixels, rounded up.
func Width(runs []Run) int {
	var w fixed.Int26_6
	for _, r := range runs {
		w += r.out.Advance
	}
	return w.Ceil()
}

// Draw paints the runs in black onto dst, starting at x with the given
// baseline. Glyphs are rasterised anti-aliased, then thresholded at 50 %;
// pixels outside the glyphs are left untouched.
func (s *Shaper) Draw(dst *image.Gray, runs []Run, x, baseline int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draw(dst, runs, x, baseline)
}

// draw is Draw for a caller that already holds s.mu.
func (s *Shaper) draw(dst *image.Gray, runs []Run, x, baseline int) {
	if len(runs) == 0 {
		return
	}

	// Rasterise only the line's box, not the whole destination.
	var ascent, descent fixed.Int26_6
	for _, r := range runs {
		ascent = max(ascent, r.out.LineBounds.Ascent, r.out.GlyphBounds.Ascent)
		descent = min(descent, r.out.LineBounds.Descent, r.out.GlyphBounds.Descent)
	}
	// Pad by one em sideways and a few pixels vertically for glyphs that
	// overhang their advance or the font's line bounds.
	hpad, vpad := runs[0].out.Size.Ceil(), 2
	box := image.Rect(x-hpad, baseline-ascent.Ceil()-vpad, x+Width(runs)+hpad, baseline-descent.Floor()+vpad)
	box = box.Intersect(dst.Bounds())
	if box.Empty() {
		return
	}
	ras := vector.NewRasterizer(box.Dx(), box.Dy())

	pen := fixed.I(x)
	for _, r := range visualOrder(runs) {
		scale := float32(r.out.Size) / 64 / float32(r.out.Face.Upem())
		for _, g := range r.out.Glyphs {
			gx := float32(pen+g.XOffset)/64 - float32(box.Min.X)
			gy := float32(fixed.I(baseline)-g.YOffset)/64 - float32(box.Min.Y)
			outline, ok := r.out.Face.GlyphData(g.GlyphID).(font.GlyphOutline)
			if ok {
				addOutline(ras, outline, gx, gy, scale)
			}
			pen += g.Advance
		}
	}

	mask := image.NewAlpha(image.Rect(0, 0, box.Dx(), box.Dy()))
	ras.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	for my := 0; my < box.Dy(); my++ {
		for mx := 0; mx < box.Dx(); mx++ {
			if mask.Pix[my*mask.Stride+mx] >= 0x80 {
				dst.Pix[dst.PixOffset(box.Min.X+mx, box.Min.Y+my)] = 0
			}
		}
	}
}

// addOutline adds a glyph outline (font units, y up) to the rasteriser at
// (ox, oy) in pixels (y down).
func addOutline(ras *vector.Rasterizer, o font.GlyphOutline, ox, oy, scale float32) {
	pt := func(p ot.SegmentPoint) (float32, float32) { return ox + p.X*scale, oy - p.Y*scale }
	open := false
	for _, seg := range o.Segments {
		switch seg.Op {
		case ot.SegmentOpMoveTo:
			if open {
				ras.ClosePath()
			}
			ras.MoveTo(pt(seg.Args[0]))
			open = true
		case ot.SegmentOpLineTo:
			ras.LineTo(pt(seg.Args[0]))
		case ot.SegmentOpQuadTo:
			x1, y1 := pt(seg.Args[0])
			x2, y2 := pt(seg.Args[1])
			ras.QuadTo(x1, y1, x2, y2)
		case ot.SegmentOpCubeTo:
			x1, y1 := pt(seg.Args[0])
			x2, y2 := pt(seg.Args[1])
			x3, y3 := pt(seg.Args[2])
			ras.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	if open {
		ras.ClosePath()
	}
}

// visualOrder returns the runs left to right for a left-to-right line:
// each sequence of consecutive right-to-left runs is reversed (the same
// rule go-text's own line wrapper uses). Glyphs inside a run are already
// in visual order.
func visualOrder(runs []Run) []Run {
	out := append([]Run(nil), runs...)
	for i := 0; i < len(out); {
		if !out[i].rtl() {
			i++
			continue
		}
		j := i
		for j < len(out) && out[j].rtl() {
			j++
		}
		for a, b := i, j-1; a < b; a, b = a+1, b-1 {
			out[a], out[b] = out[b], out[a]
		}
		i = j
	}
	return out
}

// Wrap breaks text into lines no wider than maxWidth pixels. Lines break
// at spaces (the breaking space is dropped); a word wider than maxWidth is
// broken between glyph clusters.
func (s *Shaper) Wrap(text string, px int, bold bool, maxWidth int) [][]Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wrap(text, px, bold, maxWidth)
}

// wrap is Wrap for a caller that already holds s.mu.
func (s *Shaper) wrap(text string, px int, bold bool, maxWidth int) [][]Run {
	fits := func(t string) bool { return Width(s.shape(t, px, bold)) <= maxWidth }

	var lines []string
	cur, open := "", false
	for _, word := range strings.Split(text, " ") {
		if open {
			if cand := cur + " " + word; fits(cand) {
				cur = cand
				continue
			}
			lines = append(lines, cur)
		}
		// The last piece of a split word stays open: the next word may join it.
		pieces := s.splitWord(word, px, bold, maxWidth)
		lines = append(lines, pieces[:len(pieces)-1]...)
		cur, open = pieces[len(pieces)-1], true
	}
	if open {
		lines = append(lines, cur)
	}

	out := make([][]Run, len(lines))
	for i, l := range lines {
		out[i] = s.shape(l, px, bold)
	}
	return out
}

// splitWord breaks a word into pieces that each fit maxWidth, cut between glyph clusters; a word
// that fits is one piece. A cluster wider than maxWidth on its own is a piece by itself, so
// splitting always advances. The word is shaped once and the cut points are found from each
// cluster's advance, so the work is linear in the word's length; each piece is then shaped once
// more to check it, since cutting can change the shapes at the cut (kerning, joining forms).
func (s *Shaper) splitWord(word string, px int, bold bool, maxWidth int) []string {
	shaped := s.shape(word, px, bold)
	if Width(shaped) <= maxWidth {
		return []string{word}
	}
	runes := []rune(word)
	// adv[i] is the advance of the cluster starting at rune i; start[i] marks cluster starts.
	adv := make([]fixed.Int26_6, len(runes))
	start := make([]bool, len(runes))
	start[0] = true
	for _, r := range shaped {
		for _, g := range r.out.Glyphs {
			if g.ClusterIndex >= 0 && g.ClusterIndex < len(runes) {
				start[g.ClusterIndex] = true
				adv[g.ClusterIndex] += g.Advance
			}
		}
	}
	// bounds are the cluster starts, then len(runes).
	var bounds []int
	for i, ok := range start {
		if ok {
			bounds = append(bounds, i)
		}
	}
	bounds = append(bounds, len(runes))

	var pieces []string
	for k := 0; k < len(bounds)-1; {
		end, w := k+1, adv[bounds[k]]
		for end < len(bounds)-1 && (w+adv[bounds[end]]).Ceil() <= maxWidth {
			w += adv[bounds[end]]
			end++
		}
		for end > k+1 && Width(s.shape(string(runes[bounds[k]:bounds[end]]), px, bold)) > maxWidth {
			end--
		}
		pieces = append(pieces, string(runes[bounds[k]:bounds[end]]))
		k = end
	}
	return pieces
}
