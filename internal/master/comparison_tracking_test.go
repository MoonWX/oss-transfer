package master

import (
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func startTrackedComparison(t *testing.T, f *agentHTTPFixture, id int64, want int) string {
	t.Helper()
	code, reply := comparisonGet(t, f, "POST", "/api/master/comparisons", "", map[string]any{"taskId": id, "mode": "content", "checkers": 3})
	if code != want {
		t.Fatalf("start = %d want %d: %v", code, want, reply)
	}
	result, _ := reply["id"].(string)
	return result
}

func TestComparisonTrackingDirectAndRestart(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "tracked")
	p := batchTask(t, 1, n)
	putBatchTask(t, f, p)
	c := f.master.comparisons
	plan, err := c.planComparison(t.Context(), []task.Parent{p})
	if err != nil {
		t.Fatal(err)
	}
	id := startTrackedComparison(t, f, p.ID, 202)
	g := batchGroup(t, c, p.ID)
	if !g.Active || g.ID != id || g.Mode != "content" || g.Checkers != 3 || g.OneWay || g.Token != plan.Token || len(g.Parts) != 1 || !g.FinishedAt.IsZero() {
		t.Fatal(g)
	}
	part := g.Parts[0]
	if part.ID != id || part.Node != n.ID || !part.Standalone || !part.Probe || part.Unverified || part.Expected != 2 || part.Status != "RUNNING" {
		t.Fatal(part)
	}
	startTrackedComparison(t, f, p.ID, 409)
	// A recovered observer can only look up the original ID. A bidirectional
	// comparison may count additional keys found at the destination.
	r, _ := a.progress(id)
	r.Status, r.Compared, r.Matched, r.Extra = comparison.StateCompleted, 3, 2, 1
	r.ExpiresAt = c.now().UTC().Add(24 * time.Hour)
	a.put(r, nil)
	restarted := newComparisonAPI(f.master)
	part = batchStep(t, restarted, p.ID)
	if part.Status != "COMPLETED" || part.Matched != 2 || part.Compared != 3 || part.Extra != 1 || !part.ExpiresAt.Equal(r.ExpiresAt) || len(a.calledWith("comparison_start")) != 1 {
		t.Fatal(part, a.operations())
	}
	if done := batchGroup(t, c, p.ID); done.Active || done.FinishedAt.IsZero() {
		t.Fatal(done)
	}
	next := startTrackedComparison(t, f, p.ID, 202)
	// This earlier observation must not replace the newer active run.
	g.Parts[0] = part
	g.Active = false
	if err := f.db.Update(func(tx *state.Tx) error {
		return saveDirectObservation(tx, g, comparisonObservation{nodeSession(n), r})
	}); err != nil {
		t.Fatal(err)
	}
	c.observeDirect(id, r, nodeSession(n))
	if got := batchGroup(t, c, p.ID); got.ID != next || !got.Active {
		t.Fatal(got)
	}
	finishBatchTask(t, a, next)
	if code, body := comparisonGet(t, f, "GET", "/api/master/comparisons/"+next, "", nil); code != 200 {
		t.Fatal(code, body)
	}
	done := batchGroup(t, c, p.ID)
	if done.Active || done.Parts[0].Status != "COMPLETED" || done.Parts[0].Matched != 2 {
		t.Fatal(done)
	}
}

