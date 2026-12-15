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
	testUnicodeFile    = `C:\trayspool-test\unicode.prn`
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
	for _, tc := range []struct{ printer, file string }{
		{testRawPrinter, testRawFile},
		{testUnicodePrinter, testUnicodeFile},
	} {
		t.Run(tc.printer, func(t *testing.T) {
			removePortFile(t, tc.file)
			if err := s.PrintRaw(context.Background(), tc.printer, "TraySpool raw test", want); err != nil {
				t.Fatalf("PrintRaw: %v", err)
			}
			if got := waitForPortFile(t, tc.file, func(b []byte) bool { return bytes.Equal(b, want) }); !bytes.Equal(got, want) {
				t.Fatalf("%s = % X, want % X", tc.file, got, want)
			}
		})
	}
}

// removePortFile deletes a test printer's output from an earlier run.
func removePortFile(t *testing.T, file string) {
	t.Helper()
	if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove old output: %v", err)
	}
}

// waitForPortFile returns the port file's contents once done accepts them, or what was last
// read after 15 s. The spooler writes the file after the job is handed over, so it is polled.
func waitForPortFile(t *testing.T, file string, done func([]byte) bool) []byte {
	t.Helper()
	var got []byte
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(file); err == nil {
			got = b
			if done(got) {
				return got
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return got
}

func TestWindowsMissingPrinter(t *testing.T) {
	s := printerTests(t)
	err := s.PrintRaw(context.Background(), "TraySpool No Such Printer", "doc", []byte{0x1B, 0x40})
	want := `printer "TraySpool No Such Printer" is not installed`
	if err == nil || err.Error() != want {
		t.Fatalf("PrintRaw = %v, want %q", err, want)
	}
}

// TestWindowsRawToMicrosoftPrintToPDF records what a job sees when raw bytes go to a driver that
// refuses them. It only logs: the exact error is for the report. It may open a "Save Print Output
// As" dialog if the driver takes the job; cancel it.
func TestWindowsRawToMicrosoftPrintToPDF(t *testing.T) {
	if os.Getenv("TRAYSPOOL_MSPDF_TEST") != "1" {
		t.Skip("set TRAYSPOOL_MSPDF_TEST=1 to try raw printing to Microsoft Print to PDF")
	}
	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = s.PrintRaw(context.Background(), "Microsoft Print to PDF", "TraySpool raw test", []byte{0x1B, 0x40})
	t.Logf("PrintRaw to Microsoft Print to PDF: %v", err)
}
