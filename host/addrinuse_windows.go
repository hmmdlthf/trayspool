//go:build windows

package host

import (
	"errors"
	"syscall"
)

const (
	wsaEACCES     syscall.Errno = 10013 // the port is reserved, for example by Hyper-V
	wsaEADDRINUSE syscall.Errno = 10048
)

// addrInUse reports whether err is a listen error because the address is taken or reserved.
func addrInUse(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == wsaEADDRINUSE || errno == wsaEACCES)
}
