package job

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/hmmdlthf/printbridge/protocol"
)

// FileSpooler is a Spooler for development: it lists Names as printers and writes every print
// to Dir as <n>-<printer>.<ext>, where n counts up from 1 and ext is bin (raw), png (image) or
// pdf. An image or PDF printed with Options.Copies > 1 is written once per copy.
type FileSpooler struct {
	Dir   string
	Names []string

	mu   sync.Mutex
	next int // last number used; 0 until the first write scans Dir
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Printers lists Names.
func (f *FileSpooler) Printers() ([]protocol.PrinterInfo, error) {
	out := make([]protocol.PrinterInfo, len(f.Names))
	for i, n := range f.Names {
		out[i] = protocol.PrinterInfo{Name: n, Default: i == 0}
	}
	return out, nil
}

// PrintRaw writes b to <n>-<printer>.bin.
func (f *FileSpooler) PrintRaw(_ context.Context, printer, _ string, b []byte) error {
	return f.write(printer, "bin", func(w *os.File) error { _, err := w.Write(b); return err })
}

// PrintImage writes img as <n>-<printer>.png, once per copy.
func (f *FileSpooler) PrintImage(_ context.Context, printer, _ string, img image.Image, o protocol.Options) error {
	for range max(o.Copies, 1) {
		if err := f.write(printer, "png", func(w *os.File) error { return png.Encode(w, img) }); err != nil {
			return err
		}
	}
	return nil
}

// PrintPDF writes pdf as <n>-<printer>.pdf, once per copy.
func (f *FileSpooler) PrintPDF(_ context.Context, printer, _ string, pdf []byte, o protocol.Options) error {
	for range max(o.Copies, 1) {
		if err := f.write(printer, "pdf", func(w *os.File) error { _, err := w.Write(pdf); return err }); err != nil {
			return err
		}
	}
	return nil
}

func (f *FileSpooler) write(printer, ext string, fill func(*os.File) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(f.Dir, 0o755); err != nil {
		return err
	}
	if f.next == 0 {
		f.next = f.lastNumber()
	}
	f.next++
	name := fmt.Sprintf("%d-%s.%s", f.next, unsafeName.ReplaceAllString(printer, "_"), ext)
	w, err := os.Create(filepath.Join(f.Dir, name))
	if err != nil {
		return err
	}
	if err := fill(w); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// lastNumber is the highest n among the files already in Dir, so a restart does not overwrite.
func (f *FileSpooler) lastNumber() int {
	entries, _ := os.ReadDir(f.Dir)
	last := 0
	for _, e := range entries {
		num, _, ok := strings.Cut(e.Name(), "-")
		if n, err := strconv.Atoi(num); ok && err == nil {
			last = max(last, n)
		}
	}
	return last
}
