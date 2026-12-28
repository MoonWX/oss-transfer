package execution

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// One write is in finalization and one is waiting to enter it when the
// scheduler asks for a handoff. Neither is disposable, and an operator
// stop must win over a simultaneous handoff.
func TestYieldDrainsConfirmationsAndHonorsStop(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run("stop="+strconv.FormatBool(stop), func(t *testing.T) {
			f := newFixture(t, 3)
			gate := &heldFinalization{queued: make(chan string, 6), admitted: make(chan string, 6), allow: make(chan struct{})}
			other := f.job
			other.ChildID, other.Number = "224-2", 2
			f.startEngine(StoreFactoryFunc(func(ctx context.Context, j Job) (transferstore.Store, transferstore.Store, error) {
				if j.ChildID == other.ChildID {
					<-ctx.Done()
					return nil, nil, ctx.Err()
				}
				source, target, err := f.factory().Open(ctx, j)
				gate.Store = target
				return source, gate, err
			}), Options{MaxConcurrentJobs: 2, WorkersPerJob: 1, FinalizationConcurrency: 1})
			f.acceptStart()
			e := f.engine
			if _, err := e.Accept(bg, other); err != nil {
				t.Fatal(err)
			}
			if err := e.Start(bg, other.ChildID, other.Generation); err != nil {
				t.Fatal(err)
			}
			<-gate.admitted
			<-gate.queued
			e.YieldFor(500)
			if x := e.Finalizations(); x.Active != 1 || x.Waiting != 1 {
				t.Fatalf("handoff interrupted confirmations: %+v", x)
			}
			if stop {
				if err := e.StopParent(bg, f.job.ParentID, f.job.Generation); err != nil {
					t.Fatal(err)
				}
				if r := f.wait(); r.Status != Stopped || r.Counters.Succeeded != 0 {
					t.Fatalf("stop lost the race: %s %+v", r.Status, r.Counters)
				}
				return
			}
			close(gate.allow)
			if r := f.wait(); r.Status != Waiting || r.Counters.Succeeded != 2 || r.Results[2].Status != ItemPending {
				t.Fatalf("premature success or lost receipt: %s %+v", r.Status, r.Counters)
			}
			// As with ordinary restarts, a destination changed during a
			// handoff must be checked and repaired before success.
			if err := os.WriteFile(filepath.Join(f.dst, f.job.Items[1].DestinationKey), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			if started, _, err := e.TryStartChild(bg, f.job.ChildID, f.job.Generation, false); err != nil || !started {
				t.Fatalf("cannot resume: %v", err)
			}
			if r := f.wait(); r.Status != Completed || r.Counters.Succeeded != 3 {
				t.Fatalf("resume: %s %+v", r.Status, r.Counters)
			}
			f.assertFiles()
		})
	}
}

// Queue producers in a known order, without relying on goroutine scheduling.
func waitForTransfer(t *testing.T, e *Engine, a *activeAttempt, granted chan<- *activeAttempt) <-chan error {
	t.Helper()
	ready := make(chan struct{})
	result := make(chan error, 1)
	ctx, cancel := context.WithCancel(bg)
	t.Cleanup(cancel)
	go func() {
		err := e.acquireObject(&queueSignal{Context: ctx, waiting: func() { close(ready) }}, a)
		if err == nil {
			granted <- a
		}
		result <- err
	}()
	select {
	case <-ready:
	case err := <-result:
		t.Fatalf("producer did not wait: %v", err)
	}
	return result
}

func TestObjectPermitsAreSharedAcrossParents(t *testing.T) {
	for _, limit := range []int{1, 2} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			e := &Engine{opts: Options{MaxConcurrentJobs: 6, WorkersPerJob: 1}, running: map[int64]int{1: 4, 2: 1, 3: 1}}
			e.objectSlots.Store(int64(limit))
			var batch [6]activeAttempt
			for i, parent := range []int64{1, 1, 1, 1, 2, 3} {
				batch[i] = activeAttempt{parentID: parent, objectsChanged: make(chan struct{})}
			}
			for i := range limit {
				if err := e.acquireObject(bg, &batch[i]); err != nil {
					t.Fatal(err)
				}
			}
			grants := make(chan *activeAttempt, len(batch))
			for i := limit; i < len(batch); i++ {
				waitForTransfer(t, e, &batch[i], grants)
			}
			// The first task's backlog cannot prevent a later task getting a
			// transfer, even with a single slot. Its own waiters retain FIFO.
			cur := &batch[0]
			order := []int{4, 5}
			for i := limit; i < 4; i++ {
				order = append(order, i)
			}
			for _, i := range order {
				e.releaseObject(cur)
				cur = <-grants
				if cur != &batch[i] || e.activeObjects.Load() != int64(limit) {
					t.Fatalf("want producer %d, got task %d, active=%d", i, cur.parentID, e.activeObjects.Load())
				}
			}
			e.releaseObject(cur)
			for i := 1; i < limit; i++ {
				e.releaseObject(&batch[i])
			}
			if e.activeObjects.Load() != 0 || e.transferQueue.Len() != 0 {
				t.Fatal("stranded transfers")
			}
			for id, share := range e.transferShares {
				if share.active != 0 {
					t.Fatalf("task %d has %d permits", id, share.active)
				}
			}
		})
	}
}

