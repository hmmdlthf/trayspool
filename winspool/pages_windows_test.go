package winspool

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hmmdlthf/trayspool/protocol"
)

// pdfTests skips unless printer tests are on, and points TRAYSPOOL_PDFIUM at the pdfium.dll that
// scripts/fetch-pdfium.ps1 -Dest winspool put next to these tests, unless it is already set.
func pdfTests(t *testing.T) *Spooler {
	t.Helper()
	s := printerTests(t)
	if os.Getenv("TRAYSPOOL_PDFIUM") == "" {
		p, err := filepath.Abs("pdfium.dll")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("TRAYSPOOL_PDFIUM", p)
	}
	return s
}

// waitForPrintout waits for the raw test printer's port file to have something in it.
func waitForPrintout(t *testing.T) {
	t.Helper()
	if got := waitForPortFile(t, testRawFile, func(b []byte) bool { return len(b) > 0 }); len(got) == 0 {
		t.Fatalf("%s is missing or empty", testRawFile)
	}
}

func TestWindowsPrintImage(t *testing.T) {
	s := printerTests(t)
	img := image.NewGray(image.Rect(0, 0, 576, 400))
	for y := range 400 {
		for x := range 576 {
			img.SetGray(x, y, color.Gray{Y: uint8(x * 255 / 575)})
		}
	}
	removePortFile(t, testRawFile)
	o := protocol.Options{Copies: 2, MarginMM: 5}
	if err := s.PrintImage(context.Background(), testRawPrinter, "TraySpool image test", img, o); err != nil {
		t.Fatalf("PrintImage: %v", err)
	}
	waitForPrintout(t)
}

func TestWindowsPrintPDF(t *testing.T) {
	s := pdfTests(t)
	pdf, err := os.ReadFile(filepath.Join("testdata", "two-pages.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	removePortFile(t, testRawFile)
	if err := s.PrintPDF(context.Background(), testRawPrinter, "TraySpool PDF test", pdf, protocol.Options{}); err != nil {
		t.Fatalf("PrintPDF: %v", err)
	}
	waitForPrintout(t)
}

func TestWindowsBadPDF(t *testing.T) {
	s := pdfTests(t)
	for name, b := range map[string][]byte{
		"not a PDF": []byte("this is not a PDF"),
		"empty":     nil,
	} {
		err := s.PrintPDF(context.Background(), testRawPrinter, "TraySpool bad PDF test", b, protocol.Options{})
		if err == nil || err.Error() != "the PDF could not be read" {
			t.Errorf("%s: PrintPDF = %v, want %q", name, err, "the PDF could not be read")
		}
	}
}

func TestWindowsPDFiumMissing(t *testing.T) {
	lockPDFium()
	defer unlockPDFium()
	_, err := openPDFium(`C:\trayspool-no-such-folder\pdfium.dll`)
	want := "PDF printing is not available: pdfium.dll is missing"
	if err == nil || err.Error() != want {
		t.Fatalf("openPDFium = %v, want %q", err, want)
	}
}

func TestWindowsPDFiumPath(t *testing.T) {
	t.Setenv("TRAYSPOOL_PDFIUM", `C:\TraySpool\pdfium.dll`)
	if p, err := pdfiumPath(); err != nil || p != `C:\TraySpool\pdfium.dll` {
		t.Errorf("with a full path set: pdfiumPath() = %q, %v", p, err)
	}
	t.Setenv("TRAYSPOOL_PDFIUM", `pdfium.dll`)
	if _, err := pdfiumPath(); err == nil {
		t.Error("with a relative path set: pdfiumPath() succeeded, want an error")
	}
	t.Setenv("TRAYSPOOL_PDFIUM", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if p, err := pdfiumPath(); err != nil || p != filepath.Join(filepath.Dir(exe), "pdfium.dll") {
		t.Errorf("unset: pdfiumPath() = %q, %v, want pdfium.dll next to %s", p, err, exe)
	}
}

func TestWindowsPDFiumLockCancel(t *testing.T) {
	lockPDFium()
	defer unlockPDFium()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	ran := false
	err := withPDFium(ctx, func() error { ran = true; return nil })
	if err != context.DeadlineExceeded || ran {
		t.Fatalf("withPDFium while locked = %v (ran %v), want %v without running", err, ran, context.DeadlineExceeded)
	}
	// A job cancelled before it asks does not run, even when the lock is free.
	unlockPDFium()
	defer lockPDFium() // for the deferred unlock above
	err = withPDFium(ctx, func() error { ran = true; return nil })
	if err == nil || ran {
		t.Fatalf("withPDFium after cancel = %v (ran %v), want an error without running", err, ran)
	}
}

// TestWindowsCustomPaper logs the printable width the driver reports for 80 x 200 mm paper. Many
// drivers clamp or ignore custom sizes, so only a failure to make the DC fails the test.
func TestWindowsCustomPaper(t *testing.T) {
	printerTests(t)
	for _, o := range []protocol.Options{{}, {PaperMM: [2]int{80, 200}}} {
		dc, err := openPrintDC(testRawPrinter, o)
		if err != nil {
			t.Fatalf("openPrintDC(%+v): %v", o.PaperMM, err)
		}
		t.Logf("paperMM %v: printable %d x %d px at %d x %d dpi = %.1f x %.1f mm", o.PaperMM,
			dc.area.W, dc.area.H, dc.dpiX, dc.dpiY,
			float64(dc.area.W)*25.4/float64(dc.dpiX), float64(dc.area.H)*25.4/float64(dc.dpiY))
		dc.close()
	}
}
