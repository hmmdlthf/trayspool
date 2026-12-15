//go:build windows

package winspool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/hmmdlthf/trayspool/protocol"
)

// FPDF_RenderPage flags from fpdfview.h.
const (
	fpdfAnnot    = 0x01  // FPDF_ANNOT: draw annotations, such as form fields
	fpdfPrinting = 0x800 // FPDF_PRINTING: render for printing
)

var (
	errNoPDFium = errors.New("PDF printing is not available: pdfium.dll is missing")
	errBadPDF   = errors.New("the PDF could not be read")
)

// pdfiumSem is a one-slot lock that guards every PDFium call (PDFium is not thread-safe) and
// pdfiumLib. It is a channel so a job can stop waiting for it when its context ends.
var (
	pdfiumSem = make(chan struct{}, 1)
	pdfiumLib *pdfium
)

// lockPDFium takes the PDFium lock, waiting as long as it takes.
func lockPDFium() { pdfiumSem <- struct{}{} }

// unlockPDFium releases the PDFium lock.
func unlockPDFium() { <-pdfiumSem }

// withPDFium runs f holding the PDFium lock. It gives up with ctx's error if ctx ends first,
// and does not run f if ctx has ended by the time the lock is taken.
func withPDFium(ctx context.Context, f func() error) error {
	select {
	case pdfiumSem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer unlockPDFium()
	if err := ctx.Err(); err != nil {
		return err
	}
	return f()
}

// pdfium is a loaded pdfium.dll on which FPDF_InitLibrary has run.
type pdfium struct {
	loadMemDocument, closeDocument, getPageCount, getPageSizeByIndexF *windows.LazyProc
	loadPage, closePage, renderPage                                   *windows.LazyProc
}

// fsSizeF is FS_SIZEF. FPDF_GetPageSizeByIndexF writes the page size here; it is used instead of
// FPDF_GetPageWidthF and FPDF_GetPageHeightF, whose float results come back in XMM0, which
// LazyProc.Call cannot read.
type fsSizeF struct {
	Width, Height float32
}

// pdfiumPath is where pdfium.dll is loaded from: the full path in TRAYSPOOL_PDFIUM if set, else
// pdfium.dll next to the executable.
func pdfiumPath() (string, error) {
	if p := os.Getenv("TRAYSPOOL_PDFIUM"); p != "" {
		if !filepath.IsAbs(p) {
			return "", fmt.Errorf("PDF printing is not available: TRAYSPOOL_PDFIUM %q is not a full path", p)
		}
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("PDF printing is not available: finding pdfium.dll: %w", err)
	}
	return filepath.Join(filepath.Dir(exe), "pdfium.dll"), nil
}

// loadPDFium returns the loaded PDFium, loading it on first use. A failed load is tried again on
// the next job, so a pdfium.dll put in place later is picked up. The PDFium lock must be held.
func loadPDFium() (*pdfium, error) {
	if pdfiumLib != nil {
		return pdfiumLib, nil
	}
	path, err := pdfiumPath()
	if err != nil {
		return nil, err
	}
	lib, err := openPDFium(path)
	if err != nil {
		return nil, err
	}
	pdfiumLib = lib
	return lib, nil
}

// openPDFium loads the pdfium.dll at path, finds its calls and runs FPDF_InitLibrary. The PDFium
// lock must be held.
func openPDFium(path string) (*pdfium, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, errNoPDFium
	}
	dll := windows.NewLazyDLL(path)
	if err := dll.Load(); err != nil {
		return nil, fmt.Errorf("PDF printing is not available: pdfium.dll could not be loaded: %w", err)
	}
	lib := &pdfium{
		loadMemDocument:     dll.NewProc("FPDF_LoadMemDocument"),
		closeDocument:       dll.NewProc("FPDF_CloseDocument"),
		getPageCount:        dll.NewProc("FPDF_GetPageCount"),
		getPageSizeByIndexF: dll.NewProc("FPDF_GetPageSizeByIndexF"),
		loadPage:            dll.NewProc("FPDF_LoadPage"),
		closePage:           dll.NewProc("FPDF_ClosePage"),
		renderPage:          dll.NewProc("FPDF_RenderPage"),
	}
	initLibrary := dll.NewProc("FPDF_InitLibrary")
	for _, p := range []*windows.LazyProc{initLibrary, lib.loadMemDocument, lib.closeDocument, lib.getPageCount,
		lib.getPageSizeByIndexF, lib.loadPage, lib.closePage, lib.renderPage} {
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("PDF printing is not available: pdfium.dll is not a usable PDFium: %w", err)
		}
	}
	initLibrary.Call()
	return lib, nil
}

