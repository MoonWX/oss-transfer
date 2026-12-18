package master

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestNodeFinalizationConcurrencyAndCompatibility(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := scanSettingTestAgent(t, f, "confirm")
	call := func(address string, change map[string]any, want int) {
		t.Helper()
		status, body := request(t, f.http.Client(), "PUT", f.http.URL+"/api/master/nodes/"+address, f.admin, change)
		if status != want {
			t.Fatalf("node edit %v: %d %v", change, status, body)
		}
	}
	for _, bad := range []any{-1, 129, 1.5, "4"} {
		call(a.address, map[string]any{"maxConcurrentFinalizations": bad, "objectsPerChild": 1}, 400)
	}
	if _, ok := a.service.Nodes.SavedConcurrency(); ok {
		t.Fatal("rejected edit changed transfer settings")
	}
	call(a.address, map[string]any{"maxConcurrentFinalizations": 12}, 200)
	if _, ok := a.service.Nodes.SavedConcurrency(); ok {
		t.Fatal("confirmation implicitly changed transfer settings")
	}
	call(a.address, map[string]any{"maxConcurrentChildren": 1, "objectsPerChild": 4, "maxConcurrentScans": 3}, 200)
	limits := a.service.Engine.Finalizations()
	if limits.Configured != 12 || limits.Limit != 12 || a.service.Nodes.Config().MaxConcurrentFinalizations != 12 {
		t.Fatalf("unrelated edit reset limit: %+v", limits)
	}
	// Exercise the HTTP view while this runner is connected. Reopening
	// restores the settings synchronously but starts a new poll asynchronously.
	status, body := request(t, f.http.Client(), "GET", f.http.URL+"/api/master/worker-status", f.admin, nil)
	workers, _ := body["workers"].(map[string]any)
	worker, _ := workers[a.address].(map[string]any)
	load, _ := worker["executionStatus"].(map[string]any)
	if status != 200 || load["maxConcurrentFinalizations"] != float64(12) || load["finalizationConcurrency"] != float64(12) || load["finalizationConcurrencyProtocol"] != float64(agentservice.FinalizationConcurrencyProtocol) || load["activeFinalizations"] != float64(0) || load["waitingFinalizations"] != float64(0) {
		t.Fatal(status, worker)
	}
	call(a.address, map[string]any{"maxConcurrentFinalizations": 0, "objectsPerChild": 5}, 200)
	if s := a.service.Engine.Finalizations(); s.Configured != 0 || s.Limit != 10 || scanSettingLimit(a) != 3 {
		t.Fatal(s)
	}
	call(a.address, map[string]any{"maxConcurrentFinalizations": 12}, 200)
	a.close(t)
	openScanSettingProcess(t, a)
	if a.service.Engine.Finalizations() != limits || a.service.Engine.ObjectConcurrency() != 5 {
		t.Fatal("limits lost on restart")
	}
	older := &scanSettingOlderAgent{}
	node := comparisonTestNode(t, f, "confirm-old", older)
	call(node.Address, map[string]any{"label": "renamed", "objectsPerChild": 2, "maxConcurrentChildren": 1, "maxConcurrentFinalizations": 1}, 409)
	if len(older.received()) != 0 {
		t.Fatal("sent a partial update to an older node")
	}
	for _, msg := range []string{finalizationRangeMessage, finalizationUnsupportedMessage} {
		entry := apiMessages[msg]
		if entry.zh == "" || entry.en == "" || entry.ja == "" {
			t.Fatal(msg)
		}
	}
}

func TestFinalizationMetricsAreScopedToChildAndNotSentInSeed(t *testing.T) {
	parent := task.Parent{ID: 7, Timings: execution.WriteTimings{Writes: 10}}
	child := task.Child{Job: execution.Job{ParentID: 7, Number: 1, Assignment: 1}}
	if _, ok := childTaskDTO(parent, child)["writeTimings"]; ok {
		t.Fatal("child inherited the parent aggregate")
	}
	child.Record = &execution.Record{Job: child.Job, Timings: execution.WriteTimings{Writes: 2}}
	if childTaskDTO(parent, child)["writeTimings"] != child.Record.Timings || taskDTO(parent)["writeTimings"] != parent.Timings {
		t.Fatal("wrong level of timing detail")
	}
	wire, err := json.Marshal(childAcceptance(parent, child))
	if err != nil || strings.Contains(string(wire), "writeTimings") || child.Record.Timings.Writes != 2 {
		t.Fatalf("incompatible or mutated seed: %s, %v", wire, err)
	}
	row := map[string]any{}
	addInFlightObjects(row, []task.ProgressChild{{Progress: execution.ChildProgress{ActiveObjects: 1}}})
	if _, ok := row["stageCounts"]; ok {
		t.Fatal("older agent looks like an empty queue")
	}
	addInFlightObjects(row, []task.ProgressChild{{Progress: execution.ChildProgress{ActiveObjects: 3, Stages: execution.StageCounts{Waiting: 2, Transferring: 1}}}, {Progress: execution.ChildProgress{ActiveObjects: 1, Stages: execution.StageCounts{Finalizing: 1}}}})
	if row["stageCounts"] != (execution.StageCounts{Transferring: 1, Waiting: 2, Finalizing: 1}) {
		t.Fatal(row)
	}
}
