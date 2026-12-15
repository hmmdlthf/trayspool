package job

import (
	"context"
	"image"
	"sync"

	"github.com/hmmdlthf/printbridge/protocol"
)

// FakeCall is one call recorded by a FakeSpooler.
type FakeCall struct {
	Method  string // "PrintRaw", "PrintImage" or "PrintPDF"
	Printer string
	Doc     string
	Bytes   []byte      // PrintRaw and PrintPDF
	Image   image.Image // PrintImage
	Options protocol.Options
}

// FakeSpooler is a Spooler that records its calls instead of printing.
type FakeSpooler struct {
	Names []string // printer names reported by Printers
	Err   error    // when set, every print call fails with it

	mu    sync.Mutex
	calls []FakeCall
}

// Calls returns a copy of the recorded print calls, oldest first.
func (f *FakeSpooler) Calls() []FakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeCall(nil), f.calls...)
}

func (f *FakeSpooler) record(c FakeCall) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.calls = append(f.calls, c)
	return nil
}

// Printers lists Names.
func (f *FakeSpooler) Printers() ([]protocol.PrinterInfo, error) {
	out := make([]protocol.PrinterInfo, len(f.Names))
	for i, n := range f.Names {
		out[i] = protocol.PrinterInfo{Name: n}
	}
	return out, nil
}

// PrintRaw records the call.
func (f *FakeSpooler) PrintRaw(_ context.Context, printer, doc string, b []byte) error {
	return f.record(FakeCall{Method: "PrintRaw", Printer: printer, Doc: doc, Bytes: b})
}

// PrintImage records the call.
func (f *FakeSpooler) PrintImage(_ context.Context, printer, doc string, img image.Image, o protocol.Options) error {
	return f.record(FakeCall{Method: "PrintImage", Printer: printer, Doc: doc, Image: img, Options: o})
}

// PrintPDF records the call.
func (f *FakeSpooler) PrintPDF(_ context.Context, printer, doc string, pdf []byte, o protocol.Options) error {
	return f.record(FakeCall{Method: "PrintPDF", Printer: printer, Doc: doc, Bytes: pdf, Options: o})
}
