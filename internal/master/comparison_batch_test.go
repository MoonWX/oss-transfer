package master

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

const batchPath = "/api/master/comparison-batches"

func batchCall(t *testing.T, f *agentHTTPFixture, method, path string, body any, want int) map[string]any {
	t.Helper()
	code, result := comparisonGet(t, f, method, batchPath+path, "", body)
	if code != want {
		t.Fatalf("%s %s: %d %v", method, path, code, result)
	}
	data, _ := result["data"].(map[string]any)
	return data
}

func batchPreview(t *testing.T, f *agentHTTPFixture, ids ...int64) batchComparisonInput {
	t.Helper()
	plan := batchCall(t, f, "POST", "/preview", map[string]any{"taskIds": ids}, 200)
	return batchComparisonInput{TaskIDs: ids, Token: plan["token"].(string), Mode: comparison.SizeOnly, OneWay: true, Checkers: 3}
}

func batchGroup(t *testing.T, c *comparisonAPI, id int64) comparisonGroup {
	t.Helper()
	g, err := c.group(id)
	if err != nil || g.ID == "" {
		t.Fatal(err, g)
	}
	return g
}

func batchStep(t *testing.T, c *comparisonAPI, id int64) comparisonPart {
	t.Helper()
	if _, err := c.stepGroup(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	return batchGroup(t, c, id).Parts[0]
}

// Supply completed tasks without a live transfer. The recovery and shared
// directory tests exercise the same endpoints with real transfer Agents.
func putBatchTask(t *testing.T, f *agentHTTPFixture, p task.Parent) {
	t.Helper()
	if err := f.db.Update(func(tx *state.Tx) error { return tx.Put("master-tasks", fmt.Sprintf("%020d", p.ID), p) }); err != nil {
		t.Fatal(err)
	}
}
func batchTask(t *testing.T, id int64, node task.Node) task.Parent {
	t.Helper()
	spec, _, _, err := normalizeTaskRequest(ossTaskRequest(), "add-buckets")
	if err != nil {
		t.Fatal(err)
	}
	spec.Nodes = []task.Node{node}
	spec.Prefix = fmt.Sprintf("原图/%d/", id)
	spec.MappingMode, spec.ReplaceSourcePrefix, spec.TargetPrefix = "REPLACE_PREFIX", spec.Prefix, fmt.Sprintf("照片/%d/", id)
	spec.Filters = []objectfilter.Rule{{Action: "INCLUDE", Type: "REGEX", Pattern: "中文[.]png$"}}
	keys := comparisonKeySample(spec.Prefix+"a中文.png", spec.Prefix+"b中文.png")
	return task.Parent{ID: id, Spec: spec, Generation: 1, Status: "COMPLETED", DispatchedObjects: 2, ScanComplete: true, SourceKeys: keys}
}
func batchAgent(t *testing.T, f *agentHTTPFixture, name string) (*fakeComparisonAgent, task.Node) {
	t.Helper()
	a := newFakeComparisonAgent(true)
	a.advertised = comparison.PartitionProtocol
	return a, comparisonTestNode(t, f, name, a)
}
func finishBatchTask(t *testing.T, a *fakeComparisonAgent, id string) {
	t.Helper()
	p, ok := a.progress(id)
	if !ok {
		t.Fatal("no work", id)
	}
	p.Status, p.Compared, p.Matched = comparison.StateCompleted, 2, 2
	p.SourceKeys = comparisonKeySample(p.SourcePrefix+"a中文.png", p.SourcePrefix+"b中文.png")
	a.put(p, nil)
}

func TestComparisonBatchAtomicScopeQueueAndRestart(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, n := batchAgent(t, f, "batch")
	for i := int64(1); i <= 3; i++ {
		putBatchTask(t, f, batchTask(t, i, n))
	}
	running := batchTask(t, 4, n)
	running.Status = "RUNNING"
	putBatchTask(t, f, running)
	offline := batchTask(t, 5, offlineComparisonNode(t, f, "away"))
	offline.Spec.Direction = "OSS_TO_LOCAL"
	offline.Spec.Destination = execution.Endpoint{Kind: "LOCAL"}
	offline.Spec.Nodes[0].LocalRoot = "/mnt/data"
	putBatchTask(t, f, offline)
	for _, route := range []struct{ method, path string }{{"POST", "/preview"}, {"POST", ""}, {"GET", "/foo"}, {"POST", "/foo/stop"}} {
		if status, _ := request(t, f.http.Client(), route.method, f.http.URL+batchPath+route.path, "", nil); status != 401 {
			t.Fatal(route, status)
		}
	}
	for _, ids := range [][]int64{nil, {1, -1}, make([]int64, maxComparisonBatch+1)} {
		batchCall(t, f, "POST", "/preview", map[string]any{"taskIds": ids}, 400)
	}
	ids := []int64{4, 2, 1, 3, 2, 5, 999}
	plan := batchCall(t, f, "POST", "/preview", map[string]any{"taskIds": ids}, 200)
	if len(plan["items"].([]any)) != 3 || len(plan["skipped"].([]any)) != 3 || !strings.Contains(fmt.Sprint(plan["skipped"]), "OFFLINE") {
		t.Fatal(plan)
	}
	batchCall(t, f, "POST", "", map[string]any{"taskIds": ids, "mode": "content", "destBucket": "qa/unrelated", "token": plan["token"]}, 400)
	in := batchPreview(t, f, ids...)
	for _, bad := range []batchComparisonInput{
		{TaskIDs: ids, Mode: "other", Token: in.Token},
		{TaskIDs: ids, Mode: "content", Checkers: 65, Token: in.Token},
		{TaskIDs: ids, Mode: "content", Nodes: map[int64]string{2: "unbound"}, Token: in.Token},
		{TaskIDs: ids, Mode: "content", Nodes: map[int64]string{99: n.ID}, Token: in.Token},
	} {
		batchCall(t, f, "POST", "", bad, 400)
	}
	changed := batchTask(t, 3, n)
	changed.Generation++
	putBatchTask(t, f, changed)
	batchCall(t, f, "POST", "", in, 409)
	c := f.master.comparisons
	if g, _ := c.group(1); g.ID != "" || len(a.calledWith("comparison_start")) != 0 {
		t.Fatal("partial or premature launch")
	}
	in = batchPreview(t, f, ids...)
	run := batchCall(t, f, "POST", "", in, 202)
	bid := run["id"].(string)
	if run["tasks"] != float64(3) || run["targets"] != float64(3) {
		t.Fatal(run)
	}
	batchCall(t, f, "POST", "", in, 409)
	if p := batchCall(t, f, "POST", "/preview", map[string]any{"taskIds": ids}, 200); len(p["items"].([]any)) != 0 {
		t.Fatal(p)
	}
	first := batchStep(t, c, 1)
	if first.Status != "RUNNING" {
		t.Fatal(first)
	}
	got, _ := a.progress(first.ID)
	if got.Selection == nil || got.Selection.TaskID != 1 || got.Selection.Partition != nil || !reflect.DeepEqual(got.Selection.Filters, changed.Spec.Filters) || got.SourcePrefix != "原图/1/" || got.DestinationPrefix != "照片/1/" || got.Mode != comparison.SizeOnly || !got.OneWay || got.Checkers != 3 {
		t.Fatal(got)
	}
	for _, id := range []int64{2, 3, 2} {
		if p := batchStep(t, c, id); p.Status != "PENDING" {
			t.Fatal(p)
		}
	}
	if len(a.calledWith("comparison_start")) != 1 {
		t.Fatal("queued work should not hit a busy Agent")
	}
	// Restart loses the in-memory slot. A real 429 is still a queue, not a failure.
	c = newComparisonAPI(f.master)
	pending := batchStep(t, c, 2)
	if pending.Status != "PENDING" || len(a.calledWith("comparison_start")) != 2 {
		t.Fatal(pending)
	}
	if _, _, err := c.comparisonNode(pending.ID); !errors.Is(err, comparison.ErrNotFound) {
		t.Fatal("refused assignment", err)
	}
	if p := batchStep(t, c, 3); p.Status != "PENDING" || len(a.calledWith("comparison_start")) != 2 {
		t.Fatal("a single busy reply should defer the whole queue", p)
	}
	if batchStep(t, c, 1).ID != first.ID {
		t.Fatal("restart changed the assignment")
	}
	finishBatchTask(t, a, first.ID)
	if batchStep(t, c, 1).Status != "COMPLETED" {
		t.Fatal("first did not finish")
	}
	second := batchStep(t, c, 2)
	if second.Status != "RUNNING" || second.ID != pending.ID {
		t.Fatal(second)
	}
	batchCall(t, f, "POST", "/"+bid+"/stop", nil, 200)
	if p := batchStep(t, c, 3); p.Status != "UNVERIFIED" || p.Reason != "CANCELED" || p.ID != "" {
		t.Fatal(p)
	}
	finishBatchTask(t, a, second.ID)
	if p := batchStep(t, c, 2); p.Status != "COMPLETED" {
		t.Fatal(p)
	}
	if len(a.calledWith("comparison_start")) != 3 {
		t.Fatal("canceled work was started")
	}
	code, history := comparisonGet(t, f, "GET", "/api/master/comparisons", "", nil)
	if code != 200 || !strings.Contains(fmt.Sprint(history["batches"]), bid) {
		t.Fatal(history)
	}
	// Subsequent runs must not change the batch. Deleted results are no
	// longer reported as matches, including when opening a previous batch.
	batchCall(t, f, "POST", "", batchPreview(t, f, 1), 202)
	read := func() comparisonGroup {
		result := batchCall(t, f, "GET", "/"+bid, nil, 200)
		if result["stopped"] != true || len(result["groups"].([]any)) != 3 {
			t.Fatal(result)
		}
		raw, _ := json.Marshal(result["groups"].([]any)[0])
		var g comparisonGroup
		if e := json.Unmarshal(raw, &g); e != nil {
			t.Fatal(e)
		}
		return g
	}
	if g := read(); g.Parts[0].ID != first.ID || g.Parts[0].Status != "COMPLETED" {
		t.Fatal(g)
	}
	if err := c.forget(first.ID); err != nil {
		t.Fatal(err)
	}
	if p := read().Parts[0]; p.ID != "" || p.Status != "UNVERIFIED" || p.Matched != 0 {
		t.Fatal(p)
	}
}

func TestComparisonBatchRestoredQueueWaitsForHeartbeat(t *testing.T) {
	f := newAgentHTTPFixture(t)
	n := offlineComparisonNode(t, f, "reconnecting")
	start := f.master.agents.startedAt
	c := newComparisonAPI(f.master)
	now := start
	c.now = func() time.Time { return now }

	for i, stateName := range []string{"PENDING", "RUNNING", "PENDING", "PENDING"} {
		id := int64(i + 1)
		part := comparisonPart{TaskID: id, ID: fmt.Sprint("job-", i), Status: stateName, Node: n.ID}
		g := comparisonGroup{CreatedAt: start.Add(-time.Second), Active: true, TaskID: id, ID: part.ID, BatchID: "restored"}
		switch i {
		case 0:
			part.Node = "" // Any Agent may serve this destination.
		case 1, 2:
			// The second assignment was persisted before the start reply.
			putComparisonAssignment(t, f, n, comparisonTestRequest(part.ID), g.CreatedAt)
			part.Probe = i == 1
		case 3:
			g.CreatedAt = start // A fresh submission should not wait.
		}
		g.Parts = []comparisonPart{part}
		if err := f.db.Update(func(tx *state.Tx) error { return saveGroup(tx, g) }); err != nil {
			t.Fatal(err)
		}
		got := batchStep(t, c, id)
		if i == 3 {
			if got.Reason != "OFFLINE" {
				t.Fatal(got)
			}
		} else if got.Status != stateName || got.ID != part.ID || !batchGroup(t, c, id).Active {
			t.Fatal("lost restored work before the first heartbeat", got)
		}
	}
	now = start.Add(agentOnlineWindow)
	for id := int64(1); id <= 3; id++ {
		got := batchStep(t, c, id)
		if got.Status != "UNVERIFIED" || got.Reason != "OFFLINE" || got.Probe != (id != 1) || batchGroup(t, c, id).Active {
			t.Fatal("offline timeout", got)
		}
	}
}

func TestComparisonBatchConcurrentStartAndStopBeforeAdmission(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, node := batchAgent(t, f, "atomic-batch")
	const count = 16
	var ids []int64
	for i := int64(1); i <= count; i++ {
		putBatchTask(t, f, batchTask(t, i, node))
		ids = append(ids, i)
	}
	in := batchPreview(t, f, ids...)
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range status {
		wg.Go(func() { status[i], _ = comparisonGet(t, f, "POST", batchPath, "", in) })
	}
	wg.Wait()
	slices.Sort(status)
	if !slices.Equal(status, []int{202, 409}) {
		t.Fatal(status)
	}
	c := f.master.comparisons
	batch := batchGroup(t, c, 1).BatchID
	for _, id := range ids {
		if batchGroup(t, c, id).BatchID != batch {
			t.Fatal("non-atomic batch")
		}
	}
	entered, release := make(chan struct{}), make(chan struct{})
	signal := sync.OnceFunc(func() { close(entered) })
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	a.setIntercept(func(cmd agenttransport.Command) (agenttransport.Response, bool) {
		if cmd.Operation == "storage_apply" {
			signal()
			<-release
		}
		return agenttransport.Response{}, false
	})
	done := make(chan error, 1)
	go func() { _, err := c.stepGroup(t.Context(), 1); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("storage not applied", err)
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	batchCall(t, f, "POST", "/"+batch+"/stop", nil, 200)
	unblock()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if p := batchGroup(t, c, 1).Parts[0]; p.Reason != "CANCELED" || len(a.calledWith("comparison_start")) != 0 {
		t.Fatal(p)
	}
}

func TestComparisonBatchSharedSourceAndURL(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, first := batchAgent(t, f, "source-a")
	b, second := batchAgent(t, f, "source-b")
	first.LocalRoot, second.LocalRoot = "/mnt/a", "/data/b"
	p := batchTask(t, 1, first)
	p.Spec.Direction = "LOCAL_TO_OSS"
	p.Spec.Source = execution.Endpoint{Kind: "LOCAL"}
	p.Spec.Nodes = []task.Node{first, second}
	p.Spec.SharedLocalSource, p.Spec.SharedCheckSkipped = true, true
	putBatchTask(t, f, p)
	u := batchTask(t, 2, first)
	u.Spec.Direction = "URL_TO_OSS"
	u.Spec.Source = execution.Endpoint{Kind: "URL", URLManifest: "https://example.org/dont-expose-this-url\t原图/2/中文.png"}
	putBatchTask(t, f, u)
	in := batchPreview(t, f, 2, 1)
	plan := batchCall(t, f, "POST", "/preview", map[string]any{"taskIds": in.TaskIDs}, 200)
	if strings.Contains(fmt.Sprint(plan), "dont-expose") {
		t.Fatal(plan)
	}
	batchCall(t, f, "POST", "", in, 400)
	in.Nodes = map[int64]string{1: second.ID}
	in.Mode = "metadata"
	batchCall(t, f, "POST", "", in, 400)
	in.Mode = "content"
	batchCall(t, f, "POST", "", in, 202)
	c := f.master.comparisons
	part := batchStep(t, c, 1)
	r, ok := b.progress(part.ID)
	if !ok || !part.Unverified || r.Selection == nil || !r.Selection.SharedUnchecked || r.Source.Root != "/data/b" || len(a.calledWith("comparison_start")) > 0 {
		t.Fatal(part, r)
	}
	// With the local source pinned to B, A can serve an unrelated URL
	// task immediately. Its manifest must reach A, never the summary.
	other := batchStep(t, c, 2)
	url, ok := a.progress(other.ID)
	if !ok || url.Source.URLManifest != u.Spec.Source.URLManifest || !url.OneWay {
		t.Fatal(other, url)
	}
	as, _, err := c.comparisonNode(other.ID)
	if err != nil || as.Request.Source.URLManifest != "" || as.Request.SourceURLCount != 1 {
		t.Fatal(as, err)
	}
}

func TestComparisonBatchRetentionKeepsActive(t *testing.T) {
	f := newAgentHTTPFixture(t)
	err := f.db.Update(func(tx *state.Tx) error {
		for i := 0; i < recentComparisonBatches+2; i++ {
			b := comparisonBatch{ID: fmt.Sprint(i), Tasks: 1}
			if err := saveGroup(tx, comparisonGroup{BatchID: b.ID, TaskID: int64(i + 1), Active: i == 0}); err != nil {
				return err
			}
			if err := storeBatch(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	batchCall(t, f, "GET", "/0", nil, 200)
	batchCall(t, f, "GET", "/1", nil, 404)
	batchCall(t, f, "GET", "/missing", nil, 404)
	batchCall(t, f, "POST", "/missing/stop", nil, 404)
}
