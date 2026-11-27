package agentservice

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newBackoffFixture(t *testing.T, slots int, beforeExit ...func(execution.Job)) (*scheduleFixture, *testClock) {
	clock := &testClock{now: time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)}
	options := Options{scheduleEvery: -1, Execution: execution.Options{Now: clock.Now}}
	if len(beforeExit) > 0 {
		options.Execution.BeforeExit = beforeExit[0]
	}
	return newScheduleFixture(t, slots, options), clock
}

// fails waits until a held child's failing attempt has left the engine.
func (f *scheduleFixture) fails(child string) {
	f.t.Helper()
	record, err := f.service.Engine.Wait(f.ctx, child)
	if err != nil || record.Status != execution.Recoverable {
		f.t.Fatalf("%s: %s %v", child, record.Status, err)
	}
}

// A child that fails without progress waits 1 s, then 2 s, before it starts
// again; the other children of its task start meanwhile.
func TestAChildFailingWithoutProgressWaitsLongerEachTime(t *testing.T) {
	f, clock := newBackoffFixture(t, 4)
	f.stores.setFailing("1-1", true)
	f.accept(1, 1, 1)
	f.round()
	f.fails("1-1")
	f.round()
	f.noneOpened()
	f.accept(1, 2, 1)
	f.round()
	if child := f.opened(); child != "1-2" {
		t.Fatal(child)
	}
	clock.advance(time.Second)
	f.round()
	f.fails("1-1")
	clock.advance(time.Second)
	f.round()
	f.noneOpened()
	f.stores.setFailing("1-1", false)
	clock.advance(time.Second)
	f.round()
	if child := f.opened(); child != "1-1" {
		t.Fatal(child)
	}
	f.finish("1-1")
	f.finish("1-2")
}

// When two children of a task fail in a row without progress, the task
// probes: once its hold expires, one child runs at a time however many slots
// are free, a failed probe doubles the hold, and the first progress lets the
// task fill the slots again.
func TestATaskWhoseChildrenAllFailProbesOneChildAtATime(t *testing.T) {
	// The first eight attempts leave the engine only after the round that
	// starts them, as if each took a moment to fail.
	exits := make(chan struct{})
	f, clock := newBackoffFixture(t, 8, func(execution.Job) { <-exits })
	f.stores.setFailAll(true)
	for number := 1; number <= 10; number++ {
		f.accept(1, number, 1)
	}
	f.round()
	close(exits)
	for number := 1; number <= 8; number++ {
		f.fails(fmt.Sprintf("1-%d", number))
	}
	f.round()
	f.noneOpened()
	if !f.service.Engine.ParentHold(1) {
		t.Fatal("the task does not probe")
	}
	clock.advance(time.Second)
	updates := f.counts.updates.Load()
	f.round() // The probe: one child, with eight slots free.
	if started := f.counts.updates.Load() - updates; started != 1 {
		t.Fatalf("%d children probed at once", started)
	}
	f.fails("1-1")
	f.round()
	f.noneOpened()
	clock.advance(time.Second)
	f.round()
	f.noneOpened()
	f.stores.setFailAll(false)
	clock.advance(time.Second)
	f.round()
	probed := f.opened()
	f.round()
	f.noneOpened()
	f.finish(probed)
	f.round()
	for range 8 {
		f.opened()
	}
}

// Recovering a child by hand neither waits out its hold nor keeps it.
func TestRecoveringAChildByHandClearsItsHold(t *testing.T) {
	f, _ := newBackoffFixture(t, 2)
	f.stores.setFailing("1-1", true)
	f.accept(1, 1, 1)
	f.round()
	f.fails("1-1")
	if !f.service.Engine.ChildHold("1-1") {
		t.Fatal("the failed child is not held")
	}
	f.stores.setFailing("1-1", false)
	result, err := f.service.recoverChild(f.ctx, ChildRecoverRequest{ParentID: 1, ChildID: "1-1", Generation: 1})
	if err != nil || result.Outcome != "STARTED" {
		t.Fatal(result.Outcome, err)
	}
	if f.service.Engine.ChildHold("1-1") {
		t.Fatal("recovering by hand kept the hold")
	}
	f.opened()
	f.finish("1-1")
}
