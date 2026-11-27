package nodecontrol

import "fmt"

// Concurrent objects hold file descriptors. Each object holds up to four open
// ones (for a LOCAL destination a source connection, its temporary file and
// two directory handles; between object stores two connections; a spooled
// upload part three), and each object slot keeps up to two idle connections:
// after work moves to another endpoint, the old endpoint's idle connections
// close only on their idle timeout. FileReserve more serve the database, the
// logs, the connection to the Master and scans. A node runs more than
// LegacyObjectLimit objects at once only within this budget; up to that
// limit, which Agents before 4.1.50 kept, every setting stays allowed.
const (
	FilesPerObject    = 6
	FileReserve       = 1024
	LegacyObjectLimit = 1024
	MaxObjects        = 256 * 64
)

// ErrOpenFiles rejects a concurrency setting above what the node's open-file
// limit allows.
var ErrOpenFiles = fmt.Errorf("%w: this node's open-file limit is too low for this many concurrent objects", ErrInvalid)

// AllowedObjects is how many objects may move at once under an open-file
// limit of files descriptors; 0 means a system without such a limit.
func AllowedObjects(files uint64) int {
	if files == 0 {
		return MaxObjects
	}
	if files <= FileReserve {
		return 0
	}
	return int(min(MaxObjects, (files-FileReserve)/FilesPerObject))
}

// IdleConnections is the shared pool of idle connections kept for objects
// moving at once: two per object, from 2048 to 32768.
func IdleConnections(objects int) int { return min(32768, max(2048, 2*objects)) }

// EffectiveConcurrency is the concurrency a node runs for a saved one whose
// product exceeds allowed objects: the child concurrency kept (or lowered to
// allowed when it alone exceeds it) and the objects per child that fit.
// reduced reports a change.
func EffectiveConcurrency(saved ConcurrencyConfig, allowed int) (effective ConcurrencyConfig, reduced bool) {
	if allowed < 1 || saved.MaxConcurrentChildren*saved.ObjectsPerChild <= allowed {
		return saved, false
	}
	effective.MaxConcurrentChildren = min(saved.MaxConcurrentChildren, allowed)
	effective.ObjectsPerChild = max(1, allowed/effective.MaxConcurrentChildren)
	return effective, true
}

// processFiles is the descriptors a process may open where the kernel also
// bounds a process separately (perProcess, macOS and FreeBSD
// kern.maxfilesperproc): the lower of the two, when that bound is known.
func processFiles(soft uint64, perProcess uint32, err error) uint64 {
	if err != nil || perProcess == 0 {
		return soft
	}
	return min(soft, uint64(perProcess))
}
