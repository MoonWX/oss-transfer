package master

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestReceiverAdminAndReplicaSeparation(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	root := "/api/master/receivers"
	private := "opaque-broker-password"
	conn := q.Connection{Profile: q.Profile{Name: "worker", Type: "redis", Address: "rediss://example.org:6380"}, Password: private}
	profile, e := q.Save(f.db, conn)
	if e != nil {
		t.Fatal(e)
	}
	g := q.ReceiverGroup{Name: "east", PublicURL: "https://events.example.org", Alias: "qa", Bucket: "source", Provider: "minio", Replicas: []string{"a", "b"}, Prefix: "photos/", Queue: q.Binding{ConnectionID: profile.ID, Channel: "photos"}}
	hidden := []string{private}
	check := func(method, path, token string, v any, want int) map[string]any {
		t.Helper()
		code, out := request(t, f.http.Client(), method, f.http.URL+path, token, v)
		if code != want {
			t.Fatalf("%s %s HTTP %d want %d", method, path, code, want)
		}
		b, _ := json.Marshal(out)
		for _, secret := range hidden {
			if bytes.Contains(b, []byte(secret)) {
				t.Fatal("secret in response", path)
			}
		}
		return out
	}
	check("GET", root, "", nil, 401)
	check("POST", root, "", g, 401)
	wrong := g
	wrong.Alias = "other"
	check("POST", root, f.admin, wrong, 400)
	result := check("POST", root, f.admin, g, 200)
	id := result["data"].(map[string]any)["id"].(string)
	keys := result["replicaTokens"].(map[string]any)
	a, b := keys["a"].(string), keys["b"].(string)
	hidden = append(hidden, a, b)
	list := func() map[string]any {
		return check("GET", root, f.admin, nil, 200)["data"].([]any)[0].(map[string]any)
	}
	group := list()
	if group["ready"] != float64(0) || group["publicUrl"] != g.PublicURL {
		t.Fatal("initial state")
	}
	src := map[string]string{"sourceS3Alias": "qa", "sourceBucket": "source", "prefix": "photos/", "provider": "minio", "receiverId": id}
	check("POST", draftsURL, f.admin, src, 503)
	syncURL := "/api/receivers/" + id + "/replicas/a/sync"
	report := q.ReplicaReport{Type: "redis", BrokerKey: conn.BrokerKey(), Field: "body", Provider: g.Provider, Bucket: g.Bucket, Channel: g.Queue.Channel, Prefix: g.Prefix, Ready: true}
	check("POST", syncURL, b, report, 403)
	check("POST", syncURL+"?url=admin", a, report, 403)
	check("POST", syncURL, f.admin, report, 403)
	check("GET", root, a, nil, 401)
	check("DELETE", root+"/"+id, a, nil, 401)
	invalid := report
	invalid.BrokerKey = strings.Repeat("a", 64)
	check("POST", syncURL, a, invalid, 409)
	invalid = report
	invalid.Prefix = ""
	check("POST", syncURL, a, invalid, 409)
	if s := check("POST", syncURL, a, report, 200); s["receiverId"] != id || len(s["grants"].([]any)) != 0 {
		t.Fatal("initial grants")
	}
	if list()["ready"] != float64(1) {
		t.Fatal("missing heartbeat")
	}
	src["prefix"] = "other/"
	check("POST", draftsURL, f.admin, src, 400)
	src["prefix"] = "photos/"
	issued := check("POST", draftsURL, f.admin, src, 200)["data"].(map[string]any)
	if issued["receiverOrigin"] != g.PublicURL || issued["path"] != "/events" || issued["receiverReady"] != float64(0) || issued["receiverUpdating"] != true {
		t.Fatal("issuance not pinned")
	}
	key := issued["headerValue"].(string)
	if len(key) != 43 {
		t.Fatal("missing header")
	}
	hidden = append(hidden, key)
	draft := issued["callback"].(map[string]any)["id"].(string)
	readDraft := func() map[string]any {
		return check("GET", draftsURL+"/"+draft, f.admin, nil, 200)["data"].(map[string]any)
	}
	if d := readDraft(); d["receiverOrigin"] != nil || d["path"] != nil || d["headerValue"] != nil {
		t.Fatal("repeated secret")
	}
	check("DELETE", root+"/"+id, f.admin, nil, 409)
	rules := check("POST", syncURL, a, report, 200)["grants"].([]any)
	grant := rules[0].(map[string]any)
	if len(rules) != 1 || grant["id"] != draft || grant["route"] != draft || grant["prefix"] != "photos/" || grant["expires"] == nil || len(grant["hash"].(string)) != 64 {
		t.Fatal("wrong draft grant")
	}
	report.Applied = []string{draft}
	report.Confirmed = []string{draft}
	check("POST", syncURL, a, report, 200)
	if d := readDraft(); d["receiverReady"] != float64(1) || d["receiverUpdating"] != false || d["callback"].(map[string]any)["confirmedAt"] == nil {
		t.Fatal("no confirmation")
	}
	g.Queue.Mode = q.Receiver
	g.Queue.ReceiverID = id
	spec := task.Spec{Direction: "OSS_TO_OSS", Source: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "source"}, Destination: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "target"}, Prefix: "photos/", Nodes: []task.Node{{ID: "a", EnrollmentID: "a1"}}, DistributionMode: "BALANCED", ConflictPolicy: execution.ConflictOverwriteChanged, Sync: &task.SyncOptions{ReconcileMinutes: 60, Queue: &g.Queue}}
	p, _, err := f.master.tasks.repo.CreateConfigured(spec, "receiver", task.CreateOptions{CallbackDraftID: draft})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("/api/master/tasks/%d/callback", p.ID)
	report.History = map[string][]q.QueueSample{draft: {{At: f.master.options.Now().UnixMilli(), Lag: 14}}}
	live := check("POST", syncURL, a, report, 200)["grants"].([]any)[0].(map[string]any)
	if live["active"] != true || live["group"] != "oss-transfer-"+draft || live["expires"] != nil {
		t.Fatal("consumer binding")
	}
	hidden = append(hidden, grant["hash"].(string))
	view := check("GET", endpoint, f.admin, nil, 200)["data"].(map[string]any)
	receiver := view["queue"].(map[string]any)["receiver"].(map[string]any)
	if receiver["sample"].(map[string]any)["lag"] != float64(14) || receiver["ready"] != float64(1) || len(receiver["replicas"].([]any)) != 2 {
		t.Fatal("task status")
	}
	check("POST", endpoint, f.admin, map[string]string{"action": "rotate", "expectedId": draft, "provider": "webhook"}, 409)
	rotated := check("POST", endpoint, f.admin, map[string]string{"action": "rotate", "expectedId": draft, "provider": "minio"}, 200)["data"].(map[string]any)
	if rotated["receiverOrigin"] != g.PublicURL || rotated["path"] != "/events" || rotated["receiverReady"] != float64(0) || rotated["headerValue"] == nil {
		t.Fatal("rotation")
	}
	check("DELETE", root+"/"+id, f.admin, nil, 409)
}

