package transferstore

import "golang.org/x/sys/unix"

// ProcessThreadLimit reports how many threads a macOS process may have
// (kern.num_taskthreads), or 0 when that is unknown.
func ProcessThreadLimit() int {
	return sysctlThreads(unix.SysctlUint32, "kern.num_taskthreads")
}
