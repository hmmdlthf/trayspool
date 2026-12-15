package winspool

import (
	"bytes"
	"context"
	"os"
	"slices"
	"testing"
	"time"
)

// These names, the driver and the port files match scripts/test-printers.ps1.
const (
	testRawPrinter     = "TraySpool Test Raw"
	testUnicodePrinter = "TraySpool Test Ünïcode කඩේ"
	testDriver         = "Generic / Text Only"
	testRawFile        = `C:\trayspool-test\raw.prn`
)

func printerTests(t *testing.T) *Spooler {
	t.Helper()
	if os.Getenv("TRAYSPOOL_PRINTER_TESTS") != "1" {
		t.Skip("set TRAYSPOOL_PRINTER_TESTS=1 after running scripts/test-printers.ps1")
	}
	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestWindowsPrinters(t *testing.T) {
	s := printerTests(t)
	list, err := s.Printers()
	if err != nil {
		t.Fatalf("Printers: %v", err)
	}
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	drivers, err := s.Drivers()
	if err != nil {
		t.Fatalf("Drivers: %v", err)
	}
	for _, want := range []string{testRawPrinter, testUnicodePrinter} {
		if !slices.Contains(names, want) {
			t.Errorf("Printers() = %q, missing %q", names, want)
		}
		if got := drivers[want]; got != testDriver {
			t.Errorf("Drivers()[%q] = %q, want %q", want, got, testDriver)
		}
	}
}

func TestWindowsPrintRaw(t *testing.T) {
	s := printerTests(t)
	want := append([]byte{0x1B, 0x40}, []byte("TraySpool raw test\n")...)
	want = append(want, 0x1D, 0x56, 0x42, 0x00)
	if err := os.Remove(testRawFile); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove old output: %v", err)
	}
	if err := s.PrintRaw(context.Background(), testRawPrinter, "TraySpool raw test", want); err != nil {
		t.Fatalf("PrintRaw: %v", err)
	}
	// The spooler writes the port file after EndDocPrinter returns, so wait for it.
	var got []byte
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(testRawFile); err == nil {
			got = b
			if bytes.Equal(got, want) {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%s = % X, want % X", testRawFile, got, want)
}

func TestWindowsMissingPrinter(t *testing.T) {
	s := printerTests(t)
	err := s.PrintRaw(context.Background(), "TraySpool No Such Printer", "doc", []byte{0x1B, 0x40})
	want := `printer "TraySpool No Such Printer" is not installed`
	if err == nil || err.Error() != want {
		t.Fatalf("PrintRaw = %v, want %q", err, want)
	}
}
