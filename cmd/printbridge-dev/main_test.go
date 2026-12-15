package main

import (
	"reflect"
	"testing"

	"github.com/hmmdlthf/printbridge/store"
)

func TestParseReceipts(t *testing.T) {
	printers := []string{"Receipt58", "Office"}
	got, err := parseReceipts("Receipt58=58, Office=80", printers)
	want := []store.ReceiptPrinter{{Name: "Receipt58", RollMM: 58}, {Name: "Office", RollMM: 80}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, bad := range []string{"=58", "Ghost=58", "Receipt58=70", "Receipt58", "Receipt58=x"} {
		if _, err := parseReceipts(bad, printers); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
