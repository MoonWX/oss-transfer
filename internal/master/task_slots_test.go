package master

import (
	"context"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// A task's window on a node follows the node's child concurrency; within the
// node's reserve a task fills its window only up to 64, and never past the
// node's bound.
func TestATasksRoomOnANodeFollowsItsWindowAndTheNodesReserve(t *testing.T) {
	node := func(slots int, limit, unfinished int64) *nodeSlots {
		return &nodeSlots{slots: slots, limit: limit, unfinished: unfinished, promises: map[*slotPromise]bool{}}
	}
	for _, test := range []struct {
		name string
		held int64
		node *nodeSlots
		want int
	}{
		{"not reporting", 10, nil, 54},
		{"not reporting, full", 70, nil, 0},
		{"default concurrency", 0, node(32, 16384, 0), 64},
		{"256 slots", 0, node(256, 16384, 0), 512},
		{"256 slots, half held", 300, node(256, 16384, 1000), 212},
		{"at the reserve line, below 64", 10, node(256, 16384, 15360), 54},
		{"at the reserve line, 64 held", 64, node(256, 16384, 15360), 0},
		{"near the reserve line", 0, node(256, 16384, 15300), 64},
		{"at the bound", 10, node(256, 16384, 16384), 0},
		{"just below the bound", 10, node(256, 16384, 16380), 4},
	} {
		if got := taskRoom(test.held, test.node); got != test.want {
			t.Errorf("%s: room %d, want %d", test.name, got, test.want)
		}
	}
	if taskWindow(1) != 64 || taskWindow(32) != 64 || taskWindow(100) != 200 || taskWindow(256) != 512 || taskWindow(1024) != 512 {
		t.Fatal("windows")
	}
}

// slotsTask is a task on nodes 0..n-1 with held unfinished child tasks on each.
func slotsTask(mode string, held ...int64) task.Parent {
	p := task.Parent{ID: 7, Generation: 1, Spec: task.Spec{DistributionMode: mode}, Scheduling: &task.SchedulingState{Nodes: map[string]task.PendingLoad{}}}
	for index, children := range held {
		id := string(rune('a' + index))
		p.Spec.Nodes = append(p.Spec.Nodes, task.Node{ID: id})
		p.Scheduling.Nodes[id] = task.PendingLoad{Children: children}
		p.ChildCount += int(children)
	}
	return p
}

func newSlotsRuntime() (*taskRuntime, *time.Time) {
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	t := &taskRuntime{now: func() time.Time { return now }}
	return t, &now
}

func report(slots int, unfinished int64) *agentservice.ChildExecution {
	return &agentservice.ChildExecution{MaxConcurrentChildren: slots, MaxUnfinishedChildren: 16384, UnfinishedChildren: unfinished}
}

// A task places on the nodes it may use that are available; AFFINITY on its
// first node alone; a task whose nodes do not report, or whose loads are not
// built, keeps the task-wide bound.
func TestDispatchRoomSumsTheNodesATaskPlacesOn(t *testing.T) {
	runtime, now := newSlotsRuntime()
	issued := *now
	runtime.reportSlots("a", issued, report(256, 0))
	runtime.reportSlots("b", issued, report(32, 0))
	all := map[string]bool{"a": true, "b": true, "c": true}
	if plan := runtime.planDispatch(slotsTask("BALANCED", 12, 0, 70), all, false); plan.capacity != 500+64+0 || plan.room["c"] != 0 {
		t.Fatalf("%+v", plan)
	}
	if plan := runtime.planDispatch(slotsTask("BALANCED", 12, 0, 70), map[string]bool{"b": true}, false); plan.capacity != 64 {
		t.Fatalf("%+v", plan)
	}
	if plan := runtime.planDispatch(slotsTask("AFFINITY", 12, 0), all, false); plan.capacity != 500 || len(plan.room) != 1 {
		t.Fatalf("%+v", plan)
	}
	draining := slotsTask("BALANCED", 12, 0)
	draining.Membership = &task.MembershipState{Draining: map[string]task.NodeDrain{"a": {}}}
	if plan := runtime.planDispatch(draining, all, false); plan.capacity != 64 || plan.room["a"] != 0 {
		t.Fatalf("%+v", plan)
	}
	unbuilt := slotsTask("BALANCED", 12, 0)
	unbuilt.Scheduling = nil
	if plan := runtime.planDispatch(unbuilt, all, false); plan.room != nil || plan.capacity != 2*64-12 {
		t.Fatalf("%+v", plan)
	}
	// Without any report the task-wide bound of 64 per active node stands.
	fresh, _ := newSlotsRuntime()
	if plan := fresh.planDispatch(slotsTask("BALANCED", 100, 0), all, false); plan.room != nil || plan.capacity != 2*64-100 {
		t.Fatalf("%+v", plan)
	}
	// A reply without the report means an Agent that does not report; an
	// old report stops standing after five minutes.
	runtime.reportSlots("a", issued.Add(time.Second), nil)
	*now = now.Add(slotReportLife + time.Second)
	if plan := runtime.planDispatch(slotsTask("BALANCED", 12, 0), all, false); plan.room != nil {
		t.Fatalf("%+v", plan)
	}
}

// Promises count against a node until a report sent after their delivery
// finished counts them; a refused delivery is dropped at once, and a report
// older than the standing one changes nothing.
func TestPromisesCountUntilAReportCountsTheirDeliveries(t *testing.T) {
	runtime, now := newSlotsRuntime()
	runtime.reportSlots("a", *now, report(32, 100))
	p := slotsTask("BALANCED", 0)
	plan := runtime.planDispatch(p, nil, true)
	if plan.capacity != 64 || len(plan.promises["a"]) != 64 || runtime.slots["a"].effective() != 164 {
		t.Fatalf("%+v %d", plan, runtime.slots["a"].effective())
	}
	children := []task.Child{{Job: execution.Job{ChildID: "7-1"}, Node: task.Node{ID: "a"}}, {Job: execution.Job{ChildID: "7-2"}, Node: task.Node{ID: "a"}}, {Job: execution.Job{ChildID: "7-3"}, Node: task.Node{ID: "a"}}}
	promises := promisesOf(plan, children)
	*now = now.Add(time.Second)
	runtime.settlePromise(promises["7-1"], false)
	runtime.settlePromise(promises["7-2"], true)
	runtime.dropUnsent(plan)
	if got := runtime.slots["a"].effective(); got != 101 {
		t.Fatal("after one delivery, one refusal and one unsent:", got)
	}
	runtime.reportSlots("a", now.Add(-2*time.Second), report(32, 0))
	if got := runtime.slots["a"].effective(); got != 101 {
		t.Fatal("an older report replaced a newer one:", got)
	}
	*now = now.Add(time.Second)
	runtime.reportSlots("a", *now, report(32, 101))
	if got := runtime.slots["a"].effective(); got != 101 || len(runtime.slots["a"].promises) != 0 {
		t.Fatal("a report sent after the delivery did not replace its promise:", got)
	}
}

// Steps that plan for one node at once see each other's promises: near the
// reserve line they pass it together by no more than each task's 64.
func TestConcurrentStepsShareANodesReserve(t *testing.T) {
	runtime, now := newSlotsRuntime()
	runtime.reportSlots("a", *now, report(256, 15300))
	first := runtime.planDispatch(slotsTask("BALANCED", 0), nil, true)
	second := runtime.planDispatch(slotsTask("BALANCED", 0), nil, true)
	line := reserveLine(16384) - 15300
	if first.capacity != 64 || second.capacity != 64 || int64(first.capacity+second.capacity) > line+2*64 {
		t.Fatal(first.capacity, second.capacity)
	}
	runtime.reportSlots("a", now.Add(time.Second), report(256, 15000))
	held := runtime.planDispatch(slotsTask("BALANCED", 64), nil, true)
	// 15000 reported and 128 promised leave 232 below the line.
	if held.capacity != 232 {
		t.Fatal(held.capacity)
	}
	if third := runtime.planDispatch(slotsTask("BALANCED", 64), nil, true); third.capacity != 0 || len(third.waiting) != 1 {
		t.Fatalf("%+v", third)
	}
}

// A single-node task's room follows its node's report: 512 with 256 run
// slots, 64 without a report, and 64 again once the node stops reporting.
func TestATasksRoomFollowsItsNodesReport(t *testing.T) {
	runtime, p, broker := schedulingFixture(t, 1)
	children := assignSchedulingChildren(t, runtime, p, 3)
	agents := serveFakeAgents(t, broker, p, 0)
	for _, child := range children {
		agents.setRecord("0", execution.Record{Job: child.Job, Status: execution.Running, Attempt: 1})
	}
	reporting := true
	agents.mu.Lock()
	agents.report = func(node string, reply *agentservice.ChildRecordsResponse) {
		if reporting {
			reply.Execution = report(256, 3)
		}
	}
	agents.mu.Unlock()
	p, err := runtime.repo.Get(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	available := map[string]bool{"0": true}
	if plan := runtime.planDispatch(p, available, false); plan.capacity != 64-3 {
		t.Fatal("before any report:", plan.capacity)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := runtime.observeAvailable(ctx, p, 64, available); err != nil {
		t.Fatal(err)
	}
	if plan := runtime.planDispatch(p, available, false); plan.capacity != 512-3 {
		t.Fatal("with 256 run slots:", plan.capacity)
	}
	agents.mu.Lock()
	reporting = false
	agents.mu.Unlock()
	if err := runtime.observeAvailable(ctx, p, 64, available); err != nil {
		t.Fatal(err)
	}
	if plan := runtime.planDispatch(p, available, false); plan.capacity != 64-3 {
		t.Fatal("after the node stopped reporting:", plan.capacity)
	}
}

// New child tasks go only to nodes with room: a node at its bound gets none,
// and each delivered child task stays promised to its node until a report
// counts it.
func TestDispatchPlacesNewChildTasksWithinEachNodesRoom(t *testing.T) {
	runtime, p, broker := schedulingFixture(t, 2)
	agents := serveFakeAgents(t, broker, p, 16)
	issued := runtime.now()
	runtime.reportSlots("0", issued, report(32, 16384))
	runtime.reportSlots("1", issued, report(32, 0))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	control := agentservice.ScanRequest{ParentID: p.ID, Generation: p.Generation, Epoch: p.ScannerEpoch()}
	for p.DispatchedThrough < 16 {
		if err := runtime.dispatch(ctx, p, control); err != nil {
			t.Fatal(err)
		}
		var err error
		if p, err = runtime.repo.Get(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := agents.accepted("0"); len(got) != 0 {
		t.Fatal("a node at its bound got child tasks:", got)
	}
	if got := agents.accepted("1"); len(got) != 16 {
		t.Fatal(got)
	}
	runtime.mu.Lock()
	promised := runtime.slots["1"].effective()
	runtime.mu.Unlock()
	if promised != 16 {
		t.Fatal("promised:", promised)
	}
}

func TestStepsDispatchAndObserveByTheTasksWindows(t *testing.T) {
	for windows, want := range map[int]int{0: 1, 64: 1, 65: 2, 128: 2, 512: 8, 2048: 8} {
		if got := dispatchPagesFor(windows); got != want {
			t.Errorf("%d: %d pages, want %d", windows, got, want)
		}
	}
	for windows, want := range map[int]int{0: 64, 64: 64, 256: 64, 512: 128, 1024: 256, 4096: 256} {
		if got := observationsFor(windows); got != want {
			t.Errorf("%d: %d observations, want %d", windows, got, want)
		}
	}
	runtime, _ := newSlotsRuntime()
	runtime.reportSlots("a", runtime.now(), report(256, 0))
	all := map[string]bool{"a": true, "b": true}
	if got := observationsFor(runtime.observeWindows(slotsTask("BALANCED", 5), all)); got != 128 {
		t.Fatal("one node with 256 run slots:", got)
	}
	if got := observationsFor(runtime.observeWindows(slotsTask("BALANCED", 0, 5), all)); got != 64 {
		t.Fatal("one node with the default window:", got)
	}
	// 512 and 64: nine pages' worth, at most eight.
	if got := dispatchPagesFor(runtime.dispatchWindows(slotsTask("BALANCED", 0, 0), all)); got != maxDispatchPages {
		t.Fatal(got)
	}
}

// A task on a node with 256 run slots fills it in one step: eight pages, each
// acknowledged to the scanner on its own; a node with the default window
// gets one page a step as before.
func TestAStepDispatchesAPagePer64OfTheTasksWindows(t *testing.T) {
	for _, test := range []struct {
		slots       int
		pages, sent int
	}{{256, 8, 1 + 7*16}, {32, 1, 1}} {
		runtime, p, broker := schedulingFixture(t, 1)
		agents := serveFakeAgents(t, broker, p, 200)
		if test.slots != 32 {
			runtime.reportSlots("0", runtime.now(), report(test.slots, 0))
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		control := agentservice.ScanRequest{ParentID: p.ID, Generation: p.Generation, Epoch: p.ScannerEpoch()}
		if err := runtime.dispatchPages(ctx, p, control, map[string]bool{"0": true}); err != nil {
			t.Fatal(err)
		}
		cancel()
		if agents.scanAcks() != test.pages || len(agents.accepted("0")) != test.sent {
			t.Fatalf("%d run slots: %d pages, %d child tasks", test.slots, agents.scanAcks(), len(agents.accepted("0")))
		}
	}
}
