package master

import (
	"context"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// A task keeps a window of unfinished child tasks on each node: enough to
// keep the node's run slots busy and the next ones queued, and no more, so
// later tasks find room on the node too. An Agent that reports its run slots
// and unfinished child tasks with child records (agentservice.ChildExecution)
// gets a window of twice its child concurrency, at least 64 and at most 512;
// any other node keeps the window of 64 Agents before this report had.
//
// Each node also keeps a reserve: once the unfinished child tasks it reported
// plus the deliveries the Master has promised it since reach 15/16 of its
// bound, a task only fills its window up to 64 there, and never past the
// bound. Promises are registered before a delivery that adds an unfinished
// child task, under the runtime's lock, so steps sending to one node at once
// never pass the reserve together; a report sent after a delivery finished
// replaces its promise.
const (
	defaultTaskWindow = 64
	maxTaskWindow     = 512
	// slotReportLife is how long a node's report stands without a newer one.
	slotReportLife = 5 * time.Minute
)

// taskWindow is a task's window on a node with this child concurrency.
func taskWindow(slots int) int { return min(maxTaskWindow, max(defaultTaskWindow, 2*slots)) }

// reserveLine is where a node's reserve begins: 15/16 of its bound.
func reserveLine(limit int64) int64 { return limit - limit/16 }

// nodeSlots is what a node last reported, and the deliveries promised to it.
type nodeSlots struct {
	slots      int
	limit      int64
	unfinished int64
	// issued is when the request the report answered was sent.
	issued   time.Time
	updated  time.Time
	promises map[*slotPromise]bool
}

// slotPromise is one delivery that adds an unfinished child task to a node,
// from before it is sent until a report sent after it finished counts it.
type slotPromise struct {
	node string
	// done is when the delivery finished; zero while it may still be sent.
	done time.Time
}

// effective is the node's unfinished child tasks the Master counts on: those
// it reported, and the deliveries promised since.
func (n *nodeSlots) effective() int64 { return n.unfinished + int64(len(n.promises)) }

// taskRoom is how many more unfinished child tasks a task holding held on a
// node may send it: up to its window below the reserve line, and up to 64
// within the reserve, never past the node's bound. A node that does not
// report (nil) keeps the window of 64.
func taskRoom(held int64, node *nodeSlots) int {
	if node == nil {
		return int(max(0, defaultTaskWindow-held))
	}
	window, effective := int64(taskWindow(node.slots)), node.effective()
	room := max(0, min(window-held, reserveLine(node.limit)-effective), min(defaultTaskWindow-held, node.limit-effective))
	return int(room)
}

// nodeSlotsAt returns a node's standing report, dropping one too old to
// stand. The caller holds t.mu.
func (t *taskRuntime) nodeSlotsAt(node string, now time.Time) *nodeSlots {
	slots := t.slots[node]
	if slots != nil && now.Sub(slots.updated) > slotReportLife {
		delete(t.slots, node)
		return nil
	}
	return slots
}

// reportSlots records what a node reported with child records or status, from a
// request sent at issued. A reply without the report means an Agent that
// does not report: the node keeps the default window. An older report than
// the one standing changes nothing.
func (t *taskRuntime) reportSlots(node string, issued time.Time, report *agentservice.ChildExecution) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if report == nil {
		delete(t.slots, node)
		return
	}
	now := t.now()
	slots := t.nodeSlotsAt(node, now)
	if slots == nil {
		slots = &nodeSlots{promises: map[*slotPromise]bool{}}
		if t.slots == nil {
			t.slots = map[string]*nodeSlots{}
		}
		t.slots[node] = slots
	} else if !issued.After(slots.issued) {
		return
	}
	slots.slots, slots.limit, slots.unfinished = report.MaxConcurrentChildren, report.MaxUnfinishedChildren, report.UnfinishedChildren
	slots.issued, slots.updated = issued, now
	for promise := range slots.promises {
		if !promise.done.IsZero() && promise.done.Before(issued) {
			delete(slots.promises, promise)
		}
	}
}

