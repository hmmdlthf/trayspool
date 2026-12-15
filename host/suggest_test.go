package host

import "testing"

func TestSuggestReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, driver string
		receipt      bool
		roll         int
	}{
		{"EPSON TM-T20II Receipt", "", true, 80},
		{"XP-58", "", true, 58},
		{"HP LaserJet", "", false, 80},
		{"Front desk", "Generic POS-58 Driver", true, 58},
		{"Bar", "Star TSP100 Cutter", true, 80},
		{"Counter", "RONGTA RP-80", true, 80},
		{"Thermal 2", "", true, 80},
		{"Office", "Microsoft Print to PDF", false, 80},
	} {
		receipt, roll := SuggestReceipt(tc.name, tc.driver)
		if receipt != tc.receipt || roll != tc.roll {
			t.Errorf("SuggestReceipt(%q, %q) = (%v, %d), want (%v, %d)",
				tc.name, tc.driver, receipt, roll, tc.receipt, tc.roll)
		}
	}
}
