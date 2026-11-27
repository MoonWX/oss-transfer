package master

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/execution"
)

// A node that refuses a child task for lack of room waits: it gets no more of
// the page, the other node gets all of its children, the page is still
// acknowledged, and the step notes the wait in words of its own.
func TestAFullAgentQueueIsAWaitWhenDispatching(t *testing.T) {
	runtime, p, broker := schedulingFixture(t, 2)
	agents := serveFakeAgents(t, broker, p, 16)
	agents.setRefuse(func(node string, _ execution.Job) bool { return node == "0" })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	control := agentservice.ScanRequest{ParentID: p.ID, Generation: p.Generation, Epoch: p.ScannerEpoch()}
	pages := 0
	for p.DispatchedThrough < 16 {
		if err := runtime.dispatch(ctx, p, control); err != nil {
			t.Fatal(err)
		}
		var err error
		if p, err = runtime.repo.Get(p.ID); err != nil {
			t.Fatal(err)
		}
		pages++
	}
	if agents.ackedThrough() != 16 {
		t.Fatal("acknowledged through", agents.ackedThrough())
	}
	children, err := runtime.repo.Children(p.ID, 0, 16)
	if err != nil {
		t.Fatal(err)
	}
	placed := map[string]int{}
	for _, child := range children {
		placed[child.Node.ID]++
	}
	if placed["0"] == 0 || placed["1"] == 0 {
		t.Fatal("both nodes should have children:", placed)
	}
	if got := agents.accepted("1"); len(got) != placed["1"] {
		t.Fatalf("node 1 got %d of its %d children", len(got), placed["1"])
	}
	if got := agents.accepted("0"); len(got) == 0 || len(got) > pages {
		t.Fatalf("node 0 was asked %d times in %d pages", len(got), pages)
	}
	if !runtime.hasNoRoom(p.ID, "0") || runtime.hasNoRoom(p.ID, "1") {
		t.Fatal("the full node was not noted")
	}
	problem := runtime.noRoomProblems(p, runtime.takeNoRoom(p.ID))
	if problem == nil || !strings.HasPrefix(problem.Error(), "Agent ") || !strings.HasSuffix(problem.Error(), " has no room for more unfinished child tasks for now (stopped tasks count until deleted); more work is sent as room frees") {
		t.Fatal(problem)
	}
}

// An observation whose redelivery a node refuses goes on reading that node's
// other children, keeps the node available and sends it nothing more that
// would add to its unfinished children; a later step sends the rest.
func TestAFullAgentQueueIsAWaitWhenRedelivering(t *testing.T) {
	runtime, p, broker := schedulingFixture(t, 1)
	children := assignSchedulingChildren(t, runtime, p, 3)
	agents := serveFakeAgents(t, broker, p, 0)
	running := execution.Record{Job: children[2].Job, Status: execution.Running, Attempt: 1, Counters: execution.Counters{Total: 1, TotalBytes: 1}}
	agents.setRecord("0", running)
	agents.setRefuse(func(string, execution.Job) bool { return true })
	p, err := runtime.repo.Get(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	available := map[string]bool{"0": true}
	if err := runtime.observeAvailable(ctx, p, 64, available); err != nil || !available["0"] {
		t.Fatal(err, available)
	}
	if got := agents.accepted("0"); len(got) != 1 || got[0] != children[0].Job.ChildID {
		t.Fatal(got)
	}
	observed, err := runtime.repo.Outstanding(p.ID, 2, 1)
	if err != nil || len(observed) != 1 || observed[0].Record == nil || observed[0].Record.Status != execution.Running {
		t.Fatal("the node's other children were not observed:", observed, err)
	}
	// A new step forgets the refusal; the node has room again.
	runtime.takeNoRoom(p.ID)
	agents.setRefuse(nil)
	if err := runtime.observeAvailable(ctx, p, 64, available); err != nil {
		t.Fatal(err)
	}
	if got := agents.accepted("0"); len(got) != 3 || got[1] != children[0].Job.ChildID || got[2] != children[1].Job.ChildID {
		t.Fatal(got)
	}
}
