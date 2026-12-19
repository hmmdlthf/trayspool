package host

import "strings"

// receiptHints are words in a printer's name or driver that mark a thermal receipt printer.
var receiptHints = []string{"pos", "receipt", "thermal", "tm-", "tsp", "rp-", "xp-", "80mm", "58mm"}

// SuggestReceipt guesses from a printer's name and driver whether it is a receipt printer, and
// its roll: 58 mm when either contains "58", otherwise 80 mm.
func SuggestReceipt(name, driver string) (bool, int) {
	s := strings.ToLower(name + "\x00" + driver)
	receipt := false
	for _, w := range receiptHints {
		if strings.Contains(s, w) {
			receipt = true
			break
		}
	}
	roll := 80
	if strings.Contains(s, "58") {
		roll = 58
	}
	return receipt, roll
}
