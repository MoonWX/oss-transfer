package master

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestComparisonInheritsTaskScope(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	old, current := newFakeComparisonAgent(true), newFakeComparisonAgent(true)
	current.advertised = comparison.FilteredProtocol
	node := comparisonTestNode(t, f, "a-prev", old)
	spec, _, _, err := normalizeTaskRequest(ossTaskRequest(), "add-buckets")
	if err != nil {
		t.Fatal(err)
	}
	spec.Nodes = []task.Node{node}
	spec.Destination.Bucket = "target"
	spec.Prefix = "images/"
	spec.StartKey = "images/001"
	spec.EndKey = "images/300"
	spec.MappingMode = "REPLACE_PREFIX"
	spec.ReplaceSourcePrefix, spec.TargetPrefix = spec.Prefix, "archive/"
	stamp := time.Date(2025, 12, 1, 8, 0, 0, 123456789, time.FixedZone("CST", 8*3600))
	spec.ModifiedFrom = &stamp
	spec.Filters = []objectfilter.Rule{{Action: "INCLUDE", Type: "REGEX", Pattern: "[.]png$"}}
	p, _, err := f.master.tasks.repo.Create(spec, "selection-1")
	if err != nil {
		t.Fatal(err)
	}
	preview := fmt.Sprintf("/api/master/tasks/%d/comparison-scope", p.ID)
	if code, _ := request(t, f.http.Client(), "GET", f.http.URL+preview, "", nil); code != 401 {
		t.Fatal(code)
	}
	code, body := comparisonGet(t, f, "GET", preview, "", nil)
	if code != 200 {
		t.Fatal(code, body)
	}
	data := body["data"].(map[string]any)
	if data["sourceBucket"] != "qa/source" || data["destBucket"] != "qa/target" || data["sourcePrefix"] != "images/" || data["destPrefix"] != "archive/" || data["scope"] != "prefix" {
		t.Fatal(data)
	}
	start := func(payload map[string]any) (int, map[string]any) {
		return comparisonGet(t, f, "POST", "/api/master/comparisons", "", payload)
	}
	for _, bad := range []map[string]any{
		{"taskId": p.ID, "sourceBucket": "qa/unrelated", "mode": "metadata"},
		{"taskId": p.ID, "scope": "prefix", "mode": "metadata"},
		{"taskId": 0, "mode": "metadata"},
	} {
		if code, _ := start(bad); code != 400 {
			t.Fatal(bad, code)
		}
	}
	if code, _ := start(map[string]any{"taskId": p.ID + 1, "mode": "content"}); code != 404 {
		t.Fatal(code)
	}
	payload := map[string]any{"taskId": p.ID, "mode": "content"}
	if code, body = start(payload); code != 503 || len(old.calledWith("comparison_start")) != 0 {
		t.Fatal("old agent admitted?", code, body)
	}
	comparisonTestNode(t, f, "b-current", current)
	if code, body = start(payload); code != 202 || body["scope"] != "prefix" {
		t.Fatal(code, body)
	}
	starts := current.calledWith("comparison_start")
	if len(starts) != 1 || len(old.calledWith("comparison_start")) != 0 {
		t.Fatal("wrong agent")
	}
	var got comparison.Request
	if err = json.Unmarshal(starts[0], &got); err != nil {
		t.Fatal(err)
	}
	sel := got.Selection
	if sel == nil || sel.TaskID != p.ID || sel.ModifiedFrom == nil || !sel.ModifiedFrom.Equal(stamp) || sel.StartKey != spec.StartKey || sel.EndKey != spec.EndKey || len(sel.Filters) != 1 || sel.Filters[0] != spec.Filters[0] || got.Scope != comparison.TaskPrefix || got.Mode != "content" || got.SourcePrefix != spec.Prefix || got.DestinationPrefix != spec.TargetPrefix {
		t.Fatal(got, sel)
	}
	if code, body = comparisonGet(t, f, "GET", "/api/master/comparisons/"+got.ID, "", nil); code != 200 || body["selection"] == nil || body["scope"] != "prefix" {
		t.Fatal(code, body)
	}
}

func TestComparisonTaskSingleAndAddedPrefix(t *testing.T) {
	f := newAgentHTTPFixture(t)
	for i, row := range []struct {
		mapping, source, dest string
		single                bool
	}{
		{"ADD_PREFIX", "a/", "archive/a/", false},
		{"ADD_PREFIX", "a/k", "archive/a/k", true},
		{"EXACT_KEY", "a/k", "renamed", true},
	} {
		spec, _, _, err := normalizeTaskRequest(ossTaskRequest(), "add-buckets")
		if err != nil {
			t.Fatal(err)
		}
		spec.Nodes = []task.Node{{ID: "node", EnrollmentID: "enrollment", Address: "node.example"}}
		spec.MappingMode = row.mapping
		if row.mapping == "EXACT_KEY" {
			spec.TargetKey = row.dest
		} else {
			spec.TargetPrefix = "archive"
		}
		if row.single {
			spec.ObjectKey = row.source
		} else {
			spec.Prefix = row.source
		}
		p, _, err := f.master.tasks.repo.Create(spec, fmt.Sprintf("comparison-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		code, body := comparisonGet(t, f, "GET", fmt.Sprintf("/api/master/tasks/%d/comparison-scope", p.ID), "", nil)
		if code != 200 {
			t.Fatal(code, body)
		}
		data := body["data"].(map[string]any)
		if data["destPrefix"] != row.dest || data["sourcePrefix"] != row.source || (data["scope"] == "object") != row.single {
			t.Fatal(row, data)
		}
	}
}
