//go:build windows

package winspool

import (
	"context"
	"fmt"
	"image"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/hmmdlthf/trayspool/protocol"
)

// Values from wingdi.h and winspool.h.
const (
	dmOutBuffer = 2 // DM_OUT_BUFFER
	dmInBuffer  = 8 // DM_IN_BUFFER
	idOK        = 1 // IDOK, DocumentPropertiesW's success

	capHorzRes    = 8  // HORZRES: printable width in pixels
	capVertRes    = 10 // VERTRES: printable height in pixels
	capLogPixelsX = 88 // LOGPIXELSX
	capLogPixelsY = 90 // LOGPIXELSY

	dibRGBColors = 0          // DIB_RGB_COLORS
	srcCopy      = 0x00CC0020 // SRCCOPY
	colorOnColor = 3          // COLORONCOLOR: keeps hard edges when enlarging
	halftone     = 4          // HALFTONE: averages pixels when shrinking
)

var (
	modgdi32 = windows.NewLazySystemDLL("gdi32.dll")

	procCreateDCW         = modgdi32.NewProc("CreateDCW")
	procDeleteDC          = modgdi32.NewProc("DeleteDC")
	procGetDeviceCaps     = modgdi32.NewProc("GetDeviceCaps")
	procStartDocW         = modgdi32.NewProc("StartDocW")
	procStartPage         = modgdi32.NewProc("StartPage")
	procEndPage           = modgdi32.NewProc("EndPage")
	procEndDoc            = modgdi32.NewProc("EndDoc")
	procAbortDoc          = modgdi32.NewProc("AbortDoc")
	procStretchDIBits     = modgdi32.NewProc("StretchDIBits")
	procSetStretchBltMode = modgdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx     = modgdi32.NewProc("SetBrushOrgEx")

	procDocumentPropertiesW = modwinspool.NewProc("DocumentPropertiesW")

	pageProcs = []*windows.LazyProc{
		procCreateDCW, procDeleteDC, procGetDeviceCaps, procStartDocW, procStartPage, procEndPage,
		procEndDoc, procAbortDoc, procStretchDIBits, procSetStretchBltMode, procSetBrushOrgEx,
		procDocumentPropertiesW,
	}
)

// devmodeHead is the start of DEVMODEW, up to dmPrintQuality. The driver's full DEVMODE is
// longer; only these fields are changed.
type devmodeHead struct {
	DeviceName    [32]uint16
	SpecVersion   uint16
	DriverVersion uint16
	Size          uint16
	DriverExtra   uint16
	Fields        uint32
	Orientation   int16
	PaperSize     int16
	PaperLength   int16
	PaperWidth    int16
	Scale         int16
	Copies        int16
	DefaultSource int16
	PrintQuality  int16
}

// docInfoW is DOCINFOW.
type docInfoW struct {
	Size     int32
	DocName  *uint16
	Output   *uint16
	Datatype *uint16
	Type     uint32
}

// bitmapInfoGray is a BITMAPINFO for an 8-bit bitmap with a 256-entry gray palette.
type bitmapInfoGray struct {
	Size          uint32 // BITMAPINFOHEADER from here
	Width         int32
	Height        int32 // negative: the top row comes first
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
	Colors        [256]uint32 // RGBQUAD: blue, green, red, 0
}

// printDC is a printer device context for one job, set up with the job's options.
type printDC struct {
	printer    string
	h          windows.Handle // the printer, to read its status when a call fails
	hdc        windows.Handle
	area       Rect // the printable area; (0, 0) is its top left
	dpiX, dpiY int
	docOpen    bool
}

