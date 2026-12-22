package master

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestComparisonLocalHTTPNodeAndOptions(t *testing.T) {
	f := newAgentHTTPFixture(t)
	db, err := state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc, err := agentservice.New(db, agentservice.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	n := comparisonTestNode(t, f, "local", &recordingComparisonAgent{Service: svc})
	old := newFakeComparisonAgent(true)
	old.advertised = comparison.FilteredProtocol
	outdated := comparisonTestNode(t, f, "previous", old)
	a, b := t.TempDir(), t.TempDir()
	for path, data := range map[string]string{filepath.Join(a, "same"): "AAA", filepath.Join(b, "same"): "BBB", filepath.Join(a, "omit.tmp"): "omitted", filepath.Join(b, "extra"): "extra"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := func(root string) map[string]any { return map[string]any{"type": "LOCAL", "localPath": root} }
	create := map[string]any{"sourceEndpoint": endpoint(a), "destinationEndpoint": endpoint(b), "mode": "size-only", "scope": "prefix", "oneWay": true, "checkers": 2,
		"filters": []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "*.tmp"}}}
	start := func(want int) map[string]any {
		t.Helper()
		code, body := comparisonGet(t, f, "POST", "/api/master/comparisons", "", create)
		if code != want {
			t.Fatal(code, body)
		}
		return body
	}
	start(400)
	create["node"] = outdated.ID
	start(503)
	if len(old.calledWith("comparison_start")) > 0 {
		t.Fatal("unsupported Agent accepted extended comparison")
	}
	create["node"] = n.Address
	result := start(202)
	if result["scope"] != "prefix" || result["oneWay"] != true || result["checkers"] != float64(2) {
		t.Fatal(result)
	}
	id := result["id"].(string)
	done := waitComparison(t, f, id, "RUNNING")
	if done["status"] != "COMPLETED" || done["compared"] != float64(1) || done["matched"] != float64(1) || done["bytesRead"] != float64(0) {
		t.Fatal(done)
	}
	_, files := comparisonArchive(t, mustDownloadComparison(t, f, "GET", "/api/master/comparisons/"+id+"/export", f.admin, ""))
	summary := exportSummary(t, files["summary.json"])
	if summary.Source.Kind != "LOCAL" || summary.Source.Root != a || !summary.OneWay || summary.Mode != "size-only" || summary.Checkers != 2 || summary.Selection == nil || len(summary.Selection.Filters) != 1 {
		t.Fatal(summary)
	}
	create["mode"] = "content"
	create["node"] = n.ID
	delete(create, "oneWay")
	done = waitComparison(t, f, start(202)["id"].(string), "RUNNING")
	if done["status"] != "COMPLETED" || done["different"] != float64(1) || done["extra"] != float64(1) || done["bytesRead"] != float64(6) {
		t.Fatal(done)
	}
	create["mode"] = "metadata"
	start(400)
	create["mode"] = "size-only"
	create["sourceBucket"] = "qa/source"
	start(400)
	delete(create, "sourceBucket")
	create["sourcePrefix"] = "../"
	start(400)
	delete(create, "sourcePrefix")
	create["sourceEndpoint"] = endpoint("relative")
	start(400)
	create["sourceEndpoint"] = endpoint(a)
	create["destinationEndpoint"] = map[string]any{"type": "URL", "urls": []map[string]string{{"url": "https://example.com", "key": "same"}}}
	start(400)
	create["destinationEndpoint"] = endpoint(b)
	create["sourceEndpoint"] = map[string]any{"type": "URL", "urls": []map[string]string{{"url": "http://127.0.0.1/private", "key": "same"}}}
	start(400)
	// Check the actual Local + S3 factory, both directions, against the HTTP fixture.
	mock := newComparisonS3(t, map[string]string{"target/k/same": "CCC", "source/k/same": "X"})
	if status, v := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{"alias": "test", "endpoint": mock.URL, "accessKey": "fixture-ak", "secretKey": "fixture-sk", "region": "test", "pathStyleEnable": true, "validate": false}); status != 200 {
		t.Fatal(status, v)
	}
	delete(create, "destinationEndpoint")
	create["sourceEndpoint"] = endpoint(a)
	create["destBucket"] = "test/target"
	create["destPrefix"] = "k/"
	done = waitComparison(t, f, start(202)["id"].(string), "RUNNING")
	if done["matched"] != float64(1) || done["compared"] != float64(1) {
		t.Fatal(done)
	}
	delete(create, "sourceEndpoint")
	delete(create, "destBucket")
	delete(create, "destPrefix")
	create["sourceBucket"] = "test/source"
	create["sourcePrefix"] = "k/"
	create["destinationEndpoint"] = endpoint(a)
	done = waitComparison(t, f, start(202)["id"].(string), "RUNNING")
	if done["different"] != float64(1) || done["compared"] != float64(1) {
		t.Fatal(done)
	}
}

