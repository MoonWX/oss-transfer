package execution

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// A queued enter has registered its waiter by the time it selects on Done.
// Waiting for this signal avoids sleeps and makes admission order observable.
type queueSignal struct {
	context.Context
	once    sync.Once
	waiting func()
}

func (c *queueSignal) Done() <-chan struct{} {
	c.once.Do(c.waiting)
	return c.Context.Done()
}

type heldFinalization struct {
	transferstore.Store
	queued, admitted chan string
	allow            chan struct{}
}

func (*heldFinalization) ReportsProgress() bool { return true }
func (s *heldFinalization) Write(ctx context.Context, key string, src io.Reader, options transferstore.WriteOptions) (transferstore.WriteResult, error) {
	enter := options.BeforeFinalize
	options.BeforeFinalize = func(ctx context.Context) error {
		if err := enter(&queueSignal{Context: ctx, waiting: func() { s.queued <- key }}); err != nil {
			return err
		}
		s.admitted <- key
		select {
		case <-s.allow:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.Store.Write(ctx, key, src, options)
}

func TestFinalizationHandsOffWithoutEarlySuccess(t *testing.T) {
	for _, stop := range []bool{false, true} {
		name := "complete"
		if stop {
			name = "stop"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 3) // The first object is empty.
			gate := &heldFinalization{queued: make(chan string, 3), admitted: make(chan string, 3), allow: make(chan struct{})}
			f.startEngine(StoreFactoryFunc(func(ctx context.Context, j Job) (transferstore.Store, transferstore.Store, error) {
				src, dst, err := f.factory().Open(ctx, j)
				gate.Store = dst
				return src, gate, err
			}), Options{MaxConcurrentJobs: 1, WorkersPerJob: 1, FinalizationConcurrency: 1})
			f.acceptStart()
			if <-gate.admitted != f.job.Items[0].DestinationKey || <-gate.queued != f.job.Items[1].DestinationKey {
				t.Fatal("confirmation did not release the transfer slot")
			}
			// The waiting object still owns the only transfer slot.
			if s := f.engine.Finalizations(); s.Active != 1 || s.Waiting != 1 || f.engine.IdleObjectSlots() != 0 {
				t.Fatal(s)
			}
			if err := f.engine.SetFinalizationConcurrency(2); err != nil {
				t.Fatal(err)
			}
			if <-gate.admitted != f.job.Items[1].DestinationKey || <-gate.queued != f.job.Items[2].DestinationKey {
				t.Fatal("raising the limit did not drain the waiter")
			}
			if err := f.engine.SetFinalizationConcurrency(1); err != nil {
				t.Fatal(err)
			}
			if s := f.engine.Finalizations(); s.Active != 2 || s.Waiting != 1 || s.Limit != 1 {
				t.Fatal(s)
			}
			progress, items, ok := f.engine.ProgressObjects(f.job.ParentID, f.job.Generation, f.job.ChildID)
			if !ok || len(items) != 3 || progress.Stages != (StageCounts{Finalizing: 2, Waiting: 1}) || progress.SucceededBytes != 0 || items[2].Phase != PhaseWaitFinalize {
				t.Fatalf("pending work: %+v, %+v", progress, items)
			}
			for i, item := range f.job.Items {
				if items[i].Stage != "FINALIZING" || items[i].TransferredBytes != item.Source.Size {
					t.Fatal(items[i])
				}
				if _, err := os.Stat(filepath.Join(f.dst, item.DestinationKey)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("published before confirmation: %v", err)
				}
			}
			before, err := f.repo.Get(bg, f.job.ChildID)
			if err != nil || before.Counters.Succeeded != 0 || before.Timings.Writes != 0 {
				t.Fatalf("early credit: %+v, %v", before, err)
			}
			if stop {
				if err := f.engine.Stop(bg, f.job.ChildID, f.job.Generation); err != nil {
					t.Fatal(err)
				}
			} else {
				close(gate.allow)
			}
			after := f.wait()
			if stop {
				if after.Status != Stopped || after.Counters.Succeeded != 0 || after.Timings.Writes != 0 {
					t.Fatal(after)
				}
				if files, err := os.ReadDir(filepath.Join(f.dst, "copied")); err != nil || len(files) != 0 {
					t.Fatalf("leftovers: %v (%v)", files, err)
				}
			} else {
				if after.Status != Completed || after.Counters.Succeeded != 3 || after.Timings.Writes != 3 || after.Timings.Confirmations != 3 || after.Timings.FileSyncMicros > after.Timings.FinalizeMicros {
					t.Fatal(after)
				}
				f.assertFiles()
			}
			if status := f.engine.Finalizations(); status.Active != 0 || status.Waiting != 0 || f.engine.IdleObjectSlots() != 1 {
				t.Fatalf("leaked capacity: %+v", status)
			}
		})
	}
}

func TestFinalizationFIFOAndCancellationAcrossChildren(t *testing.T) {
	f := newFixture(t, 1)
	f.startEngine(nil, Options{MaxConcurrentJobs: 4, WorkersPerJob: 1, FinalizationConcurrency: 1})
	e := f.engine
	start := func() *objectSlot {
		attempt := &activeAttempt{objectsChanged: make(chan struct{})}
		if err := e.acquireObject(bg, attempt); err != nil {
			t.Fatal(err)
		}
		return &objectSlot{engine: e, attempt: attempt}
	}
	first := start()
	if err := first.enter(bg); err != nil {
		t.Fatal(err)
	}
	enqueue := func(ctx context.Context) (*objectSlot, <-chan error) {
		s := start()
		waiting := make(chan struct{})
		done := make(chan error, 1)
		go func() { done <- s.enter(&queueSignal{Context: ctx, waiting: func() { close(waiting) }}) }()
		<-waiting
		return s, done
	}
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	next, n := enqueue(bg)
	middle, m := enqueue(ctx)
	last, l := enqueue(bg)
	cancel()
	if err := <-m; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	middle.release()
	if s := e.Finalizations(); s.Active != 1 || s.Waiting != 2 {
		t.Fatal(s)
	}
	first.release()
	if err := <-n; err != nil {
		t.Fatal(err)
	}
	if s := e.Finalizations(); s.Active != 1 || s.Waiting != 1 {
		t.Fatal(s)
	}
	next.release()
	if err := <-l; err != nil {
		t.Fatal(err)
	}
	last.release()
	if s := e.Finalizations(); s.Active != 0 || s.Waiting != 0 || e.IdleObjectSlots() != 4 {
		t.Fatal(s)
	}
}

