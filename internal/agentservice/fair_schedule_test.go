package agentservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/ratelimit"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// countingDatabase counts the transactions a scheduling round opens on the
// execution database, and no others: attempts and background cleanup use the
// same database meanwhile. onView, when set, runs before each such read.
type countingDatabase struct {
	execution.Database
	views, updates atomic.Int64
	onView         func()
}

// inRound reports whether the caller runs within a scheduling round.
func inRound() bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, ".(*Service).scheduleRound") {
			return true
		}
		if !more {
			return false
		}
	}
}

func (c *countingDatabase) View(fn func(*state.Tx) error) error {
	if inRound() {
		c.views.Add(1)
		if c.onView != nil {
			c.onView()
		}
	}
	return c.Database.View(fn)
}

func (c *countingDatabase) Update(fn func(*state.Tx) error) error {
	if inRound() {
		c.updates.Add(1)
	}
	return c.Database.Update(fn)
}

// heldStores reports each child that opens its storage and holds it there
// until the test releases that child. A child in failOnce fails its next
// Open, a child in failing every Open, and with failAll every child fails.
type heldStores struct {
	base       execution.StoreFactory
	wrapTarget func(transferstore.Store) transferstore.Store
	opened     chan string
	mu         sync.Mutex
	gates      map[string]chan struct{}
	failOnce   map[string]bool
	failing    map[string]bool
	failAll    bool
}

func (h *heldStores) gate(child string) chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gates[child] == nil {
		h.gates[child] = make(chan struct{})
	}
	return h.gates[child]
}

func (h *heldStores) release(child string) { close(h.gate(child)) }

func (h *heldStores) failNext(child string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failOnce[child] = true
}

// setFailing makes every Open of child fail, or no longer.
func (h *heldStores) setFailing(child string, fail bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failing[child] = fail
}

func (h *heldStores) setFailAll(fail bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failAll = fail
}

