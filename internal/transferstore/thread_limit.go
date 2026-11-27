package transferstore

import (
	"path"
	"strconv"
	"strings"
)

// ConfigureFileCalls sizes the file gate from this process's thread limit
// (see FileCallsFor) and writes both to logf, with a warning when the limit is
// low enough to stop transfers.
func ConfigureFileCalls(logf func(format string, args ...any)) {
	configureFileCalls(ProcessThreadLimit(), logf)
}

func configureFileCalls(threads int, logf func(format string, args ...any)) {
	calls := FileCallsFor(threads)
	SetFileCalls(calls)
	if logf == nil {
		return
	}
	if threads > 0 {
		logf("Local file calls: at most %d at once, for a limit of %d threads on this process", calls, threads)
	} else {
		logf("Local file calls: at most %d at once; this process has no thread limit of its own", calls)
	}
	if threads > 0 && threads < 1024 {
		logf("Warning: this process may have only %d threads; raise the service's task limit (TasksMax, or the container's pids limit) to at least 1024", threads)
	}
}

// cgroupPidsMax reads a Linux process's limit on tasks (threads) from the
// pids.max of the cgroup /proc/self/cgroup names, through read: the pids
// controller's under cgroup v1, the unified hierarchy's under v2. It returns
// 0 when the limit cannot be read or is "max".
func cgroupPidsMax(procCgroup string, read func(file string) (string, error)) int {
	var file string
	for _, line := range strings.Split(procCgroup, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(fields) != 3 || !strings.HasPrefix(fields[2], "/") {
			continue
		}
		controllers, group := fields[1], fields[2]
		for _, controller := range strings.Split(controllers, ",") {
			if controller == "pids" {
				file = path.Join("/sys/fs/cgroup/pids", group, "pids.max")
			}
		}
		if fields[0] == "0" && controllers == "" && file == "" {
			file = path.Join("/sys/fs/cgroup", group, "pids.max")
		}
	}
	if file == "" {
		return 0
	}
	value, err := read(file)
	if err != nil {
		return 0
	}
	limit, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || limit < 1 {
		return 0 // "max": no limit.
	}
	return limit
}

// sysctlThreads reads a thread limit through a sysctl; 0 when it cannot.
func sysctlThreads(read func(name string) (uint32, error), name string) int {
	value, err := read(name)
	if err != nil || value == 0 || value > 1<<30 {
		return 0
	}
	return int(value)
}