func TestComparisonTrackingRejectAndRollback(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "refusal")
	p := batchTask(t, 1, n)
	putBatchTask(t, f, p)
	c := f.master.comparisons
	reject := func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		return agenttransport.Response{Status: 429, Payload: json.RawMessage(`{"message":"busy"}`)}, cmd.Operation == "comparison_start"
	}
	a.setIntercept(reject)
	startTrackedComparison(t, f, p.ID, 503)
	if g, err := c.group(p.ID); err != nil || g.ID != "" {
		t.Fatal(g, err)
	}
	a.setIntercept(nil)
	in := batchPreview(t, f, p.ID)
	batchCall(t, f, "POST", "", in, 202)
	startTrackedComparison(t, f, p.ID, 409)
	part := batchStep(t, c, p.ID)
	finishBatchTask(t, a, part.ID)
	batchStep(t, c, p.ID)
	before := batchGroup(t, c, p.ID)
	a.setIntercept(reject)
	startTrackedComparison(t, f, p.ID, 503)
	if after := batchGroup(t, c, p.ID); !reflect.DeepEqual(before, after) {
		t.Fatal("refusal replaced previous run", before, after)
	}
	assignments, err := c.assignments()
	if err != nil || len(assignments) != 1 || assignments[0].Request.ID != part.ID {
		t.Fatal(err, assignments)
	}
	if err := f.db.View(func(tx *state.Tx) error {
		var id int64
		if active, err := tx.Get(comparisonGroups, "active/"+groupKey(p.ID), &id); err != nil {
			return err
		} else if active {
			return errors.New("refusal left an active index")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestComparisonTrackingAdmissionAndUnknownReply(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "unknown")
	p := batchTask(t, 1, n)
	p.Status = "PARTIAL_FAILED"
	putBatchTask(t, f, p)
	c := f.master.comparisons
	entered, release := make(chan struct{}), make(chan struct{})
	notify, unblock := sync.OnceFunc(func() { close(entered) }), sync.OnceFunc(func() { close(release) })
	defer unblock()
	a.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		if cmd.Operation != "comparison_start" {
			return agenttransport.Response{}, false
		}
		notify()
		<-release
		return agenttransport.Response{Status: 500, Payload: json.RawMessage(`{"message":"uncertain"}`)}, true
	})
	type reply struct {
		code int
		data map[string]any
		err  error
	}
	result := make(chan reply, 1)
	go func() {
		code, _, body, err := localizedRequest(f.http.Client(), "POST", f.http.URL+"/api/master/comparisons", f.admin, "", map[string]any{"taskId": p.ID, "mode": "content"})
		result <- reply{code, body, err}
	}()
	select {
	case <-entered:
	case <-result:
		t.Fatal("start did not reach Agent")
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	g := batchGroup(t, c, p.ID)
	if _, _, err := c.comparisonNode(g.ID); err != nil {
		t.Fatal(err)
	}
	if got := batchStep(t, c, p.ID); got.Status != "RUNNING" || len(a.calledWith("comparison_rows")) != 0 {
		t.Fatal("queried during admission", got)
	}
	startTrackedComparison(t, f, p.ID, 409)
	unblock()
	if got := <-result; got.err != nil || got.code != 502 || got.data["id"] != g.ID {
		t.Fatal("uncertain reply lost its ID", got, g)
	}
	if got := batchStep(t, newComparisonAPI(f.master), p.ID); got.Status != "UNVERIFIED" || got.Reason != "UNAVAILABLE" || len(a.calledWith("comparison_start")) != 1 {
		t.Fatal(got, a.operations())
	}
}

func TestComparisonTrackingOnlyStableTasks(t *testing.T) {
	f := newAgentHTTPFixture(t)
	snapshot := createComparisonStorage(t, f)
	c := f.master.comparisons
	_, node := batchAgent(t, f, "scope")
	p := batchTask(t, 1, node)
	p.Spec.SharedCheckSkipped = true
	selection := &comparison.TaskSelection{TaskID: p.ID, SharedUnchecked: true}
	r := comparison.Request{ID: "test", Mode: comparison.SizeOnly, OneWay: true, Selection: selection}
	direct, err := c.trackDirect(t.Context(), taskComparisonScope{parent: &p}, r, snapshot)
	if err != nil || direct == nil || !direct.group.OneWay || !direct.group.Parts[0].Unverified {
		t.Fatal(err, direct)
	}
	for _, owner := range []*task.Parent{nil, {Status: "COMPLETED", ScanComplete: true}, {Status: "COMPLETED", DispatchedObjects: 4}, {Status: "RUNNING", ScanComplete: true, DispatchedObjects: 4}} {
		if tracked, err := c.trackDirect(t.Context(), taskComparisonScope{parent: owner}, r, snapshot); tracked != nil || err != nil {
			t.Fatal("unexpected tracking", tracked, err)
		}
	}
}

func TestComparisonTrackingResumeKeepsAttempt(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, node := batchAgent(t, f, "resumed")
	p := batchTask(t, 1, node)
	putBatchTask(t, f, p)
	c := f.master.comparisons
	id := startTrackedComparison(t, f, p.ID, 202)
	route := "/api/master/comparisons/" + id
	if code, result := comparisonGet(t, f, "POST", route+"/cancel", "", nil); code != 200 {
		t.Fatal(code, result)
	}
	canceled := batchGroup(t, c, p.ID)
	old, _ := a.progress(id)
	if canceled.Active || canceled.Parts[0].Status != "UNVERIFIED" || canceled.FinishedAt.IsZero() {
		t.Fatal(canceled)
	}
	if code, result := comparisonGet(t, f, "POST", route+"/resume", "", nil); code != 202 {
		t.Fatal(code, result)
	}
	// A late reply from before resume must not win a race with the new
	// attempt, even when both observations name the very same result ID.
	c.observeDirect(id, old, nodeSession(node))
	if err := f.db.Update(func(tx *state.Tx) error {
		return saveDirectObservation(tx, canceled, comparisonObservation{nodeSession(node), old})
	}); err != nil {
		t.Fatal(err)
	}
	resumed := batchGroup(t, c, p.ID)
	if !resumed.Active || resumed.ID != id || resumed.Parts[0].Resumes != 1 || resumed.Token != canceled.Token || !resumed.FinishedAt.IsZero() {
		t.Fatal(resumed)
	}
	finishBatchTask(t, a, id)
	if done := batchStep(t, newComparisonAPI(f.master), p.ID); done.Status != "COMPLETED" || done.Resumes != 1 || len(a.calledWith("comparison_start")) != 1 {
		t.Fatal(done, a.operations())
	}
}

func TestComparisonTrackingRejectsChangedProof(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, node := batchAgent(t, f, "changed")
	p := batchTask(t, 1, node)
	putBatchTask(t, f, p)
	id := startTrackedComparison(t, f, p.ID, 202)
	wrong, _ := a.progress(id)
	wrong.Selection.Filters = nil
	wrong.Status, wrong.Compared, wrong.Matched = comparison.StateCompleted, 2, 2
	a.put(wrong, nil)
	if got := batchStep(t, f.master.comparisons, p.ID); got.Status != "UNVERIFIED" {
		t.Fatal(got)
	}
}
