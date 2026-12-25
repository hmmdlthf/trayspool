package host

import "github.com/hmmdlthf/trayspool/models"

// SuggestReceipt guesses from a printer's name and driver whether it is a receipt printer, and
// its roll in millimetres.
func SuggestReceipt(name, driver string) (bool, int) {
	m, ok := models.Suggest(name, driver)
	if !ok || m.Kind != models.KindReceipt {
		return false, 80
	}
	rolls := m.RollMMs()
	return true, rolls[len(rolls)-1]
}