func (h *heldStores) Open(ctx context.Context, job execution.Job) (transferstore.Store, transferstore.Store, error) {
	h.mu.Lock()
	fail := h.failOnce[job.ChildID] || h.failing[job.ChildID] || h.failAll
	delete(h.failOnce, job.ChildID)
	h.mu.Unlock()
	if fail {
		return nil, nil, errors.New("storage is not mounted")
	}
	h.opened <- job.ChildID
	select {
	case <-h.gate(job.ChildID):
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	source, target, err := h.base.Open(ctx, job)
	if err == nil && h.wrapTarget != nil {
		target = h.wrapTarget(target)
	}
	return source, target, err
}

type scheduleFixture struct {
	t        *testing.T
	ctx      context.Context
	service  *Service
	db       *state.Store
	counts   *countingDatabase
	stores   *heldStores
	source   string
	target   string
	object   transferstore.Object
	limits   map[[2]uint64]bool
	finished chan string
}

// newScheduleFixture opens an Agent whose children run from one local file,
// held at Open until the test releases them. With scheduleEvery negative the
// test runs the scheduler's rounds itself.
func newScheduleFixture(t *testing.T, slots int, options Options) *scheduleFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	f := &scheduleFixture{t: t, ctx: ctx, source: t.TempDir(), target: t.TempDir(), limits: map[[2]uint64]bool{}, finished: make(chan string, 256)}
	if err := os.WriteFile(filepath.Join(f.source, "data"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := transferstore.NewLocal(f.source)
	if err != nil {
		t.Fatal(err)
	}
	f.object, err = store.Stat(ctx, "data")
	store.Close()
	if err != nil {
		t.Fatal(err)
	}
	f.db, err = state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	f.stores = &heldStores{opened: make(chan string, 256), gates: map[string]chan struct{}{}, failOnce: map[string]bool{}, failing: map[string]bool{}}
	options.Execution.MaxConcurrentJobs, options.Execution.WorkersPerJob = slots, 1
	options.jobsDatabase = func(db execution.Database) execution.Database {
		f.counts = &countingDatabase{Database: db}
		return f.counts
	}
	options.storeFactory = func(base execution.StoreFactory) execution.StoreFactory {
		f.stores.base = base
		return f.stores
	}
	f.service, err = New(f.db, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.stores.mu.Lock()
		for child, gate := range f.stores.gates {
			select {
			case <-gate:
			default:
				close(gate)
			}
			delete(f.stores.gates, child)
		}
		f.stores.mu.Unlock()
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := f.service.Close(closeCtx); err != nil {
			t.Error(err)
		}
		_ = f.db.Close()
	})
	return f
}

func (f *scheduleFixture) accept(parent int64, number int, generation uint64) {
	f.t.Helper()
	f.acceptBatch(parent, number, generation, 1)
}

func (f *scheduleFixture) acceptBatch(parent int64, number int, generation uint64, count int) {
	f.t.Helper()
	if !f.limits[[2]uint64{uint64(parent), generation}] {
		if err := f.service.Limits.ApplyParent(f.ctx, ratelimit.ParentLimit{ParentID: parent, Generation: generation, Revision: generation}); err != nil {
			f.t.Fatal(err)
		}
		f.limits[[2]uint64{uint64(parent), generation}] = true
	}
	child := fmt.Sprintf("%d-%d", parent, number)
	job := execution.Job{ChildID: child, ParentID: parent, Number: number, Generation: generation, Source: execution.Endpoint{Kind: "LOCAL", Root: f.source}, Destination: execution.Endpoint{Kind: "LOCAL", Root: f.target}, ConflictPolicy: "OVERWRITE", DiscoveryComplete: true, Items: []execution.Item{{ID: "data", Source: f.object, DestinationKey: child}}}
	for i := 1; i < count; i++ {
		key := fmt.Sprintf("%s.%d", child, i)
		job.Items = append(job.Items, execution.Item{ID: key, Source: f.object, DestinationKey: key})
	}
	if _, err := f.service.Engine.Accept(f.ctx, job); err != nil {
		f.t.Fatal(err)
	}
}

// opened returns the next child that opened its storage.
func (f *scheduleFixture) opened() string {
	f.t.Helper()
	select {
	case child := <-f.stores.opened:
		return child
	case <-f.ctx.Done():
		f.t.Fatal("no child started")
		return ""
	}
}

// noneOpened checks that no child has opened its storage since the last look.
func (f *scheduleFixture) noneOpened() {
	f.t.Helper()
	select {
	case child := <-f.stores.opened:
		f.t.Fatalf("%s started", child)
	default:
	}
}

// finish releases a held child and waits until its attempt has left the
// engine.
func (f *scheduleFixture) finish(child string) {
	f.t.Helper()
	f.stores.release(child)
	record, err := f.service.Engine.Wait(f.ctx, child)
	if err != nil || record.Status != execution.Completed {
		f.t.Fatalf("%s: %s %v", child, record.Status, err)
	}
}

func (f *scheduleFixture) round() bool {
	f.t.Helper()
	idle, done := f.service.scheduleRound()
	if done {
		f.t.Fatal("the scheduler is closing")
	}
	return idle
}

// With one run slot, a later task with a single child starts as soon as the
// slot frees, although an earlier task has many children waiting: the two
// take turns instead of the earlier one running all of its children first.
func TestTasksTakeTurnsForANodesRunSlots(t *testing.T) {
	f := newScheduleFixture(t, 1, Options{scheduleEvery: -1})
	for number := 1; number <= 40; number++ {
		f.accept(1, number, 1)
	}
	f.accept(2, 1, 1)
	for _, want := range []string{"1-1", "2-1", "1-2", "1-3"} {
		f.round()
		if child := f.opened(); child != want {
			t.Fatalf("%s started where %s should have", child, want)
		}
		f.round() // Every slot is taken: nothing more starts.
		f.noneOpened()
		f.finish(want)
	}
}

// Tasks with many children each keep within one running child of each other
// as run slots free one at a time.
func TestTasksShareANodesRunSlotsEvenly(t *testing.T) {
	f := newScheduleFixture(t, 4, Options{scheduleEvery: -1})
	for parent := int64(1); parent <= 3; parent++ {
		for number := 1; number <= 12; number++ {
			f.accept(parent, number, 1)
		}
	}
	f.round()
	var running []string
	for range 4 {
		running = append(running, f.opened())
	}
	for step := 0; step < 20; step++ {
		counts := map[byte]int{}
		for _, child := range running {
			counts[child[0]]++
		}
		low, high := 4, 0
		for parent := byte('1'); parent <= '3'; parent++ {
			low, high = min(low, counts[parent]), max(high, counts[parent])
		}
		if high-low > 1 {
			t.Fatalf("step %d: running %v", step, running)
		}
		f.finish(running[0])
		running = running[1:]
		f.round()
		running = append(running, f.opened())
		f.noneOpened()
	}
}

// A child whose last attempt has recorded its outcome but not yet left the
// engine is busy: the round that finds it is not idle, so the attempt's exit
// starts the next round, and the child runs again without the timer. Here a
// lease change interrupts the attempt, so the child has no hold to wait out.
func TestABusyChildStartsWhenItsLastAttemptExits(t *testing.T) {
	exiting, leave := make(chan string, 8), make(chan struct{})
	var hold atomic.Bool
	hold.Store(true)
	rounds := make(chan bool, 64)
	f := newScheduleFixture(t, 2, Options{scheduleEvery: time.Hour, roundDone: func(ran, idle bool) {
		if ran {
			rounds <- idle
		}
	}, Execution: execution.Options{BeforeExit: func(job execution.Job) {
		if job.ChildID == "1-1" && hold.CompareAndSwap(true, false) {
			exiting <- job.ChildID
			<-leave
		}
	}}})
	f.accept(1, 1, 1)
	f.service.signal()
	<-rounds
	if child := f.opened(); child != "1-1" {
		t.Fatal(child)
	}
	quiesced := make(chan error, 1)
	go func() { quiesced <- f.service.Engine.QuiesceParent(f.ctx, 1, transferstore.ErrInterrupted) }()
	select {
	case <-exiting:
	case <-f.ctx.Done():
		t.Fatal("the interrupted attempt did not end")
	}
	if record, err := f.service.Engine.Get(f.ctx, "1-1"); err != nil || record.Status != execution.Recoverable {
		t.Fatal(record.Status, err)
	}
	f.service.signal()
	if idle := <-rounds; idle {
		t.Fatal("a round that found a busy child was idle")
	}
	f.noneOpened()
	close(leave)
	if err := <-quiesced; err != nil {
		t.Fatal(err)
	}
	if child := f.opened(); child != "1-1" {
		t.Fatal(child)
	}
	f.finish("1-1")
}

// A round reads no child record and writes nothing for tasks it cannot start
// for the task's sake: one deleted, one stopped, one without its lease.
func TestTasksHeldBackAsAWholeCostNoChildReads(t *testing.T) {
	f := newScheduleFixture(t, 2, Options{scheduleEvery: -1})
	for parent := int64(1); parent <= 3; parent++ {
		f.accept(parent, 1, 1)
		f.accept(parent, 2, 1)
	}
	if err := f.db.Update(func(tx *state.Tx) error {
		for parent, fence := range map[int64]execution.ParentFence{1: {ParentID: 1, Generation: 1, Stopped: true, Deleted: true}, 2: {ParentID: 2, Generation: 1, Stopped: true}} {
			if err := tx.Put("execution_parents", fmt.Sprint(parent), fence); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Leases.Prepare(f.ctx, LeasePrepareRequest{ParentID: 3, Generation: 1, LeaseID: "lease", Sequence: 1, TTLMillis: 60000}); err != nil {
		t.Fatal(err)
	}
	views, updates := f.counts.views.Load(), f.counts.updates.Load()
	if !f.round() {
		t.Fatal("a round with nothing it could start was not idle")
	}
	if read, written := f.counts.views.Load()-views, f.counts.updates.Load()-updates; read != 1 || written != 0 {
		t.Fatalf("the round read %d times and wrote %d times", read, written)
	}
	f.noneOpened()
}

// Children of an earlier generation, not readmitted since their task resumed,
// cost no write and no engine call; the readmitted children behind them start
// within a few rounds.
func TestChildrenAwaitingReadmissionAreSkippedWithoutWrites(t *testing.T) {
	f := newScheduleFixture(t, 1, Options{scheduleEvery: -1})
	for number := 1; number <= 25; number++ {
		f.accept(2, number, 1)
	}
	if err := f.service.Engine.ResumeParent(f.ctx, 2, 2, false); err != nil {
		t.Fatal(err)
	}
	for number := 21; number <= 25; number++ {
		f.accept(2, number, 2)
	}
	updates := f.counts.updates.Load()
	for round := 1; round <= (25+7)/8+1; round++ {
		f.round()
		switch written := f.counts.updates.Load() - updates; written {
		case 0:
			f.noneOpened()
		case 1:
			// The one write began the attempt of a readmitted child.
			if child := f.opened(); child != "2-21" {
				t.Fatalf("round %d started %s", round, child)
			}
			return
		default:
			t.Fatalf("round %d wrote %d times", round, written)
		}
	}
	t.Fatal("the readmitted children did not start")
}

// The scheduler takes the software update fence for each start alone: an
// update or backup cleanup can take it between two starts of one round.
func TestAnUpdateWaitsForOneStartAtMost(t *testing.T) {
	f := newScheduleFixture(t, 2, Options{scheduleEvery: -1})
	f.accept(1, 1, 1)
	f.accept(2, 1, 1)
	var between atomic.Bool
	updates := f.counts.updates.Load()
	f.counts.onView = func() {
		if f.counts.updates.Load()-updates == 1 && f.service.softwareMu.TryLock() {
			between.Store(true)
			f.service.softwareMu.Unlock()
		}
	}
	f.round()
	f.counts.onView = nil
	f.opened()
	f.opened()
	if !between.Load() {
		t.Fatal("the software update fence was held between two starts")
	}
}

// While every ready task is held back, an attempt that ends starts no round;
// a signal still does.
func TestAnIdleSchedulerWaitsForASignal(t *testing.T) {
	type report struct{ ran, idle bool }
	rounds := make(chan report, 64)
	f := newScheduleFixture(t, 2, Options{scheduleEvery: time.Hour, roundDone: func(ran, idle bool) { rounds <- report{ran, idle} }})
	f.accept(1, 1, 1)
	f.accept(2, 1, 1)
	f.accept(2, 2, 1)
	if _, err := f.service.Leases.Prepare(f.ctx, LeasePrepareRequest{ParentID: 1, Generation: 1, LeaseID: "lease", Sequence: 1, TTLMillis: 60000}); err != nil {
		t.Fatal(err)
	}
	f.service.signal()
	if got := <-rounds; !got.ran || got.idle {
		t.Fatalf("%+v", got)
	}
	f.opened()
	f.opened()
	// The first child to end frees a slot: a round finds only the task
	// without its lease, and is idle.
	f.finish("2-1")
	if got := <-rounds; !got.ran || !got.idle {
		t.Fatalf("%+v", got)
	}
	f.finish("2-2")
	if got := <-rounds; got.ran {
		t.Fatal("an ended attempt started a round while the scheduler was idle")
	}
	f.service.signal()
	if got := <-rounds; !got.ran || !got.idle {
		t.Fatalf("%+v", got)
	}
	f.noneOpened()
}

// A task its own limits hold back yields a freed slot to a task that can use
// it, and takes the slot when no other task has a ready child.
func TestATaskHeldBackByItsOwnLimitYieldsRunSlots(t *testing.T) {
	var saturated sync.Map
	f := newScheduleFixture(t, 3, Options{scheduleEvery: -1, saturated: func() map[int64]bool {
		out := map[int64]bool{}
		saturated.Range(func(key, _ any) bool { out[key.(int64)] = true; return true })
		return out
	}})
	for number := 1; number <= 3; number++ {
		f.accept(1, number, 1)
	}
	f.accept(2, 1, 1)
	f.accept(2, 2, 1)
	f.accept(3, 1, 1)
	f.round()
	running := map[string]bool{}
	for range 3 {
		running[f.opened()] = true
	}
	if !running["1-1"] || !running["2-1"] || !running["3-1"] {
		t.Fatal(running)
	}
	// Task 1 and task 2 run one child each, and task 1 started first: the
	// freed slot would be task 1's turn, but its own limit holds it back.
	saturated.Store(int64(1), true)
	f.finish("3-1")
	f.round()
	if child := f.opened(); child != "2-2" {
		t.Fatal(child)
	}
	// Task 2 has nothing more ready: the slot goes to task 1 after all.
	f.finish("2-2")
	f.round()
	if child := f.opened(); child != "1-2" {
		t.Fatal(child)
	}
	f.finish("1-1")
	f.finish("1-2")
	f.finish("2-1")
}
