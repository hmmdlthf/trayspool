package models

import "testing"

func TestEveryModelIsUsable(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range All() {
		if m.ID == "" || m.Vendor == "" || m.Name == "" || seen[m.ID] {
			t.Errorf("bad or repeated id: %+v", m)
		}
		seen[m.ID] = true
		if m.DPI != 180 && m.DPI != 203 && m.DPI != 300 {
			t.Errorf("%s: %d dpi", m.ID, m.DPI)
		}
		switch m.Kind {
		case KindReceipt:
			if m.Language != ESCPOS || len(m.Rolls) == 0 {
				t.Errorf("%s: %+v", m.ID, m)
			}
			for _, roll := range m.RollMMs() {
				r, err := ReceiptSetup(m.ID, roll, 0)
				if err != nil || (roll != 58 && roll != 80) {
					t.Errorf("%s %d: %v", m.ID, roll, err)
				}
				// The line fits the paper.
				if mm := float64(r.Dots) / float64(r.DPI) * 25.4; mm > float64(roll)+0.5 || mm < 44 {
					t.Errorf("%s: %.1f mm of print on a %d mm roll", m.ID, mm, roll)
				}
			}
		case KindLabel:
			if (m.Language != TSPL && m.Language != ZPL) || m.Dots < 500 {
				t.Errorf("%s: %+v", m.ID, m)
			}
		default:
			t.Errorf("%s: kind %q", m.ID, m.Kind)
		}
		for _, w := range m.Match {
			if got, ok := Suggest(w, ""); !ok || got.ID != m.ID {
				t.Errorf("%q suggests %s, want %s", w, got.ID, m.ID)
			}
		}
	}
}

func TestSuggest(t *testing.T) {
	for _, c := range []struct{ name, driver, want string }{
		{"EPSON TM-T88V Receipt", "", "epson-tm-t88v"},
		{"EPSON TM-T88VI Receipt5", "", "epson-tm-t88vi"},
		{"Till", "EPSON TM-T20III Receipt", "epson-tm-t20iii"},
		{"XP-80C", "XP-80C", Generic80},
		{"POS-58", "POS-58 11.3.0.1", Generic58},
		{"Xprinter XP-365B", "", "xprinter-xp-365b"},
		{"ZDesigner ZD421-300dpi ZPL", "", "zebra-zd421-300"},
		{"ZDesigner GK420d", "", "generic-label-zpl"},
		{"TSC TA210", "", "generic-label-tspl"},
		{"HP LaserJet", "HP Universal", ""},
	} {
		m, _ := Suggest(c.name, c.driver)
		if m.ID != c.want {
			t.Errorf("Suggest(%q, %q) = %q, want %q", c.name, c.driver, m.ID, c.want)
		}
	}
}

func TestReceiptSetup(t *testing.T) {
	r, err := ReceiptSetup("", 58, 0)
	if err != nil || r.Dots != 384 || r.DPI != 203 || r.Cut != CutPartial {
		t.Errorf("no model: %+v %v", r, err)
	}
	if r, err = ReceiptSetup("epson-tm-t88v", 80, 0); err != nil || r.Dots != 512 || r.DPI != 180 {
		t.Errorf("T88V: %+v %v", r, err)
	}
	if r, err = ReceiptSetup("epson-tm-t88v", 80, 504); err != nil || r.Dots != 504 {
		t.Errorf("override: %+v %v", r, err)
	}
	for _, bad := range []struct {
		model      string
		roll, dots int
	}{{"nope", 80, 0}, {"zebra-zd220", 80, 0}, {Generic58, 80, 0}, {"", 80, 5}, {"", 80, 5000}} {
		if _, err := ReceiptSetup(bad.model, bad.roll, bad.dots); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}
