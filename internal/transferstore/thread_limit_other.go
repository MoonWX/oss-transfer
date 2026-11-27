//go:build !linux && !darwin && !freebsd

package transferstore

// ProcessThreadLimit reports 0: this system gives a process no thread limit
// of its own that the Agent reads.
func ProcessThreadLimit() int { return 0 }
