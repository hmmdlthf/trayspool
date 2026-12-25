// Package receipt defines the JSON receipt document the print bridge accepts.
package receipt

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Limits on what a document may ask for, so a website cannot make the bridge do unbounded work.
const (
	MaxBlocks     = 2000    // blocks per document
	MaxTextChars  = 2000    // characters (runes) in one text block or one column
	MaxSpaceLines = 50      // lines of one space block
	MaxBarHeight  = 400     // barcode height in dots
	MaxCopies     = 100     // copies of the document
	MaxImageBytes = 4 << 20 // bytes of one image block, after base64 decoding
)

// Symbologies are the barcodes that can be drawn.
var Symbologies = []string{"code128", "ean13", "ean8", "upca"}

// Doc is a receipt: a roll width, a margin and a list of blocks.
type Doc struct {
	Version  string  `json:"version"`
	RollMM   int     `json:"rollMM"`
	MarginMM float64 `json:"marginMM"`
	Font     string  `json:"font"`
	Copies   int     `json:"copies"`
	Blocks   []Block `json:"blocks"`
}

// Block is one element of a receipt. Which fields apply depends on Type.
// Size is 1-3, a multiple of the base 24-dot line. Lines is for space.
// Image is a PNG (base64 in JSON). Symbology is one of Symbologies.
type Block struct {
	Type      string   `json:"type"`
	Text      string   `json:"text"`
	Align     string   `json:"align"`
	Bold      bool     `json:"bold"`
	Size      int      `json:"size"`
	Columns   []Column `json:"columns"`
	Lines     int      `json:"lines"`
	Image     []byte   `json:"image"`
	Value     string   `json:"value"`
	Symbology string   `json:"symbology"`
	Height    int      `json:"height"`
	Invert    bool     `json:"invert"` // text and row: white on black
	Strike    bool     `json:"strike"` // text and row: crossed out

	MaxWidthMM  float64 `json:"maxWidthMM"`  // image: scaled down to fit, 0 is the roll's width
	MaxHeightMM float64 `json:"maxHeightMM"` // image: scaled down to fit, 0 is any height
}

// Column is one cell of a row. Width is a share: widths of a row are proportions.
type Column struct {
	Text  string `json:"text"`
	Width int    `json:"width"`
	Align string `json:"align"`
	Bold  bool   `json:"bold"`
}

// Parse decodes and validates a receipt document, filling defaults:
// RollMM 80, MarginMM 2, Copies 1, block Size 1, Align "left"
// (column Width 1, Align "left"; space Lines 1). It refuses a document over
// any of the Max limits; a block error names the block index.
func Parse(b []byte) (Doc, error) {
	var d Doc
	if err := json.Unmarshal(b, &d); err != nil {
		return Doc{}, fmt.Errorf("receipt: %w", err)
	}
	if d.Version != "1" {
		return Doc{}, fmt.Errorf("receipt: unsupported version %q", d.Version)
	}
	switch d.RollMM {
	case 0:
		d.RollMM = 80
	case 58, 80:
	default:
		return Doc{}, fmt.Errorf("receipt: rollMM %d not supported (58 or 80)", d.RollMM)
	}
	if d.MarginMM < 0 {
		return Doc{}, fmt.Errorf("receipt: marginMM %v is negative", d.MarginMM)
	}
	if d.MarginMM == 0 {
		d.MarginMM = 2
	}
	if d.Copies < 0 {
		return Doc{}, fmt.Errorf("receipt: copies %d is negative", d.Copies)
	}
	if d.Copies > MaxCopies {
		return Doc{}, fmt.Errorf("receipt: copies %d is more than %d", d.Copies, MaxCopies)
	}
	if d.Copies == 0 {
		d.Copies = 1
	}
	if len(d.Blocks) > MaxBlocks {
		return Doc{}, fmt.Errorf("receipt: %d blocks is more than %d", len(d.Blocks), MaxBlocks)
	}
	for i := range d.Blocks {
		if err := d.Blocks[i].normalize(); err != nil {
			return Doc{}, fmt.Errorf("receipt: block %d: %w", i, err)
		}
	}
	return d, nil
}

func normalizeAlign(a *string) error {
	switch *a {
	case "":
		*a = "left"
	case "left", "center", "right":
	default:
		return fmt.Errorf("align %q not one of left, center, right", *a)
	}
	return nil
}

func checkText(s string) error {
	if n := utf8.RuneCountInString(s); n > MaxTextChars {
		return fmt.Errorf("text of %d characters is more than %d", n, MaxTextChars)
	}
	return nil
}

func (b *Block) normalize() error {
	if err := checkText(b.Text); err != nil {
		return err
	}
	if err := normalizeAlign(&b.Align); err != nil {
		return err
	}
	if b.Size < 0 || b.Size > 3 {
		return fmt.Errorf("size %d out of range 1-3", b.Size)
	}
	if b.Size == 0 {
		b.Size = 1
	}
	switch b.Type {
	case "text", "divider", "cut", "drawer":
	case "row":
		if len(b.Columns) == 0 {
			return fmt.Errorf("row has no columns")
		}
		for j := range b.Columns {
			c := &b.Columns[j]
			if c.Width < 0 {
				return fmt.Errorf("column %d: width %d is negative", j, c.Width)
			}
			if c.Width == 0 {
				c.Width = 1
			}
			if err := checkText(c.Text); err != nil {
				return fmt.Errorf("column %d: %w", j, err)
			}
			if err := normalizeAlign(&c.Align); err != nil {
				return fmt.Errorf("column %d: %w", j, err)
			}
		}
	case "space":
		if b.Lines < 0 {
			return fmt.Errorf("lines %d is negative", b.Lines)
		}
		if b.Lines > MaxSpaceLines {
			return fmt.Errorf("lines %d is more than %d", b.Lines, MaxSpaceLines)
		}
		if b.Lines == 0 {
			b.Lines = 1
		}
	case "image":
		if len(b.Image) == 0 {
			return fmt.Errorf("image has no data")
		}
		if b.MaxWidthMM < 0 || b.MaxHeightMM < 0 {
			return fmt.Errorf("an image cannot be smaller than 0 mm")
		}
		if len(b.Image) > MaxImageBytes {
			return fmt.Errorf("image of %d bytes is more than %d", len(b.Image), MaxImageBytes)
		}
	case "barcode":
		if !slices.Contains(Symbologies, b.Symbology) {
			return fmt.Errorf("symbology %q not one of %s", b.Symbology, strings.Join(Symbologies, ", "))
		}
		if b.Value == "" {
			return fmt.Errorf("barcode has no value")
		}
		if b.Height < 0 {
			return fmt.Errorf("height %d is negative", b.Height)
		}
		if b.Height > MaxBarHeight {
			return fmt.Errorf("height %d is more than %d dots", b.Height, MaxBarHeight)
		}
	case "qr":
		if b.Value == "" {
			return fmt.Errorf("qr has no value")
		}
	default:
		return fmt.Errorf("unknown type %q", b.Type)
	}
	return nil
}