// openPrintDC opens printerName and makes a device context for it with o's paper and
// orientation. The caller must close it.
func openPrintDC(printerName string, o protocol.Options) (*printDC, error) {
	name, err := windows.UTF16PtrFromString(printerName)
	if err != nil { // a NUL in the name: no installed printer has it
		return nil, describe("open", printerName, errorInvalidPrinterName, 0)
	}
	var h windows.Handle
	if r, _, e := procOpenPrinterW.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return nil, describe("open", printerName, errnoOf(e), 0)
	}
	dc := &printDC{printer: printerName, h: h}
	// The spooler takes jobs for a paused or offline printer and holds them, so check first.
	if st := printerStatus(h); st&(printerStatusOffline|printerStatusPaused|printerStatusError) != 0 {
		dc.close()
		return nil, describe("open", printerName, 0, st)
	}
	dm, err := dc.devmode(name, devmodeFields(o))
	if err != nil {
		dc.close()
		return nil, err
	}
	winspoolName, err := windows.UTF16PtrFromString("WINSPOOL")
	if err != nil {
		dc.close()
		return nil, err
	}
	r, _, e := procCreateDCW.Call(uintptr(unsafe.Pointer(winspoolName)), uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&dm[0])))
	runtime.KeepAlive(dm)
	if r == 0 {
		err := dc.fail("prepare the page", e)
		dc.close()
		return nil, err
	}
	dc.hdc = windows.Handle(r)
	caps := func(index uintptr) int {
		v, _, _ := procGetDeviceCaps.Call(uintptr(dc.hdc), index)
		return int(int32(v))
	}
	dc.area = Rect{W: caps(capHorzRes), H: caps(capVertRes)}
	dc.dpiX, dc.dpiY = caps(capLogPixelsX), caps(capLogPixelsY)
	if dc.area.W <= 0 || dc.area.H <= 0 || dc.dpiX <= 0 || dc.dpiY <= 0 {
		dc.close()
		return nil, fmt.Errorf("printer %q reports no printable area", printerName)
	}
	return dc, nil
}

// devmode is the printer's default DEVMODE with set applied, as the driver returns it after
// merging (DM_IN_BUFFER|DM_OUT_BUFFER). The slice is uint64s to keep it 8-byte aligned.
func (dc *printDC) devmode(name *uint16, set devmodeSettings) ([]uint64, error) {
	n, _, e := procDocumentPropertiesW.Call(0, uintptr(dc.h), uintptr(unsafe.Pointer(name)), 0, 0, 0)
	size := int32(n)
	if size < int32(unsafe.Sizeof(devmodeHead{})) {
		return nil, dc.fail("read the printer's settings", e)
	}
	in := make([]uint64, (size+7)/8)
	r, _, e := procDocumentPropertiesW.Call(0, uintptr(dc.h), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&in[0])), 0, dmOutBuffer)
	if int32(r) != idOK {
		return nil, dc.fail("read the printer's settings", e)
	}
	head := (*devmodeHead)(unsafe.Pointer(&in[0]))
	head.Fields |= set.Fields
	if set.Fields&dmOrientation != 0 {
		head.Orientation = set.Orientation
	}
	if set.Fields&dmPaperSize != 0 {
		head.PaperSize = set.PaperSize
	}
	if set.Fields&dmPaperWidth != 0 {
		head.PaperWidth = set.PaperWidth
	}
	if set.Fields&dmPaperLength != 0 {
		head.PaperLength = set.PaperLength
	}
	out := make([]uint64, len(in))
	r, _, e = procDocumentPropertiesW.Call(0, uintptr(dc.h), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&in[0])), dmInBuffer|dmOutBuffer)
	runtime.KeepAlive(in)
	if int32(r) != idOK {
		return nil, dc.fail("apply the paper settings", e)
	}
	return out, nil
}

// fail describes a failed call, with the printer's current status.
func (dc *printDC) fail(op string, e error) error {
	return describe(op, dc.printer, errnoOf(e), printerStatus(dc.h))
}

// startDoc starts the job, named doc.
func (dc *printDC) startDoc(doc string) error {
	docName, err := windows.UTF16PtrFromString(docTitle(doc))
	if err != nil {
		return err
	}
	di := docInfoW{DocName: docName}
	di.Size = int32(unsafe.Sizeof(di))
	if r, _, e := procStartDocW.Call(uintptr(dc.hdc), uintptr(unsafe.Pointer(&di))); int32(r) <= 0 {
		return dc.fail("start document", e)
	}
	dc.docOpen = true
	return nil
}

