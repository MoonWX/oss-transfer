package master

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// The fixture has one original file, two keys assigned to a second local
// path (one was skipped), and one key assigned to another bucket.
func checkRecoveryComparison(t *testing.T, f *agentHTTPFixture, orig task.Parent, node task.Node, root, dest string, lists *atomic.Int32) {
	t.Helper()
	c := f.master.comparisons
	base := fmt.Sprintf("/api/master/tasks/%d/comparison-", orig.ID)
	call := func(method, route string, payload any, want int) map[string]any {
		t.Helper()
		code, result := comparisonGet(t, f, method, base+route, "", payload)
		if code != want {
			t.Fatalf("%s %s = %d %v", method, route, code, result)
		}
		data, _ := result["data"].(map[string]any)
		return data
	}
	if code, _ := request(t, f.http.Client(), "GET", f.http.URL+base+"group", "", nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ := request(t, f.http.Client(), "POST", f.http.URL+base+"group", "", nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ := comparisonGet(t, f, "POST", "/api/master/comparisons", "", map[string]any{"mode": "size-only", "taskId": orig.ID}); code != 409 {
		t.Fatal("ordinary comparison would widen scope", code)
	}
	scope := call("GET", "scope", nil, 200)
	plan := scope["group"].(map[string]any)
	targets := plan["targets"].([]any)
	if len(targets) != 3 || scope["sourcePrefix"] != "objects/" || scope["destPrefix"] != "photos/" {
		t.Fatal(scope)
	}
	for i, count := range []float64{1, 2, 1} {
		if targets[i].(map[string]any)["expected"] != count {
			t.Fatal(targets)
		}
	}
	t.Log("planned object counts", 1, 2, 1)
	second := int64(targets[1].(map[string]any)["taskId"].(float64))
	if code, reply := comparisonGet(t, f, "GET", fmt.Sprintf("/api/master/tasks/%d/comparison-scope", second), "", nil); code != 200 || !reflect.DeepEqual(reply["data"], scope) {
		t.Fatal("the child should resolve to the original allocation", reply)
	}
	if code, _ := comparisonGet(t, f, "POST", "/api/master/comparisons", "", map[string]any{"taskId": second, "mode": "size-only"}); code != 409 {
		t.Fatal("child started an unscoped comparison", code)
	}
	in := groupInput{Token: "old", Mode: "content", Checkers: 3}
	call("POST", "group", in, 409)
	in.Token = plan["token"].(string)
	in.Nodes = map[int64]string{orig.ID: "not-bound"}
	call("POST", "group", in, 400)
	in.Nodes = map[int64]string{orig.ID: node.ID, second: node.ID}
	call("POST", "group", map[string]any{"token": in.Token, "mode": "content", "sourceBucket": "other"}, 400)
	if g := call("GET", "group", nil, 200); g != nil {
		t.Fatal(g)
	}
	// Same-size wrong content on the recovery destination. Neither an old
	// copy there nor a leftover at the original path may influence routing.
	filename := filepath.Join(dest, "photos", "002")
	for name, value := range map[string]string{filename: "x-xxxxxx", filepath.Join(root, "photos", "001"): "noise", filepath.Join(dest, "photos", "unrelated"): "noise"} {
		if err := os.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := lists.Load()
	start := call("POST", "group", in, 202)
	call("POST", "group", in, 409)
	if start["active"] != true {
		t.Fatal(start)
	}
	// No browser requests drive the comparisons. Recreate the dispatcher
	// between steps, as a Master would after a restart.
	drive := func() comparisonGroup {
		t.Helper()
		for {
			g, e := c.group(orig.ID)
			if e != nil {
				t.Fatal(e)
			}
			if !g.Active {
				return g
			}
			for _, part := range g.Parts {
				if part.Status == "RUNNING" {
					waitComparison(t, f, part.ID, comparison.StateRunning)
				}
			}
			if _, err := newComparisonAPI(f.master).stepGroup(t.Context(), orig.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	g := drive()
	if len(g.Parts) != 3 || g.ID != start["id"] {
		t.Fatal(g)
	}
	for _, id := range []int64{orig.ID, second} {
		summary := detailComparison(t, f, id)
		if summary["state"] != "DIFFERENT" || summary["differences"] != float64(1) ||
			summary["objects"] != float64(4) || summary["targets"] != float64(3) ||
			summary["rootTaskId"] != float64(orig.ID) || summary["comparisonId"] != nil {
			t.Fatalf("task %d should show the full family result: %v", id, summary)
		}
	}
	for i, part := range g.Parts {
		if part.Status != "COMPLETED" || part.Compared != []int64{1, 2, 1}[i] || part.Matched != 1 {
			t.Fatalf("part %d: %+v", i, g)
		}
		t.Logf("destination %d compared=%d matched=%d", i, part.Compared, part.Matched)
	}
	if lists.Load() != before+1 {
		t.Fatalf("source was listed %d times", lists.Load()-before)
	}
	if out := call("GET", "group", nil, 200); out["active"] != false || out["id"] != g.ID {
		t.Fatal(out)
	}
	result := waitComparison(t, f, g.Parts[1].ID)
	if result["different"] != float64(1) || !strings.Contains(fmt.Sprint(result["items"]), "photos/002") {
		t.Fatal(result)
	}
	if data, err := os.ReadFile(filename); err != nil || string(data) != "x-xxxxxx" {
		t.Fatal("comparison wrote to the target", err)
	}
	if err := os.WriteFile(filename, []byte("object-2"), 0600); err != nil {
		t.Fatal(err)
	}
	in.Previous = g.ID
	in.Retry = second
	in.Nodes = map[int64]string{second: node.ID}
	call("POST", "group", in, 202)
	fixed := drive()
	if summary := detailComparison(t, f, orig.ID); summary["state"] != "MATCHED" || summary["mode"] != "content" {
		t.Fatal("missing complete result after targeted retry", summary)
	}
	if fixed.Parts[0] != g.Parts[0] || fixed.Parts[2] != g.Parts[2] || fixed.Parts[1].Matched != 2 || fixed.Parts[1].ID == g.Parts[1].ID || lists.Load() != before+1 {
		t.Fatal(fixed)
	}
	call("POST", "group", in, 409)
	// Simulate a Master stopping after persisting the assignment but before
	// recording the RPC result. A disconnected Agent must only be queried
	// about the assigned ID, never offered the same work a second time.
	offline := offlineComparisonNode(t, f, "comparison-offline")
	assigned, _, err := c.comparisonNode(fixed.Parts[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	lost := assigned
	lost.NodeID, lost.EnrollmentID = offline.ID, offline.EnrollmentID
	prior := fixed.Parts[1]
	fixed.Parts[1] = comparisonPart{TaskID: second, Node: node.ID, ID: prior.ID, Status: "PENDING"}
	fixed.Active = true
	err = f.master.store.Update(func(tx *state.Tx) error {
		if e := tx.Put(comparisonAssignmentsBucket, prior.ID, lost); e != nil {
			return e
		}
		return saveGroup(tx, fixed)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newComparisonAPI(f.master).stepGroup(t.Context(), orig.ID); err != nil {
		t.Fatal(err)
	}
	unknown, e := c.group(orig.ID)
	if e != nil || unknown.Active || !unknown.Parts[1].Probe || unknown.Parts[1].ID != prior.ID || unknown.Parts[1].Reason != "OFFLINE" || unknown.Parts[1].Status != "UNVERIFIED" {
		t.Fatal(e, unknown)
	}
	if e := f.master.store.Update(func(tx *state.Tx) error { return tx.Put(comparisonAssignmentsBucket, prior.ID, assigned) }); e != nil {
		t.Fatal(e)
	}
	in.Previous = unknown.ID
	call("POST", "group", in, 202)
	if _, err := newComparisonAPI(f.master).stepGroup(t.Context(), orig.ID); err != nil {
		t.Fatal(err)
	}
	restored, e := c.group(orig.ID)
	if e != nil || restored.Active || restored.Parts[1] != prior || lists.Load() != before+1 {
		t.Fatal("lost assignment was not restored", e, restored)
	}
	if code, out := comparisonGet(t, f, "DELETE", "/api/master/comparisons/"+prior.ID, "", nil); code != 200 {
		t.Fatal(code, out)
	}
	parts := call("GET", "group", nil, 200)["parts"].([]any)
	if row := parts[1].(map[string]any); row["status"] != "UNVERIFIED" || row["id"] != nil || row["matched"] != float64(0) || parts[0].(map[string]any)["status"] != "COMPLETED" {
		t.Fatal("deleted comparison was still considered verified", parts)
	}
	in.Previous = restored.ID
	call("POST", "group", in, 202)
	rechecked := drive()
	if rechecked.Parts[1].ID == prior.ID || rechecked.Parts[1].Matched != 2 || rechecked.Parts[0] != restored.Parts[0] || rechecked.Parts[2] != restored.Parts[2] || lists.Load() != before+1 {
		t.Fatal(rechecked)
	}
	// Select the original and both children, including one duplicate.
	// The batch must use the same partitions, not execute three full scans.
	before = lists.Load()
	batch := batchPreview(t, f, rechecked.Parts[2].TaskID, second, orig.ID, second)
	batch.Mode = "content"
	started := batchCall(t, f, "POST", "", batch, 202)
	if started["tasks"] != float64(1) || started["targets"] != float64(3) {
		t.Fatal(started)
	}
	check := drive()
	if len(check.Parts) != 3 || check.BatchID != started["id"] || lists.Load() != before+1 {
		t.Fatal(check, lists.Load()-before)
	}
	for i, part := range check.Parts {
		if part.Status != "COMPLETED" || part.Compared != []int64{1, 2, 1}[i] || part.Matched != part.Compared {
			t.Fatal(check)
		}
	}
	t.Log("batch selected the original and recovery children, one LIST for three correct partitions")
	if p, e := f.master.tasks.repo.Get(orig.ID); e != nil || !reflect.DeepEqual(orig, p) {
		t.Fatal("original task changed", e)
	}
}

// Two real Agent services share one local target. Comparing it must open
// exactly one source listing, see the whole directory, and use only the
// binding the operator selected.
func TestComparisonSharedDownloadOnce(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a, b := takeoverTestAgent(t, f, "shared-a"), takeoverTestAgent(t, f, "shared-b")
	waitOnline(t, f, a.node, b.node)
	storage := &takeoverStorage{source: map[string][]byte{"objects/000": []byte("zero"), "objects/001": []byte("one")}, target: map[string][]byte{}, reads: map[string]int{}, writes: map[string]int{}}
	var lists atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.TrimRight(r.URL.Path, "/") == "/source" {
			lists.Add(1)
		}
		storage.ServeHTTP(w, r)
	}))
	defer server.Close()
	code, result := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{"alias": "qa", "endpoint": server.URL, "accessKey": "fixture-ak", "secretKey": "fixture-sk", "region": "test", "pathStyleEnable": true, "validate": false})
	if code != 200 {
		t.Fatal(code, result)
	}
	root := t.TempDir()
	row := mappedDownload("objects/", "", taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "objects/", TargetPrefix: "photos/"})
	row.SourceEndpoint.Bucket = "source"
	row.DestinationEndpoint.NodeBindings = []taskBinding{{a.node.Address, root}, {b.node.Address, root}}
	spec, checks, err := f.master.resolveTaskSpec(t.Context(), row, "local-transfers")
	if err != nil || len(checks) != 2 || checks[0].Code != "SHARED_STORAGE_VERIFIED" || checks[1].Code != "SHARED_STORAGE_VERIFIED" {
		t.Fatal(err, checks)
	}
	p, _, err := f.master.createTransfer(t.Context(), spec, "two-agent-download", task.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	orig := driveTransfer(t, f, p.ID, func(p task.Parent) bool { return task.Ended(p.Status) })
	if orig.Status != "COMPLETED" || orig.Counters.Succeeded != 2 {
		t.Fatal(orig.Status, orig.Counters, orig.Error, orig.RuntimeError)
	}
	code, result = comparisonGet(t, f, "GET", fmt.Sprintf("/api/master/tasks/%d/comparison-scope", p.ID), "", nil)
	if code != 200 || result["data"].(map[string]any)["sharedDirectory"] != true {
		t.Fatal(result)
	}
	before := lists.Load()
	code, result = comparisonGet(t, f, "POST", "/api/master/comparisons", "", map[string]any{"taskId": p.ID, "mode": "content", "node": b.node.ID})
	if code != 202 {
		t.Fatal(code, result)
	}
	id := result["id"].(string)
	done := waitComparison(t, f, id, "RUNNING")
	if done["status"] != "COMPLETED" || done["matched"] != float64(2) || done["compared"] != float64(2) || lists.Load() != before+1 {
		t.Fatal(done, lists.Load()-before)
	}
	if summary := detailComparison(t, f, p.ID); summary["state"] != "MATCHED" || summary["targets"] != float64(1) ||
		summary["comparisonId"] != id || summary["objects"] != float64(2) || lists.Load() != before+1 {
		t.Fatal("one verified shared directory must count once without another LIST", summary)
	}
	assignment, _, err := f.master.comparisons.comparisonNode(id)
	if err != nil || assignment.NodeID != b.node.ID || assignment.Request.Destination.Root != root {
		t.Fatal(err, assignment)
	}
	before = lists.Load()
	in := batchPreview(t, f, p.ID)
	in.Nodes = map[int64]string{p.ID: b.node.ID}
	batchCall(t, f, "POST", "", in, 202)
	part := batchStep(t, f.master.comparisons, p.ID)
	if part.Status == "RUNNING" {
		waitComparison(t, f, part.ID, comparison.StateRunning)
		part = batchStep(t, f.master.comparisons, p.ID)
	}
	allocation, _, err := f.master.comparisons.comparisonNode(part.ID)
	if err != nil || allocation.NodeID != b.node.ID || lists.Load() != before+1 || part.Status != "COMPLETED" || part.Matched != 2 {
		t.Fatal(err, part, lists.Load()-before)
	}
	t.Log("two Agents, one verified directory, one LIST and two matches for each of single and batch comparison")
	// A new Agent with an empty database claims the same node name. Listing
	// history rebinds routes, but must not resurrect the old Agent's matches.
	listedComparisons(t, f)
	if got := detailComparison(t, f, p.ID); got["state"] != "MATCHED" {
		t.Fatal("history lost a valid comparison", got)
	}
	b.cancel()
	if _, err := f.master.agents.registry.Revoke(b.node.ID); err != nil {
		t.Fatal(err)
	}
	replacement := takeoverTestAgent(t, f, "shared-b")
	if replacement.node.ID != b.node.ID || replacement.node.EnrollmentID == b.node.EnrollmentID {
		t.Fatal("expected a different enrollment of the same node")
	}
	history, _ := listedComparisons(t, f)
	if history[part.ID] != nil || detailComparison(t, f, p.ID) != nil {
		t.Fatal("empty replacement Agent certified an old result")
	}
}

func TestComparisonGroupRejectsPartialOrInconsistentCounts(t *testing.T) {
	selection := &comparison.TaskSelection{TaskID: 2, Partition: &comparison.Partition{TargetTaskID: 17, Expected: 3}}
	for _, report := range []comparison.Progress{
		{Compared: 3, Matched: 4},
		{Compared: 3, Matched: -1},
		{Compared: 3, Matched: 2},
		{Compared: 3, Matched: 3, Missing: 1},
		{Compared: 2, Matched: 2},
		{Compared: 3, Matched: 2, Errors: 1},
		{Compared: 3, Matched: 2, Changed: 1},
	} {
		report.ID, report.Selection, report.Status = "check", selection, comparison.StateCompleted
		part := comparisonPart{ID: "check", TaskID: 17, Probe: true}
		part.observe(report)
		if part.Status != "UNVERIFIED" || part.Reason != "INCOMPLETE" || part.Probe {
			t.Fatal(report, part)
		}
	}
}

// A worker recovering an existing assignment may block in an Agent call.
// A new group on another Agent must progress independently, and repeated
// wake-ups must not start the existing work again.
func TestComparisonGroupRestartAndIndependentDispatch(t *testing.T) {
	f := newAgentHTTPFixture(t)
	c := newComparisonAPI(f.master)
	setup := func(root int64, agent *fakeComparisonAgent, count int) {
		t.Helper()
		name := fmt.Sprintf("restarted-%d", root)
		node := comparisonTestNode(t, f, name, agent)
		g := comparisonGroup{ID: name, Active: true, TaskID: root, Mode: "content"}
		for i := range count {
			target := root + int64(i)
			r := comparisonTestRequest(fmt.Sprintf("assigned-%d", target))
			r.Selection = &comparison.TaskSelection{TaskID: root, Partition: &comparison.Partition{TargetTaskID: target, Expected: 1}}
			putComparisonAssignment(t, f, node, r, c.now())
			agent.put(comparison.Progress{Request: r, Status: comparison.StateCompleted, Compared: 1, Matched: 1}, nil)
			g.Parts = append(g.Parts, comparisonPart{ID: r.ID, TaskID: target, Status: "PENDING"})
		}
		if err := f.db.Update(func(tx *state.Tx) error { return saveGroup(tx, g) }); err != nil {
			t.Fatal(err)
		}
	}
	stalled, fast := newFakeComparisonAgent(true), newFakeComparisonAgent(true)
	entered, release, second := make(chan struct{}), make(chan struct{}), make(chan struct{})
	notify := sync.OnceFunc(func() { close(entered) })
	unblock := sync.OnceFunc(func() { close(release) })
	stalled.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		if cmd.Operation == "comparison_rows" {
			notify()
			<-release
		}
		return agenttransport.Response{}, false
	})
	setup(1, stalled, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); c.groupLoop(ctx) }()
	defer func() { unblock(); cancel(); <-done }()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(time.Minute): // hang guard only
			t.Fatal("no response from comparison worker")
		}
	}
	wait(entered)
	notifySecond := sync.OnceFunc(func() { close(second) })
	fast.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		if cmd.Operation == "comparison_rows" && strings.Contains(string(cmd.Payload), "assigned-11") {
			notifySecond()
		}
		return agenttransport.Response{}, false
	})
	setup(10, fast, 2)
	for range 8 {
		c.wakeGroups()
	}
	wait(second)
	g, err := c.group(10)
	if err != nil || g.Parts[0].Status != "COMPLETED" || len(stalled.calledWith("comparison_rows")) != 1 || len(fast.calledWith("comparison_rows")) != 2 || len(fast.calledWith("comparison_start")) != 0 {
		t.Fatal(err, g, stalled.operations(), fast.operations())
	}
}
