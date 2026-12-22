package master

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func recoveryCall(t *testing.T, f *agentHTTPFixture, op string, body any, expected int) map[string]any {
	t.Helper()
	status, out := inventoryCall(t, f, "POST", "/api/master/task-recovery/"+op, "", f.admin, body)
	if status != expected {
		t.Fatalf("%s: HTTP %d: %v", op, status, out)
	}
	return out
}
func recoveryArchive(t *testing.T, f *agentHTTPFixture, ids ...int64) map[string]string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"taskIds": ids})
	req, _ := http.NewRequest("POST", f.http.URL+"/api/master/task-recovery/export", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+f.admin)
	resp, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("export: %v: %s", err, data)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, file := range z.File {
		in, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[file.Name] = string(data)
	}
	return files
}

func recoveryTestConfig(t *testing.T, f *agentHTTPFixture) {
	t.Helper()
	_, err := storageconfig.NewMaster(f.db).Create(storageconfig.Config{Alias: "qa", Endpoint: "http://127.0.0.1:9", AccessKey: "fixture-ak", SecretKey: "fixture-sk"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryExportPreviewAuthAndStalePlan(t *testing.T) {
	g := newGenerationReport(t, "=SUM(1)", "b", "ok")
	recoveryTestConfig(t, g.f)
	g.failures.set("b", "=SUM(1)")
	g.assign([]string{"=SUM(1)", "ok"}, []string{"b"})
	g.run(1)
	g.run(2)
	g.finish("PARTIAL_FAILED")
	id := g.parent.ID
	files := recoveryArchive(t, g.f, id)
	base := fmt.Sprintf("task-%d/", id)
	if files[base+"source-keys.incr"] != "=SUM(1)\nb\n" || len(files) != 3 || strings.Contains(files[base+"items.jsonl"], `"ok"`) || strings.Contains(files["summary.json"], "fixture-sk") {
		t.Fatal(files)
	}
	target := recoveryTarget{Type: "OSS", Alias: "qa", Bucket: "other"}
	r := recoveryRequest{Groups: []recoveryGroup{{id, []recoveryTarget{target}}}}
	for _, route := range []string{"export", "create", "preview"} {
		if code, _ := inventoryCall(t, g.f, "POST", "/api/master/task-recovery/"+route, "", "invalid", r); code != 401 {
			t.Fatal(route, code)
		}
	}
	recoveryCall(t, g.f, "export", map[string]any{"taskIds": []int64{id, id}}, 400)
	recoveryCall(t, g.f, "create", r, 400)
	q := recoveryCall(t, g.f, "preview", r, 200)["data"].(map[string]any)
	r.PlanID = q["planId"].(string)
	r.Groups[0].Targets[0].Bucket = "changed"
	recoveryCall(t, g.f, "create", r, 409)
	r.Groups[0].Targets[0].Bucket = "other"
	g.resume()
	recoveryCall(t, g.f, "create", r, 409)
	parents, err := g.f.master.tasks.repo.List(0, 5, false)
	if err != nil || len(parents) != 1 {
		t.Fatal("unexpected task created", err)
	}
}

func TestRecoveryUnknownIsReviewOnly(t *testing.T) {
	g := newGenerationReport(t, "one", "two")
	recoveryTestConfig(t, g.f)
	g.assign([]string{"one"}, []string{"two"})
	g.accept(2)
	g.stop()
	files := recoveryArchive(t, g.f, g.parent.ID)
	base := fmt.Sprintf("task-%d/", g.parent.ID)
	if !strings.Contains(files[base+"review.jsonl"], `"review":"UNKNOWN"`) || files[base+"source-keys.incr"] != "two\n" || !strings.Contains(files["summary.json"], `"incomplete":true`) {
		t.Fatal(files)
	}
	r := recoveryRequest{Groups: []recoveryGroup{{g.parent.ID, []recoveryTarget{{Type: "OSS", Alias: "qa", Bucket: "other"}}}}}
	recoveryCall(t, g.f, "preview", r, 409)
}

func TestRecoveryPartitionsLargeTaskAndSharedVolume(t *testing.T) {
	state := recoveryAllocationState{free: map[string]int64{}, used: map[string]struct{}{}}
	free := int64(13417)
	g := recoveryDistribution{Targets: []recoveryAllocation{{volume: "dev", root: "a", limit: 6709, FreeBytes: &free}, {volume: "dev", root: "b", limit: 15000, FreeBytes: &free}}}
	for _, a := range g.Targets {
		state.budget(a)
	}
	files := make([]recoveryFile, 13418)
	for i := range files {
		k := fmt.Sprintf("part/%05d", i)
		files[i] = recoveryFile{SourceKey: k, DestinationKey: k, Size: 1}
	}
	if err := state.distribute(&g, files); err != nil {
		t.Fatal(err)
	}
	if g.Targets[0].Files != 6709 || g.Targets[1].Files != 6708 || g.Unassigned != 1 || len(state.used) != 13417 {
		t.Fatal("capacity or disjointness lost")
	}
	g.Targets[0].limit = 10000
	state.free["dev"] = 100
	if err := state.distribute(&g, files[:1]); !errors.Is(err, errRecoveryCollision) {
		t.Fatal("target collision accepted", err)
	}
}

// Run an original download and the two new inventories through a real Agent,
// its local filesystem and S3 HTTP requests. The store refuses selected GETs
// on the first pass. Neither recovery job may list the bucket or read a
// successful key. The original counters and the user's existing file survive.
func TestRecoveryTransferLocalAndBucketEndToEnd(t *testing.T) {
	f := newAgentHTTPFixture(t)
	node := takeoverTestAgent(t, f, "recover").node
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	master := f.master
	startTakeoverLeaseLoop(t, ctx, master.tasks)
	for {
		online, err := master.onlineAgents()
		if err != nil {
			t.Fatal(err)
		}
		if len(online) == 1 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(time.Millisecond)
	}
	storage := &takeoverStorage{source: map[string][]byte{}, target: map[string][]byte{}, reads: map[string]int{}, writes: map[string]int{}}
	for i := 0; i < 4; i++ {
		storage.source[fmt.Sprintf("objects/%03d", i)] = []byte(fmt.Sprintf("object-%d", i))
	}
	var first atomic.Bool
	var lists atomic.Int32
	first.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/source/objects/") && r.URL.Path != "/source/objects/000" && first.Load() {
			w.WriteHeader(403)
			return
		}
		if r.Method == "GET" && strings.TrimRight(r.URL.Path, "/") == "/source" {
			lists.Add(1)
		}
		storage.ServeHTTP(w, r)
	}))
	defer server.Close()
	code, out := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{"alias": "qa", "endpoint": server.URL, "accessKey": "fixture-ak", "secretKey": "fixture-sk", "region": "test", "pathStyleEnable": true, "validate": false})
	if code != 200 {
		t.Fatal("storage", code, out)
	}
	run := func(id int64) task.Parent {
		t.Helper()
		for {
			err := master.tasks.step(ctx, id)
			if err != nil && strings.Contains(err.Error(), "unknown_operation") {
				t.Fatal(err)
			}
			parent, e := master.tasks.repo.Get(id)
			if e != nil {
				t.Fatal(e)
			}
			if task.Ended(parent.Status) {
				return parent
			}
			if ctx.Err() != nil {
				t.Fatal("hung", id, parent.Status, parent.Error, parent.RuntimeError, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	root, dest := t.TempDir(), t.TempDir()
	row := taskCreateRequest{Direction: "OSS_TO_LOCAL", SourceEndpoint: &taskEndpoint{Type: "OSS", S3Alias: "qa", Bucket: "source", Prefix: "objects/"},
		DestinationEndpoint: &taskEndpoint{Type: "LOCAL", NodeBindings: []taskBinding{{node.Address, root}}},
		KeyMapping:          &taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "objects/", TargetPrefix: "photos/"}, ConflictPolicy: execution.ConflictOverwrite}
	spec, _, err := master.resolveTaskSpec(ctx, row, "local-transfers")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := master.createTransfer(ctx, spec, "original", task.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	orig := run(p.ID)
	if orig.Status != "PARTIAL_FAILED" || orig.Counters.Failed != 3 || orig.Counters.Succeeded != 1 {
		t.Fatal(orig.Status, orig.Error, orig.Counters)
	}
	first.Store(false)
	listCount := lists.Load()
	if err := os.MkdirAll(filepath.Join(dest, "photos"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "photos", "002"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	limit := int64(16)
	r := recoveryRequest{Groups: []recoveryGroup{{p.ID, []recoveryTarget{{Type: "LOCAL", LocalPath: dest, ExecutionNodeIP: node.Address, LimitBytes: &limit}, {Type: "OSS", Alias: "qa", Bucket: "target"}}}}}
	q := recoveryCall(t, f, "preview", r, 200)["data"].(map[string]any)
	if q["taskCount"] != float64(2) {
		t.Fatal("unexpected plan", q)
	}
	r.PlanID = q["planId"].(string)
	got := recoveryCall(t, f, "create", r, 200)["taskIds"].([]any)
	if len(got) != 2 {
		t.Fatal(got)
	}
	if replay := recoveryCall(t, f, "create", r, 200)["taskIds"]; !reflect.DeepEqual(got, replay) {
		t.Fatal("duplicated tasks", got, replay)
	}
	checkRecoveryView(t, f, p.ID, "RECOVERING", 0, 0)
	for _, id := range got {
		child := run(int64(id.(float64)))
		if child.Status != "COMPLETED" || child.Spec.RecoveryOf != p.ID || child.Spec.ConflictPolicy != execution.ConflictSkip || !inventory.ValidID(child.Spec.InventoryID) {
			t.Fatal("recovery failed", child.Status, child.Error, child.Counters)
		}
	}
	checkRecoveryView(t, f, p.ID, "RECOVERY_REVIEW", 2, 1)
	for filename, want := range map[string]string{filepath.Join(root, "photos", "000"): "object-0", filepath.Join(dest, "photos", "001"): "object-1", filepath.Join(dest, "photos", "002"): "keep"} {
		data, err := os.ReadFile(filename)
		if err != nil || string(data) != want {
			t.Fatalf("%s: %s, %v", filename, data, err)
		}
	}
	after, err := master.tasks.repo.Get(p.ID)
	if err != nil || !reflect.DeepEqual(orig, after) {
		t.Fatal("original changed", err)
	}
	storage.mu.Lock()
	if lists.Load() != listCount || storage.reads["objects/000"] != 1 || len(storage.target) != 1 || string(storage.target["photos/003"]) != "object-3" {
		storage.mu.Unlock()
		t.Fatal("unexpected storage activity", lists.Load(), storage.reads, storage.writes)
	}
	storage.mu.Unlock()
	t.Run("CompareAllDestinations", func(t *testing.T) {
		checkRecoveryComparison(t, f, orig, node, root, dest, &lists)
	})
}

func TestRecoveryBatchIsAtomicAndReplayable(t *testing.T) {
	g := newGenerationReport(t, "a", "b", "c", "d")
	recoveryTestConfig(t, g.f)
	s := g.f.master
	repo := s.tasks.repo
	g.failures.set("a", "d")
	g.assign([]string{"a", "b"})
	g.run(1)
	g.finish("PARTIAL_FAILED")
	h := *g
	spec := g.parent.Spec
	spec.Destination.Bucket = "destination-other"
	var err error
	h.parent, _, err = repo.Create(spec, "second")
	if err != nil {
		t.Fatal(err)
	}
	h.assign([]string{"c", "d"})
	h.run(1)
	h.finish("PARTIAL_FAILED")

	files := recoveryArchive(t, g.f, g.parent.ID, h.parent.ID)
	for id, want := range map[int64]string{g.parent.ID: "a\n", h.parent.ID: "d\n"} {
		if got := files[fmt.Sprintf("task-%d/source-keys.incr", id)]; got != want {
			t.Fatalf("task #%d: got %q, want %q", id, got, want)
		}
	}
	target := recoveryTarget{Type: "OSS", Alias: "qa", Bucket: "new-target"}
	req := recoveryRequest{Groups: []recoveryGroup{
		{g.parent.ID, []recoveryTarget{target}},
		{h.parent.ID, []recoveryTarget{target}},
	}}
	plan, err := s.planRecovery(t.Context(), "admin", req.Groups)
	if err != nil || len(plan.parts) != 2 {
		t.Fatal("expected two partitions", err)
	}
	// Induce a constraint failure only after the first part has been created.
	plan.parts[1].Keys = []string{"d", "d"}
	receipt := inventoryDigest("invalid-plan")
	if _, err = repo.CreateRecovery(t.Context(), receipt, plan.sources, plan.parts, func(*state.Tx) error { return nil }); !errors.Is(err, inventory.ErrConflict) {
		t.Fatal("invalid keys accepted", err)
	}
	if ids, e := repo.RecoveryReceipt(receipt); e != nil || len(ids) != 0 {
		t.Fatal("receipt leaked", ids, e)
	}
	if tasks, e := repo.List(0, 10, false); e != nil || len(tasks) != 2 {
		t.Fatal("task leaked", e)
	}
	for _, part := range plan.parts {
		if _, e := inventory.New(g.f.db).Get(t.Context(), part.Spec.InventoryID); !errors.Is(e, inventory.ErrNotFound) {
			t.Fatal("inventory leaked", e)
		}
	}
	q := recoveryCall(t, g.f, "preview", req, 200)["data"].(map[string]any)
	req.PlanID = q["planId"].(string)
	var responses [2]map[string]any
	var codes [2]int
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range responses {
		wg.Go(func() {
			<-start
			codes[i], responses[i] = inventoryCall(t, g.f, "POST", "/api/master/task-recovery/create", "", g.f.admin, req)
		})
	}
	close(start)
	wg.Wait()
	if codes != [2]int{200, 200} || !reflect.DeepEqual(responses[0], responses[1]) {
		t.Fatal("repeated submission", codes, responses)
	}
	ids := responses[0]["taskIds"].([]any)
	if tasks, e := repo.List(0, 10, false); e != nil || len(tasks) != 4 || len(ids) != 2 {
		t.Fatal("duplicate or missing tasks", e, ids)
	}
	for i, id := range ids {
		p, err := repo.Get(int64(id.(float64)))
		if err != nil || p.Spec.RecoveryOf != req.Groups[i].TaskID {
			t.Fatal("incorrect source", err, p.Spec.RecoveryOf)
		}
		// An out-of-list key must be rejected even if a stale scanner sends it.
		if _, err := repo.Assign(p.ID, p.Generation, 1, []transferstore.Object{{Key: "b"}}); !errors.Is(err, inventory.ErrConflict) {
			t.Fatal("accepted unrelated key", err)
		}
		checkRecoveryView(t, g.f, p.Spec.RecoveryOf, "RECOVERING", 0, 0)
		part := *g
		part.parent = p
		part.failures.set()
		part.assign([]string{[]string{"a", "d"}[i]})
		part.run(1)
		part.finish("COMPLETED")
		checkRecoveryView(t, g.f, p.Spec.RecoveryOf, "RECOVERED", 1, 0)
	}
}

func TestRecoveryChecksLocalNamesAndNestedRoots(t *testing.T) {
	a := recoveryAllocationState{used: map[string]struct{}{}}
	slot := recoveryAllocation{limit: 100, spec: task.Spec{Nodes: []task.Node{{ID: "node"}}, Destination: execution.Endpoint{Kind: "LOCAL", Root: "C:\\Data"}}}
	g := recoveryDistribution{Targets: []recoveryAllocation{slot}}
	if err := a.distribute(&g, []recoveryFile{{SourceKey: "one", DestinationKey: "../escape"}}); !errors.Is(err, errRecoveryPath) {
		t.Fatalf("accepted escaping name: %v", err)
	}
	if err := a.distribute(&g, []recoveryFile{{SourceKey: "one", DestinationKey: "a"}}); err != nil {
		t.Fatal(err)
	}
	slot.spec.Destination.Root = "c:/data/A"
	other := recoveryDistribution{Targets: []recoveryAllocation{slot}}
	if err := a.distribute(&other, []recoveryFile{{SourceKey: "two", DestinationKey: "b"}}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(a.checkLocalPaths(), errRecoveryCollision) {
		t.Fatal("file and parent directory conflict missed")
	}
}

func checkRecoveryView(t *testing.T, f *agentHTTPFixture, id int64, want string, written, skipped int64) {
	t.Helper()
	for _, url := range []string{"/api/master/status", fmt.Sprintf("/api/master/tasks/%d", id)} {
		code, res := inventoryCall(t, f, "GET", url, "", f.admin, nil)
		if code != 200 {
			t.Fatal(code, res)
		}
		row, _ := res["data"].(map[string]any)
		if rows, ok := res["tasks"].([]any); ok {
			for _, item := range rows {
				current := item.(map[string]any)
				if current["taskIndex"] == float64(id) {
					row = current
					break
				}
			}
		}
		status, _ := row["recoverySummary"].(map[string]any)
		if row["status"] != "PARTIAL_FAILED" || status["status"] != want || status["written"] != float64(written) || status["skipped"] != float64(skipped) {
			t.Fatalf("%s: expected original counters and %s, got %v (%v)", url, want, status, row["status"])
		}
	}
}
