package master

import "testing"

func TestAdaptiveNodeModeCapabilityUpdateAndRestart(t *testing.T) {
	f := newAgentHTTPFixture(t)
	a := scanSettingTestAgent(t, f, "adaptive")
	edit := func(addr string, update map[string]any, expect int) {
		t.Helper()
		status, res := request(t, f.http.Client(), "PUT", f.http.URL+"/api/master/nodes/"+addr, f.admin, update)
		if status != expect {
			t.Fatalf("%v: %d %v", update, status, res)
		}
	}
	for _, bad := range []any{1, "adaptive", "true", []bool{true}} {
		edit(a.address, map[string]any{"adaptiveConcurrency": bad, "objectsPerChild": 2}, 400)
	}
	if _, saved := a.service.Nodes.SavedConcurrency(); saved {
		t.Fatal("invalid update changed settings")
	}
	edit(a.address, map[string]any{"adaptiveConcurrency": true, "objectsPerChild": 8, "maxConcurrentChildren": 32, "maxConcurrentFinalizations": 7}, 200)
	edit(a.address, map[string]any{"maxConcurrentScans": 4}, 200)
	status, body := request(t, f.http.Client(), "GET", f.http.URL+"/api/master/worker-status", f.admin, nil)
	workers, _ := body["workers"].(map[string]any)
	node, _ := workers[a.address].(map[string]any)
	view, _ := node["executionStatus"].(map[string]any)
	if status != 200 || view["adaptiveConcurrencyProtocol"] != float64(1) || view["adaptiveConcurrency"] != true || view["transferLimit"] != float64(16) || view["activeTransfers"] != float64(0) || view["maxConcurrentChildren"] != float64(32) || view["objectsPerChild"] != float64(8) || view["adaptiveSample"] == nil {
		t.Fatal(view)
	}
	if a.service.Engine.Finalizations().Configured != 7 {
		t.Fatal("lost explicit finalization setting")
	}
	edit(a.address, map[string]any{"adaptiveConcurrency": false}, 200)
	if cur := a.service.Engine.Transfers(); cur.Adaptive || cur.Limit != 256 {
		t.Fatal(cur)
	}
	edit(a.address, map[string]any{"adaptiveConcurrency": true}, 200)
	older := &scanSettingOlderAgent{}
	nodeOld := comparisonTestNode(t, f, "adaptive-old", older)
	for _, v := range []bool{true, false} {
		edit(nodeOld.Address, map[string]any{"adaptiveConcurrency": v, "objectsPerChild": 2, "label": "not applied"}, 409)
	}
	if len(older.received()) != 0 {
		t.Fatal("sent part of the update to an incompatible Agent")
	}
	if msg := apiMessages[adaptiveUnsupportedMessage]; msg.zh == "" || msg.en == "" || msg.ja == "" {
		t.Fatal(msg)
	}
	a.close(t)
	openScanSettingProcess(t, a)
	if cur := a.service.Engine.Transfers(); !cur.Adaptive || cur.Limit != 16 || a.service.Engine.ObjectConcurrency() != 8 || a.service.Engine.Finalizations().Configured != 7 || scanSettingLimit(a) != 4 {
		t.Fatal("restart changed settings", cur)
	}
}