func TestYieldWakesOnlyUnstartedProducerUnderNodeLimit(t *testing.T) {
	first := &activeAttempt{parentID: 1, objectsChanged: make(chan struct{}), unissued: 3}
	queued := &activeAttempt{parentID: 1, objectsChanged: make(chan struct{}), unissued: 3}
	last := &activeAttempt{parentID: 1, objectsChanged: make(chan struct{}), unissued: 1}
	e := &Engine{opts: Options{MaxConcurrentJobs: 3, WorkersPerJob: 1}, running: map[int64]int{1: 3}, active: map[string]*activeAttempt{"a": first, "b": queued, "c": last}}
	e.objectSlots.Store(2)
	for _, a := range []*activeAttempt{first, last} {
		if err := e.acquireObject(bg, a); err != nil {
			t.Fatal(err)
		}
	}
	grants := make(chan *activeAttempt, 1)
	result := waitForTransfer(t, e, queued, grants)
	e.YieldFor(2)
	e.YieldFor(2)
	if err := <-result; err != errYield {
		t.Fatalf("waiter returned %v", err)
	}
	if first.yieldTo != 0 || queued.yieldTo != 2 || last.yieldTo != 0 || e.transferQueue.Len() != 0 || e.activeObjects.Load() != 2 {
		t.Fatal("duplicate request or an open transfer was disturbed")
	}
	// A child with nothing left to issue cannot hand off its slot.
	e.YieldFor(3)
	e.YieldFor(4)
	if first.yieldTo != 3 || last.yieldTo != 0 {
		t.Fatal("wrong donors")
	}
	e.releaseObject(first)
	e.releaseObject(last)
	if err := e.acquireObject(bg, first); err != errYield || e.activeObjects.Load() != 0 {
		t.Fatalf("yield did not stop the next transfer: %v", err)
	}
}

// A write-only store treats every old receipt as unconfirmed when
// overwriting. Repeatedly handing off after the same prefix would keep
// rewriting that prefix without ever reaching the end of the job.
func TestWriteOnlyRepairFinishesUnderContention(t *testing.T) {
	const count = 37
	f := newFixture(t, count)
	var writes atomic.Int64
	f.startEngine(StoreFactoryFunc(func(ctx context.Context, j Job) (transferstore.Store, transferstore.Store, error) {
		f.engine.YieldFor(500)
		src, dst, err := f.factory().Open(ctx, j)
		return src, writeOnlyTarget{Store: dst, writes: &writes}, err
	}), Options{MaxConcurrentJobs: 1, WorkersPerJob: 1})
	f.acceptStart()
	first := f.wait()
	if first.Status != Waiting || first.Counters.Succeeded != 16 {
		t.Fatalf("first turn: %s %+v", first.Status, first.Counters)
	}
	if started, _, err := f.engine.TryStartChild(bg, f.job.ChildID, f.job.Generation, false); err != nil || !started {
		t.Fatal(started, err)
	}
	if r := f.wait(); r.Status != Completed || r.Counters.Succeeded != count || writes.Load() != count+first.Counters.Succeeded {
		t.Fatalf("repair: %s %+v writes=%d %s", r.Status, r.Counters, writes.Load(), r.Error)
	}
	f.assertFiles()
}

func TestTurnBudgetCountsOnlyPendingFiles(t *testing.T) {
	var a activeAttempt
	r := Record{Job: Job{Items: make([]Item, 20)}, Results: make([]ItemResult, 20)}
	for i := range r.Job.Items {
		r.Job.Items[i].Source.Size = 8 << 20
		r.Results[i].Status = ItemPending
	}
	r.Results[0].Status = ItemSucceeded
	r.Job.Items[0].Source.Size = 64 << 20
	r.Counters.Total, r.Counters.Succeeded = 20, 1
	a.beginTurn(r)
	if a.unissued != 19 || a.turnLeft != 4 || !a.preparing {
		t.Fatalf("bad budget %#v", a)
	}
	r.Job.Items[1].Source.Size = 64 << 20
	var large activeAttempt
	large.beginTurn(r)
	if large.turnLeft != 1 {
		t.Fatal("one large file should consume a turn")
	}
}
