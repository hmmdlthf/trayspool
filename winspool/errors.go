// Package winspool prints through the Windows print spooler.
package winspool

import (
	"fmt"
	"strings"
	"syscall"
)

// Win32 error codes from winerror.h that describe names.
const (
	errorInvalidPrinterName = 1801 // ERROR_INVALID_PRINTER_NAME
	errorInvalidDatatype    = 1804 // ERROR_INVALID_DATATYPE
	errorPrinterNotFound    = 3012 // ERROR_PRINTER_NOT_FOUND
)

// PRINTER_STATUS_* bits from winspool.h that describe names.
const (
	printerStatusPaused  = 0x00000001 // PRINTER_STATUS_PAUSED
	printerStatusError   = 0x00000002 // PRINTER_STATUS_ERROR
	printerStatusOffline = 0x00000080 // PRINTER_STATUS_OFFLINE
)

// describe turns a failed spooler call into the error a job reports. op names the call that
// failed, errno is its Win32 error code and status is the printer's PRINTER_STATUS_* bits (0 when
// unknown). A missing printer comes first, then the printer's state, then the error code.
func describe(op, printer string, errno uint32, status uint32) error {
	switch {
	case errno == errorInvalidPrinterName || errno == errorPrinterNotFound:
		return fmt.Errorf("printer %q is not installed", printer)
	case status&printerStatusOffline != 0:
		return fmt.Errorf("printer %q is offline", printer)
	case status&printerStatusPaused != 0:
		return fmt.Errorf("printer %q is paused", printer)
	case status&printerStatusError != 0:
		return fmt.Errorf("printer %q has an error", printer)
	case errno == errorInvalidDatatype:
		return fmt.Errorf("printer %q does not accept raw data; turn off \"Receipt printer\" for it in TraySpool", printer)
	}
	return fmt.Errorf("printer %q: %s failed (%s)", printer, op, errnoText(errno))
}

// errnoText is the system's message for a Win32 error code, without the final full stop. Code 0
// means the call failed without setting one (many GDI calls), so it is "unknown error" rather than
// the system's "The operation completed successfully".
func errnoText(errno uint32) string {
	if errno == 0 {
		return "unknown error"
	}
	return strings.TrimSuffix(syscall.Errno(errno).Error(), ".")
}