// pdfDoc is an open PDFium document. data is the PDF's bytes, which PDFium reads from until the
// document is closed.
type pdfDoc struct {
	lib  *pdfium
	h    uintptr // FPDF_DOCUMENT
	data []byte
}

// open loads a PDF from memory.
func (lib *pdfium) open(data []byte) (*pdfDoc, error) {
	if len(data) == 0 || len(data) > 1<<31-1 { // FPDF_LoadMemDocument takes an int size
		return nil, errBadPDF
	}
	h, _, _ := lib.loadMemDocument.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0)
	if h == 0 {
		return nil, errBadPDF
	}
	return &pdfDoc{lib: lib, h: h, data: data}, nil
}

// close closes the document; after it, PDFium no longer reads data.
func (d *pdfDoc) close() {
	d.lib.closeDocument.Call(d.h)
	runtime.KeepAlive(d.data)
}

// pageCount is the number of pages.
func (d *pdfDoc) pageCount() int {
	n, _, _ := d.lib.getPageCount.Call(d.h)
	return int(int32(n))
}

// pageSize is page i's width and height in points, with its rotation applied.
func (d *pdfDoc) pageSize(i int) (w, h float64, err error) {
	var sz fsSizeF
	r, _, _ := d.lib.getPageSizeByIndexF.Call(d.h, uintptr(i), uintptr(unsafe.Pointer(&sz)))
	if int32(r) == 0 || sz.Width <= 0 || sz.Height <= 0 {
		return 0, 0, errBadPDF
	}
	return float64(sz.Width), float64(sz.Height), nil
}

// render draws page i into r on hdc.
func (d *pdfDoc) render(hdc windows.Handle, i int, r Rect) error {
	page, _, _ := d.lib.loadPage.Call(d.h, uintptr(i))
	if page == 0 {
		return errBadPDF
	}
	d.lib.renderPage.Call(uintptr(hdc), page, uintptr(r.X), uintptr(r.Y), uintptr(r.W), uintptr(r.H),
		0, fpdfAnnot|fpdfPrinting)
	d.lib.closePage.Call(page)
	return nil
}

// PrintPDF prints a PDF through the printer's driver, each page fitted into the printable area
// with its own margins kept. With no orientation given, the paper follows the first page.
// o.Copies repeats the pages and o.PaperMM sets the paper; o.MarginMM is ignored. Only the PDFium
// calls hold the PDFium lock, so a printer that stalls doesn't hold up PDF jobs for others.
func (s *Spooler) PrintPDF(ctx context.Context, printerName, doc string, pdf []byte, o protocol.Options) error {
	var d *pdfDoc
	var pages int
	var w0, h0 float64
	err := withPDFium(ctx, func() error {
		lib, err := loadPDFium()
		if err != nil {
			return err
		}
		if d, err = lib.open(pdf); err != nil {
			return err
		}
		if pages = d.pageCount(); pages <= 0 {
			return errBadPDF
		}
		w0, h0, err = d.pageSize(0)
		return err
	})
	if d != nil {
		// Closing always waits for the lock, even after a cancel: PDFium must let go of pdf.
		defer func() {
			lockPDFium()
			defer unlockPDFium()
			d.close()
		}()
	}
	if err != nil {
		return err
	}

	dc, err := openPrintDC(printerName, pdfOptions(o, w0, h0))
	if err != nil {
		return err
	}
	defer dc.close() // before d.close, as defers run last first
	if err := dc.startDoc(doc); err != nil {
		return err
	}
	for range max(o.Copies, 1) {
		for i := range pages {
			if err := ctx.Err(); err != nil {
				return err
			}
			err := dc.page(func() error {
				return withPDFium(ctx, func() error {
					w, h, err := d.pageSize(i)
					if err != nil {
						return err
					}
					return d.render(dc.hdc, i, fitPage(w, h, dc.area))
				})
			})
			if err != nil {
				return err
			}
		}
	}
	return dc.endDoc()
}
