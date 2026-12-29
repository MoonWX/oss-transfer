//go:build linux

package mountguard

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func use(t *testing.T, pins rules) {
	t.Helper()
	old := active.Swap(&policy{rules: pins})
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
	pins, err := merge(db, map[string]entry{"92": {point, "jdufs", "/"}, "94": {"/etc/other", "ext4", "/"}}, nil)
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
	pins, err = merge(db, map[string]entry{"92": {point, "nfs4", "/"}}, nil)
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
	if len(table) != 1 || table["11"] != (entry{"/mnt/share one", "jdufs", "/"}) {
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

func TestDiskPinPersistsAcrossRestartAndAllowsOriginalMount(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "agent.db")
	original := entry{"/mnt/disk", "ext4", "/some directory"}
	other := entry{original.point, original.kind, "/other"}
	id := [2]int32{-100, 34}
	for attempt := range 2 {
		db, err := state.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		p := &policy{db: db, volumes: make(map[string]string)}
		if p.acceptDisk(original, [2]int32{}) {
			t.Fatal("accepted missing identity")
		}
		if attempt == 0 && !p.acceptDisk(original, id) {
			t.Fatal("cannot enroll original disk")
		}
		if p.acceptDisk(original, [2]int32{-100, 35}) || p.acceptDisk(other, id) {
			t.Fatal("accepted other disk or bind root", attempt)
		}
		if !p.acceptDisk(original, id) {
			t.Fatal("lost original after mismatch", attempt)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if p.acceptDisk(entry{"/mnt/extra", "ext4", "/"}, id) {
			t.Fatal("allowed first use without durable identity")
		}
	}
}

func TestDiskPinConcurrentFirstUse(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &policy{db: db, volumes: make(map[string]string)}
	e := entry{"/mnt/disk", "ext4", "/"}
	var wg sync.WaitGroup
	var accepted [2]atomic.Int32
	for i := range 64 {
		wg.Go(func() {
			k := i % 2
			if p.acceptDisk(e, [2]int32{7, int32(k)}) {
				accepted[k].Add(1)
			}
		})
	}
	wg.Wait()
	a, b := accepted[0].Load(), accepted[1].Load()
	if a+b != 32 || a*b != 0 {
		t.Fatalf("expected exactly one winning disk, got %d, %d", a, b)
	}
}

func TestDiskPinInvalidRecordIsNotReplaced(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e := entry{"/mnt/disk", "ext4", "/"}
	if err := db.Update(func(tx *state.Tx) error {
		return tx.Put("agent-mount-identities", e.point, 10)
	}); err != nil {
		t.Fatal(err)
	}
	p := &policy{db: db, volumes: make(map[string]string)}
	if p.acceptDisk(e, [2]int32{10, 20}) {
		t.Fatal("overwrote an unreadable disk pin")
	}
	for _, kind := range []string{"jdufs", "nfs4", "tmpfs", "proc", "cifs"} {
		if diskIdentity(kind) {
			t.Fatal("must not pin network or volatile filesystem IDs", kind)
		}
	}
}
