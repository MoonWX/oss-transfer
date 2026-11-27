package execution

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// heldFactory opens storage only once the test releases each Open, and
// reports each child it opens, so a child runs until the test lets it go.
type heldFactory struct {
	base    StoreFactory
	opened  chan string
	release chan struct{}
}

func newHeldFactory(base StoreFactory) *heldFactory {
	return &heldFactory{base: base, opened: make(chan string, 64), release: make(chan struct{}, 64)}
}

func (h *heldFactory) Open(ctx context.Context, job Job) (transferstore.Store, transferstore.Store, error) {
	h.opened <- job.ChildID
	select {
	case <-h.release:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	return h.base.Open(ctx, job)
}

func (f *fixture) acceptChild(parent int64, number int) Job {
	f.t.Helper()
	job := f.job
	job.ParentID, job.Number, job.ChildID = parent, number, fmt.Sprintf("%d-%d", parent, number)
	if _, err := f.engine.Accept(bg, job); err != nil {
		f.t.Fatal(err)
	}
	return job
}

func receiveChild(t *testing.T, opened <-chan string) string {
	t.Helper()
	select {
	case child := <-opened:
		return child
	case <-time.After(time.Minute):
		t.Fatal("no child opened its storage")
		return ""
	}
}

// ReadyParents reads index keys and fences only: a child record that cannot
// be decoded still lists its parent and its first ready child, and a small
// limit pages through every parent.
func TestReadyParentsListEachParentFromIndexKeysAlone(t *testing.T) {
	f := newFixture(t, 1)
	f.startEngine(nil, Options{})
	for _, child := range [][2]int{{7, 3}, {7, 5}, {9, 1}, {12, 2}, {12, 4}} {
		f.acceptChild(int64(child[0]), child[1])
	}
	if err := f.db.Update(func(tx *state.Tx) error {
		key, _ := jobKey("7-3")
		return tx.Put(jobsBucket, key, "not a child record")
	}); err != nil {
		t.Fatal(err)
	}
	parents, complete, err := f.repo.ReadyParents(bg, 0, 2)
	if err != nil || complete || len(parents) != 2 {
		t.Fatal(parents, complete, err)
	}
	if parents[0].ParentID != 7 || parents[0].FirstChild != "7-3" || !parents[0].Fenced || parents[0].Fence.Generation != 1 || parents[1].ParentID != 9 || parents[1].FirstChild != "9-1" {
		t.Fatalf("%+v", parents)
	}
	rest, complete, err := f.repo.ReadyParents(bg, parents[1].ParentID, 2)
	if err != nil || !complete || len(rest) != 1 || rest[0].ParentID != 12 || rest[0].FirstChild != "12-2" {
		t.Fatal(rest, complete, err)
	}
	if none, complete, err := f.repo.ReadyParents(bg, 12, 2); err != nil || !complete || len(none) != 0 {
		t.Fatal(none, complete, err)
	}
	if _, err := f.repo.ReadyChildren(bg, 7, "", 1); err == nil {
		t.Fatal("an undecodable child record was read as ready")
	}
}

// ReadyChildren pages through one parent's ready children and stops at the
// next parent's; ParentLoads counts each parent's ready and running children.
func TestReadyChildrenStayWithinTheirParentAndLoadsCountEachIndex(t *testing.T) {
	f := newFixture(t, 1)
	held := newHeldFactory(f.factory())
	f.startEngine(held, Options{MaxConcurrentJobs: 4})
	defer func() {
		for range 4 {
			held.release <- struct{}{}
		}
	}()
	for _, child := range [][2]int{{7, 1}, {7, 2}, {7, 3}, {8, 1}} {
		f.acceptChild(int64(child[0]), child[1])
	}
	children, err := f.repo.ReadyChildren(bg, 7, "7-1", 8)
	if err != nil || len(children) != 2 || children[0].Job.ChildID != "7-2" || children[1].Job.ChildID != "7-3" {
		t.Fatal(children, err)
	}
	if _, err := f.repo.ReadyChildren(bg, 7, "8-1", 8); err == nil {
		t.Fatal("a cursor of another parent was accepted")
	}
	if started, busy, err := f.engine.TryStartChild(bg, "7-1", 1, false); !started || busy || err != nil {
		t.Fatal(started, busy, err)
	}
	receiveChild(t, held.opened)
	loads, err := f.repo.ParentLoads(bg, []int64{7, 8, 7, 9})
	if err != nil || len(loads) != 3 || loads[7] != (ParentLoad{Queued: 2, Running: 1}) || loads[8] != (ParentLoad{Queued: 1}) || loads[9] != (ParentLoad{}) {
		t.Fatal(loads, err)
	}
}

// TryStartChild says what happened: it starts a ready child once, reports a
// child that already runs or has finished as neither started nor busy, a
// child whose last attempt has recorded its outcome but not left the engine
// as busy, and full run slots as ErrCapacity.
func TestTryStartChildSaysWhetherItStarted(t *testing.T) {
	f := newFixture(t, 1)
	held := newHeldFactory(f.factory())
	exiting, leave := make(chan string, 8), make(chan struct{})
	f.startEngine(held, Options{MaxConcurrentJobs: 2, BeforeExit: func(job Job) {
		exiting <- job.ChildID
		<-leave
	}})
	first := f.acceptChild(224, 1)
	f.acceptChild(224, 2)
	f.acceptChild(224, 3)
	if started, busy, err := f.engine.TryStartChild(bg, first.ChildID, 1, false); !started || busy || err != nil {
		t.Fatal(started, busy, err)
	}
	receiveChild(t, held.opened)
	if started, busy, err := f.engine.TryStartChild(bg, first.ChildID, 1, false); started || busy || err != nil {
		t.Fatal("a running child:", started, busy, err)
	}
	if started, busy, err := f.engine.TryStartChild(bg, "224-2", 1, false); !started || busy || err != nil {
		t.Fatal(started, busy, err)
	}
	receiveChild(t, held.opened)
	if _, _, err := f.engine.TryStartChild(bg, "224-3", 1, false); !errors.Is(err, ErrCapacity) {
		t.Fatal("full run slots:", err)
	}
	// The first child completes and is held between recording its outcome
	// and leaving the engine.
	held.release <- struct{}{}
	if child := <-exiting; child != first.ChildID {
		t.Fatal(child)
	}
	if record, err := f.repo.Get(bg, first.ChildID); err != nil || record.Status != Completed {
		t.Fatal(record.Status, err)
	}
	if started, busy, err := f.engine.TryStartChild(bg, first.ChildID, 1, false); started || !busy || err != nil {
		t.Fatal("a child whose attempt is exiting:", started, busy, err)
	}
	changed := f.engine.CapacityChanged()
	leave <- struct{}{}
	<-changed
	if started, busy, err := f.engine.TryStartChild(bg, first.ChildID, 1, false); started || busy || err != nil {
		t.Fatal("a finished child:", started, busy, err)
	}
	if started, busy, err := f.engine.TryStartChild(bg, "224-3", 1, true); started || busy || !errors.Is(err, ErrNotRecoverable) {
		t.Fatal("a waiting child as recoverable:", started, busy, err)
	}
	if started, busy, err := f.engine.TryStartChild(bg, "224-3", 1, false); !started || busy || err != nil {
		t.Fatal(started, busy, err)
	}
	receiveChild(t, held.opened)
	held.release <- struct{}{}
	held.release <- struct{}{}
	close(leave)
}
