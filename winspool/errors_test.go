package winspool

import (
	"strings"
	"syscall"
	"testing"
)

func TestDescribe(t *testing.T) {
	generic := strings.TrimSuffix(syscall.Errno(5).Error(), ".")
	tests := []struct {
		name   string
		op     string
		errno  uint32
		status uint32
		want   string
	}{
		{"invalid name", "open", errorInvalidPrinterName, 0, `printer "Kitchen" is not installed`},
		{"printer not found", "open", errorPrinterNotFound, 0, `printer "Kitchen" is not installed`},
		{"offline", "write", 0, printerStatusOffline, `printer "Kitchen" is offline`},
		{"paused", "start", 0, printerStatusPaused, `printer "Kitchen" is paused`},
		{"error", "write", 0, printerStatusError, `printer "Kitchen" has an error`},
		{"offline wins over error", "write", 0, printerStatusOffline | printerStatusError, `printer "Kitchen" is offline`},
		{"status wins over errno", "write", 5, printerStatusPaused, `printer "Kitchen" is paused`},
		{"missing wins over status", "open", errorInvalidPrinterName, printerStatusOffline, `printer "Kitchen" is not installed`},
		{"raw refused", "start document", errorInvalidDatatype, 0,
			`printer "Kitchen" does not accept raw data; turn off "Receipt printer" for it in TraySpool`},
		{"other status bits ignored", "write", 5, 0x400, `printer "Kitchen": write failed (` + generic + `)`},
		{"anything else", "write", 5, 0, `printer "Kitchen": write failed (` + generic + `)`},
		{"no error code", "end page", 0, 0, `printer "Kitchen": end page failed (unknown error)`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := describe(tc.op, "Kitchen", tc.errno, tc.status)
			if err == nil || err.Error() != tc.want {
				t.Errorf("describe(%q, Kitchen, %d, %#x) = %v, want %q", tc.op, tc.errno, tc.status, err, tc.want)
			}
		})
	}
}
