package agentservice

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func openFileLimitService(t *testing.T, path string, files uint64, logf func(string, ...any)) (*Service, func()) {
	t.Helper()
	db, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(db, Options{scheduleEvery: -1, openFiles: func() uint64 { return files }, Logf: logf})
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	closeService := sync.OnceFunc(func() {
		if err := service.Close(context.Background()); err != nil {
			t.Error(err)
		}
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(closeService)
	return service, closeService
}

// A node moved under a lower open-file limit starts and runs what the limit
// allows: its child concurrency, with fewer objects per child. node_status
// reports what runs, node_config what is saved, and the log says both.
func TestANodeRunsWhatItsOpenFileLimitAllows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	first, closeFirst := openFileLimitService(t, path, 1048576, nil)
	if got := first.LeaseCapabilities()["maxConcurrentObjects"]; got != 16384 {
		t.Fatal("capabilities:", got)
	}
	if status, body := scanConcurrencyCall(t, first, "node_config_set", `{"maxConcurrentChildren":256,"objectsPerChild":64}`, true); status != 200 {
		t.Fatal(status, body)
	}
	closeFirst()
	var mu sync.Mutex
	var lines []string
	service, _ := openFileLimitService(t, path, 65535, func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	})
	if _, children := service.Engine.Concurrency(); children != 256 || service.Engine.ObjectConcurrency() != 41 {
		t.Fatal("running", children, service.Engine.ObjectConcurrency())
	}
	code, body := scanConcurrencyCall(t, service, "node_status", "{}", false)
	status, _ := body["executionStatus"].(map[string]any)
	if code != 200 || status["maxConcurrentChildren"] != 256.0 || status["objectsPerChild"] != 41.0 {
		t.Fatal(code, body)
	}
	if code, config := scanConcurrencyCall(t, service, "node_config", "{}", false); code != 200 || config["maxConcurrentChildren"] != 256.0 || config["objectsPerChild"] != 64.0 {
		t.Fatal(code, config)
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
	if code, body := scanConcurrencyCall(t, service, "node_config_set", `{"objectsPerChild":64}`, true); code != 400 || body["message"] != nodecontrol.ErrOpenFiles.Error() {
		t.Fatal(code, body)
	}
}

// A system without an open-file limit, such as Windows, keeps the saved
// concurrency after a restart without advertising a file limit.
func TestANodeWithoutAnOpenFileLimitReportsNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	first, closeFirst := openFileLimitService(t, path, 0, nil)
	if status, body := scanConcurrencyCall(t, first, "node_config_set", `{"maxConcurrentChildren":256,"objectsPerChild":64}`, true); status != 200 {
		t.Fatal(status, body)
	}
	closeFirst()
	service, _ := openFileLimitService(t, path, 0, nil)
	if _, reported := service.LeaseCapabilities()["maxConcurrentObjects"]; reported {
		t.Fatal("a limit was reported")
	}
	if _, children := service.Engine.Concurrency(); children != 256 || service.Engine.ObjectConcurrency() != 64 {
		t.Fatalf("after restart: %d × %d, want 256 × 64", children, service.Engine.ObjectConcurrency())
	}
}

func TestLowOpenFileLimitKeepsLegacyConcurrencyCeiling(t *testing.T) {
	for _, files := range []uint64{1024, 4095} {
		t.Run(fmt.Sprint(files), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "agent.db")
			service, closeFirst := openFileLimitService(t, path, files, nil)
			if got := service.LeaseCapabilities()["maxConcurrentObjects"]; got != nodecontrol.LegacyObjectLimit {
				t.Errorf("advertised limit: %v, want %d", got, nodecontrol.LegacyObjectLimit)
			}
			if status, body := scanConcurrencyCall(t, service, "node_config_set", `{"maxConcurrentChildren":256,"objectsPerChild":4}`, true); status != 200 {
				t.Fatal("legacy concurrency refused", status, body)
			}
			if status, body := scanConcurrencyCall(t, service, "node_config_set", `{"objectsPerChild":64}`, true); status != 400 || body["message"] != nodecontrol.ErrOpenFiles.Error() {
				t.Fatal(status, body)
			}
			closeFirst()

			// The warning must still give the actual file budget.
			var mu sync.Mutex
			var lines []string
			restarted, _ := openFileLimitService(t, path, files, func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()
				lines = append(lines, fmt.Sprintf(format, args...))
			})
			if _, children := restarted.Engine.Concurrency(); children != 256 || restarted.Engine.ObjectConcurrency() != 4 {
				t.Fatalf("after restart: %d × %d, want 256 × 4", children, restarted.Engine.ObjectConcurrency())
			}
			want := fmt.Sprintf("limit of %d allows %d objects at once", files, nodecontrol.AllowedObjects(files))
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(strings.Join(lines, "\n"), want) {
				t.Fatalf("missing %q in %v", want, lines)
			}
		})
	}
}