func TestComparisonTaskNodeAndURLScope(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, b := newFakeComparisonAgent(true), newFakeComparisonAgent(true)
	a.advertised, b.advertised = comparison.EndpointProtocol, comparison.EndpointProtocol
	n := comparisonTestNode(t, f, "first", a)
	m := comparisonTestNode(t, f, "second", b)
	n.LocalRoot = "/exports/a"
	m.LocalRoot = "/mnt/mirror"
	spec := task.Spec{Direction: "LOCAL_TO_OSS", Source: execution.Endpoint{Kind: "LOCAL", Root: n.LocalRoot}, Destination: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "target"}, Nodes: []task.Node{n, m}, SharedLocalSource: true, ConflictPolicy: "SKIP", DistributionMode: "BALANCED", MappingMode: "ADD_PREFIX", TargetPrefix: "data", Filters: []objectfilter.Rule{{Action: "INCLUDE", Type: "REGEX", Pattern: "^test/"}}}
	p, _, err := f.master.tasks.repo.Create(spec, "compare-local")
	if err != nil {
		t.Fatal(err)
	}
	post := func(v map[string]any, want int) map[string]any {
		t.Helper()
		code, got := comparisonGet(t, f, "POST", "/api/master/comparisons", "", v)
		if code != want {
			t.Fatal(code, got)
		}
		return got
	}
	preview := func(id int64) map[string]any {
		t.Helper()
		code, got := comparisonGet(t, f, "GET", fmt.Sprintf("/api/master/tasks/%d/comparison-scope", id), "", nil)
		if code != 200 {
			t.Fatal(code, got)
		}
		return got["data"].(map[string]any)
	}
	scope := preview(p.ID)
	if len(scope["nodes"].([]any)) != 2 || scope["destPrefix"] != "data/" || scope["sharedDirectory"] != true || scope["nodes"].([]any)[0].(map[string]any)["available"] != true {
		t.Fatal(scope)
	}
	post(map[string]any{"taskId": p.ID, "mode": "size-only"}, 400)
	post(map[string]any{"taskId": p.ID, "mode": "size-only", "node": n.ID, "filters": []any{}}, 400)
	post(map[string]any{"taskId": p.ID, "mode": "size-only", "node": n.ID, "sourceEndpoint": map[string]any{"type": "LOCAL", "localPath": "/"}}, 400)
	post(map[string]any{"taskId": p.ID, "mode": "size-only", "node": "missing"}, 400)
	post(map[string]any{"taskId": p.ID, "mode": "size-only", "node": m.ID, "oneWay": true}, 202)
	if len(a.calledWith("comparison_start")) != 0 {
		t.Fatal("wrong node")
	}
	var delegated comparison.Request
	if err := json.Unmarshal(b.calledWith("comparison_start")[0], &delegated); err != nil {
		t.Fatal(err)
	}
	if delegated.Source.Root != m.LocalRoot || delegated.DestinationPrefix != "data/" || delegated.Selection.TaskID != p.ID || len(delegated.Selection.Filters) != 1 || !delegated.OneWay {
		t.Fatal(delegated)
	}
	spec.SharedCheckSkipped = true
	skipped, _, err := f.master.tasks.repo.Create(spec, "compare-unverified")
	if err != nil {
		t.Fatal(err)
	}
	unchecked := preview(skipped.ID)
	if unchecked["selection"].(map[string]any)["sharedUnchecked"] != true || unchecked["nodes"].([]any)[1].(map[string]any)["unverified"] != true {
		t.Fatal(unchecked)
	}
	post(map[string]any{"taskId": skipped.ID, "mode": "size-only"}, 400)
	text := "https://example.com/hidden/path"
	manifest, err := transferstore.URLManifest([]transferstore.URLItem{{URL: text, Key: "test/picture"}})
	if err != nil {
		t.Fatal(err)
	}
	n.LocalRoot = ""
	spec = task.Spec{Direction: "URL_TO_OSS", Source: execution.Endpoint{Kind: "URL", URLManifest: manifest}, Destination: spec.Destination, Nodes: []task.Node{n}, ConflictPolicy: "SKIP", DistributionMode: "BALANCED", Filters: spec.Filters}
	p, _, err = f.master.tasks.repo.Create(spec, "compare-url")
	if err != nil {
		t.Fatal(err)
	}
	safe := func(v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if bytes.Contains(raw, []byte(text)) || bytes.Contains(raw, []byte("urlManifest")) {
			t.Fatal("URL leaked")
		}
	}
	scope = preview(p.ID)
	safe(scope)
	if scope["sourceUrlCount"] != float64(1) {
		t.Fatal(scope)
	}
	start := post(map[string]any{"taskId": p.ID, "mode": "content", "node": n.ID}, 202)
	safe(start)
	if len(a.calledWith("comparison_start")) != 1 || !bytes.Contains(a.calledWith("comparison_start")[0], []byte(text)) {
		t.Fatal("missing private manifest")
	}
	if err := f.db.View(func(tx *state.Tx) error {
		var assignment comparisonAssignment
		ok, e := tx.Get(comparisonAssignmentsBucket, start["id"].(string), &assignment)
		if !ok || assignment.Request.Source.URLManifest != "" {
			t.Error("assignment retained URL")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	item, _ := listedComparison(t, f, start["id"].(string))
	safe(item)
}