// page prints one page, drawn by draw.
func (dc *printDC) page(draw func() error) error {
	if r, _, e := procStartPage.Call(uintptr(dc.hdc)); int32(r) <= 0 {
		return dc.fail("start page", e)
	}
	if err := draw(); err != nil {
		return err
	}
	if r, _, e := procEndPage.Call(uintptr(dc.hdc)); int32(r) <= 0 {
		return dc.fail("end page", e)
	}
	return nil
}

// endDoc finishes the job and hands it to the spooler.
func (dc *printDC) endDoc() error {
	if r, _, e := procEndDoc.Call(uintptr(dc.hdc)); int32(r) <= 0 {
		return dc.fail("end document", e)
	}
	dc.docOpen = false
	return nil
}

// close deletes a job that was not finished, then frees the device context and the printer.
func (dc *printDC) close() {
	if dc.docOpen {
		procAbortDoc.Call(uintptr(dc.hdc))
		dc.docOpen = false
	}
	if dc.hdc != 0 {
		procDeleteDC.Call(uintptr(dc.hdc))
		dc.hdc = 0
	}
	if dc.h != 0 {
		procClosePrinter.Call(uintptr(dc.h))
		dc.h = 0
	}
}

// drawGray draws rows sl.SrcY to sl.SrcY+sl.SrcH of a gray bitmap w pixels wide (from grayDIB)
// into sl.Dst.
func (dc *printDC) drawGray(pix []byte, stride, w int, sl Slice) error {
	bmi := bitmapInfoGray{
		Width:    int32(w),
		Height:   -int32(sl.SrcH),
		Planes:   1,
		BitCount: 8,
		ClrUsed:  256,
	}
	bmi.Size = uint32(unsafe.Offsetof(bmi.Colors))
	for i := range bmi.Colors {
		v := uint32(i)
		bmi.Colors[i] = v | v<<8 | v<<16
	}
	mode := uintptr(colorOnColor)
	if sl.Dst.W < w {
		mode = halftone
	}
	procSetStretchBltMode.Call(uintptr(dc.hdc), mode)
	procSetBrushOrgEx.Call(uintptr(dc.hdc), 0, 0, 0) // HALFTONE needs it set after the mode
	rows := pix[sl.SrcY*stride : (sl.SrcY+sl.SrcH)*stride]
	r, _, e := procStretchDIBits.Call(uintptr(dc.hdc),
		uintptr(sl.Dst.X), uintptr(sl.Dst.Y), uintptr(sl.Dst.W), uintptr(sl.Dst.H),
		0, 0, uintptr(w), uintptr(sl.SrcH),
		uintptr(unsafe.Pointer(&rows[0])), uintptr(unsafe.Pointer(&bmi)), dibRGBColors, srcCopy)
	runtime.KeepAlive(rows)
	if int32(r) <= 0 { // 0 lines, or GDI_ERROR
		return dc.fail("draw the image", e)
	}
	return nil
}

// PrintImage prints img through the printer's driver, as gray, with each pixel a 203 dpi dot. It
// is shrunk to fit the page width, and a tall image continues on further pages. o.Copies repeats
// the pages; o.PaperMM, o.Orientation and o.MarginMM shape them.
func (s *Spooler) PrintImage(ctx context.Context, printerName, doc string, img image.Image, o protocol.Options) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b := img.Bounds()
	if b.Empty() {
		return fmt.Errorf("printer %q: the image is empty", printerName)
	}
	dc, err := openPrintDC(printerName, o)
	if err != nil {
		return err
	}
	defer dc.close()

	slices := imagePlacement(b.Dx(), b.Dy(), dc.area, dc.dpiX, dc.dpiY, o.MarginMM)
	if len(slices) == 0 {
		return fmt.Errorf("printer %q: the margins leave no room to print", printerName)
	}
	pix, stride := grayDIB(img)
	if err := dc.startDoc(doc); err != nil {
		return err
	}
	for range max(o.Copies, 1) {
		for _, sl := range slices {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := dc.page(func() error { return dc.drawGray(pix, stride, b.Dx(), sl) }); err != nil {
				return err
			}
		}
	}
	return dc.endDoc()
}
