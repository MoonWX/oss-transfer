package master

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestTransferHistoryOnlyInDetail(t *testing.T) {
	f, p := progressMasterFixture(t, 2)
	for _, node := range p.Spec.Nodes {
		serveProgressAgent(t, f, node, func(c agenttransport.Command) (any, error) {
			if c.Operation != "task_metrics" {
				return nil, fmt.Errorf("unexpected operation %s", c.Operation)
			}
			reply := requestMetrics(p, nodecontrol.TaskRequestRates{Get: 1, Head: 2, Put: 1}, nodecontrol.NodeRequestLimits{})
			reply.BytesPerSecond = 512
			return reply, nil
		})
	}
	f.master.tasks.sampleRates(context.Background(), p)
	if _, ok := f.master.taskView(p)["transferHistory"]; ok {
		t.Fatal("history repeated in task list")
	}
	for range 2 {
		status, body := request(t, f.http.Client(), "GET", fmt.Sprintf("%s/api/master/tasks/%d", f.http.URL, p.ID), f.admin, nil)
		if status != 200 {
			t.Fatal(status)
		}
		rows := body["data"].(map[string]any)["transferHistory"].([]any)
		if len(rows) != 1 {
			t.Fatalf("reads must not create samples: %v", rows)
		}
		row := rows[0].(map[string]any)
		rates := row["requests"].(map[string]any)
		if row["bytesPerSecond"] != float64(1024) || row["objects"] != float64(0) || rates["head"] != float64(4) || rates["put"] != float64(2) {
			t.Fatalf("incomplete sample %v", row)
		}
	}
}

func TestTransferHistoryCountsGapsAndGenerations(t *testing.T) {
	rt := new(taskRuntime)
	p := task.Parent{ID: 1, Generation: 2}
	sample := taskRateCache{generation: p.Generation, observed: time.Unix(1700000000, 0), valid: true, requests: &nodecontrol.TaskRequestRates{Head: 3}}
	sample.progress = &task.ProgressProjection{Parent: p}
	sample.progress.Parent.Counters.Succeeded = 27
	rt.recordTransfer(p, sample)
	sample.requests.Head = 5
	sample.progress = nil
	sample.observed = sample.observed.Add(time.Second)
	sample.valid = false
	sample.partial = true
	sample.total = 99
	p.Counters.Succeeded = 29
	rt.recordTransfer(p, sample)
	sample.requests = nil
	sample.valid = true
	sample.partial = false
	sample.observed = sample.observed.Add(time.Second)
	rt.recordTransfer(p, sample)
	got := rt.transferHistory(p)
	if len(got) != 3 || got[0].Objects != 27 || *got[0].Speed != 0 || got[0].Requests.Head != 3 || got[1].Objects != 29 || got[1].Speed != nil || got[1].Requests != nil || *got[2].Speed != 99 || got[2].Requests != nil {
		t.Fatalf("bad gaps or projection: %v", got)
	}
	old := p
	p.Generation++
	if rt.transferHistory(p) != nil {
		t.Fatal("previous run shown")
	}
	sample.generation = p.Generation
	rt.recordTransfer(p, sample)
	sample.generation = old.Generation
	rt.recordTransfer(old, sample)
	if rt.transferHistory(old) != nil || len(rt.transferHistory(p)) != 1 {
		t.Fatal("old sample reused")
	}
}
func TestTransferHistoryFinalCountBetweenSamples(t *testing.T) {
	rt := new(taskRuntime)
	p := task.Parent{ID: 1, Generation: 1, Status: "RUNNING"}
	now := time.Unix(1700000000, 0)
	p.Counters.Succeeded = 588
	rt.recordTransfer(p, taskRateCache{generation: 1, observed: now, valid: true, total: 10})
	end := now.Add(350 * time.Millisecond)
	p.FinishedAt = &end
	p.Counters.Succeeded = 600
	for _, status := range []string{"COMPLETED", "STOPPED", "FAILED", "PARTIAL_FAILED"} {
		p.Status = status
		got := rt.transferHistory(p)
		if len(got) != 2 || got[0].Objects != 588 || got[1].At != end.UnixMilli() || got[1].Objects != 600 || got[1].Speed != nil || got[1].Requests != nil {
			t.Fatalf("%s final point = %+v", status, got)
		}
	}
	end = now
	if got := rt.transferHistory(p); len(got) != 1 || got[0].Objects != 600 || got[0].Speed == nil {
		t.Fatalf("same millisecond = %+v", got)
	}
	if rt.history[p.ID].points[0].Objects != 588 {
		t.Fatal("detail reads mutated the original sample")
	}
	end = now.Add(transferWindow + time.Second)
	if got := rt.transferHistory(p); len(got) > 0 {
		t.Fatalf("stale history = %+v", got)
	}
}

func TestTransferHistoryBoundsAndConcurrentRead(t *testing.T) {
	rt := new(taskRuntime)
	p := task.Parent{ID: 1, Generation: 1}
	epoch := time.Unix(1700000000, 0)
	write := func(parent task.Parent, i int) {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		rt.recordTransfer(parent, taskRateCache{generation: parent.Generation, observed: epoch.Add(time.Duration(i) * time.Second), valid: true, total: float64(i)})
	}
	write(p, 0)
	first := rt.transferHistory(p)
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		for i := 1; i <= maxTransferPoints*2; i++ {
			write(p, i)
		}
	}()
	for range 50 {
		view := rt.transferHistory(p)
		for i := 1; i < len(view); i++ {
			if view[i-1].At >= view[i].At {
				t.Errorf("out of order points %d", i)
				break
			}
		}
	}
	group.Wait()
	got := rt.transferHistory(p)
	if len(got) != maxTransferPoints || *got[0].Speed != float64(maxTransferPoints+1) || *first[0].Speed != 0 {
		t.Fatal("unbounded window or stale reference")
	}
	last := 2 * maxTransferPoints
	write(p, last+30)
	write(p, last+30)
	if len(rt.transferHistory(p)) != maxTransferPoints-29 {
		t.Fatal("duplicate timestamp or expired samples")
	}
	write(p, last+900)
	if len(rt.transferHistory(p)) != 1 {
		t.Fatal("idle period retained")
	}
	write(p, 1)
	if len(rt.transferHistory(p)) != 1 || *rt.transferHistory(p)[0].Speed != 1 {
		t.Fatal("clock rollback")
	}
	for n := 2; n <= maxTransferHistories+1; n++ {
		write(task.Parent{ID: int64(n), Generation: 1}, n)
	}
	if len(rt.history) != maxTransferHistories || rt.transferHistory(p) != nil {
		t.Fatal("least recently sampled task was not evicted")
	}
}
