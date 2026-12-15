// Package receipt defines the JSON receipt document the print bridge accepts.
package receipt

import (
	"encoding/json"
	"fmt"
)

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
// Image is a PNG (base64 in JSON). Symbology is code128 or ean13.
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
// (column Width 1, Align "left"; space Lines 1).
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
	if d.Copies == 0 {
		d.Copies = 1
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

func (b *Block) normalize() error {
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
			if err := normalizeAlign(&c.Align); err != nil {
				return fmt.Errorf("column %d: %w", j, err)
			}
		}
	case "space":
		if b.Lines < 0 {
			return fmt.Errorf("lines %d is negative", b.Lines)
		}
		if b.Lines == 0 {
			b.Lines = 1
		}
	case "image":
		if len(b.Image) == 0 {
			return fmt.Errorf("image has no data")
		}
	case "barcode":
		if b.Symbology != "code128" && b.Symbology != "ean13" {
			return fmt.Errorf("symbology %q not one of code128, ean13", b.Symbology)
		}
		if b.Value == "" {
			return fmt.Errorf("barcode has no value")
		}
		if b.Height < 0 {
			return fmt.Errorf("height %d is negative", b.Height)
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
