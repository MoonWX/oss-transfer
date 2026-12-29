package master

import (
	"errors"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestSameBucketAliasKeyScopes(t *testing.T) {
	f := newAgentHTTPFixture(t)
	_, node := taskAPIAgent(t, f)
	for alias, endpoint := range map[string]string{"a": "http://oss.example.org:80", "b": "https://OSS.EXAMPLE.org.:443", "other": "http://oss.example.org:9000"} {
		if _, err := storageconfig.NewMaster(f.db).Create(storageconfig.Config{Alias: alias, Endpoint: endpoint, AccessKey: "fixture-ak", SecretKey: "fixture-sk"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, prefix, key, mode, target string
		valid                           bool
	}{
		{"whole bucket", "", "", "PRESERVE", "", false},
		{"no mapping", "live/", "", "", "", false},
		{"add to whole bucket", "", "", "ADD_PREFIX", "archive", false},
		{"add below self", "live/", "", "ADD_PREFIX", "live", false},
		{"disjoint add", "live/", "", "ADD_PREFIX", "archive", true},
		{"same prefix", "live/", "", "REPLACE_PREFIX", "live/", false},
		{"nested prefix", "live/", "", "REPLACE_PREFIX", "live/sub/", false},
		{"target is ancestor", "live/sub/", "", "REPLACE_PREFIX", "live/", false},
		{"strip source", "live/", "", "REPLACE_PREFIX", "", false},
		{"byte prefix, not directory", "live", "", "REPLACE_PREFIX", "live2/", false},
		{"disjoint replacement", "live/", "", "REPLACE_PREFIX", "live2/", true},
		{"literal slashes", "a//b/", "", "REPLACE_PREFIX", "a/b/", true},
		{"same object", "", "目录/file", "EXACT_KEY", "目录/file", false},
		{"separate object", "", "目录/file", "EXACT_KEY", "目录/file.copy", true},
		{"single key add", "", "目录/file", "ADD_PREFIX", "目录/", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := taskCreateRequest{SourceS3Alias: "a", SourceBucket: "same", DestS3Alias: "b", DestBucket: "same", Prefix: tc.prefix, ObjectKey: tc.key}
			if tc.mode != "" {
				m := &taskMapping{Mode: tc.mode, TargetPrefix: tc.target}
				if m.Mode == "REPLACE_PREFIX" {
					m.SourcePrefix = tc.prefix
				}
				if m.Mode == "EXACT_KEY" {
					m.TargetKey, m.TargetPrefix = tc.target, ""
				}
				row.KeyMapping = m
			}
			spec, _, _, err := normalizeTaskRequest(row, "add-buckets")
			if err != nil {
				t.Fatal(err)
			}
			spec.Nodes = []task.Node{node}
			_, err = f.master.checkTaskDefinition(t.Context(), spec)
			if (err == nil) != tc.valid {
				t.Errorf("valid=%v, got %v", tc.valid, err)
			}
			spec.Destination.Ref = "other"
			if _, err = f.master.checkTaskDefinition(t.Context(), spec); err != nil {
				t.Error("different service port", err)
			}
			spec.Destination.Ref = "b"
			spec.Destination.Bucket = "separate"
			if _, err = f.master.checkTaskDefinition(t.Context(), spec); err != nil {
				t.Error("different bucket", err)
			}
		})
	}
}

func TestSameBucketAliasesRejectedBeforeCreatingTasks(t *testing.T) {
	f := newAgentHTTPFixture(t)
	_, node := taskAPIAgent(t, f)
	for _, alias := range []string{"source", "mirror"} {
		if _, err := storageconfig.NewMaster(f.db).Create(storageconfig.Config{Alias: alias, Endpoint: "http://127.0.0.1:9", AccessKey: "fixture-ak", SecretKey: "fixture-sk"}); err != nil {
			t.Fatal(err)
		}
	}
	row := taskCreateRequest{SourceS3Alias: "source", DestS3Alias: "mirror", SourceBucket: "same", DestBucket: "same", EligibleWorkerNodes: []string{node.Address}, Prefix: "case/", KeyMapping: &taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "case/", TargetPrefix: "case/zz/"}}
	for _, route := range []string{"add-buckets", "import"} {
		code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/"+route, f.admin, []taskCreateRequest{row})
		if code != 200 || body["rejectedCount"] != float64(1) || len(body["taskIds"].([]any)) != 0 {
			t.Errorf("%s allowed overlapping keys: %d %v", route, code, body)
		}
	}
	begin := inventoryRequest{SourceS3Alias: "source", SourceBucket: "same", DestS3Alias: "mirror", DestBucket: "same", EligibleWorkerNodes: []string{node.Address}, Name: "keys.incr", ContentSHA256: manifestSHA("case/a\n")}
	if code, _ := inventoryCall(t, f, "POST", "/api/master/inventory-imports", "overlap", f.admin, begin); code != 400 {
		t.Errorf("accepted an inventory for same bucket: HTTP %d", code)
	}
	if tasks, err := f.master.tasks.repo.List(0, 10, false); err != nil || len(tasks) != 0 {
		t.Fatalf("expected no task rows: count=%d, err=%v", len(tasks), err)
	}
}

func TestSameBucketAliasBoundedScanAndSync(t *testing.T) {
	snapshot := storageconfig.Snapshot{Connections: []storageconfig.Config{
		{Alias: "a", Endpoint: "http://oss.example:80"},
		{Alias: "b", Endpoint: "https://oss.example"},
	}}
	row := taskCreateRequest{
		SourceS3Alias: "a", DestS3Alias: "b", SourceBucket: "same", DestBucket: "same",
		Prefix: "in/", KeyMapping: &taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "in/", TargetPrefix: "in/out/"},
	}
	spec, _, _, err := normalizeTaskRequest(row, "import")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		start, end string
		overlap    bool
	}{
		{"in/a", "in/out/a", false}, // The lower bound is exclusive.
		{"in/a", "in/out/b", true},
		{"in/a", "in/b", false},
		{"in/z", "", false},
		{"", "in/z", true},
	} {
		spec.StartKey, spec.EndKey = tc.start, tc.end
		if err := checkTaskBucketScope(spec, snapshot); errors.Is(err, errTaskKeyOverlap) != tc.overlap {
			t.Errorf("(%q,%q] overlap=%v, err=%v", tc.start, tc.end, tc.overlap, err)
		}
	}
	spec.StartKey, spec.EndKey, spec.TargetPrefix = "", "", "archive/"
	spec.Sync = &task.SyncOptions{ReconcileMinutes: 60}
	if err := checkTaskBucketScope(spec, snapshot); !errors.Is(err, errSyncSameBucket) {
		t.Fatal("continuous sync must still require independent buckets", err)
	}
}

