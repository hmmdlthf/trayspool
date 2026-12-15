//go:build windows

package winspool

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/protocol"
)

var _ job.Spooler = (*Spooler)(nil)

// Flags and attributes from winspool.h.
const (
	printerEnumLocal            = 0x00000002 // PRINTER_ENUM_LOCAL
	printerEnumConnections      = 0x00000004 // PRINTER_ENUM_CONNECTIONS
	printerAttributeWorkOffline = 0x00000400 // PRINTER_ATTRIBUTE_WORK_OFFLINE ("Use Printer Offline")
)

// writeChunk is the most bytes handed to one WritePrinter call, so a cancel is seen between calls.
const writeChunk = 64 << 10

// maxSizeTries bounds the "ask for the size, then fetch" loops; the size can grow between calls
// when a printer is added.
const maxSizeTries = 5

var (
	modwinspool = windows.NewLazySystemDLL("winspool.drv")

	procEnumPrintersW      = modwinspool.NewProc("EnumPrintersW")
	procGetDefaultPrinterW = modwinspool.NewProc("GetDefaultPrinterW")
	procOpenPrinterW       = modwinspool.NewProc("OpenPrinterW")
	procGetPrinterW        = modwinspool.NewProc("GetPrinterW")
	procStartDocPrinterW   = modwinspool.NewProc("StartDocPrinterW")
	procStartPagePrinter   = modwinspool.NewProc("StartPagePrinter")
	procWritePrinter       = modwinspool.NewProc("WritePrinter")
	procEndPagePrinter     = modwinspool.NewProc("EndPagePrinter")
	procEndDocPrinter      = modwinspool.NewProc("EndDocPrinter")
	procAbortPrinter       = modwinspool.NewProc("AbortPrinter")
	procClosePrinter       = modwinspool.NewProc("ClosePrinter")

	allProcs = []*windows.LazyProc{
		procEnumPrintersW, procGetDefaultPrinterW, procOpenPrinterW, procGetPrinterW,
		procStartDocPrinterW, procStartPagePrinter, procWritePrinter, procEndPagePrinter,
		procEndDocPrinter, procAbortPrinter, procClosePrinter,
	}
)

// printerInfo2 is PRINTER_INFO_2W.
type printerInfo2 struct {
	ServerName         *uint16
	PrinterName        *uint16
	ShareName          *uint16
	PortName           *uint16
	DriverName         *uint16
	Comment            *uint16
	Location           *uint16
	DevMode            uintptr // LPDEVMODEW
	SepFile            *uint16
	PrintProcessor     *uint16
	Datatype           *uint16
	Parameters         *uint16
	SecurityDescriptor uintptr // PSECURITY_DESCRIPTOR
	Attributes         uint32
	Priority           uint32
	DefaultPriority    uint32
	StartTime          uint32
	UntilTime          uint32
	Status             uint32
	Jobs               uint32
	AveragePPM         uint32
}

// docInfo1 is DOC_INFO_1W.
type docInfo1 struct {
	DocName    *uint16
	OutputFile *uint16
	Datatype   *uint16
}

// Spooler prints through the Windows print spooler (winspool.drv).
type Spooler struct{}

// New checks that winspool.drv and the calls it needs are present.
func New() (*Spooler, error) {
	if err := modwinspool.Load(); err != nil {
		return nil, fmt.Errorf("load winspool.drv: %w", err)
	}
	for _, p := range allProcs {
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("winspool.drv: %w", err)
		}
	}
	return &Spooler{}, nil
}

// printer is what TraySpool keeps from one PRINTER_INFO_2W.
type printer struct {
	name, driver string
}

// Printers lists the local and connected printers and marks the default one.
func (s *Spooler) Printers() ([]protocol.PrinterInfo, error) {
	found, err := enumPrinters()
	if err != nil {
		return nil, err
	}
	def, err := defaultPrinter()
	if err != nil {
		return nil, err
	}
	list := make([]protocol.PrinterInfo, 0, len(found))
	for _, p := range found {
		list = append(list, protocol.PrinterInfo{
			Name:    p.name,
			Default: def != "" && strings.EqualFold(p.name, def),
		})
	}
	return list, nil
}

// Drivers maps each printer's name to its driver's name.
func (s *Spooler) Drivers() (map[string]string, error) {
	found, err := enumPrinters()
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(found))
	for _, p := range found {
		m[p.name] = p.driver
	}
	return m, nil
}