// A new task has no children to observe, so it cannot refresh a full queue
// after cleanup frees slots. Ask once within the remaining cleanup deadline.
// A failed or incomplete status leaves both the cleanup and the report intact.
func (t *taskRuntime) refreshFullQueue(ctx context.Context, node task.Node) {
	t.mu.Lock()
	issued := t.now()
	slots := t.nodeSlotsAt(node.ID, issued)
	full := slots != nil && slots.effective() >= slots.limit
	t.mu.Unlock()
	if !full || ctx.Err() != nil {
		return
	}
	var reply struct {
		Execution struct {
			Children   int    `json:"maxConcurrentChildren"`
			Limit      int64  `json:"maxUnfinishedChildren"`
			Unfinished *int64 `json:"unfinishedChildren"`
		} `json:"executionStatus"`
	}
	call, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := t.server.agentCall(call, nodeSession(node), "node_status", false, struct{}{}, &reply); err != nil {
		return
	}
	load := reply.Execution
	if load.Children < 1 || load.Limit < 1 || load.Unfinished == nil || *load.Unfinished < 0 || *load.Unfinished > load.Limit {
		return
	}
	t.reportSlots(node.ID, issued, &agentservice.ChildExecution{
		MaxConcurrentChildren: load.Children, MaxUnfinishedChildren: load.Limit, UnfinishedChildren: *load.Unfinished,
	})
}

// reportedSlots updates the child concurrency of a node whose report stands,
// after the node's settings changed it.
func (t *taskRuntime) reportedSlots(node string, slots int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if current := t.nodeSlotsAt(node, t.now()); current != nil {
		current.slots = slots
	}
}

// settlePromise ends a promise's wait for its delivery: a delivery that
// reached the node, or may have, stays counted until a later report counts
// it; one the node refused is dropped at once.
func (t *taskRuntime) settlePromise(promise *slotPromise, refused bool) {
	if promise == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	slots := t.slots[promise.node]
	if slots == nil || !slots.promises[promise] {
		return
	}
	if refused {
		delete(slots.promises, promise)
		return
	}
	promise.done = t.now()
}

// dispatchPlan is the room a task has for new child tasks in one step.
type dispatchPlan struct {
	// room bounds the new child tasks per node; nil places as before, by
	// the task-wide bound, when no node the task places on reports.
	room     map[string]int
	capacity int
	// promises reserves the room on each reporting node.
	promises map[string][]*slotPromise
	// waiting lists the nodes whose reserve or bound, not the task's own
	// window, leaves the task no room there.
	waiting []string
}

// planDispatch works out a task's room for new child tasks on the nodes it
// places them on that are available, and with reserve set registers a
// promise for each child task of that room. The caller places within the
// room, gives the placed child tasks their promises (promisesOf), settles
// those it delivers and drops the rest (dropUnsent).
func (t *taskRuntime) planDispatch(p task.Parent, available map[string]bool, reserve bool) dispatchPlan {
	nodes := p.PlacementNodes()
	if p.Spec.DistributionMode != "BALANCED" && len(nodes) > 1 {
		nodes = nodes[:1] // AFFINITY places on its first node alone.
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	reporting := false
	for _, node := range nodes {
		if (available == nil || available[node.ID]) && t.nodeSlotsAt(node.ID, now) != nil {
			reporting = true
		}
	}
	// A task whose per-node loads are not built yet, but that holds
	// unfinished child tasks, keeps the task-wide bound until they are.
	if !reporting || p.Scheduling == nil && p.ChildCount > p.FinishedChildren {
		return dispatchPlan{capacity: pendingDispatchCapacity(p)}
	}
	plan := dispatchPlan{room: map[string]int{}, promises: map[string][]*slotPromise{}}
	for _, node := range nodes {
		if available != nil && !available[node.ID] {
			continue
		}
		slots := t.nodeSlotsAt(node.ID, now)
		var held int64
		if p.Scheduling != nil {
			held = p.Scheduling.Nodes[node.ID].Children
		}
		room := taskRoom(held, slots)
		if t.noRoom[p.ID][node.ID] {
			room = 0 // The node refused a child task in this step.
		}
		plan.room[node.ID] = room
		plan.capacity += room
		if slots != nil && room == 0 && held < int64(taskWindow(slots.slots)) {
			plan.waiting = append(plan.waiting, node.ID)
		}
		if reserve && slots != nil {
			for range room {
				promise := &slotPromise{node: node.ID}
				slots.promises[promise] = true
				plan.promises[node.ID] = append(plan.promises[node.ID], promise)
			}
		}
	}
	return plan
}

// promisesOf gives each placed child task one of its node's promises.
func promisesOf(plan dispatchPlan, children []task.Child) map[string]*slotPromise {
	kept := map[string]*slotPromise{}
	unused := map[string][]*slotPromise{}
	for node, promises := range plan.promises {
		unused[node] = promises
	}
	for _, child := range children {
		if promises := unused[child.Node.ID]; len(promises) > 0 {
			kept[child.Job.ChildID] = promises[0]
			unused[child.Node.ID] = promises[1:]
		}
	}
	return kept
}

// dropUnsent drops the promises of a plan whose deliveries were never sent:
// room no child task used, and child tasks a step did not get to deliver.
func (t *taskRuntime) dropUnsent(plan dispatchPlan) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for node, promises := range plan.promises {
		slots := t.slots[node]
		if slots == nil {
			continue
		}
		for _, promise := range promises {
			if promise != nil && promise.done.IsZero() {
				delete(slots.promises, promise)
			}
		}
	}
}

