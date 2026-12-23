package master

import (
	"fmt"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func comparisonKeySample(keys ...string) (coverage objectfilter.Coverage) {
	for _, key := range keys {
		coverage.Add(key)
	}
	return
}

func detailComparison(t *testing.T, f *agentHTTPFixture, id int64) map[string]any {
	t.Helper()
	code, response := comparisonGet(t, f, "GET", fmt.Sprintf("/api/master/tasks/%d", id), "", nil)
	if code != 200 {
		t.Fatal(code, response)
	}
	summary, _ := response["data"].(map[string]any)["comparisonSummary"].(map[string]any)
	return summary
}

func TestTaskComparisonSummaryFollowsBatchAndInvalidates(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "summary")
	p := batchTask(t, 1, n)
	// Create the listing index as well, then supply the terminal counters.
	created, _, err := f.master.tasks.repo.Create(p.Spec, "comparison-summary")
	if err != nil {
		t.Fatal(err)
	}
	p.ID = created.ID
	p.SourceKeys = comparisonKeySample("a", "b")
	putBatchTask(t, f, p)
	if v := detailComparison(t, f, p.ID); v != nil {
		t.Fatal(v)
	}
	in := batchPreview(t, f, p.ID)
	b := batchCall(t, f, "POST", "", in, 202)
	if v := detailComparison(t, f, p.ID); v["state"] != "RUNNING" || v["comparisonId"] != nil || v["batchId"] != b["id"] {
		t.Fatal("pending batch must not link to an unassigned ID", v)
	}
	c := f.master.comparisons
	part := batchStep(t, c, p.ID)
	if v := detailComparison(t, f, p.ID); v["state"] != "RUNNING" || v["comparisonId"] != part.ID {
		t.Fatal("missing running result", v)
	}
	finishBatchTask(t, a, part.ID)
	progress, _ := a.progress(part.ID)
	progress.SourceKeys = p.SourceKeys
	a.put(progress, nil)
	if done := batchStep(t, c, p.ID); done.Status != "COMPLETED" {
		t.Fatal(done)
	}
	a.resetCalls()
	got := detailComparison(t, f, p.ID)
	if got["state"] != "MATCHED" || got["comparisonId"] != part.ID || got["mode"] != comparison.SizeOnly ||
		got["oneWay"] != true || got["objects"] != float64(2) || got["targets"] != float64(1) ||
		got["differences"] != float64(0) || got["createdAt"] == nil || got["finishedAt"] == nil {
		t.Fatal(got)
	}
	if value := newComparisonAPI(f.master).taskSummary(t.Context(), p); value == nil || value.ComparisonID != part.ID {
		t.Fatal("summary must survive dispatcher replacement", value)
	}
	code, list := comparisonGet(t, f, "GET", "/api/master/status", "", nil)
	rows, _ := list["tasks"].([]any)
	if code != 200 || len(rows) != 1 || rows[0].(map[string]any)["comparisonSummary"] != nil {
		t.Fatal("details only", code, list)
	}
	if calls := a.operations(); len(calls) != 0 {
		t.Fatal("task reads must not fetch or restart comparisons", calls)
	}
	stale := p
	stale.Generation++
	putBatchTask(t, f, stale)
	if v := detailComparison(t, f, p.ID); v != nil {
		t.Fatal("retry", v)
	}
	stale = p
	stale.Spec.Prefix = "changed/"
	putBatchTask(t, f, stale)
	if v := detailComparison(t, f, p.ID); v != nil {
		t.Fatal("scope change", v)
	}
	putBatchTask(t, f, p)
	assignment, _, err := c.comparisonNode(part.ID)
	if err != nil {
		t.Fatal(err)
	}
	replace := func(enrollment string) {
		t.Helper()
		assignment.EnrollmentID = enrollment
		if err := f.db.Update(func(tx *state.Tx) error { return tx.Put(comparisonAssignmentsBucket, part.ID, assignment) }); err != nil {
			t.Fatal(err)
		}
	}
	replace("old-enrollment")
	if v := detailComparison(t, f, p.ID); v != nil {
		t.Fatal("offline or replaced Agent", v)
	}
	replace(n.EnrollmentID)
	if v := detailComparison(t, f, p.ID); v["state"] != "MATCHED" {
		t.Fatal("restored assignment", v)
	}
	if err := c.forget(part.ID); err != nil {
		t.Fatal(err)
	}
	if v := detailComparison(t, f, p.ID); v != nil {
		t.Fatal("deleted comparison", v)
	}
}

