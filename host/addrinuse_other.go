//go:build !windows

package host

import (
	"errors"
	"syscall"
)

// addrInUse reports whether err is a listen error because the address is taken.
func addrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