// Each step dispatches and observes in proportion to the task's windows, so
// a task on several nodes, or on nodes with many run slots, refills them and
// sees their finished child tasks in time: about a quarter of the windows a
// step. A task on one node with the default window keeps one page of 16
// batches and 64 observations a step.
const (
	maxDispatchPages  = 8
	minObservations   = 64
	maxObservations   = 256
	dispatchTimeFloor = 5 * time.Second
)

// dispatchPagesFor is how many pages of up to 16 batches a step dispatches
// for windows summing to windows: one per 64, from 1 to maxDispatchPages.
func dispatchPagesFor(windows int) int {
	return min(maxDispatchPages, max(1, (windows+defaultTaskWindow-1)/defaultTaskWindow))
}

// observationsFor is how many unfinished child tasks a step observes for
// windows summing to windows: a quarter, from 64 to 256.
func observationsFor(windows int) int { return min(maxObservations, max(minObservations, windows/4)) }

// windowOf is a task's window on a node, by its report.
func (t *taskRuntime) windowOf(node string, now time.Time) int {
	if slots := t.nodeSlotsAt(node, now); slots != nil {
		return taskWindow(slots.slots)
	}
	return defaultTaskWindow
}

// dispatchWindows sums a task's windows on the available nodes it places new
// child tasks on.
func (t *taskRuntime) dispatchWindows(p task.Parent, available map[string]bool) int {
	nodes := p.PlacementNodes()
	if p.Spec.DistributionMode != "BALANCED" && len(nodes) > 1 {
		nodes = nodes[:1]
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now, sum := t.now(), 0
	for _, node := range nodes {
		if available == nil || available[node.ID] {
			sum += t.windowOf(node.ID, now)
		}
	}
	return sum
}

// observeWindows sums a task's windows on the available nodes that hold its
// unfinished child tasks.
func (t *taskRuntime) observeWindows(p task.Parent, available map[string]bool) int {
	if p.Scheduling == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now, sum := t.now(), 0
	for _, node := range p.ActiveNodes() {
		if (available == nil || available[node.ID]) && p.Scheduling.Nodes[node.ID].Children > 0 {
			sum += t.windowOf(node.ID, now)
		}
	}
	return sum
}

// admitRedelivery decides a redelivery that adds an unfinished child task to
// a node, for a task with live child tasks queued or running there: within
// the task's window, within the node's bound, and past the node's reserve
// line only up to 64, as dispatch places new child tasks. It registers a
// promise for an admitted redelivery; wait reports one refused for the
// node's reserve or bound rather than the task's own window. A node that
// does not report admits every redelivery, without a promise.
func (t *taskRuntime) admitRedelivery(node string, live int64) (promise *slotPromise, admitted, wait bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	slots := t.nodeSlotsAt(node, t.now())
	if slots == nil {
		return nil, true, false
	}
	effective := slots.effective()
	switch {
	case live+1 > int64(taskWindow(slots.slots)):
		return nil, false, false
	case effective+1 > slots.limit, effective+1 > reserveLine(slots.limit) && live+1 > defaultTaskWindow:
		return nil, false, true
	}
	promise = &slotPromise{node: node}
	slots.promises[promise] = true
	return promise, true, false
}
