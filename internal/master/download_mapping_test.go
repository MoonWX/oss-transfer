package master

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/task"
)

func mappedDownload(prefix, object string, m taskMapping) taskCreateRequest {
	return taskCreateRequest{Direction: "OSS_TO_LOCAL", SourceEndpoint: &taskEndpoint{Type: "OSS", S3Alias: "qa", Bucket: "data", Prefix: prefix, ObjectKey: object}, DestinationEndpoint: &taskEndpoint{Type: "LOCAL", NodeBindings: []taskBinding{{"worker", "/mnt/storage"}}}, KeyMapping: &m}
}
func TestDownloadNamingComparisonScope(t *testing.T) {
	f := newAgentHTTPFixture(t)
	node := comparisonTestNode(t, f, "download", newFakeComparisonAgent(true))
	node.LocalRoot = "/mnt/storage"
	for _, tc := range []struct {
		mapping taskMapping
		want    string
	}{
		{taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "photos/", TargetPrefix: "archive/"}, "archive/"},
		{taskMapping{Mode: "ADD_PREFIX", TargetPrefix: "backup"}, "backup/photos/"},
		{taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "photos/"}, ""},
	} {
		req := mappedDownload("photos/", "", tc.mapping)
		spec, _, _, err := normalizeTaskRequest(req, "local-transfers")
		if err != nil {
			t.Fatal(err)
		}
		spec.Nodes = []task.Node{node}
		p, _, err := f.master.tasks.repo.Create(spec, "mapping-"+tc.mapping.Mode+tc.mapping.TargetPrefix)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		scope, bindings, ok := newComparisonAPI(f.master).taskScope(w, p.ID)
		if !ok || scope.DestinationPrefix != tc.want || scope.SourcePrefix != "photos/" || len(bindings) != 1 {
			t.Fatal(w.Body.String(), scope.DestinationPrefix)
		}
	}
}

func TestDownloadNamingSurvivesCopyAndExport(t *testing.T) {
	for _, tc := range []struct {
		prefix, object string
		mapping        taskMapping
		want           string
	}{
		{"", "", taskMapping{Mode: "PRESERVE"}, "photos/01.jpg"},
		{"", "", taskMapping{Mode: "ADD_PREFIX", TargetPrefix: "archive"}, "archive/photos/01.jpg"},
		{"photos/", "", taskMapping{Mode: "ADD_PREFIX", TargetPrefix: "archive/"}, "archive/photos/01.jpg"},
		{"photos/", "", taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "photos/", TargetPrefix: "archive/"}, "archive/01.jpg"},
		{"photos/", "", taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "photos/"}, "01.jpg"},
		{"photos/", "", taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "photos/", TargetPrefix: "saved-"}, "saved-01.jpg"},
		{"", "photos/01.jpg", taskMapping{Mode: "EXACT_KEY", TargetKey: "dst/ new name.jpg"}, "dst/ new name.jpg"},
	} {
		r := mappedDownload(tc.prefix, tc.object, tc.mapping)
		s, _, _, err := normalizeTaskRequest(r, "local-transfers")
		if err != nil {
			t.Errorf("mapping %+v: %v", tc.mapping, err)
			continue
		}
		s.Nodes = []task.Node{{Address: "worker", LocalRoot: "/mnt/storage"}}
		p := task.Parent{ID: 9, Generation: 2, Spec: s, Status: "RUNNING"}
		kind, tpl, err := taskTemplate(p)
		if err != nil || kind != "local" {
			t.Fatal(kind, err)
		}
		dto := taskDTO(p)
		dto["estimatedRemainingSeconds"] = 12
		for _, row := range []map[string]any{tpl, dto} {
			b, err := json.Marshal([]any{row})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/api/master/local-transfers/validate", bytes.NewReader(b))
			rows, ok := readTaskRows(w, req)
			if !ok || len(rows) != 1 {
				t.Fatal(w.Body.String())
			}
			restored, _, _, err := normalizeTaskRequest(rows[0], "local-transfers")
			if err != nil || restored.KeyMapping() != s.KeyMapping() {
				t.Fatalf("round trip %+v: %+v %v", s.KeyMapping(), restored.KeyMapping(), err)
			}
			if dst, err := restored.KeyMapping().Target("photos/01.jpg"); err != nil || dst != tc.want {
				t.Fatal(dst, err, tc.want)
			}
		}
	}
}

func TestDownloadNamingRejectsUnsafeOrConflictingPaths(t *testing.T) {
	for _, path := range []string{"/bad", "../bad", "dir/../x", "a//b", "a/./b", "C:/tmp", `dir\bad`, "a\x00b", "/", "a//"} {
		for _, row := range []taskCreateRequest{
			mappedDownload("", "", taskMapping{Mode: "ADD_PREFIX", TargetPrefix: path}),
			mappedDownload("photos/", "", taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "photos/", TargetPrefix: path}),
			mappedDownload("", "photos/a", taskMapping{Mode: "EXACT_KEY", TargetKey: path}),
		} {
			if _, _, _, err := normalizeTaskRequest(row, "local-transfers"); err == nil {
				t.Errorf("accepted %q for %s", path, row.KeyMapping.Mode)
			}
		}
	}
	row := mappedDownload("", "a", taskMapping{Mode: "EXACT_KEY", TargetKey: "out"})
	row.TargetRelativePath = "elsewhere"
	if _, _, _, err := normalizeTaskRequest(row, "local-transfers"); err == nil {
		t.Fatal("conflicting paths")
	}
	row.TargetRelativePath = "out"
	if _, _, _, err := normalizeTaskRequest(row, "local-transfers"); err != nil {
		t.Fatal("matching legacy path", err)
	}
	for _, bad := range []taskCreateRequest{
		mappedDownload("a/", "", taskMapping{Mode: "REPLACE_PREFIX", SourcePrefix: "b/"}),
		mappedDownload("", "", taskMapping{Mode: "EXACT_KEY", TargetKey: "out"}),
		mappedDownload("", "../name", taskMapping{Mode: "ADD_PREFIX", TargetPrefix: "safe"}),
	} {
		if _, _, _, err := normalizeTaskRequest(bad, "local-transfers"); err == nil {
			t.Fatalf("accepted invalid mapping %+v", bad.KeyMapping)
		}
	}
}
