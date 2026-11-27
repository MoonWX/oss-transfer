//go:build !windows && !darwin && !freebsd

package nodecontrol

import "syscall"

// OpenFileLimit is the descriptors this process may open: its soft
// RLIMIT_NOFILE, which Go raised to the hard limit when it started.
func OpenFileLimit() uint64 {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return 0
	}
	return uint64(limit.Cur)
}
