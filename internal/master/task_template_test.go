package master

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestTaskTemplatePreservesScopeWithoutState(t *testing.T) {
	node := task.Node{ID: "agent", EnrollmentID: "enrollment", Address: "10.0.0.1", LocalRoot: "/data"}
	date := time.Date(2026, 12, 1, 12, 30, 55, 123456789, time.FixedZone("CST", 8*3600))
	for _, direction := range []string{"OSS_TO_OSS", "URL_TO_OSS", "OSS_TO_LOCAL", "LOCAL_TO_OSS"} {
		t.Run(direction, func(t *testing.T) {
			s := task.Spec{Direction: direction, Nodes: []task.Node{node}, Source: execution.Endpoint{Kind: "S3", Ref: "a", Bucket: "source"}, Destination: execution.Endpoint{Kind: "S3", Ref: "b", Bucket: "target"}, MappingMode: "PRESERVE", DistributionMode: "BALANCED", ConflictPolicy: execution.ConflictOverwriteSize}
			switch direction {
			case "OSS_TO_OSS":
				s.Prefix = " items/"
				s.StartKey = " items/a"
				s.EndKey = " items/z"
				s.Marker = "past"
				s.MappingMode = "REPLACE_PREFIX"
				s.ReplaceSourcePrefix = s.Prefix
				s.TargetPrefix = "archive"
			case "URL_TO_OSS":
				spec, _, _, err := normalizeTaskRequest(urlRequest(), "add-buckets")
				if err != nil {
					t.Fatal(err)
				}
				spec.Nodes = s.Nodes
				spec.ConflictPolicy = s.ConflictPolicy
				s = spec
			case "OSS_TO_LOCAL":
				s.Destination = execution.Endpoint{Kind: "LOCAL", Root: "/data"}
				s.Sync = &task.SyncOptions{ReconcileMinutes: 120}
				s.RangedDownload = "off"
				s.ObjectKey = "x/y"
				s.TargetKey = "out/target"
				s.MappingMode = "EXACT_KEY"
				s.Nodes = append(s.Nodes, task.Node{ID: "b", EnrollmentID: "e", Address: "10.0.0.2", LocalRoot: "/mount"})
				s.SharedCheckSkipped = true
			case "LOCAL_TO_OSS":
				s.Source = execution.Endpoint{Kind: "LOCAL", Root: "/data"}
				s.ObjectKey = " photo .png"
				s.TargetKey = "output.png"
				s.MappingMode = "EXACT_KEY"
				s.DistributionMode = "AFFINITY"
			}
			s.Filters = []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "**/*.tmp"}}
			s.ModifiedFrom = &date
			s.BandwidthMbps = 12.5
			s.RequestLimits = &execution.RequestLimits{Scope: "CLUSTER", HeadQPS: 5}
			kind, row, err := taskTemplate(task.Parent{ID: 123, Generation: 9, Spec: s, Status: "RUNNING", Sync: &task.SyncState{Pending: 11}})
			if err != nil {
				t.Fatal(err)
			}
			for _, unwanted := range []string{"taskIndex", "parentTaskId", "status", "marker", "generation", "syncState", "skipSharedCheck", "skipSharedCheckAcknowledged", "scanComplete"} {
				if _, ok := row[unwanted]; ok {
					t.Error("copied runtime state", unwanted)
				}
			}
			route := map[string]string{"buckets": "add-buckets", "tasks": "import", "local": "local-transfers"}[kind]
			data, err := json.Marshal([]any{row})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			input, ok := readTaskRows(w, httptest.NewRequest("POST", "/api/master/"+route, bytes.NewReader(data)))
			if !ok || len(input) != 1 {
				t.Fatal(w.Body.String())
			}
			got, bindings, nodes, err := normalizeTaskRequest(input[0], route)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Filters, s.Filters) || !reflect.DeepEqual(got.Sync, s.Sync) || !reflect.DeepEqual(got.RequestLimits, s.RequestLimits) || got.BandwidthMbps != s.BandwidthMbps || !got.ModifiedFrom.Equal(date) || got.ConflictPolicy != s.ConflictPolicy || got.SharedCheckSkipped || got.RangedDownload != s.RangedDownload || got.TargetKey != s.TargetKey || got.TargetPrefix != s.TargetPrefix || got.StartKey != s.StartKey || got.EndKey != s.EndKey || got.Source.URLManifest != s.Source.URLManifest {
				t.Fatal(got, s)
			}
			if task.LocalDirection(direction) {
				if len(bindings) != len(s.Nodes) || direction == "LOCAL_TO_OSS" && bindings[0].LocalPath != "/data/ photo .png" {
					t.Fatal(bindings)
				}
			} else if !reflect.DeepEqual(nodes, []string{node.Address}) {
				t.Fatal(nodes)
			}
		})
	}
	if _, _, err := taskTemplate(task.Parent{Spec: task.Spec{InventoryID: "manifest"}}); err == nil {
		t.Fatal("broadened manifest to bucket")
	}
}
func TestTaskTemplateHTTPDoesNotCreateOrStart(t *testing.T) {
	f := newAgentHTTPFixture(t)
	p := persistAPITask(t, f, "template")
	url := fmt.Sprintf("%s/api/master/tasks/%d/template", f.http.URL, p.ID)
	if code, _ := request(t, f.http.Client(), "GET", url, "", nil); code != 401 {
		t.Fatal(code)
	}
	for range 2 {
		code, body := request(t, f.http.Client(), "GET", url, f.admin, nil)
		if code != 200 || body["data"].(map[string]any)["kind"] != "buckets" {
			t.Fatal(code, body)
		}
	}
	rows, _, err := f.master.allTaskParents()
	if err != nil || len(rows) != 1 || rows[0].Generation != p.Generation || rows[0].Status != p.Status {
		t.Fatal(rows, err)
	}
}
