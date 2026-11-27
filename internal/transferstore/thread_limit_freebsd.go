package transferstore

import "golang.org/x/sys/unix"

// ProcessThreadLimit reports how many threads a FreeBSD process may have
// (kern.threads.max_threads_per_proc), or 0 when that is unknown.
func ProcessThreadLimit() int {
	return sysctlThreads(unix.SysctlUint32, "kern.threads.max_threads_per_proc")
}
