//go:build !windows

package main

import (
	"path/filepath"

	"github.com/hmmdlthf/trayspool/job"
)

// newSpooler returns the dev mode's spooler: it writes every print to <dataDir>/out and offers
// the printers Office and Receipt. There are no drivers to report.
func newSpooler(dataDir string) (job.Spooler, func() (map[string]string, error), error) {
	return &job.FileSpooler{Dir: filepath.Join(dataDir, "out"), Names: []string{"Office", "Receipt"}}, nil, nil
}
