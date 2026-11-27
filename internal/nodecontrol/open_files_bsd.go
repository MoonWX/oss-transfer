//go:build darwin || freebsd

package nodecontrol

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// OpenFileLimit is the descriptors this process may open: the lower of its
// soft RLIMIT_NOFILE and kern.maxfilesperproc, both of which the kernel
// enforces.
func OpenFileLimit() uint64 {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return 0
	}
	perProcess, err := unix.SysctlUint32("kern.maxfilesperproc")
	return processFiles(uint64(limit.Cur), perProcess, err)
}
