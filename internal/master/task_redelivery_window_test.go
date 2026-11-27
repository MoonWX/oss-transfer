package master

import (
	"context"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// resumedTask is a one-node task whose n child tasks all failed, resumed to a
// new generation: every child task is outstanding again, and the node keeps
// each one's record of the old generation with status.
func resumedTask(t *testing.T, n int, status execution.Status) (*taskRuntime, task.Parent, *fakeAgents) {
	t.Helper()
	runtime, p, broker := schedulingFixture(t, 1)
	children := assignSchedulingChildren(t, runtime, p, n)
	failed := func(child task.Child) execution.Record {
		return execution.Record{Job: child.Job, Status: execution.Failed, Attempt: 1, Counters: execution.Counters{Total: 1, TotalBytes: 1, Failed: 1, FailedBytes: 1}}
	}
	for start := 0; start < n; start += 256 {
		var observations []task.Observation
		for _, child := range children[start:min(start+256, n)] {
			observations = append(observations, task.Observation{Number: child.Job.Number, Record: failed(child)})
		}
		if err := runtime.repo.ObserveBatch(p.ID, p.Generation, observations); err != nil {
			t.Fatal(err)
		}
	}
	p, err := runtime.repo.Stop(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.repo.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if p, _, err = runtime.repo.RequestResume(p.ID, nil); err != nil {
		t.Fatal(err)
	}
	for ready := false; !ready; {
		if ready, err = runtime.repo.PrepareResume(p.ID, p.Generation); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.repo.Resumed(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if p, err = runtime.repo.Get(p.ID); err != nil || p.Status != "RUNNING" || p.Generation != 2 {
		t.Fatal(p.Status, p.Generation, err)
	}
	agents := serveFakeAgents(t, broker, p, 0)
	for _, child := range children {
		record := failed(child)
		record.Status = status
		agents.setRecord("0", record)
	}
	return runtime, p, agents
}

// reportQueued makes the node report 32 run slots, and the task's queued
// child tasks as base plus those it accepted in the new generation.
func reportQueued(agents *fakeAgents, p task.Parent, base *int) {
	agents.mu.Lock()
	defer agents.mu.Unlock()
	agents.report = func(node string, reply *agentservice.ChildRecordsResponse) {
		accepted := 0
		for _, record := range agents.records[node] {
			if record.Job.Generation == p.Generation && record.Status == execution.Waiting {
				accepted++
			}
		}
		reply.Execution = &agentservice.ChildExecution{MaxConcurrentChildren: 32, MaxUnfinishedChildren: execution.DefaultMaxPendingJobs, UnfinishedChildren: int64(*base + accepted),
			Parents: []agentservice.ParentChildren{{ParentID: p.ID, QueuedChildren: *base + accepted}}}
	}
}

func (a *fakeAgents) setBase(base *int, value int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	*base = value
}

// Retrying a task's failed child tasks redelivers them to a node that reports
// only within the task's window there: with 10 queued and a window of 64, an
// observation redelivers 54, and once the node has run some, the next one
// sends that many more.
func TestRetriedChildTasksAreRedeliveredWithinTheTasksWindow(t *testing.T) {
	runtime, p, agents := resumedTask(t, 200, execution.Failed)
	base := 10
	reportQueued(agents, p, &base)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	available := map[string]bool{"0": true}
	if err := runtime.observeAvailable(ctx, p, 64, available); err != nil {
		t.Fatal(err)
	}
	if got := len(agents.accepted("0")); got != 54 {
		t.Fatal("redelivered:", got)
	}
	agents.setBase(&base, 10-40) // The node ran 40 of the 64 queued.
	runtime.takeNoRoom(p.ID)
	if err := runtime.observeAvailable(ctx, p, 64, available); err != nil {
		t.Fatal(err)
	}
	if got := len(agents.accepted("0")); got != 94 {
		t.Fatal("redelivered after the node had room:", got)
	}
}

// A redelivery that adds nothing to the node's unfinished child tasks is not
// limited, and a node that does not report redelivers as before.
func TestRedeliveriesThatAddNothingOrGoToOlderAgentsAreNotLimited(t *testing.T) {
	runtime, p, agents := resumedTask(t, 100, execution.Waiting)
	base := 100
	reportQueued(agents, p, &base)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := runtime.observeAvailable(ctx, p, 64, map[string]bool{"0": true}); err != nil {
		t.Fatal(err)
	}
	if got := len(agents.accepted("0")); got != 64 {
		t.Fatal("readmitted waiting child tasks:", got)
	}
	runtime, p, agents = resumedTask(t, 100, execution.Failed)
	if err := runtime.observeAvailable(ctx, p, 64, map[string]bool{"0": true}); err != nil {
		t.Fatal(err)
	}
	if got := len(agents.accepted("0")); got != 64 {
		t.Fatal("redelivered to a node that does not report:", got)
	}
}
