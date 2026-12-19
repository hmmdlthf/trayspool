//go:build windows

// Package autostart starts TraySpool when the user signs in to Windows, through the per-user
// Run registry key. It needs no admin rights.
package autostart

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName = "TraySpool"
)

// Adapter implements host.AutoStart. The login command is `"<Exe>" --background`, followed by Args.
type Adapter struct {
	Exe  string
	Args []string

	valueName string // tests only; empty means "TraySpool"
}

func (a Adapter) name() string {
	if a.valueName != "" {
		return a.valueName
	}
	return valueName
}

func (a Adapter) command() string {
	return strings.Join(append([]string{`"` + a.Exe + `"`, "--background"}, a.Args...), " ")
}

// Enabled reports whether the Run value exists.
func (a Adapter) Enabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	_, _, err = k.GetStringValue(a.name())
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Set adds or removes the Run value. Both are safe to repeat.
func (a Adapter) Set(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue(a.name(), a.command())
	}
	if err := k.DeleteValue(a.name()); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
