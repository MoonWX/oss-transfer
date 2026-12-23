//go:build linux

package mountguard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func use(t *testing.T, pins rules) {
	t.Helper()
	old := active.Swap(&pins)
	t.Cleanup(func() { active.Store(old) })
}

func TestLinuxMountGuardRejectsUnderlayAfterRestart(t *testing.T) {
	dir := t.TempDir()
	point := filepath.Join(dir, "shared")
	if err := os.Mkdir(point, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent.db")
	db, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pins, err := merge(db, map[string]entry{"92": {point, "jdufs"}, "94": {"/etc/other", "ext4"}}, nil)
	if err != nil || len(pins) != 1 || pins[point] != "jdufs" {
		t.Fatal(pins, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pins, err = merge(db, map[string]entry{"92": {point, "nfs4"}}, nil)
	if err != nil || pins[point] != "jdufs" {
		t.Fatal("silently changed filesystem", pins, err)
	}
	use(t, pins)
	if _, err := OpenRoot(point); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err := CheckPath(filepath.Join(point, "nested")); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(point, "new", "sub"), 0750); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(point, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenRoot(alias); !errors.Is(err, ErrUnavailable) {
		t.Fatal("alias", err)
	}
	if err := MkdirAll(filepath.Join(alias, "nested"), 0750); !errors.Is(err, ErrUnavailable) {
		t.Fatal("alias creation", err)
	}
	if err := MkdirAll(point+"-archive", 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(point); err != nil {
		t.Fatal("unexpected writes to underlay", err)
	}
	if err := MkdirAll(point, 0750); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := os.Stat(point); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created missing mount", err)
	}
}

func TestLinuxMountGuardUsesRealPinnedHandle(t *testing.T) {
	use(t, rules{"/proc": "proc"})
	f, err := OpenRoot("/proc/self")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	use(t, rules{"/proc": "nfs"})
	if _, err := OpenRoot("/proc/self"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	table := mountTable([]byte("11 12 0:61 / /mnt/share\\040one ro shared:42 - jdufs dev rw,credential=private\n"))
	if len(table) != 1 || table["11"] != (entry{"/mnt/share one", "jdufs"}) {
		t.Fatal(table)
	}
}

func TestLinuxMountGuardManualFirstStartAndInvalidConfig(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	use(t, nil)
	point := filepath.Join(t.TempDir(), "unmounted")
	t.Setenv(Env, point+"=jdufs:/mnt/example-nfs=nfs4")
	if err := Configure(db); err != nil {
		t.Fatal(err)
	}
	if err := CheckPath(filepath.Join(point, "missing")); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	for _, bad := range []string{"relative=nfs", "/mnt/jpfs/../disk=jdufs", "/=jdufs", "/mnt/a=cifs:/mnt/a=nfs", "/mnt/disk="} {
		t.Setenv(Env, bad)
		if err := Configure(db); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