// A cancellation can race a grant after ownership has moved but before the
// waiter wakes. Both outcomes must return exactly one permit to the engine.
func TestFinalizationCancellationRacingHandoff(t *testing.T) {
	f := newFixture(t, 1)
	f.startEngine(nil, Options{MaxConcurrentJobs: 1, WorkersPerJob: 1, FinalizationConcurrency: 1})
	e := f.engine
	attempt := &activeAttempt{objectsChanged: make(chan struct{})}
	for range 64 {
		if err := e.acquireObject(bg, attempt); err != nil {
			t.Fatal(err)
		}
		owner := objectSlot{engine: e, attempt: attempt}
		if err := owner.enter(bg); err != nil {
			t.Fatal(err)
		}
		if err := e.acquireObject(bg, attempt); err != nil {
			t.Fatal(err)
		}
		next := objectSlot{engine: e, attempt: attempt}
		queued, cancelled := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		ctx, cancel := context.WithCancel(bg)
		go func() {
			done <- next.enter(&queueSignal{Context: ctx, waiting: func() { close(queued) }})
		}()
		<-queued
		go func() { cancel(); close(cancelled) }()
		owner.release()
		err := <-done
		<-cancelled
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		next.release()
		if status := e.Finalizations(); status.Waiting != 0 || status.Active != 0 || e.activeObjects.Load() != 0 || attempt.objects != 0 {
			t.Fatalf("unbalanced counters after cancellation: %+v", status)
		}
	}
}

func TestFinalizationRespectsOpenBudgetAndAtomicResize(t *testing.T) {
	f := newFixture(t, 1)
	f.startEngine(nil, Options{MaxConcurrentJobs: 1, WorkersPerJob: 1, OpenObjectBudget: 1})
	e := f.engine
	attempt := &activeAttempt{objectsChanged: make(chan struct{})}
	if err := e.acquireObject(bg, attempt); err != nil {
		t.Fatal(err)
	}
	s := objectSlot{engine: e, attempt: attempt}
	if err := s.enter(bg); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan struct{})
	granted := make(chan error, 1)
	go func() {
		granted <- e.acquireObject(&queueSignal{Context: bg, waiting: func() { close(waiting) }}, attempt)
	}()
	<-waiting
	invalid := MaxFinalizationConcurrency + 1
	if err := e.SetConcurrencyLimits(3, 2, &invalid); err == nil || e.ObjectConcurrency() != 1 || e.Finalizations().Configured != 0 {
		t.Fatal("invalid edit changed limits")
	}
	s.release()
	if err := <-granted; err != nil {
		t.Fatal(err)
	}
	e.releaseObject(attempt)
	explicit := 3
	if err := e.SetConcurrencyLimits(2, 2, &explicit); err != nil || e.Finalizations().Limit != 3 {
		t.Fatal(err)
	}
	if err := e.SetConcurrency(1, 5); err != nil || e.Finalizations().Limit != 3 {
		t.Fatal(err)
	}
	if err := e.SetFinalizationConcurrency(0); err != nil || e.Finalizations().Limit != 10 {
		t.Fatal(err)
	}
}

func TestWriteTimingsCountOnlySuccessfulWritesOnce(t *testing.T) {
	start := time.Unix(1234, 0)
	at := func(n time.Duration) time.Time { return start.Add(n * time.Microsecond) }
	multi := writeClock{start: start, queued: at(10), admitted: at(12), synced: at(15)}.elapsed(at(19))
	single := writeClock{start: start}.elapsed(at(5))
	if multi != (WriteTimings{Writes: 1, Confirmations: 1, TransferMicros: 10, WaitMicros: 2, FinalizeMicros: 7, FileSyncMicros: 3}) || single != (WriteTimings{Writes: 1, TransferMicros: 5}) {
		t.Fatal(multi, single)
	}
	r := Record{}
	var results []ItemResult
	for i, status := range []ItemStatus{ItemSucceeded, ItemSucceeded, ItemSkipped, ItemFailed} {
		id := string(rune('a' + i))
		r.Job.Items = append(r.Job.Items, Item{ID: id})
		r.Results = append(r.Results, ItemResult{ID: id, Status: ItemPending})
		timing := &multi
		if i == 1 {
			timing = &single
		}
		results = append(results, ItemResult{ID: id, Status: status, TargetCommitted: status == ItemSucceeded, timing: timing})
	}
	for range 2 {
		if err := applyResults(&r, results); err != nil {
			t.Fatal(err)
		}
	}
	if r.Timings != (WriteTimings{Writes: 2, Confirmations: 1, TransferMicros: 15, WaitMicros: 2, FinalizeMicros: 7, FileSyncMicros: 3}) {
		t.Fatal(r.Timings)
	}
	for _, result := range r.Results {
		if result.timing != nil {
			t.Fatal("individual timings retained")
		}
	}
}