// PrintRaw sends b to the printer unchanged, as one job named doc with datatype RAW.
func (s *Spooler) PrintRaw(ctx context.Context, printerName, doc string, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(printerName)
	if err != nil { // a NUL in the name: no installed printer has it
		return describe("open", printerName, errorInvalidPrinterName, 0)
	}
	docName, err := windows.UTF16PtrFromString(strings.ReplaceAll(doc, "\x00", ""))
	if err != nil {
		return err
	}
	raw, err := windows.UTF16PtrFromString("RAW")
	if err != nil {
		return err
	}

	var h windows.Handle
	if r, _, e := procOpenPrinterW.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return describe("open", printerName, errnoOf(e), 0)
	}
	defer procClosePrinter.Call(uintptr(h))

	// The spooler takes jobs for a paused or offline printer and holds them, so check first.
	if st := printerStatus(h); st&(printerStatusOffline|printerStatusPaused|printerStatusError) != 0 {
		return describe("open", printerName, 0, st)
	}
	fail := func(op string, e error) error {
		return describe(op, printerName, errnoOf(e), printerStatus(h))
	}

	di := docInfo1{DocName: docName, Datatype: raw}
	if r, _, e := procStartDocPrinterW.Call(uintptr(h), 1, uintptr(unsafe.Pointer(&di))); r == 0 {
		return fail("start document", e)
	}
	// Until EndDocPrinter succeeds, a failure or cancel deletes the half-sent job. Deferred after
	// ClosePrinter, so it runs before it.
	docOpen := true
	defer func() {
		if docOpen {
			procAbortPrinter.Call(uintptr(h))
		}
	}()

	if r, _, e := procStartPagePrinter.Call(uintptr(h)); r == 0 {
		return fail("start page", e)
	}
	for rest := b; len(rest) > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := rest[:min(len(rest), writeChunk)]
		var written uint32
		r, _, e := procWritePrinter.Call(uintptr(h), uintptr(unsafe.Pointer(&chunk[0])), uintptr(len(chunk)),
			uintptr(unsafe.Pointer(&written)))
		if r == 0 {
			return fail("write", e)
		}
		if written == 0 { // success that moved nothing would loop forever
			return fail("write", windows.ERROR_WRITE_FAULT)
		}
		rest = rest[min(int(written), len(chunk)):]
	}
	if r, _, e := procEndPagePrinter.Call(uintptr(h)); r == 0 {
		return fail("end page", e)
	}
	if r, _, e := procEndDocPrinter.Call(uintptr(h)); r == 0 {
		return fail("end document", e)
	}
	docOpen = false
	return nil
}

// PrintImage comes in Task 5.
func (s *Spooler) PrintImage(ctx context.Context, printer, doc string, img image.Image, o protocol.Options) error {
	return errors.New("not implemented yet")
}

// PrintPDF comes in Task 5.
func (s *Spooler) PrintPDF(ctx context.Context, printer, doc string, pdf []byte, o protocol.Options) error {
	return errors.New("not implemented yet")
}

// enumPrinters calls EnumPrintersW(PRINTER_ENUM_LOCAL|PRINTER_ENUM_CONNECTIONS, level 2).
func enumPrinters() ([]printer, error) {
	var buf []uint64 // uint64 keeps the PRINTER_INFO_2W array 8-byte aligned
	var needed, returned uint32
	for try := 0; ; try++ {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p = unsafe.Pointer(&buf[0])
		}
		r, _, e := procEnumPrintersW.Call(printerEnumLocal|printerEnumConnections, 0, 2,
			uintptr(p), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&returned)))
		if r != 0 {
			break
		}
		if errnoOf(e) != uint32(windows.ERROR_INSUFFICIENT_BUFFER) || needed == 0 || try == maxSizeTries {
			return nil, fmt.Errorf("list printers: %w", e)
		}
		buf = make([]uint64, (needed+7)/8)
	}
	if returned == 0 {
		return nil, nil
	}
	infos := unsafe.Slice((*printerInfo2)(unsafe.Pointer(&buf[0])), returned)
	out := make([]printer, 0, returned)
	for i := range infos {
		out = append(out, printer{
			name:   windows.UTF16PtrToString(infos[i].PrinterName),
			driver: windows.UTF16PtrToString(infos[i].DriverName),
		})
	}
	runtime.KeepAlive(buf)
	return out, nil
}

// defaultPrinter is the user's default printer's name, or "" when there is none.
func defaultPrinter() (string, error) {
	var buf []uint16
	for try := 0; ; try++ {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p = unsafe.Pointer(&buf[0])
		}
		n := uint32(len(buf)) // in characters, including the final NUL
		r, _, e := procGetDefaultPrinterW.Call(uintptr(p), uintptr(unsafe.Pointer(&n)))
		if r != 0 {
			return windows.UTF16ToString(buf), nil
		}
		switch errnoOf(e) {
		case uint32(windows.ERROR_FILE_NOT_FOUND): // no default printer
			return "", nil
		case uint32(windows.ERROR_INSUFFICIENT_BUFFER):
			if n > uint32(len(buf)) && try < maxSizeTries {
				buf = make([]uint16, n)
				continue
			}
		}
		return "", fmt.Errorf("find the default printer: %w", e)
	}
}

// printerStatus is the printer's PRINTER_STATUS_* bits, with "Use Printer Offline" counted as
// offline. It is 0 when the status cannot be read.
func printerStatus(h windows.Handle) uint32 {
	var buf []uint64
	var needed uint32
	for try := 0; ; try++ {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p = unsafe.Pointer(&buf[0])
		}
		r, _, e := procGetPrinterW.Call(uintptr(h), 2, uintptr(p), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&needed)))
		if r != 0 {
			break
		}
		if errnoOf(e) != uint32(windows.ERROR_INSUFFICIENT_BUFFER) || needed == 0 || try == maxSizeTries {
			return 0
		}
		buf = make([]uint64, (needed+7)/8)
	}
	if len(buf) == 0 {
		return 0
	}
	info := (*printerInfo2)(unsafe.Pointer(&buf[0]))
	st := info.Status
	if info.Attributes&printerAttributeWorkOffline != 0 {
		st |= printerStatusOffline
	}
	runtime.KeepAlive(buf)
	return st
}

// errnoOf is the Win32 error code in err, or 0.
func errnoOf(err error) uint32 {
	var e windows.Errno
	if errors.As(err, &e) {
		return uint32(e)
	}
	return 0
}
