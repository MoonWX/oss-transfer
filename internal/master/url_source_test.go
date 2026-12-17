package master

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func urlRequest() taskCreateRequest {
	return taskCreateRequest{Direction: "URL_TO_OSS", SourceEndpoint: &taskEndpoint{Type: "URL", URLs: []transferstore.URLItem{{URL: "https://example.org/a", Key: "a.jpg"}}}, DestS3Alias: "qa", DestBucket: "dst", KeyMapping: &taskMapping{Mode: "ADD_PREFIX", TargetPrefix: "archive/"}}
}
func TestURLSourceRequestScopeAndCapabilities(t *testing.T) {
	for _, mutate := range []func(*taskCreateRequest){
		func(r *taskCreateRequest) { r.SourceS3Alias = "extra" },
		func(r *taskCreateRequest) { r.Direction = "OSS_TO_OSS" },
		func(r *taskCreateRequest) { r.Prefix = "in/" },
		func(r *taskCreateRequest) { r.SourceEndpoint.URLs = nil },
		func(r *taskCreateRequest) { r.SourceEndpoint.URLs[0].URL += "?x=1" },
		func(r *taskCreateRequest) { r.DestinationEndpoint = r.SourceEndpoint },
	} {
		r := urlRequest()
		mutate(&r)
		if _, _, _, err := normalizeTaskRequest(r, "add-buckets"); err == nil {
			t.Fatalf("invalid URL request: %+v", r)
		}
	}
	f := newAgentHTTPFixture(t)
	current := takeoverTestAgent(t, f, "source-capable")
	old := preConflictTestAgent(t, f, "source-older")
	waitOnline(t, f, current.node, old)
	row := urlRequest()
	row.EligibleWorkerNodes = []string{old.Address}
	_, _, err := f.master.resolveTaskSpec(context.Background(), row, "add-buckets")
	if err == nil || !strings.Contains(err.Error(), "URL sources") {
		t.Fatal(err)
	}
	row.EligibleWorkerNodes = []string{current.node.Address}
	spec, _, err := f.master.resolveTaskSpec(context.Background(), row, "add-buckets")
	if err != nil || spec.Source.Kind != "URL" || spec.Destination.Bucket != "dst" {
		t.Fatal(spec, err)
	}
	p, _, err := f.master.tasks.repo.Create(spec, "url")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := taskDTO(p)["sourceEndpoint"].(taskEndpoint)
	if endpoint.URLCount != 1 || endpoint.URLs != nil {
		t.Fatal(endpoint)
	}
	status, view := request(t, f.http.Client(), "GET", fmt.Sprintf("%s/api/master/tasks/%d", f.http.URL, p.ID), f.admin, nil)
	if status != 200 || len(view["data"].(map[string]any)["sourceEndpoint"].(map[string]any)["urls"].([]any)) != 1 {
		t.Fatal(view)
	}
	if _, err := f.master.tasks.repo.Assign(p.ID, 1, 1, []transferstore.Object{{Key: "a.jpg", Size: 3}}); err != nil {
		t.Fatal(err)
	}
	row = ossTaskRequest()
	row.Filters = []objectfilter.Rule{{Action: "INCLUDE", Type: "GLOB", Pattern: "**/*.jpg"}}
	row.EligibleWorkerNodes = []string{old.Address}
	if _, _, err := f.master.resolveTaskSpec(context.Background(), row, "add-buckets"); err == nil || !strings.Contains(err.Error(), "object filters") {
		t.Fatal(err)
	}
	row.EligibleWorkerNodes = []string{current.node.Address}
	spec, _, err = f.master.resolveTaskSpec(context.Background(), row, "add-buckets")
	if err != nil {
		t.Fatal(err)
	}
	if taskOptionsCapable(spec, memberCapabilities{}) || !taskOptionsCapable(spec, memberCapabilities{ObjectFilterProtocol: 1}) {
		t.Fatal("filter capability")
	}
	p, _, err = f.master.tasks.repo.Create(spec, "filtered")
	if err != nil {
		t.Fatal(err)
	}
	if status, body := postNodes(t, f, p.ID, map[string]any{"add": []string{old.ID}}); status != 409 || body["code"] != "AGENT_TOO_OLD" {
		t.Fatal(status, body)
	}
	if task.LocalDirection("URL_TO_OSS") {
		t.Fatal("URL task listed as local")
	}
}

type testURLTransport struct {
	server *url.URL
	base   http.RoundTripper
}

func (r testURLTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = r.server.Scheme, r.server.Host
	clone.URL.Path = "/source" + clone.URL.Path
	return r.base.RoundTrip(clone)
}

func testMigrationStorage(t *testing.T, f *agentHTTPFixture) (*takeoverStorage, *httptest.Server) {
	t.Helper()
	store := &takeoverStorage{source: map[string][]byte{}, target: map[string][]byte{}, writes: map[string]int{}, reads: map[string]int{}}
	server := httptest.NewServer(store)
	t.Cleanup(server.Close)
	status, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{
		"alias": "qa", "endpoint": server.URL, "accessKey": "fixture-ak", "secretKey": "fixture-sk", "region": "test", "pathStyleEnable": true, "validate": false,
	})
	if status != http.StatusOK {
		t.Fatal(status, body)
	}
	return store, server
}

