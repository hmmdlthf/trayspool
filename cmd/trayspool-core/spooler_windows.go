//go:build windows

package main

import (
	"github.com/hmmdlthf/trayspool/job"
	"github.com/hmmdlthf/trayspool/winspool"
)

// newSpooler returns the Windows print spooler and its printer drivers.
func newSpooler(string) (job.Spooler, func() (map[string]string, error), error) {
	s, err := winspool.New()
	if err != nil {
		return nil, nil, err
	}
	return s, s.Drivers, nil
}