func TestReceiverRecoveryRequiresOneFreshReplicaWithThisGrant(t *testing.T) {
	var registry receiverRegistry
	now := time.Unix(1700000000, 0)
	update := func(group, replica, grant string, ready bool, age time.Duration) {
		registry.observe(group, replica, now.Add(-age), q.ReplicaReport{Ready: ready, Applied: []string{grant}})
	}
	update("elsewhere", "a", "current", true, 0)
	update("group", "a", "current", true, q.ReceiverFresh)
	update("group", "b", "old", true, 0)
	update("group", "c", "current", false, 0)
	if registry.anyReady("group", "current", now) {
		t.Fatal("no replica can accept this callback")
	}
	update("group", "b", "current", true, 0)
	if !registry.anyReady("group", "current", now) {
		t.Fatal("one serving replica prevents a group outage")
	}
	if registry.anyReady("group", "current", now.Add(q.ReceiverFresh)) {
		t.Fatal("stale heartbeats masked a group outage")
	}
}

func TestReceiverHealthUsesFreshSingleObservations(t *testing.T) {
	now := time.Unix(2000000, 0)
	var registry receiverRegistry
	g := q.ReceiverGroup{ID: "id", Replicas: []string{"a", "b", "c"}}
	report := func(replica string, delta time.Duration, n int64) {
		at := now.Add(delta)
		registry.observe(g.ID, replica, at, q.ReplicaReport{Ready: true, Applied: []string{"expected"}, History: map[string][]q.QueueSample{"job": {{At: at.UnixMilli(), Lag: n}}}})
	}
	report("a", -time.Second, 42)
	report("b", 0, 17)
	s := registry.summary(g, "expected", "job", now)
	if s.Ready != 2 || s.Sample == nil || s.Sample.Lag != 17 || s.Replicas[2].State != "offline" {
		t.Fatal("stale or double-counted data")
	}
	registry.observe(g.ID, "b", now, q.ReplicaReport{Ready: false})
	s = registry.summary(g, "expected", "job", now)
	if s.Ready != 1 || s.Replicas[1].State != "unavailable" || s.Sample == nil || s.Sample.Lag != 42 {
		t.Fatal("no fallback")
	}
	if s = registry.summary(g, "new", "unknown", now); s.Sample != nil || s.Replicas[0].State != "updating" {
		t.Fatal("stale id")
	}
	if s = registry.summary(g, "expected", "job", now.Add(q.ReceiverFresh)); s.Ready != 0 || s.Sample != nil || s.History != nil {
		t.Fatal("expired data")
	}
}

