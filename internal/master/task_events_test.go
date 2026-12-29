package master

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestTaskEventsDecodeProviderKeys(t *testing.T) {
	for _, tc := range []struct {
		input, key string
		remove     bool
	}{
		{`{"Records":[{"eventSource":"aws:s3","eventName":"ObjectCreated:Put","s3":{"bucket":{"name":"media"},"object":{"key":"a+b%2Bc%252F%E4%B8%AD","size":0}}}]}`, "a b+c%2F中", false},
		{`{"events":[{"eventSource":"acs:oss","eventName":"ObjectCreated:PutObject","oss":{"bucket":{"name":"media"},"object":{"key":"a+b%2Bc 中文"}}}]}`, "a+b%2Bc 中文", false},
		{`{"events":[{"eventSource":"tos","eventName":"tos:ObjectCreated:Put","tos":{"bucket":{"name":"media"},"object":{"key":"a+b %2F"}}}]}`, "a+b %2F", false},
		{`{"Records":[{"eventSource":"aws:s3","eventName":"ObjectRemoved:Delete","s3":{"bucket":{"name":"media"},"object":{"key":"a%2Fb"}}}]}`, "a/b", true},
		{`{"bucket":"media","keys":["a%2Fb +"]}`, "a%2Fb +", false},
	} {
		got, err := decodeTaskEvents([]byte(tc.input))
		if err != nil || len(got) != 1 || got[0].Key != tc.key || got[0].Bucket != "media" || got[0].Removed != tc.remove {
			t.Fatal(tc, got, err)
		}
	}
	for _, bad := range []string{`{}`, `{"keys":[]}`, `{"bucket":"b","keys":["a"],"events":[]}`, `{"Records":[{"eventSource":"aws:s3","eventName":"ObjectCreated:Put","s3":{"object":{"key":"bad%"}}}]}`, `{"events":[{"eventSource":"other","eventName":"ObjectCreated:Put","tos":{}}]}`, `{"Records":[{"eventSource":"aws:s3","eventName":"ObjectAccessed:Get","s3":{}}]}`} {
		if _, err := decodeTaskEvents([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestSyncHTTPRealAgentCoalescesAndPauses(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := takeoverTestAgent(t, f, "live-source")
	waitOnline(t, f, a.node)
	store := &takeoverStorage{source: map[string][]byte{"objects/000": []byte("base")}, target: map[string][]byte{}, reads: map[string]int{}, writes: map[string]int{}}
	var lists, heads atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Query().Has("list-type") {
			lists.Add(1)
		}
		if r.Method == "HEAD" {
			heads.Add(1)
		}
		store.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{
		"alias": "qa", "endpoint": server.URL, "accessKey": "fixture-ak", "secretKey": "fixture-sk", "region": "test", "pathStyleEnable": true, "validate": false,
	})
	if code != 200 {
		t.Fatal(code, body)
	}
	row := ossTaskRequest()
	row.DestBucket = "target"
	row.EligibleWorkerNodes = []string{a.node.Address}
	row.Sync = &task.SyncOptions{}
	row.Prefix = "objects/"
	row.Filters = []objectfilter.Rule{{Action: "INCLUDE", Type: "REGEX", Pattern: "^[0-9]{3}$"}}
	row.KeyMapping = &taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "objects/", TargetPrefix: "out/"}
	id := createRemoteTestTask(t, f, row)
	endpoint := fmt.Sprintf("%s/api/master/tasks/%d/events", f.http.URL, id)
	send := func(payload any) map[string]any {
		t.Helper()
		code, body := request(t, f.http.Client(), "POST", endpoint, f.admin, payload)
		if code != 200 {
			t.Fatal(code, body)
		}
		return body["data"].(map[string]any)
	}
	event := func(keys ...string) map[string]any { return map[string]any{"bucket": "source", "keys": keys} }
	if code, _ := request(t, f.http.Client(), "POST", endpoint, "", event("objects/000")); code != 401 {
		t.Fatal(code)
	}
	if code, _ := request(t, f.http.Client(), "POST", endpoint, f.admin, map[string]any{"bucket": "wrong", "keys": []string{"objects/000"}}); code != 400 {
		t.Fatal(code)
	}
	if result := send(map[string]any{"Service": "Amazon S3", "Event": "s3:TestEvent", "Bucket": "source"}); result["ignored"] != float64(1) || result["accepted"] != float64(0) {
		t.Fatal(result)
	}
	if result := send(event("out/123", "objects/skip")); result["ignored"] != float64(2) {
		t.Fatal(result)
	}
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	p := driveTransfer(t, f, id, task.Parent.Listening)
	if lists.Load() != 1 || p.Spec.ConflictPolicy != execution.ConflictOverwriteChanged || p.Spec.Sync.ReconcileMinutes != 1440 || p.Counters.Succeeded != 1 {
		t.Fatal(p, lists.Load())
	}
	baselineHeads := heads.Load()
	code, body = request(t, f.http.Client(), "GET", fmt.Sprintf("%s/api/master/tasks/%d/progress", f.http.URL, id), f.admin, nil)
	if code != 200 {
		t.Fatal(code, body)
	}
	progress := body["data"].(map[string]any)
	if progress["partial"] != false || progress["syncState"].(map[string]any)["phase"] != "LISTENING" || progress["total"] != float64(0) {
		t.Fatal(progress)
	}
	for range 3 {
		if err := f.master.tasks.step(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if heads.Load() != baselineHeads || lists.Load() != 1 {
		t.Fatal("idle poll")
	}
	put := func(k, v string) { store.mu.Lock(); defer store.mu.Unlock(); store.source[k] = []byte(v) }
	put("objects/000", "same")
	put("objects/001", "added")
	if result := send(event("objects/000", "objects/000", "objects/001")); result["pending"] != float64(2) || result["coalesced"] != float64(1) {
		t.Fatal(result)
	}
	started := time.Now()
	p = driveTransfer(t, f, id, func(p task.Parent) bool { return p.Sync.Pending == 0 && p.ChildCount == p.FinishedChildren })
	t.Logf("event delivery to local fixture: %v, HEAD=%d LIST=%d", time.Since(started), heads.Load()-baselineHeads, lists.Load()-1)
	if p.Sync.Scheduled != 2 || p.Counters.Succeeded != 3 || lists.Load() != 1 {
		t.Fatal(p.Sync, p.Counters, lists.Load())
	}
	// A delayed, duplicate event must consult the current object, not replay
	// an older version or create a second transfer for identical data.
	send(json.RawMessage(`{"Records":[{"eventSource":"aws:s3","eventName":"ObjectCreated:Put","s3":{"bucket":{"name":"source"},"object":{"key":"objects%2F000","size":999,"versionId":"stale"}}}]}`))
	p = driveTransfer(t, f, id, func(p task.Parent) bool { return p.Sync.Pending == 0 && p.ChildCount == p.FinishedChildren })
	if p.Sync.Scheduled != 2 || p.ChildCount != 2 {
		t.Fatal(p.Sync, p.ChildCount)
	}
	if _, err := f.master.controlTask(t.Context(), id, "stop"); err != nil {
		t.Fatal(err)
	}
	driveTransfer(t, f, id, func(p task.Parent) bool { return p.Status == "STOPPED" })
	put("objects/001", "updated while paused")
	send(event("objects/001", "objects/020"))
	if _, err := f.master.controlTask(context.Background(), id, "resume"); err != nil {
		t.Fatal(err)
	}
	p = driveTransfer(t, f, id, func(p task.Parent) bool {
		return p.Status == "RUNNING" && p.Sync.Pending == 1 && p.Sync.Retrying == 1 && p.ChildCount == p.FinishedChildren
	})
	if p.Sync.Missing != 0 || p.Sync.Scheduled != 3 || p.Generation != 2 || lists.Load() != 1 {
		t.Fatal(p.Sync, p.Generation, lists.Load())
	}
	// The first HEAD raced source visibility. A new notification can
	// expedite the retry without holding up the other key from the batch.
	put("objects/020", "visible now")
	send(event("objects/020"))
	p = driveTransfer(t, f, id, func(p task.Parent) bool { return p.Sync.Pending == 0 && p.ChildCount == p.FinishedChildren })
	if p.Sync.Missing != 0 || p.Sync.Retrying != 0 || p.Sync.Scheduled != 4 || lists.Load() != 1 {
		t.Fatal(p.Sync, lists.Load())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if string(store.target["out/000"]) != "same" || string(store.target["out/001"]) != "updated while paused" || store.writes["out/000"] != 2 || store.writes["out/001"] != 2 ||
		string(store.target["out/020"]) != "visible now" || store.writes["out/020"] != 1 {
		t.Fatal(store.target, store.writes)
	}
}

func TestSyncDownloadUsesBoundRootAndPreservesEqualSizeAndDeletions(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := takeoverTestAgent(t, f, "download")
	waitOnline(t, f, a.node)
	store, _ := testMigrationStorage(t, f)
	const key = "objects/000"
	store.source[key] = []byte("base")
	root := t.TempDir()
	row := taskCreateRequest{
		Direction:           "OSS_TO_LOCAL",
		SourceEndpoint:      &taskEndpoint{Type: "OSS", S3Alias: "qa", Bucket: "source", ObjectKey: key},
		DestinationEndpoint: &taskEndpoint{Type: "LOCAL", NodeBindings: []taskBinding{{a.node.Address, root}}},
		TargetRelativePath:  "out/download.bin",
		ConflictPolicy:      execution.ConflictOverwriteSize,
		Sync:                &task.SyncOptions{},
	}
	code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/local-transfers", f.admin, []taskCreateRequest{row})
	if code != 200 || body["data"].(map[string]any)["acceptedCount"] != float64(1) {
		t.Fatal(code, body)
	}
	id := int64(body["data"].(map[string]any)["parentTaskIds"].([]any)[0].(float64))
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	check := func(want string, transfers int64, retrying int) {
		t.Helper()
		p := driveTransfer(t, f, id, func(p task.Parent) bool {
			return p.Listening() && p.Sync.Pending == retrying && p.Sync.Retrying == retrying && p.ChildCount == p.FinishedChildren
		})
		data, err := os.ReadFile(filepath.Join(root, "out", "download.bin"))
		if err != nil || string(data) != want || p.Counters.Succeeded != transfers || p.Sync.Unresolved != 0 {
			t.Fatalf("local result %q (%v), counters %+v, sync %+v", data, err, p.Counters, p.Sync)
		}
	}
	notify := func(value string) {
		t.Helper()
		store.mu.Lock()
		if value == "" {
			delete(store.source, key)
		} else {
			store.source[key] = []byte(value)
		}
		store.mu.Unlock()
		payload := map[string]any{"bucket": "source", "keys": []string{key, "objects/001"}}
		code, receipt := request(t, f.http.Client(), "POST", fmt.Sprintf("%s/api/master/tasks/%d/events", f.http.URL, id), f.admin, payload)
		if code != 200 || receipt["data"].(map[string]any)["accepted"] != float64(1) {
			t.Fatal(code, receipt)
		}
	}
	check("base", 1, 0)
	notify("same")
	check("base", 1, 0)
	notify("expanded")
	check("expanded", 2, 0)
	// A delayed creation notification can arrive after the key disappeared.
	notify("")
	check("expanded", 2, 1)
}

// Drive the ordinary background loop, including wakeups and its idle ticker.
// Wall time is diagnostic only. Completion is decided by durable counters.
func TestSyncEventBackgroundLoop(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := takeoverTestAgent(t, f, "background")
	waitOnline(t, f, a.node)
	store, _ := testMigrationStorage(t, f)
	row := ossTaskRequest()
	row.DestBucket = "target"
	row.EligibleWorkerNodes = []string{a.node.Address}
	row.Sync = &task.SyncOptions{ReconcileMinutes: 60}
	row.ConflictPolicy = execution.ConflictOverwriteSize
	id := createRemoteTestTask(t, f, row)
	runtime := f.master.tasks
	runtime.workers.Add(1)
	go runtime.loop()
	t.Cleanup(runtime.close)
	wait := func(succeeded int64) {
		t.Helper()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			p, err := runtime.repo.Get(id)
			if err != nil || p.Error != "" || p.RuntimeError != "" || p.Counters.Failed > 0 || task.Ended(p.Status) {
				t.Fatal(p, err)
			}
			if p.Listening() && p.Sync.Pending == 0 && p.Counters.Succeeded == succeeded && p.FinishedChildren == p.ChildCount {
				return
			}
			select {
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			case <-ticker.C:
			}
		}
	}
	wait(0)
	endpoint := fmt.Sprintf("%s/api/master/tasks/%d/events", f.http.URL, id)
	for i := 1; i <= 3; i++ {
		key := fmt.Sprintf("objects/%03d", i)
		store.mu.Lock()
		store.source[key] = []byte(key)
		store.mu.Unlock()
		started := time.Now()
		code, body := request(t, f.http.Client(), "POST", endpoint, f.admin, map[string]any{"bucket": "source", "keys": []string{key}})
		if code != 200 {
			t.Fatal(code, body)
		}
		wait(int64(i))
		elapsed := time.Since(started)
		store.mu.Lock()
		got, writes := string(store.target[key]), store.writes[key]
		store.mu.Unlock()
		if got != key || writes != 1 {
			t.Fatal(got, writes)
		}
		t.Logf("notification POST to durable task completion round %d: %v", i, elapsed)
	}
}

// Retrying a failed continuous task must never rerun a bucket listing or
// use the source version captured by the failed child. Only reconciliation
// may discover a new object for which no notification arrived.
func TestSyncRetriesLatestAndRepairsGap(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := takeoverTestAgent(t, f, "repair-source")
	waitOnline(t, f, a.node)
	store := &takeoverStorage{source: map[string][]byte{"objects/000": []byte("healthy"), "objects/001": []byte("failed")}, target: map[string][]byte{}, reads: map[string]int{}, writes: map[string]int{}}
	var lists atomic.Int64
	var allow atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Has("list-type") {
			lists.Add(1)
		}
		if r.Method == http.MethodPut && r.URL.Path == "/target/objects/001" && !allow.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		store.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{
		"alias": "qa", "endpoint": server.URL, "accessKey": "test", "secretKey": "test", "region": "test", "pathStyleEnable": true, "validate": false,
	})
	if code != 200 {
		t.Fatal(code, body)
	}
	row := ossTaskRequest()
	row.DestBucket = "target"
	row.EligibleWorkerNodes = []string{a.node.Address}
	row.Sync = &task.SyncOptions{ReconcileMinutes: 15}
	id := createRemoteTestTask(t, f, row)
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	p := driveTransfer(t, f, id, task.Parent.Listening)
	if p.Sync.Unresolved != 1 || p.Sync.Pending != 1 || p.Counters.Succeeded != 1 || p.Counters.Failed != 1 || lists.Load() != 1 {
		t.Fatal(p.Sync, p.Counters, lists.Load())
	}
	store.mu.Lock()
	store.source["objects/001"] = []byte("new version")
	store.source["objects/002"] = []byte("missed event")
	store.mu.Unlock()
	allow.Store(true)
	retry := func(want int) {
		t.Helper()
		code, body := request(t, f.http.Client(), "POST", fmt.Sprintf("%s/api/master/tasks/%d/retry-failed", f.http.URL, id), f.admin, map[string]any{"expectedGeneration": p.Generation})
		if code != 200 {
			t.Fatal(code, body)
		}
		data := body["data"].(map[string]any)
		if data["mode"] != "SYNC_OBJECTS" || data["accepted"] != float64(want) || data["retriedObjects"] != float64(want) || data["hasMore"] != false {
			t.Fatal(data)
		}
	}
	retry(1)
	retry(0)
	drained := func(p task.Parent) bool { return p.ChildCount == p.FinishedChildren && p.Sync.Pending == 0 }
	p = driveTransfer(t, f, id, drained)
	if p.Sync.Unresolved != 0 || p.Sync.UnresolvedBytes != 0 || p.Sync.LastProblem != "" || p.Counters.Succeeded != 2 || p.Counters.Failed != 1 || lists.Load() != 1 {
		t.Fatal(p.Sync, p.Counters, lists.Load())
	}
	retry(0)
	var entries []task.Exception
	if err := f.master.tasks.repo.VisitExceptions(t.Context(), task.ExceptionFilter{ParentID: id}, func(e task.Exception) error { entries = append(entries, e); return nil }); err != nil || len(entries) != 1 || entries[0].RetryStatus != task.ExceptionRecovered || entries[0].RetryCount != 1 {
		t.Fatal(entries, err)
	}
	endpoint := fmt.Sprintf("%s/api/master/tasks/%d/reconcile", f.http.URL, id)
	recheck := func(token string, payload any, want int) map[string]any {
		t.Helper()
		code, resp := request(t, f.http.Client(), "POST", endpoint, token, payload)
		if code != want {
			t.Fatalf("reconcile HTTP %d, want %d: %v", code, want, resp)
		}
		if want != 200 {
			return nil
		}
		return resp["data"].(map[string]any)
	}
	input := map[string]any{"expectedGeneration": p.Generation, "expectedRounds": p.Sync.Rounds}
	recheck("", input, 401)
	recheck(f.admin, map[string]any{"expectedGeneration": p.Generation}, 400)
	recheck(f.admin, map[string]any{"expectedGeneration": p.Generation + 1, "expectedRounds": 0}, 409)
	scheduled := p.Sync.NextReconcile
	for _, want := range []bool{true, false} {
		got := recheck(f.admin, input, 200)
		if got["accepted"] != want || got["taskId"] != float64(id) || got["generation"] != float64(p.Generation) || got["rounds"] != float64(0) {
			t.Fatal(got)
		}
	}
	current, err := f.master.tasks.repo.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if view := syncView(current); view["reconciling"] != true || view["phase"] != "RECONCILING" || view["nextReconcile"] != scheduled.UnixMilli() {
		t.Fatal(view)
	}
	p = driveTransfer(t, f, id, func(p task.Parent) bool { return p.Sync.Rounds == 1 && drained(p) })
	if !p.Sync.NextReconcile.Equal(scheduled) || p.Sync.Reconciling() {
		t.Fatal(p.Sync)
	}
	recheck(f.admin, input, 409)
	if p.Counters.Succeeded != 3 || p.Sync.Unresolved != 0 || lists.Load() != 2 {
		t.Fatal(p.Sync, p.Counters, lists.Load())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for name, value := range store.source {
		if string(store.target[name]) != string(value) || store.writes[name] != 1 {
			t.Fatal(name, store.writes, store.target)
		}
	}
}

func TestSyncManyIdleListenersLeaveCapacityForEvents(t *testing.T) {
	runtime, now := newSlotsRuntime()
	const n = stepPage*3 + 4
	list := turnTasks(n)
	turn := stepTurn{running: func(int64) bool { return false }, idle: runtime.idleSync, list: func(after int64) ([]task.Parent, error) {
		page, err := list(after)
		for i := range page {
			p := &page[i]
			p.Status = "RUNNING"
			p.Sync = &task.SyncState{Ready: true, NextReconcile: now.Add(time.Hour)}
			switch p.ID {
			case n - 2:
				p.Sync.Pending = 1
			case n - 1:
				p.Sync.NextReconcile = *now
			case n:
				p.RuntimeError = "check member"
			}
		}
		return page, err
	}}
	parents, _, err := planStepTurns(turn, 0, maxTaskSteps)
	if err != nil || len(parents) != 3 || parents[0].ID != n-2 || parents[2].ID != n {
		t.Fatal(parents, err)
	}
	// No repository or Agent is installed. A probe when the copy queue
	// is already full would panic before reporting the correct wait.
	runtime.reportSlots("a", *now, report(1, 16384))
	p := slotsTask("AFFINITY", 0)
	if err := runtime.probeChanges(t.Context(), p, map[string]bool{"a": true}); err != nil || !runtime.takeNoRoom(p.ID)["a"] {
		t.Fatal(err)
	}
}

func TestSyncOriginAccountsForAliasesAndIndependentPorts(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"http://oss.example.org", "https://OSS.Example.org.:443", true},
		{"http://oss.example.org:80", "https://oss.example.org", true},
		{"http://oss.example.org:9000", "http://oss.example.org:9000", true},
		{"http://oss.example.org:09000", "http://oss.example.org:9000", true},
		{"http://[::1]:80", "https://[0:0:0:0:0:0:0:1]:0443", true},
		{"https://[::ffff:127.0.0.1]:9000", "http://127.0.0.1:9000", true},
		{"http://oss.example.org:9000", "http://oss.example.org:9001", false},
		{"http://north.example.org", "http://south.example.org", false},
	} {
		a, err := url.Parse(tc.a)
		if err != nil {
			t.Fatal(err)
		}
		b, err := url.Parse(tc.b)
		if err != nil {
			t.Fatal(err)
		}
		if sameSyncOrigin(a, b) != tc.same {
			t.Fatal(tc)
		}
	}
}
