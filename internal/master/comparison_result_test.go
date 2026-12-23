package master

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestComparisonRestoredPartitionChecksManifest(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a, n := batchAgent(t, f, "partition")
	c := f.master.comparisons
	req := comparisonTestRequest("part")
	req.Selection = &comparison.TaskSelection{TaskID: 1, Partition: &comparison.Partition{
		TargetTaskID: 2, Expected: 1, Include: &comparison.Manifest{ID: strings.Repeat("a", 64), TaskID: 2, Count: 1},
	}}
	putComparisonAssignment(t, f, n, req, c.now())
	g := comparisonGroup{ID: "group", TaskID: 1, Active: true, CreatedAt: c.now(), Mode: req.Mode, Parts: []comparisonPart{
		{TaskID: 1, Status: "EMPTY"}, {TaskID: 2, ID: req.ID, Status: "PENDING"},
	}}
	if err := f.db.Update(func(tx *state.Tx) error { return saveGroup(tx, g) }); err != nil {
		t.Fatal(err)
	}
	// The assignment is durable, but the Master stopped before the admission
	// reply. A different manifest can have the same target ID and length.
	req.Selection.Partition.Include.ID = strings.Repeat("b", 64)
	a.put(comparison.Progress{Request: req, Status: comparison.StateCompleted, Compared: 1, Matched: 1, SourceKeys: comparisonKeySample("photo")}, nil)
	batchStep(t, newComparisonAPI(f.master), 1)
	done := batchGroup(t, c, 1)
	if done.Active || done.Parts[1].Status != "UNVERIFIED" || done.Parts[1].Reason != "UNKNOWN" || len(a.calledWith("comparison_start")) != 0 {
		t.Fatal(done)
	}
}

func TestComparisonResultChecksAdmittedRequest(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "receipt")
	parent := batchTask(t, 1, n)
	putBatchTask(t, f, parent)
	for _, tc := range []struct {
		name   string
		change func(*comparison.Progress)
	}{
		{"source", func(p *comparison.Progress) { p.Source.Bucket = "unrelated" }},
		{"target", func(p *comparison.Progress) { p.Destination.Bucket = "unrelated" }},
		{"mode", func(p *comparison.Progress) { p.Mode = "metadata" }},
		{"revision", func(p *comparison.Progress) { p.StorageRevision++ }},
		{"directory", func(p *comparison.Progress) { p.Selection.SharedUnchecked = true }},
		{"unavailable", func(p *comparison.Progress) { p.Error = "Comparison results are unavailable on this node" }},
		{"counters", func(p *comparison.Progress) { p.Missing, p.Different = -1, 1 }},
		{"names", func(p *comparison.Progress) { p.SourceKeys = comparisonKeySample("a", "replacement") }},
		{"old agent", func(p *comparison.Progress) { p.SourceKeys = comparisonKeySample() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := batchCall(t, f, "POST", "", batchPreview(t, f, parent.ID), 202)
			part := batchStep(t, newComparisonAPI(f.master), parent.ID)
			finishBatchTask(t, a, part.ID)
			p, _ := a.progress(part.ID)
			tc.change(&p)
			a.put(p, nil)
			restarted := newComparisonAPI(f.master)
			batchStep(t, restarted, parent.ID)
			if got := restarted.taskSummary(t.Context(), parent); got != nil {
				t.Fatal("invalid task badge", got)
			}
			data := batchCall(t, f, "GET", "/"+start["id"].(string), nil, 200)
			result := data["groups"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)
			if result["status"] != "UNVERIFIED" || result["reason"] == nil {
				t.Fatal("batch certified incomplete work", result)
			}
		})
	}
}

func TestComparisonImmediateCompletionUsesSameProof(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "instant")
	p := batchTask(t, 1, n)
	putBatchTask(t, f, p)
	for _, wrong := range []bool{false, true} {
		a.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
			if cmd.Operation != "comparison_start" {
				return agenttransport.Response{}, false
			}
			var request comparison.Request
			if err := json.Unmarshal(cmd.Payload, &request); err != nil {
				return agenttransport.Response{Status: 400}, true
			}
			if wrong {
				request.DestinationPrefix = "other/"
			}
			reply, _ := fakeReply(200, comparison.Progress{Request: request, Status: comparison.StateCompleted, Compared: 2, Matched: 2, SourceKeys: p.SourceKeys})
			return reply, true
		})
		batchCall(t, f, "POST", "", batchPreview(t, f, p.ID), 202)
		batchStep(t, f.master.comparisons, p.ID)
		if got := detailComparison(t, f, p.ID); (got != nil) == wrong {
			t.Fatal(wrong, got)
		}
	}
}

func TestComparisonReEnrollmentRequiresOriginalResult(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "renew")
	p := batchTask(t, 1, n)
	putBatchTask(t, f, p)
	id := startTrackedComparison(t, f, p.ID, 202)
	finishBatchTask(t, a, id)
	complete, _ := a.progress(id)
	batchStep(t, f.master.comparisons, p.ID)
	if _, err := f.master.agents.registry.Revoke(n.ID); err != nil {
		t.Fatal(err)
	}
	next, replacement := batchAgent(t, f, "renew")
	if n.EnrollmentID == replacement.EnrollmentID || n.ID != replacement.ID {
		t.Fatal(n, replacement)
	}
	assert := func(want bool) {
		t.Helper()
		got := newComparisonAPI(f.master).taskSummary(t.Context(), p)
		if (got != nil) != want || got != nil && got.State != "MATCHED" {
			t.Fatal(want, got)
		}
	}
	assert(false)
	next.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		reply, _ := fakeReply(503, map[string]string{"message": "unavailable"})
		return reply, cmd.Operation == "comparison_list"
	})
	items, _ := listedComparisons(t, f)
	if items[id]["status"] != comparisonUnavailable {
		t.Fatal(items[id])
	}
	assert(false)
	next.setIntercept(nil)
	compact := complete
	compact.Selection = nil
	next.put(compact, nil)
	listedComparisons(t, f)
	assert(false)
	next.put(complete, nil)
	listedComparisons(t, f)
	assert(true)
	// The same verified enrollment can recover from a transient history
	// failure through the compact listing without fetching each result.
	next.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		reply, _ := fakeReply(503, map[string]string{"message": "unavailable"})
		return reply, cmd.Operation == "comparison_list"
	})
	listedComparisons(t, f)
	assert(false)
	next.setIntercept(nil)
	next.put(compact, nil)
	listedComparisons(t, f)
	assert(true)
	// A restore of an earlier or unrelated Agent result must also invalidate
	// an already confirmed route, even if the enrollment did not change.
	for _, edit := range []func(*comparison.Progress){
		func(p *comparison.Progress) { p.Status = comparison.StateInterrupted },
		func(p *comparison.Progress) { p.Destination.Bucket = "another" },
		func(p *comparison.Progress) { p.Error = "Comparison results are unavailable on this node" },
	} {
		bad := complete
		edit(&bad)
		next.put(bad, nil)
		listedComparisons(t, f)
		assert(false)
		next.put(complete, nil)
		if code, reply := comparisonGet(t, f, "GET", "/api/master/comparisons/"+id, "", nil); code != 200 {
			t.Fatal(code, reply)
		}
		assert(true)
	}
}
