package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestCopySavesOnlyANewTemplateAndForwardsEvents(t *testing.T) {
	events, reads := 0, 0
	client := adminTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/master/tasks/99/template":
			reads++
			io.WriteString(w, `{"success":true,"data":{"kind":"buckets","request":{"sourceBucket":"src","destBucket":"dst","sync":{"reconcileMinutes":1440},"conflictPolicy":"OVERWRITE_CHANGED"}}}`)
		case "POST /api/master/tasks/99/events":
			events++
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["bucket"] != "src" {
				t.Fatal(data, err)
			}
			io.WriteString(w, `{"success":true,"data":{"accepted":1,"coalesced":0,"ignored":0,"pending":1}}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
	})
	file := filepath.Join(t.TempDir(), "copy.json")
	args := []string{"copy", "99", "--output", file}
	if _, err := runTaskCommand(client, args); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 || rows[0]["sourceBucket"] != "src" || rows[0]["sync"] == nil {
		t.Fatal(string(raw), err)
	}
	if _, err := runTaskCommand(client, args); err == nil {
		t.Fatal("overwrote template")
	}
	payload := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(payload, []byte(`{"bucket":"src","keys":["file"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runTaskCommand(client, []string{"events", "99", "--file", payload}); err != nil {
		t.Fatal(err)
	}
	if reads != 2 || events != 1 {
		t.Fatal(reads, events)
	}
}
func TestSyncCreateFlagDefaultsAndConstraints(t *testing.T) {
	client := creationTestClient(t, creationNodesExchange(), creationExchange{method: "POST", path: "/add-buckets", response: `{"success":true,"addedCount":1,"creationIds":["c1"]}`, inspect: func(rows []map[string]interface{}) {
		r := rows[0]
		if r["conflictPolicy"] != "OVERWRITE_CHANGED" || r["sync"].(map[string]any)["reconcileMinutes"] != float64(60) {
			t.Fatal(r)
		}
	}})
	args := []string{"oss-to-oss", "a/src", "b/dst"}
	for _, flags := range [][]string{{"--sync", "--conflict", "skip"}, {"--sync", "--overwrite"}, {"--reconcile-minutes", "30"}, {"--sync", "--reconcile-minutes", "5"}} {
		if _, err := runTaskCreate(client, append(args, flags...)); err == nil {
			t.Fatal(flags)
		}
	}
	if _, err := runTaskCreate(client, append(args, "--sync", "--reconcile-minutes", "60")); err != nil {
		t.Fatal(err)
	}
}

func TestEventsProviderIsExplicit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(file, []byte(`{"events":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var calls int
	client := adminTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.RequestURI() != "/api/master/tasks/99/events?provider=volcengine" {
			t.Error(r.URL.RequestURI())
		}
		io.WriteString(w, `{"success":true,"data":{"accepted":1,"pending":1}}`)
	})
	for _, name := range []string{"unrecognized", "webhook&x=1", "volcengine"} {
		_, err := runTaskCommand(client, []string{"events", "99", "--provider", name, "--file", file})
		if (err == nil) != (name == "volcengine") {
			t.Fatal(name, err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
