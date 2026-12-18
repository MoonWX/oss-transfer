package transferstore

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDirectorySyncFencesLateWritersAndIsolatesNamespaces(t *testing.T) {
	var g directorySyncs
	ns := LocalTempNamespace{ID: "id", ParentPath: "one", ParentIdentity: "old", DirectoryIdentity: "tmp"}
	_, first, lead := g.join(ns)
	if !lead {
		t.Fatal("first caller is not the leader")
	}
	prev, second, lead := g.join(ns)
	if prev != first || second == first || !lead {
		t.Fatal("late arrival joined a sync that may be in progress")
	}
	if prev, another, lead := g.join(ns); prev != first || second != another || lead {
		t.Fatal("concurrent late arrivals should share the next sync")
	}
	for _, different := range []LocalTempNamespace{
		{ID: "id", ParentPath: "one", ParentIdentity: "new", DirectoryIdentity: "tmp"},
		{ID: "id", ParentPath: "one", ParentIdentity: "old", DirectoryIdentity: "new"},
		{ID: "another", ParentPath: "one", ParentIdentity: "old", DirectoryIdentity: "tmp"},
	} {
		prev, other, lead := g.join(different)
		if !lead || prev != nil {
			t.Fatal("different directory or staging identity shared a sync")
		}
		g.finish(different, other, nil)
	}
	g.finish(ns, first, nil)
	<-first.done
	select {
	case <-second.done:
		t.Fatal("an earlier sync acknowledged a later rename")
	default:
	}
	prev, third, lead := g.join(ns)
	if prev != second || third == second || !lead {
		t.Fatal("a running batch was reused")
	}
	failure := errors.New("writeback failure")
	g.finish(ns, second, failure)
	for _, b := range []*directoryBatch{second, third} {
		<-b.done
		if b.err != failure {
			t.Fatal("writeback failure was lost")
		}
	}
	if len(g.active) != 0 {
		t.Fatal("completed directory retained")
	}
	if err := g.run(ns, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestDirectorySyncCoversEveryConcurrentPublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows flushes individual files")
	}
	var published, synced atomic.Int64
	var g directorySyncs
	var writers sync.WaitGroup
	ns := LocalTempNamespace{ID: "verified"}
	start := make(chan struct{})
	for range 128 {
		writers.Go(func() {
			<-start
			seq := published.Add(1)
			err := g.run(ns, func() error {
				boundary := published.Load()
				runtime.Gosched()
				synced.Store(boundary)
				return nil
			})
			if err != nil || synced.Load() < seq {
				t.Errorf("publication %d acknowledged before directory sync: %v", seq, err)
			}
		})
	}
	close(start)
	writers.Wait()
	if synced.Load() != 128 || len(g.active) != 0 {
		t.Fatalf("synced %d, active %d", synced.Load(), len(g.active))
	}
}

func TestDirectorySyncPanicUnblocksNextBatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows flushes individual files")
	}
	ns := LocalTempNamespace{ID: "verified"}
	var g directorySyncs
	started := make(chan struct{})
	allow := make(chan struct{})
	panicValue := make(chan any, 1)
	go func() {
		defer func() { panicValue <- recover() }()
		_ = g.run(ns, func() error {
			close(started)
			<-allow
			panic("io hook")
		})
	}()
	<-started
	prev, pending, lead := g.join(ns)
	close(allow)
	if !lead || prev == nil || <-panicValue != "io hook" {
		t.Fatal("hook not reached")
	}
	<-pending.done
	if !errors.Is(pending.err, errDirectorySyncInterrupted) || len(g.active) != 0 {
		t.Fatalf("pending after interrupted sync: %v", pending.err)
	}
}

func TestDirectorySyncNeverSharesUnverifiedOrNamedFlushes(t *testing.T) {
	var g directorySyncs
	ns := LocalTempNamespace{}
	if runtime.GOOS == "windows" {
		ns.ID = "verified"
	}
	// A nested flush for another file must run independently in these cases.
	sentinel := errors.New("second flush")
	err := g.run(ns, func() error {
		return g.run(ns, func() error { return sentinel })
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
}