func TestSameBucketConnectionChangeAndOldTaskResume(t *testing.T) {
	f := newAgentHTTPFixture(t)
	_, node := taskAPIAgent(t, f)
	configs := storageconfig.NewMaster(f.db)
	source := storageconfig.Config{Alias: "src", Endpoint: "http://127.0.0.1:8", AccessKey: "fixture-ak", SecretKey: "fixture-sk"}
	target := source
	target.Alias, target.Endpoint = "dst", "http://127.0.0.1:9"
	if _, err := configs.Create(source); err != nil {
		t.Fatal(err)
	}
	before, err := configs.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	row := taskCreateRequest{SourceS3Alias: "src", DestS3Alias: "dst", SourceBucket: "same", DestBucket: "same", Prefix: "live/", KeyMapping: &taskMapping{Mode: "ADD_PREFIX", TargetPrefix: "live"}}
	spec, _, _, err := normalizeTaskRequest(row, "add-buckets")
	if err != nil {
		t.Fatal(err)
	}
	spec.Nodes = []task.Node{node}
	p, created, err := f.master.createTransfer(t.Context(), spec, "different-ports", task.CreateOptions{})
	if err != nil || !created {
		t.Fatal(created, err)
	}
	unsafe := target
	unsafe.Endpoint = source.Endpoint
	if code, _ := request(t, f.http.Client(), "PUT", f.http.URL+"/api/master/s3-config/dst", f.admin, unsafe); code != 409 {
		t.Fatal("allowed active alias change", code)
	}
	after, err := configs.Snapshot()
	if err != nil || after.Revision != before.Revision {
		t.Fatal("rejected update changed storage", err)
	}
	if _, err := configs.Delete("dst"); err != nil {
		t.Fatal(err)
	}
	if code, _ := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, unsafe); code != 409 {
		t.Fatal("allowed active alias recreation", code)
	}
	// Model an older installation already containing an unsafe connection.
	if _, err := configs.Create(unsafe); err != nil {
		t.Fatal(err)
	}
	if err := f.master.tasks.step(t.Context(), p.ID); !errors.Is(err, errTaskKeyOverlap) {
		t.Fatal("legacy task dispatched", err)
	}
	if _, err := f.master.tasks.repo.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.master.tasks.repo.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.master.requestTaskResume(t.Context(), p.ID, nil); !errors.Is(err, errTaskKeyOverlap) || ok {
		t.Fatal("resumed with overlapping connections", ok, err)
	}
	for lang, want := range map[string]string{
		"":   errTaskKeyOverlap.Error(),
		"zh": "同一存储桶内，源和目标的对象范围不能重叠",
		"ja": "同じバケット内で転送元と転送先のオブジェクト範囲が重複しています",
	} {
		code, _, body, err := localizedRequest(f.http.Client(), "POST", f.http.URL+"/api/master/resume", f.admin, lang, map[string]any{"taskIds": []int64{p.ID}})
		details, _ := body["details"].([]any)
		if err != nil || code != 200 || body["failed"] != float64(1) || len(details) != 1 || details[0].(map[string]any)["message"] != want {
			t.Errorf("language %q: resume returned %d %v (%v)", lang, code, body, err)
		}
	}
	current, err := f.master.tasks.repo.Get(p.ID)
	if err != nil || current.Generation != p.Generation || current.Status != "STOPPED" || current.ChildCount != 0 {
		t.Fatal("unsafe resume changed task", current.Generation, current.Status, current.ChildCount, err)
	}
	if _, err := configs.Update("dst", target); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.master.requestTaskResume(t.Context(), p.ID, nil); err != nil || !ok {
		t.Fatal("repaired task did not resume", ok, err)
	}
}
