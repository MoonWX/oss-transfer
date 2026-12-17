package state

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"
)

// A writer deliberately bypassing Store.Close models the file state left on
// disk by an abrupt exit after a successful commit. No tests depend on elapsed
// time, block-device statistics or the physical allocation of the file.
func TestDeferredFreelistReopen(t *testing.T) {
	for _, clean := range []bool{true, false} {
		for _, nextDeferred := range []bool{true, false} {
			t.Run(fmt.Sprintf("clean=%t/nextDeferred=%t", clean, nextDeferred), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "agent.db")
				db, err := OpenRuntime(path, true)
				if err != nil {
					t.Fatal(err)
				}
				if db.db.NoSync || !db.db.NoFreelistSync {
					t.Fatal("data page durability or index setting")
				}
				if err := db.ClaimRole("agent"); err != nil {
					t.Fatal(err)
				}
				for i := range 20 {
					if err := db.Update(func(tx *Tx) error { return tx.Put("objects", fmt.Sprint(i), i) }); err != nil {
						t.Fatal(err)
					}
				}
				if err := db.Update(func(tx *Tx) error { return tx.Delete("objects", "2") }); err != nil {
					t.Fatal(err)
				}
				if clean {
					if err := db.Close(); err != nil {
						t.Fatal(err)
					}
					if db.db.NoFreelistSync {
						t.Fatal("shutdown did not persist the freelist")
					}
					if err := db.Close(); err != nil {
						t.Fatal(err)
					}
				} else if err := db.db.Close(); err != nil {
					t.Fatal(err)
				}
				next, err := OpenRuntime(path, nextDeferred)
				if err != nil {
					t.Fatal(err)
				}
				defer next.Close()
				if err := next.ClaimRole("agent"); err != nil {
					t.Fatal(err)
				}
				if err := next.View(func(tx *Tx) error {
					for i := range 20 {
						var v int
						ok, err := tx.Get("objects", fmt.Sprint(i), &v)
						if err != nil {
							return err
						}
						if ok != (i != 2) || ok && v != i {
							return fmt.Errorf("wrong object %d after restart", i)
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if err := next.db.View(func(tx *bolt.Tx) error {
					var problems []error
					for e := range tx.Check() {
						problems = append(problems, e)
					}
					return errors.Join(problems...)
				}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
func TestDeferredFreelistAvoidsRepeatedIndexWrites(t *testing.T) {
	measure := func(deferIndex bool) int64 {
		db, err := OpenRuntime(filepath.Join(t.TempDir(), "master.db"), deferIndex)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.ClaimRole("master"); err != nil {
			t.Fatal(err)
		}
		if err := db.db.Update(func(tx *bolt.Tx) error {
			bucket, err := tx.CreateBucket([]byte("old"))
			if err != nil {
				return err
			}
			return bucket.Put([]byte("a"), make([]byte, 4<<20))
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket([]byte("old")) }); err != nil {
			t.Fatal(err)
		}
		update := func(i int) {
			if err := db.Update(func(tx *Tx) error { return tx.Put("current", "count", i) }); err != nil {
				t.Fatal(err)
			}
		}
		update(0)
		before := db.db.Stats()
		for i := 1; i <= 16; i++ {
			update(i)
		}
		after := db.db.Stats()
		return after.TxStats.GetPageAlloc() - before.TxStats.GetPageAlloc()
	}
	if base, reduced := measure(false), measure(true); base-reduced < 16*int64(os.Getpagesize()) {
		t.Fatalf("expected to save at least a page per commit; base %d deferred %d", base, reduced)
	}
}

// The subprocess exits inside an uncommitted write transaction, leaving both
// the deferred freelist and a pending write to recover without Store.Close.
func TestDeferredFreelistAbruptExit(t *testing.T) {
	const flag = "OSS_TRANSFER_TEST_FREELIST_EXIT"
	if os.Getenv(flag) == "1" {
		db, err := OpenRuntime("state.db", true)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.ClaimRole("agent"); err != nil {
			t.Fatal(err)
		}
		for n := 1; n <= 8; n++ {
			if err := db.Update(func(tx *Tx) error {
				if err := tx.Put("history", "latest", n); err != nil {
					return err
				}
				return tx.Put("history", "replaced", make([]byte, n*65536))
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Update(func(tx *Tx) error {
			if err := tx.Put("history", "latest", 9); err != nil {
				return err
			}
			if err := tx.Delete("history", "replaced"); err != nil {
				return err
			}
			os.Exit(91)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		t.Fatal("expected exit")
	}
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), exe, "-test.run=^TestDeferredFreelistAbruptExit$")
	child.Dir = dir
	child.Env = append(os.Environ(), flag+"=1")
	out, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 91 {
		t.Fatalf("helper: %v, %s", err, out)
	}
	db, err := OpenRuntime(filepath.Join(dir, "state.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ClaimRole("agent"); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *Tx) error {
		var version int
		var value []byte
		if ok, err := tx.Get("history", "latest", &version); err != nil || !ok || version != 8 {
			return fmt.Errorf("recovered version %d (%v)", version, err)
		}
		if ok, err := tx.Get("history", "replaced", &value); err != nil || !ok || len(value) != 8*65536 {
			return fmt.Errorf("recovered bytes %d (%v)", len(value), err)
		}
		return tx.Put("history", "reallocated", make([]byte, 524288))
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.db.View(func(tx *bolt.Tx) error {
		var problems []error
		for e := range tx.Check() {
			problems = append(problems, e)
		}
		return errors.Join(problems...)
	}); err != nil {
		t.Fatal(err)
	}
}
