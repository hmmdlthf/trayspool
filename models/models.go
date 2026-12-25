// Package models knows the printers people buy: how many dots a line has, the resolution, the
// command language and how the paper is cut. Choosing a model is all the setup a printer needs.
package models

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Kinds of printer.
const (
	KindReceipt = "receipt"
	KindLabel   = "label"
)

// Command languages.
const (
	ESCPOS = "escpos"
	TSPL   = "tspl"
	ZPL    = "zpl"
)

// Raster commands of ESC/POS printers.
const (
	RasterGSv0     = "gsv0"     // GS v 0: nearly every printer
	RasterGraphics = "graphics" // GS ( L / GS 8 L: printers without GS v 0
)

// Cuts.
const (
	CutPartial = "partial"
	CutFull    = "full"
	CutNone    = "none" // no cutter: the paper is torn off
)

// Model is one printer model. Rolls maps a paper roll in millimetres to the dots of a line on it
// (receipt printers). Dots is the widest line of a label printer.
type Model struct {
	ID       string         `json:"id"`
	Vendor   string         `json:"vendor"`
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Language string         `json:"language"`
	DPI      int            `json:"dpi"`
	Rolls    map[string]int `json:"rolls,omitempty"`
	Dots     int            `json:"dots,omitempty"`
	Raster   string         `json:"raster,omitempty"`
	Cut      string         `json:"cut,omitempty"`
	// Match are words found in the printer's name or driver, lower case, that give the model away.
	Match []string `json:"-"`
}

// Generic models, used when the real one is not known.
const (
	Generic80 = "generic-80mm"
	Generic58 = "generic-58mm"
)

//go:embed models.json
var file []byte

var all = load()

func load() []Model {
	var in []struct {
		Model
		Match []string `json:"match"`
	}
	if err := json.Unmarshal(file, &in); err != nil {
		panic("models.json: " + err.Error()) // the file is part of the program
	}
	out := make([]Model, len(in))
	for i, m := range in {
		out[i] = m.Model
		out[i].Match = m.Match
	}
	return out
}

// All lists every model, generic ones first.
func All() []Model { return slices.Clone(all) }

// Find returns the model with the given id.
func Find(id string) (Model, bool) {
	i := slices.IndexFunc(all, func(m Model) bool { return m.ID == id })
	if i < 0 {
		return Model{}, false
	}
	return all[i], true
}

// RollMMs lists the rolls the model takes, narrow first.
func (m Model) RollMMs() []int {
	var out []int
	for k := range m.Rolls {
		if n, err := strconv.Atoi(k); err == nil {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// Receipt is everything needed to print on a receipt printer.
type Receipt struct {
	RollMM int
	Dots   int // printed dots in a line
	DPI    int
	Raster string
	Cut    string
}

// MaxDots is the widest line accepted as an override.
const MaxDots = 1000

// ReceiptSetup resolves a model and a roll. An empty model is the generic printer for the roll.
// dots, when not zero, replaces the model's line width, for a printer that differs from its data.
func ReceiptSetup(model string, rollMM, dots int) (Receipt, error) {
	if model == "" {
		model = Generic80
	}
	m, ok := Find(model)
	if !ok || m.Kind != KindReceipt {
		return Receipt{}, fmt.Errorf("%q is not a receipt printer model", model)
	}
	w, ok := m.Rolls[strconv.Itoa(rollMM)]
	if !ok {
		return Receipt{}, fmt.Errorf("%s %s does not take a %d mm roll", m.Vendor, m.Name, rollMM)
	}
	if dots != 0 {
		if dots < 100 || dots > MaxDots {
			return Receipt{}, fmt.Errorf("a line of %d dots is not 100 to %d", dots, MaxDots)
		}
		w = dots
	}
	return Receipt{RollMM: rollMM, Dots: w, DPI: m.DPI, Raster: m.Raster, Cut: m.Cut}, nil
}

// labelHints are words that mark a label printer whose model is not in the list, and the
// generic model to use for it.
var labelHints = []struct{ word, model string }{
	{"zdesigner", "generic-label-zpl"}, {"zebra", "generic-label-zpl"},
	{"tsc ", "generic-label-tspl"}, {"label", "generic-label-tspl"}, {"barcode", "generic-label-tspl"},
}

// receiptHints are words that mark a receipt printer whose model is not in the list.
var receiptHints = []string{"pos", "receipt", "thermal", "tm-", "tsp", "rp-", "xp-", "80mm", "58mm"}

// Suggest guesses the model from a printer's name and driver. The longest matching word wins, so
// "TM-T88V" is not taken for "TM-T88". It answers false for a printer that looks like neither a
// receipt nor a label printer.
func Suggest(name, driver string) (Model, bool) {
	s := strings.ToLower(name + "\x00" + driver)
	best, length := -1, 0
	for i, m := range all {
		for _, w := range m.Match {
			if len(w) > length && strings.Contains(s, w) {
				best, length = i, len(w)
			}
		}
	}
	if best >= 0 {
		return all[best], true
	}
	for _, h := range labelHints {
		if strings.Contains(s, h.word) {
			return Find(h.model)
		}
	}
	for _, w := range receiptHints {
		if strings.Contains(s, w) {
			if strings.Contains(s, "58") {
				return Find(Generic58)
			}
			return Find(Generic80)
		}
	}
	return Model{}, false
}
