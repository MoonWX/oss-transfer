// Package mountguard protects a local endpoint from falling back to the
// filesystem under a missing shared mount. It is installed by the Agent
// before opening any transfer stores, including temporary-file recovery.
package mountguard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/MoonWX/oss-transfer/internal/state"
)

const Env = "OSS_TRANSFER_REQUIRED_MOUNTS"

var ErrUnavailable = errors.New("required shared filesystem is not mounted")

type rules map[string]string

var active atomic.Pointer[rules]

// Configure runs once at Agent startup. The database stores mount points
// and filesystem types only. Sources and mount options may contain secrets.
func Configure(db *state.Store) error {
	spec := os.Getenv(Env)
	extra := rules{}
	for _, s := range filepath.SplitList(spec) {
		point, kind, ok := strings.Cut(s, "=")
		if !ok || !filepath.IsAbs(point) || filepath.Clean(point) != point || point == "/" ||
			kind == "" || strings.ContainsAny(kind, "/ \t\r\n=") || extra[point] != "" {
			return errors.New("invalid OSS_TRANSFER_REQUIRED_MOUNTS: expected absolute-path=filesystem entries")
		}
		extra[point] = kind
	}
	pins, err := load(db, extra)
	if err != nil {
		return err
	}
	active.Store(&pins)
	return nil
}

func (r rules) match(path string) string {
	best := ""
	for point := range r {
		if len(point) > len(best) && (path == point || strings.HasPrefix(path, point+string(filepath.Separator))) {
			best = point
		}
	}
	return best
}

// OpenRoot verifies the pinned handle that will actually serve I/O. Checking
// a path and reopening it later would allow an unmount between those steps.
func OpenRoot(path string) (*os.Root, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	if p := active.Load(); p != nil && len(*p) != 0 {
		if err := verify(root, path, *p); err != nil {
			_ = root.Close()
			return nil, err
		}
	}
	return root, nil
}

// CheckPath also handles a missing destination. A write probe must never
// climb past a missing mount point and report success on the system disk.
func CheckPath(path string) error {
	p := active.Load()
	if p == nil || len(*p) == 0 {
		return nil
	}
	point := p.match(filepath.Clean(path))
	if point == "" {
		return nil
	}
	root, err := OpenRoot(point)
	if err != nil {
		return mountError(point)
	}
	return root.Close()
}

func mountError(point string) error {
	return &os.PathError{Op: "check mount", Path: point, Err: ErrUnavailable}
}

func MkdirAll(path string, mode os.FileMode) error {
	p := active.Load()
	if p == nil || len(*p) == 0 {
		return os.MkdirAll(path, mode)
	}
	if err := CheckPath(path); err != nil {
		return err
	}
	// Resolve the nearest existing parent once. This also protects aliases
	// that point into an unmounted share, even if more directories are
	// still to be created below that alias.
	clean := filepath.Clean(path)
	for parent := clean; ; parent = filepath.Dir(parent) {
		root, err := OpenRoot(parent)
		if err == nil {
			defer root.Close()
			if parent == clean {
				return nil
			}
			rel, err := filepath.Rel(parent, clean)
			if err != nil {
				return err
			}
			return root.MkdirAll(rel, mode)
		}
		if !errors.Is(err, os.ErrNotExist) || parent == filepath.Dir(parent) || p.match(parent) == parent {
			return err
		}
	}
}
