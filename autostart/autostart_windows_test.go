//go:build windows

package autostart

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestAutostartRoundTrip(t *testing.T) {
	// Use a throwaway value name so a real install is never touched.
	a := Adapter{Exe: `C:\Program Files\TraySpool Test\trayspool.exe`, valueName: "TraySpoolTest"}
	t.Cleanup(func() { _ = a.Set(false) })

	if on, err := a.Enabled(); err != nil || on {
		t.Fatalf("before: Enabled = %v, %v", on, err)
	}
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	if on, err := a.Enabled(); err != nil || !on {
		t.Fatalf("after Set(true): Enabled = %v, %v", on, err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	got, _, err := k.GetStringValue("TraySpoolTest")
	if err != nil {
		t.Fatal(err)
	}
	if want := `"C:\Program Files\TraySpool Test\trayspool.exe" --background`; got != want {
		t.Errorf("value %q, want %q", got, want)
	}
	if err := a.Set(true); err != nil {
		t.Errorf("Set(true) twice: %v", err)
	}
	if err := a.Set(false); err != nil {
		t.Fatal(err)
	}
	if on, err := a.Enabled(); err != nil || on {
		t.Fatalf("after Set(false): Enabled = %v, %v", on, err)
	}
	if err := a.Set(false); err != nil {
		t.Errorf("Set(false) twice: %v", err)
	}
}