func TestReceiverMetricsUntrustedReports(t *testing.T) {
	now := time.Unix(100, 0)
	var end, committed, negative int64 = 8, 6, -1
	grants := []q.Grant{{ID: "new", Route: "live", Active: true}}
	at := now.UnixMilli()
	for _, bad := range [][]q.QueueSample{
		{{At: at, Lag: -1}}, {{At: at, Lag: 2, End: &end}}, {{At: at, Lag: 1, End: &end, Committed: &committed}},
		{{At: at, Quarantine: &negative}}, {{At: at}, {At: at - 1}}, {{At: now.Add(time.Minute).UnixMilli()}},
		make([]q.QueueSample, q.MaxSamples+1),
	} {
		if scrubReport(&q.ReplicaReport{History: map[string][]q.QueueSample{"live": bad}}, grants, now) {
			t.Fatal("allowed invalid readings")
		}
	}
	good := q.ReplicaReport{Applied: []string{"old", "new"}, History: map[string][]q.QueueSample{"other": {{At: at}}, "live": {{At: at, Lag: 2, End: &end, Committed: &committed}}}}
	if !scrubReport(&good, grants, now) || len(good.Applied) != 1 || good.Applied[0] != "new" || len(good.History) != 1 || good.History["other"] != nil {
		t.Fatal("unscoped report")
	}
}
func TestReceiverChartKeepsOfflinePeakAfterReplicaFailover(t *testing.T) {
	now := time.Unix(2200, 0)
	r := receiverRegistry{}
	g := q.ReceiverGroup{ID: "pool", Replicas: []string{"a", "b"}}
	observe := func(name string, at time.Time, lag int64) bool {
		return r.observe(g.ID, name, at, q.ReplicaReport{Ready: true, History: map[string][]q.QueueSample{"job": {{At: at.UnixMilli(), Lag: lag}}}})
	}
	if !observe("a", now.Add(-2*q.SampleInterval), 66) || observe("a", now.Add(-q.SampleInterval), 22) || !observe("b", now, 0) {
		t.Fatal("expected replay only on first heartbeat")
	}
	s := r.summary(g, "", "job", now)
	if s.Sample == nil || s.Sample.Lag != 0 || len(s.History) != 3 || s.History[0].Lag != 66 || s.History[1].Lag != 22 {
		t.Fatal("lost prior observations", s.History)
	}
	for i := range q.MaxSamples + 10 {
		at := now.Add(time.Duration(i+1) * q.SampleInterval)
		observe("a", at, 4)
		observe("b", at.Add(time.Second), 3)
		observe("b", at.Add(time.Second), 3)
	}
	s = r.summary(g, "", "job", now.Add(time.Duration(q.MaxSamples+10)*q.SampleInterval+time.Second))
	if s.Sample == nil || s.Sample.Lag != 3 || len(s.History) != q.MaxSamples || s.History[len(s.History)-1].Lag != 3 {
		t.Fatal("uncapped or added samples")
	}
	for i, p := range s.History {
		if p.Lag > 4 || i > 0 && s.History[i-1].At >= p.At {
			t.Fatal("invalid merged series")
		}
	}
}
