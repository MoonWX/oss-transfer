package agentservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type namespaceWait struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (w *namespaceWait) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

// Both different directories must reach the one durable writer even while
// that writer is blocked. A failed transaction must release neither caller
// to start writing payload bytes, even if its context was since cancelled.
func TestNamespaceRegistrationRollback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry, db := openTempRegistry(t, filepath.Join(t.TempDir(), "agent.db"))
	if _, err := registry.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	unblock := holdRecoveryWriter(t, registry)
	defer unblock()
	roots := []string{t.TempDir(), t.TempDir()}
	results := make(chan error, len(roots))
	for _, root := range roots {
		parent, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			defer parent.Close()
			_, err := registry.PrepareNamespace(ctx, parent, root)
			results <- err
		}()
	}
	waitRecoveryQueue(t, registry, len(roots))
	// A second caller for the same directory has not made any changes.
	// Unlike the two queued owners it can cancel without waiting for disk.
	parent, err := os.OpenRoot(roots[0])
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	wait := &namespaceWait{Context: ctx, waiting: make(chan struct{})}
	second := make(chan error, 1)
	go func() {
		_, err := registry.PrepareNamespace(wait, parent, roots[0])
		second <- err
	}()
	<-wait.waiting
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatal("caller waiting for creation did not cancel", err)
	}
	injected := errors.New("namespace rollback")
	rejected := recoveryMutation{apply: func(*state.Tx) error { return injected }, done: make(chan error, 1)}
	registry.queue <- rejected
	unblock()
	if err := <-rejected.done; !errors.Is(err, injected) {
		t.Fatal("expected batch rollback", err)
	}
	for range roots {
		if err := <-results; !errors.Is(err, injected) {
			t.Fatal("returned before registration rollback", err)
		}
	}
	for _, root := range roots {
		if len(stagingDirectories(t, root)) != 0 {
			t.Fatal("unregistered directory left behind")
		}
	}
	if err := db.View(func(tx *state.Tx) error {
		return tx.ScanKeys(localTempNamespacesBucket, "", "", 1, func(string, int64) error {
			return errors.New("rolled back record persisted")
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSweepRetiresOnlyRemovedIdentity(t *testing.T) {
	ctx := context.Background()
	registry, db := openTempRegistry(t, filepath.Join(t.TempDir(), "agent.db"))
	if _, err := registry.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	parent, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	old, err := registry.PrepareNamespace(ctx, parent, root)
	if err != nil {
		t.Fatal(err)
	}
	registry.ReleaseNamespace(old)
	key := namespaceKey(root)
	removed, done, err := registry.sweepNamespace(ctx, key)
	if err != nil || !done || removed != old {
		t.Fatalf("remove old directory: %v, %v", done, err)
	}
	// Another writer registers a new directory before the delete batch flushes.
	current, err := registry.PrepareNamespace(ctx, parent, root)
	if err != nil || current.ID == old.ID {
		t.Fatal("replacement not registered", err)
	}
	if err := registry.forgetNamespaces([]transferstore.LocalTempNamespace{removed}); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		var got transferstore.LocalTempNamespace
		found, err := tx.Get(localTempNamespacesBucket, key, &got)
		if !found || got != current {
			t.Fatal("delayed cleanup lost the new directory registration")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	registry.ReleaseNamespace(current)
	if n, err := registry.SweepNamespaces(ctx); n != 1 || err != nil {
		t.Fatalf("replacement cleanup: %d, %v", n, err)
	}
}

func TestRecoverBetweenNamespaceRemovalAndJournalCommit(t *testing.T) {
	for _, mode := range []string{"original", "after-marker-unlink", "replacement", "unmounted"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			registry, db := openTempRegistry(t, filepath.Join(t.TempDir(), "agent.db"))
			if _, err := registry.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(t.TempDir(), "parent")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			parent, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			old, err := registry.PrepareNamespace(ctx, parent, root)
			parent.Close()
			if err != nil {
				t.Fatal(err)
			}
			registry.ReleaseNamespace(old)
			if mode == "after-marker-unlink" {
				if err := os.Remove(filepath.Join(root, old.Name, ".oss-transfer-namespace")); err != nil {
					t.Fatal(err)
				}
			} else if gone, err := transferstore.RemoveEmptyLocalTempNamespace(ctx, old); err != nil || !gone {
				t.Fatalf("fixture removal: %t, %v", gone, err)
			}
			registry.Close()
			retain := mode == "replacement" || mode == "unmounted"
			if retain {
				if err := os.Rename(root, root+"-old"); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "replacement" {
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			next, err := NewLocalTempRegistry(db)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			report, err := next.Recover(ctx)
			if err != nil || (len(report.Retained) != 0) != retain {
				t.Fatalf("recovery report: %+v, %v", report, err)
			}
			if err := db.View(func(tx *state.Tx) error {
				var got transferstore.LocalTempNamespace
				found, err := tx.Get(localTempNamespacesBucket, namespaceKey(root), &got)
				if found != retain || found && got != old {
					t.Fatalf("unexpected journal after recovery, found=%t", found)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if mode == "after-marker-unlink" {
				if _, err := os.Stat(filepath.Join(root, old.Name)); !os.IsNotExist(err) {
					t.Fatal("partial cleanup was not finished", err)
				}
				local, err := transferstore.NewLocal(root)
				if err != nil {
					t.Fatal(err)
				}
				defer local.Close()
				local.SetTempRegistry(next)
				res, err := local.Write(ctx, "new-file", strings.NewReader("file"), transferstore.WriteOptions{Size: 4})
				if err != nil || !res.Committed {
					t.Fatal("write after interrupted cleanup", err)
				}
				if b, err := os.ReadFile(filepath.Join(root, "new-file")); err != nil || string(b) != "file" {
					t.Fatal("incorrect file after recovery", err)
				}
			}
		})
	}
}

func TestConcurrentNamespaceWritersAndSweeps(t *testing.T) {
	ctx := context.Background()
	registry, _ := openTempRegistry(t, filepath.Join(t.TempDir(), "agent.db"))
	if _, err := registry.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	local, err := transferstore.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	local.SetTempRegistry(registry)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, name := range []string{"a/1", "b/1", "a/2", "b/2", "c/1", "a/3"} {
		wg.Go(func() {
			<-start
			res, err := local.Write(ctx, name, strings.NewReader(name), transferstore.WriteOptions{Size: int64(len(name))})
			if err != nil || !res.Committed {
				t.Errorf("write %s: %v", name, err)
				return
			}
			if _, err := registry.SweepNamespaces(ctx); err != nil {
				t.Error(err)
			}
			if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != name {
				t.Errorf("unexpected content for %s: %v", name, err)
			}
		})
	}
	close(start)
	wg.Wait()
	if _, err := registry.SweepNamespaces(ctx); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"a", "b", "c"} {
		if len(stagingDirectories(t, filepath.Join(root, dir))) != 0 {
			t.Fatalf("staging directory leaked in %s", dir)
		}
	}
}

func TestSweepRevisitsCancelledAndNonemptyNamespaces(t *testing.T) {
	for _, mode := range []string{"cancelled", "nonempty"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			registry, _ := openTempRegistry(t, filepath.Join(t.TempDir(), "agent.db"))
			if _, err := registry.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			parent, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			ns, err := registry.PrepareNamespace(ctx, parent, root)
			if err != nil {
				t.Fatal(err)
			}
			registry.ReleaseNamespace(ns)
			if mode == "cancelled" {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				if n, err := registry.SweepNamespaces(cancelled); n != 0 || !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled sweep: %d, %v", n, err)
				}
			} else {
				name := filepath.Join(root, ns.Name, "keep.bin")
				if err := os.WriteFile(name, []byte("unrelated"), 0600); err != nil {
					t.Fatal(err)
				}
				if n, err := registry.SweepNamespaces(ctx); n != 0 || err != nil {
					t.Fatalf("nonempty sweep: %d, %v", n, err)
				}
				if got, err := os.ReadFile(name); err != nil || string(got) != "unrelated" {
					t.Fatal("file in a retained namespace changed", err)
				}
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := registry.SweepNamespaces(ctx); n != 1 || err != nil {
				t.Fatalf("retry without another writer: %d, %v", n, err)
			}
			if len(stagingDirectories(t, root)) != 0 {
				t.Fatal("staging directory was left behind")
			}
		})
	}
}

func stagingDirectories(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".oss-transfer-staging-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// A finished download leaves no staging directory beside its files, while a
// staging directory in use is kept.
func TestIdleStagingNamespacesAreRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	registry, db := openTempRegistry(t, path)
	if _, err := registry.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	local, err := transferstore.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	local.SetTempRegistry(registry)
	for _, key := range []string{"medium/a.bin", "medium/b.bin", "top.bin"} {
		if result, err := local.Write(context.Background(), key, strings.NewReader("value"), transferstore.WriteOptions{Size: 5, Overwrite: true}); err != nil || !result.Committed {
			t.Fatalf("write %s: %+v %v", key, result, err)
		}
	}
	if len(stagingDirectories(t, filepath.Join(root, "medium"))) != 1 || len(stagingDirectories(t, root)) != 1 {
		t.Fatal("fixture did not stage through namespaces")
	}
	// A writer still holding a namespace keeps it.
	held, err := os.OpenRoot(filepath.Join(root, "medium"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	namespace, err := registry.PrepareNamespace(context.Background(), held, filepath.Join(root, "medium"))
	if err != nil {
		t.Fatal(err)
	}
	if removed, err := registry.SweepNamespaces(context.Background()); err != nil || removed != 1 {
		t.Fatalf("sweep with one namespace in use: %d %v", removed, err)
	}
	if len(stagingDirectories(t, filepath.Join(root, "medium"))) != 1 || len(stagingDirectories(t, root)) != 0 {
		t.Fatal("sweep removed a namespace in use or kept an idle one")
	}
	registry.ReleaseNamespace(namespace)
	if removed, err := registry.SweepNamespaces(context.Background()); err != nil || removed != 1 || len(stagingDirectories(t, filepath.Join(root, "medium"))) != 0 {
		t.Fatalf("released namespace was not removed: %d %v", removed, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "medium", "a.bin")); err != nil || string(data) != "value" {
		t.Fatalf("downloaded file changed: %q %v", data, err)
	}
	count := 0
	if err := db.View(func(tx *state.Tx) error {
		return tx.ScanKeys(localTempNamespacesBucket, "", "", 100, func(string, int64) error { count++; return nil })
	}); err != nil || count != 0 {
		t.Fatalf("namespace records kept: %d %v", count, err)
	}
	// Later writes stage through a fresh namespace.
	if result, err := local.Write(context.Background(), "medium/c.bin", strings.NewReader("value"), transferstore.WriteOptions{Size: 5, Overwrite: true}); err != nil || !result.Committed {
		t.Fatalf("write after sweep: %+v %v", result, err)
	}
}

// Staging directories left by an older Agent or a crash are removed at the
// next start once they hold nothing to recover.
func TestRecoveryRemovesEmptyStagingNamespaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	registry, db := openTempRegistry(t, path)
	if _, err := registry.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	local, err := transferstore.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	local.SetTempRegistry(registry)
	if _, err := local.Write(context.Background(), "dir/file", strings.NewReader("value"), transferstore.WriteOptions{Size: 5, Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	local.Close()
	if len(stagingDirectories(t, filepath.Join(root, "dir"))) != 1 {
		t.Fatal("fixture did not stage through a namespace")
	}
	registry.Close()
	restarted, err := NewLocalTempRegistry(db)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if report, err := restarted.Recover(context.Background()); err != nil || len(report.Retained) != 0 {
		t.Fatalf("recovery: %+v %v", report, err)
	}
	if len(stagingDirectories(t, filepath.Join(root, "dir"))) != 0 {
		t.Fatal("recovery kept an empty staging directory")
	}
}
