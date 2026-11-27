package agentservice

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// A node moved under a lower open-file limit starts and runs what the limit
// allows: its child concurrency, with fewer objects per child. node_status
// reports what runs, node_config what is saved, and the log says both.
func TestANodeRunsWhatItsOpenFileLimitAllows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	open := func(files uint64, logf func(string, ...any)) *Service {
		t.Helper()
		db, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		service, err := New(db, Options{scheduleEvery: -1, openFiles: func() uint64 { return files }, Logf: logf})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = service.Close(context.Background()); _ = db.Close() })
		return service
	}
	call := func(service *Service, operation string, payload any) map[string]any {
		t.Helper()
		data, _ := json.Marshal(payload)
		result, err := service.Execute(context.Background(), agenttransport.Command{Request: agenttransport.Request{Operation: operation, Payload: data, Mutating: true}})
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(result.Payload, &body); err != nil || result.Status != 200 {
			t.Fatal(operation, result.Status, string(result.Payload))
		}
		return body
	}
	first := open(1048576, nil)
	if got := first.LeaseCapabilities()["maxConcurrentObjects"]; got != 16384 {
		t.Fatal("capabilities:", got)
	}
	call(first, "node_config_set", map[string]any{"maxConcurrentChildren": 256, "objectsPerChild": 64})
	if err := first.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	first.store.Close()
	var mu sync.Mutex
	var lines []string
	service := open(65535, func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	})
	if _, children := service.Engine.Concurrency(); children != 256 || service.Engine.ObjectConcurrency() != 41 {
		t.Fatal("running", children, service.Engine.ObjectConcurrency())
	}
	status := call(service, "node_status", struct{}{})["executionStatus"].(map[string]any)
	if status["maxConcurrentChildren"] != 256.0 || status["objectsPerChild"] != 41.0 {
		t.Fatal(status)
	}
	if config := call(service, "node_config", struct{}{}); config["maxConcurrentChildren"] != 256.0 || config["objectsPerChild"] != 64.0 {
		t.Fatal(config)
	}
	mu.Lock()
	logged := strings.Join(lines, "\n")
	mu.Unlock()
	if !strings.Contains(logged, "256 child tasks × 64 objects") || !strings.Contains(logged, "limit of 65535; running 256 × 41") {
		t.Fatal(logged)
	}
	if got := service.LeaseCapabilities()["maxConcurrentObjects"]; got != 10751 {
		t.Fatal("capabilities:", got)
	}
	// Above 1024, a change must fit the limit.
	data, _ := json.Marshal(map[string]any{"objectsPerChild": 64})
	result, err := service.Execute(context.Background(), agenttransport.Command{Request: agenttransport.Request{Operation: "node_config_set", Payload: data, Mutating: true}})
	if err != nil || result.Status != 400 || !strings.Contains(string(result.Payload), nodecontrol.ErrOpenFiles.Error()) {
		t.Fatal(result.Status, string(result.Payload), err)
	}
}

// A system without an open-file limit reports none.
func TestANodeWithoutAnOpenFileLimitReportsNone(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service, err := New(db, Options{scheduleEvery: -1, openFiles: func() uint64 { return 0 }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(context.Background())
	if _, reported := service.LeaseCapabilities()["maxConcurrentObjects"]; reported {
		t.Fatal("a limit was reported")
	}
}
