package models

import "fmt"

// Label is everything needed to print on a label printer.
type Label struct {
	Language string
	Dots     int // widest line
	DPI      int
	Density  int     // darkness, 1 to 15; 0 leaves the printer's own
	Speed    int     // inches a second, 1 to 12; 0 leaves the printer's own
	OffsetX  float64 // mm; moves the print right, or left when negative
	OffsetY  float64 // mm; moves the print down, or up when negative
	Upside   bool    // print the other way up
}

// Validate checks the ranges.
func (l Label) Validate() error {
	switch {
	case l.Density < 0 || l.Density > 15:
		return fmt.Errorf("darkness %d is not 0 to 15", l.Density)
	case l.Speed < 0 || l.Speed > 12:
		return fmt.Errorf("speed %d is not 0 to 12", l.Speed)
	case l.OffsetX < -20 || l.OffsetX > 20 || l.OffsetY < -20 || l.OffsetY > 20:
		return fmt.Errorf("an offset of %v x %v mm is more than 20", l.OffsetX, l.OffsetY)
	}
	return nil
}

// LabelModel resolves the printer's part of a Label from its model.
func LabelModel(model string) (Label, error) {
	m, ok := Find(model)
	if !ok || m.Kind != KindLabel {
		return Label{}, fmt.Errorf("%q is not a label printer model", model)
	}
	return Label{Language: m.Language, Dots: m.Dots, DPI: m.DPI}, nil
}
