//go:build !windows

package autostart

import (
	"errors"
	"testing"
)

func TestUnsupportedOffWindows(t *testing.T) {
	a := Adapter{Exe: "x"}
	if _, err := a.Enabled(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Enabled error %v", err)
	}
	if err := a.Set(true); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Set error %v", err)
	}
}
