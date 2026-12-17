package master

import (
	"testing"
	"time"
)

// Uses the real Master API and reverse Agent channel, then reopens the Agent DB.
func TestNodeConcurrencyAppliedImmediatelyAndPersists(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := nodeTestAgent(t, f, "concurrency-a")
	b := nodeTestAgent(t, f, "concurrency-b")
	call := func(body any) (int, map[string]any) {
		return request(t, f.http.Client(), "PUT", f.http.URL+"/api/master/nodes/"+a.address, f.admin, body)
	}
	// Enrollment alone marks a node online. Wait for a real round trip
	// through its command channel before issuing a non-retried update.
	assertReportedLimits := func(children, objects int) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			status, body := request(t, f.http.Client(), "GET", f.http.URL+"/api/master/worker-status", f.admin, nil)
			if status != 200 {
				t.Fatal(status, body)
			}
			workers, _ := body["workers"].(map[string]any)
			worker, _ := workers[a.address].(map[string]any)
			load, _ := worker["executionStatus"].(map[string]any)
			if load != nil {
				if load["maxConcurrentChildren"] != float64(children) || load["objectsPerChild"] != float64(objects) {
					t.Fatal("status did not report applied settings", load)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("Agent never reported its status", body)
			}
		}
	}
	assertLimits := func(wantChildren, wantObjects int) {
		t.Helper()
		_, children := a.service.Engine.Concurrency()
		if children != wantChildren || a.service.Engine.ObjectConcurrency() != wantObjects {
			t.Fatal("running engine did not apply setting", children, a.service.Engine.ObjectConcurrency())
		}
		config := a.service.Nodes.Config()
		if config.MaxConcurrentChildren != wantChildren || config.ObjectsPerChild != wantObjects {
			t.Fatal("node config and running engine differ", config)
		}
		_, otherChildren := b.service.Engine.Concurrency()
		if otherChildren != 32 || b.service.Engine.ObjectConcurrency() != 4 {
			t.Fatal("changed another node")
		}
	}
	assertReportedLimits(32, 4)
	assertLimits(32, 4)
	if _, saved := a.service.Nodes.SavedConcurrency(); saved {
		t.Fatal("new node unexpectedly has saved concurrency overrides")
	}
	status, body := call(map[string]any{"objectsPerChild": 6})
	if status != 200 || body["success"] != true {
		t.Fatal(status, body)
	}
	assertLimits(32, 6)
	status, body = call(map[string]any{"maxConcurrentChildren": 12, "objectsPerChild": 6})
	if status != 200 || body["success"] != true {
		t.Fatal(status, body)
	}
	assertLimits(12, 6)
	status, body = call(map[string]any{"maxConcurrentChildren": 3})
	if status != 200 {
		t.Fatal(status, body)
	}
	assertLimits(3, 6)
	for _, invalid := range []map[string]any{{"maxConcurrentChildren": 0}, {"objectsPerChild": 65}, {"maxConcurrentChildren": 257}} {
		if status, _ := call(invalid); status != 400 {
			t.Fatal("invalid setting accepted", invalid, status)
		}
		assertLimits(3, 6)
	}
	if status, _ := call(map[string]any{"label": "Renamed"}); status != 200 {
		t.Fatal(status)
	}
	a.close(t)
	a.open(t)
	assertLimits(3, 6)
	assertReportedLimits(3, 6)
	// The former default remains a valid saved choice after restart.
	if status, body := call(map[string]any{"maxConcurrentChildren": 8, "objectsPerChild": 4}); status != 200 || body["success"] != true {
		t.Fatal(status, body)
	}
	a.close(t)
	a.open(t)
	assertLimits(8, 4)
	if status, _ := request(t, f.http.Client(), "PUT", f.http.URL+"/api/master/nodes/"+a.address, "", map[string]any{"maxConcurrentChildren": 8}); status != 401 {
		t.Fatal("unauthenticated concurrency change", status)
	}
}