func TestTaskComparisonSummaryRequiresAllDestinations(t *testing.T) {
	now := time.Date(2026, 4, 8, 0, 0, 0, 0, time.UTC)
	plan := comparisonPlan{Targets: []comparisonTarget{{TaskID: 1}, {TaskID: 2, Expected: 2}, {TaskID: 3, Expected: 1}}}
	group := comparisonGroup{ID: "group", TaskID: 1, CreatedAt: now, Mode: "content", Parts: []comparisonPart{
		{TaskID: 1, Status: "EMPTY"}, {TaskID: 2, Status: "COMPLETED", ID: "a", Compared: 2, Matched: 2}, {TaskID: 3, Status: "COMPLETED", ID: "b", Compared: 1, Matched: 1},
	}}
	group.SourceKeys = comparisonKeySample("a", "b", "c")
	group.Parts[1].SourceKeys = comparisonKeySample("b", "a")
	group.Parts[2].SourceKeys = comparisonKeySample("c")
	group.TargetKeys = []objectfilter.Coverage{{}, group.Parts[1].SourceKeys, group.Parts[2].SourceKeys}
	plan.sourceKeys = group.SourceKeys
	if got := comparisonConclusion(group, plan, now); got == nil || got.State != "MATCHED" || got.Targets != 2 || got.Objects != 3 || got.ComparisonID != "" || !got.OneWay || !got.FinishedAt.IsZero() {
		t.Fatal(got)
	}
	for name, edit := range map[string]func(*comparisonPart){
		"unverified share":   func(p *comparisonPart) { p.Unverified = true },
		"older agent":        func(p *comparisonPart) { p.SourceKeys = objectfilter.Coverage{} },
		"same count new key": func(p *comparisonPart) { p.SourceKeys = comparisonKeySample("d") },
		"pending probe":      func(p *comparisonPart) { p.Probe = true },
		"unknown outcome":    func(p *comparisonPart) { p.Reason = "UNKNOWN" },
		"missing assignment": func(p *comparisonPart) { p.ID = "" },
		"canceled":           func(p *comparisonPart) { p.Status = "UNVERIFIED" },
		"unfinished":         func(p *comparisonPart) { p.Status = "RUNNING" },
		"wrong task":         func(p *comparisonPart) { p.TaskID = 2 },
		"missing object":     func(p *comparisonPart) { p.Compared = 0; p.Matched = 0 },
		"over count":         func(p *comparisonPart) { p.Compared = 2 },
		"expired":            func(p *comparisonPart) { p.ExpiresAt = now },
		"wrong result type":  func(p *comparisonPart) { p.Standalone = true },
	} {
		t.Run(name, func(t *testing.T) {
			g := group
			g.Parts = append([]comparisonPart(nil), group.Parts...)
			edit(&g.Parts[2])
			if got := comparisonConclusion(g, plan, now); got != nil {
				t.Fatal(got)
			}
		})
	}
	swapped := group
	swapped.Parts = append([]comparisonPart(nil), group.Parts...)
	swapped.Parts[1].SourceKeys = comparisonKeySample("a", "c")
	swapped.Parts[2].SourceKeys = comparisonKeySample("b")
	if got := comparisonConclusion(swapped, plan, now); got != nil {
		t.Fatal("the union is right, but two destinations exchanged keys", got)
	}
	group.Parts = group.Parts[:2]
	if got := comparisonConclusion(group, plan, now); got != nil {
		t.Fatal("missing destination", got)
	}
}

func TestTaskComparisonSummaryTreatsExtrasAsDifferences(t *testing.T) {
	now := time.Date(2026, 4, 8, 0, 0, 0, 0, time.UTC)
	plan := comparisonPlan{base: comparison.Request{Scope: comparison.TaskPrefix}, Targets: []comparisonTarget{{TaskID: 7, Expected: 2}}}
	g := comparisonGroup{ID: "group", TaskID: 7, CreatedAt: now, Mode: "metadata", Parts: []comparisonPart{
		{TaskID: 7, Status: "COMPLETED", Standalone: true, ID: "single", Expected: 2, Compared: 3, Matched: 2, Extra: 1},
	}}
	g.SourceKeys = comparisonKeySample("x", "y")
	plan.sourceKeys, g.Parts[0].SourceKeys = g.SourceKeys, g.SourceKeys
	if got := comparisonConclusion(g, plan, now); got == nil || got.State != "DIFFERENT" || got.Differences != 1 || got.OneWay || got.Objects != 2 {
		t.Fatal(got)
	}
	g.OneWay = true
	if got := comparisonConclusion(g, plan, now); got != nil {
		t.Fatal("extra keys in one-way result", got)
	}
	g.OneWay = false
	g.Parts[0].Extra = 0
	if got := comparisonConclusion(g, plan, now); got != nil {
		t.Fatal("source count changed", got)
	}
}
