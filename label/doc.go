// Package label defines the JSON label document: the label stock, and what each label shows.
package label

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hmmdlthf/trayspool/receipt"
)

// Limits, so a website cannot make the bridge do unbounded work.
const (
	MaxLabels   = 5000 // labels in one document, copies included
	MaxDesigns  = 2000 // different labels in one document
	MaxBlocks   = 20   // blocks on one label
	MaxTextSize = 2000 // characters of one text
)

// Doc is a run of labels on one stock. The labels fill the places across the liner from left to
// right, so a new design starts where the one before it ended.
type Doc struct {
	Version  string  `json:"version"`
	WidthMM  float64 `json:"widthMM"`  // one label
	HeightMM float64 `json:"heightMM"` // one label
	Across   int     `json:"across"`   // labels side by side on the liner, default 1
	GapXMM   float64 `json:"gapXMM"`   // between labels side by side
	GapMM    float64 `json:"gapMM"`    // between one row and the next; 0 is a continuous roll
	EdgeMM   float64 `json:"edgeMM"`   // from the liner's edge to the first label
	Labels   []Label `json:"labels"`
}

// Label is one design and how many of it to print.
type Label struct {
	Copies int     `json:"copies"` // default 1
	Blocks []Block `json:"blocks"`
}

// Block is one element of a label, stacked top to bottom. A barcode or qr without a height takes
// the room the others leave.
type Block struct {
	Type      string  `json:"type"` // text, barcode, qr, space
	Text      string  `json:"text"`
	Align     string  `json:"align"`    // default center
	Bold      bool    `json:"bold"`     //
	SizeMM    float64 `json:"sizeMM"`   // text: font size; default follows the label's size
	MaxLines  int     `json:"maxLines"` // text: default 2
	Value     string  `json:"value"`    // barcode, qr
	Symbology string  `json:"symbology"`
	HeightMM  float64 `json:"heightMM"` // barcode, qr, space
}

// RowWidthMM is the width of the liner that is printed on.
func (d Doc) RowWidthMM() float64 {
	return 2*d.EdgeMM + float64(d.Across)*d.WidthMM + float64(d.Across-1)*d.GapXMM
}

// Parse decodes and checks a label document and fills the defaults.
func Parse(b []byte) (Doc, error) {
	var d Doc
	if err := json.Unmarshal(b, &d); err != nil {
		return Doc{}, fmt.Errorf("label: %w", err)
	}
	if d.Version != "1" {
		return Doc{}, fmt.Errorf("label: unsupported version %q", d.Version)
	}
	if d.WidthMM < 5 || d.WidthMM > 300 || d.HeightMM < 5 || d.HeightMM > 300 {
		return Doc{}, fmt.Errorf("label: a label of %v x %v mm is not 5 to 300 mm", d.WidthMM, d.HeightMM)
	}
	if d.Across == 0 {
		d.Across = 1
	}
	if d.Across < 1 || d.Across > 10 {
		return Doc{}, fmt.Errorf("label: %d labels across is not 1 to 10", d.Across)
	}
	for _, v := range []float64{d.GapXMM, d.GapMM, d.EdgeMM} {
		if v < 0 || v > 50 {
			return Doc{}, fmt.Errorf("label: a gap of %v mm is not 0 to 50", v)
		}
	}
	if d.RowWidthMM() > 300 {
		return Doc{}, fmt.Errorf("label: a row %v mm wide is more than 300", d.RowWidthMM())
	}
	if len(d.Labels) == 0 {
		return Doc{}, errors.New("label: there are no labels")
	}
	if len(d.Labels) > MaxDesigns {
		return Doc{}, fmt.Errorf("label: %d different labels is more than %d", len(d.Labels), MaxDesigns)
	}
	total := 0
	for i := range d.Labels {
		l := &d.Labels[i]
		if l.Copies < 0 || l.Copies > MaxLabels {
			return Doc{}, fmt.Errorf("label: label %d: copies %d is not 0 to %d", i, l.Copies, MaxLabels)
		}
		if l.Copies == 0 {
			l.Copies = 1
		}
		if total += l.Copies; total > MaxLabels {
			return Doc{}, fmt.Errorf("label: more than %d labels", MaxLabels)
		}
		if len(l.Blocks) == 0 || len(l.Blocks) > MaxBlocks {
			return Doc{}, fmt.Errorf("label: label %d: %d blocks is not 1 to %d", i, len(l.Blocks), MaxBlocks)
		}
		for j := range l.Blocks {
			if err := l.Blocks[j].normalize(); err != nil {
				return Doc{}, fmt.Errorf("label: label %d: block %d: %w", i, j, err)
			}
		}
	}
	return d, nil
}

func (b *Block) normalize() error {
	switch b.Align {
	case "":
		b.Align = "center"
	case "left", "center", "right":
	default:
		return fmt.Errorf("align %q not one of left, center, right", b.Align)
	}
	if n := utf8.RuneCountInString(b.Text); n > MaxTextSize {
		return fmt.Errorf("text of %d characters is more than %d", n, MaxTextSize)
	}
	if b.SizeMM != 0 && (b.SizeMM < 1 || b.SizeMM > 100) {
		return fmt.Errorf("sizeMM %v is not 1 to 100", b.SizeMM)
	}
	if b.HeightMM < 0 || b.HeightMM > 300 {
		return fmt.Errorf("heightMM %v is not 0 to 300", b.HeightMM)
	}
	if b.MaxLines < 0 || b.MaxLines > 20 {
		return fmt.Errorf("maxLines %d is not 0 to 20", b.MaxLines)
	}
	if b.MaxLines == 0 {
		b.MaxLines = 2
	}
	switch b.Type {
	case "text", "space":
	case "barcode":
		if !slices.Contains(receipt.Symbologies, b.Symbology) {
			return fmt.Errorf("symbology %q not one of %s", b.Symbology, strings.Join(receipt.Symbologies, ", "))
		}
		if b.Value == "" {
			return errors.New("barcode has no value")
		}
	case "qr":
		if b.Value == "" {
			return errors.New("qr has no value")
		}
	default:
		return fmt.Errorf("unknown type %q", b.Type)
	}
	return nil
}
