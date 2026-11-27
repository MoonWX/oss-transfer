package transferstore

import "os"

// ProcessThreadLimit reports how many threads this process may have, from
// its cgroup's pids.max (a systemd TasksMax, or a container's pids limit),
// or 0 when that is unknown or unlimited.
func ProcessThreadLimit() int {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return 0
	}
	return cgroupPidsMax(string(data), func(file string) (string, error) {
		value, err := os.ReadFile(file)
		return string(value), err
	})
}
