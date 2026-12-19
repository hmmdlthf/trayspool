//go:build !windows

// Package autostart starts TraySpool when the user signs in to Windows. Only Windows is supported.
package autostart

import "errors"

// Adapter implements host.AutoStart. Off Windows every call returns errors.ErrUnsupported.
type Adapter struct {
	Exe  string
	Args []string
}

// Enabled is not supported on this system.
func (Adapter) Enabled() (bool, error) { return false, errors.ErrUnsupported }

// Set is not supported on this system.
func (Adapter) Set(bool) error { return errors.ErrUnsupported }