func createRemoteTestTask(t *testing.T, f *agentHTTPFixture, row taskCreateRequest) int64 {
	t.Helper()
	code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/add-buckets", f.admin, []taskCreateRequest{row})
	if code != 200 || body["addedCount"] != float64(1) {
		t.Fatal(code, body)
	}
	return int64(body["taskIds"].([]any)[0].(float64))
}

func driveTransfer(t *testing.T, f *agentHTTPFixture, id int64, until func(task.Parent) bool) task.Parent {
	t.Helper()
	for {
		if err := f.master.tasks.step(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		p, err := f.master.tasks.repo.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if until(p) {
			return p
		}
		if task.Ended(p.Status) {
			t.Fatal(p.Status, p.Error, p.RuntimeError)
		}
		if err := t.Context().Err(); err != nil {
			t.Fatal(err)
		}
	}
}
func TestURLTransferHTTPWithFiltersAndSizeOnly(t *testing.T) {
	f := newAgentHTTPFixture(t)
	store, server := testMigrationStorage(t, f)
	agent := takeoverTestAgent(t, f, "http-source")
	waitOnline(t, f, agent.node)
	service, node := agent.service, agent.node
	store.source["a"] = []byte("first")
	store.source["b"] = []byte("second")
	store.target["archive/b.jpg"] = []byte("xxxxxx")
	endpoint, _ := url.Parse(server.URL)
	wrap := service.Factory.URLTransport
	service.Factory.URLTransport = func(ctx context.Context, _ http.RoundTripper) http.RoundTripper {
		return wrap(ctx, testURLTransport{endpoint, server.Client().Transport})
	}
	row := urlRequest()
	row.DestBucket = "target"
	row.EligibleWorkerNodes = []string{node.Address}
	row.SourceEndpoint.URLs = append(row.SourceEndpoint.URLs, transferstore.URLItem{URL: "https://example.org/b", Key: "b.jpg"}, transferstore.URLItem{URL: "https://example.org/missing", Key: "skip.jpg"})
	row.Filters = []objectfilter.Rule{{Action: "INCLUDE", Type: "GLOB", Pattern: "**/*.jpg"}, {Action: "EXCLUDE", Type: "REGEX", Pattern: "^skip"}}
	row.ConflictPolicy = "OVERWRITE_SIZE"
	id := createRemoteTestTask(t, f, row)
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	p := driveTransfer(t, f, id, func(p task.Parent) bool { return task.Ended(p.Status) })
	store.mu.Lock()
	defer store.mu.Unlock()
	if p.Status != "COMPLETED" || p.Counters.Succeeded != 1 || p.Counters.Skipped != 1 || string(store.target["archive/a.jpg"]) != "first" || string(store.target["archive/b.jpg"]) != "xxxxxx" || store.reads["b"] != 0 {
		t.Fatalf("status=%s counters=%+v err=%s reads=%v writes=%v", p.Status, p.Counters, p.Error, store.reads, store.writes)
	}
}

func TestURLFailureDoesNotBlockOtherKeysAndCanBeRetried(t *testing.T) {
	f := newAgentHTTPFixture(t)
	store, server := testMigrationStorage(t, f)
	a := takeoverTestAgent(t, f, "http-retry")
	waitOnline(t, f, a.node)
	store.source["a"] = []byte("available")
	endpoint, _ := url.Parse(server.URL)
	wrap := a.service.Factory.URLTransport
	a.service.Factory.URLTransport = func(ctx context.Context, _ http.RoundTripper) http.RoundTripper {
		return wrap(ctx, testURLTransport{endpoint, server.Client().Transport})
	}
	row := urlRequest()
	row.DestBucket = "target"
	row.DateAfter = "2025-01-01T00:00:00Z"
	row.EligibleWorkerNodes = []string{a.node.Address}
	row.SourceEndpoint.URLs = append(row.SourceEndpoint.URLs, transferstore.URLItem{URL: "https://example.org/b", Key: "b.jpg"})
	id := createRemoteTestTask(t, f, row)
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	ended := func(p task.Parent) bool { return task.Ended(p.Status) }
	p := driveTransfer(t, f, id, ended)
	if p.Counters.Failed != 1 || p.Counters.Succeeded != 1 || p.Status != "PARTIAL_FAILED" || !p.ScanComplete {
		t.Fatal(p.Counters, p.Status, p.Error, p.RuntimeError)
	}
	store.mu.Lock()
	store.source["b"] = []byte("back online")
	store.mu.Unlock()
	if _, err := f.master.controlTask(t.Context(), id, "resume"); err != nil {
		t.Fatal(err)
	}
	p = driveTransfer(t, f, id, ended)
	if p.Status != "COMPLETED" || p.Counters.Failed != 0 || p.Counters.Succeeded != 2 || p.Counters.TotalBytes != int64(len("availableback online")) {
		t.Fatal(p.Counters, p.Status, p.Error, p.RuntimeError)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if string(store.target["archive/b.jpg"]) != "back online" || store.writes["archive/a.jpg"] != 1 || store.writes["archive/b.jpg"] != 1 {
		t.Fatal(store.writes, store.target)
	}
}
