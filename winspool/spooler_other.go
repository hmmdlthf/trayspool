//go:build !windows

package winspool

import "errors"

// Spooler prints through the Windows print spooler. It exists only on Windows.
type Spooler struct{}

// New always fails: the Windows print spooler exists only on Windows.
func New() (*Spooler, error) {
	return nil, errors.New("windows only")
}
