package master

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/execution"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestQueueConnectionsRequireAdminAndNeverReturnSecrets(t *testing.T) {
	f := newAgentHTTPFixture(t)
	root := f.http.URL + "/api/master/queue-connections"
	creds := "secret-for-visibility-test"
	profile := map[string]any{"type": "redis", "address": "rediss://queue.example.org:6380", "name": "private", "username": "user", "password": creds}
	check := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		code, response := request(t, f.http.Client(), method, root+path, token, body)
		b, e := json.Marshal(response)
		if e != nil || bytes.Contains(b, []byte(creds)) || bytes.Contains(b, []byte("password")) || bytes.Contains(b, []byte("username")) {
			t.Fatal("exposed credentials", e)
		}
		if code != want {
			t.Fatalf("%s %s got %d, want %d", method, path, code, want)
		}
		return response
	}
	check("GET", "", "", nil, 401)
	check("POST", "", "", profile, 401)
	check("POST", "/test", "", profile, 401)
	check("POST", "", f.admin, map[string]string{"name": "bad", "type": "redis", "address": "rediss://user:" + creds + "@server:6379"}, 400)
	check("POST", "", f.admin, map[string]string{"type": "redis", "name": "bad", "address": "rediss://example.org:6379", "passwordEnv": "OTHER"}, 400)
	saved := check("POST", "", f.admin, profile, 200)["data"].(map[string]any)
	id := saved["id"].(string)
	if !q.ValidID(id) {
		t.Fatal("invalid identifier")
	}
	if check("POST", "", f.admin, profile, 200)["data"].(map[string]any)["id"] != id {
		t.Fatal("lost idempotency")
	}
	profile["password"] = "changed"
	check("POST", "", f.admin, profile, 400)
	profile["name"] = "other"
	profile["id"] = id
	check("POST", "", f.admin, profile, 400)
	check("POST", "/"+id+"/test", "", struct{}{}, 401)
	check("DELETE", "/"+id, "", nil, 401)
	check("POST", "/"+id+"/test", f.admin, profile, 400)
	if all := check("GET", "", f.admin, nil, 200)["data"].([]any); len(all) != 1 {
		t.Fatal("unrelated writes")
	}
	check("DELETE", "/"+id, f.admin, nil, 200)
	check("POST", "/"+id+"/test", f.admin, struct{}{}, 404)
	check("DELETE", "/"+id, f.admin, nil, 404)
}

func TestQueueDirectTaskMetadataAndAcknowledgement(t *testing.T) {
	f := newAgentHTTPFixture(t)
	conn, err := q.Save(f.db, q.Connection{Profile: q.Profile{Name: "events", Type: "redis", Address: "rediss://example.org:6380"}, Password: "sensitive-test-value"})
	if err != nil {
		t.Fatal(err)
	}
	b := &q.Binding{ConnectionID: conn.ID, Mode: q.Direct, Format: "minio", Channel: "notification"}
	spec := task.Spec{Direction: "OSS_TO_OSS", Source: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "source"}, Destination: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "target"}, Nodes: []task.Node{{ID: "a", EnrollmentID: "a1"}}, DistributionMode: "BALANCED", ConflictPolicy: execution.ConflictOverwriteChanged, Sync: &task.SyncOptions{ReconcileMinutes: 60, Queue: b}}
	p, _, err := f.master.tasks.repo.Create(spec, "queue-direct")
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("%s/api/master/tasks/%d/callback", f.http.URL, p.ID)
	code, body := request(t, f.http.Client(), http.MethodGet, url, f.admin, nil)
	raw, _ := json.Marshal(body)
	if code != 200 || bytes.Contains(raw, []byte("sensitive-test-value")) {
		t.Fatal("queue summary", code)
	}
	summary := body["data"].(map[string]any)["queue"].(map[string]any)
	if summary["mode"] != q.Direct || summary["name"] != conn.Name || summary["group"] != "oss-transfer-"+p.Sync.QueueID || summary["format"] != "minio" {
		t.Fatal(summary)
	}
	if status, _ := request(t, f.http.Client(), "POST", url, f.admin, map[string]string{"action": "create", "provider": "minio"}); status != 409 {
		t.Fatal(status)
	}
	routes, err := q.Routes(f.db)
	if err != nil || len(routes) != 1 {
		t.Fatal(err)
	}
	route := routes[0]
	msg := q.Message{Body: []byte(`{"bucket":"source","keys":["incoming"]}`)}
	wrong := route
	wrong.ID = strings.Repeat("e", 32)
	if err := f.master.queues.receive(wrong, msg); !errors.Is(err, task.ErrState) {
		t.Fatal("wrong route acknowledged", err)
	}
	if err := f.master.queues.receive(route, q.Message{Body: []byte(`{"malformed":true}`)}); err == nil {
		t.Fatal("malformed handoff acknowledged")
	}
	gap := q.Message{Sequence: 8, Gap: &q.QueueGap{Partition: -1, Offset: 10}}
	for _, invalid := range []q.Message{{Gap: gap.Gap}, {Sequence: 1, Gap: gap.Gap, Body: msg.Body}, {Sequence: 2, Gap: gap.Gap, CallbackID: "bad"}, {Sequence: 3, Gap: gap.Gap, Problem: "bad"}} {
		if err := f.master.queues.receive(route, invalid); !errors.Is(err, task.ErrInvalidEvent) {
			t.Fatal("invalid control message accepted", err)
		}
	}
	if err := f.master.queues.receive(wrong, gap); !errors.Is(err, task.ErrState) {
		t.Fatal("foreign gap acknowledged", err)
	}
	for range 2 {
		if err := f.master.queues.receive(route, gap); err != nil {
			t.Fatal(err)
		}
	}
	marked, err := f.master.tasks.repo.Get(p.ID)
	if err != nil || marked.Sync.Received != 0 || marked.Sync.Pending != 0 || marked.Sync.QueueGaps != 1 || marked.Sync.GapPendingAt.IsZero() {
		t.Fatal("loss report counted as delivery", marked.Sync, err)
	}
	if view := syncView(marked); view["queueGaps"] != uint64(1) || view["gapRepairPending"] != true {
		t.Fatal(view)
	}
	if err := f.master.queues.receive(route, msg); err != nil {
		t.Fatal(err)
	}
	after, err := f.master.tasks.repo.Get(p.ID)
	if err != nil || after.Sync.Received != 1 || after.Sync.Pending != 1 {
		t.Fatal("receipt without durable write", err)
	}
	if status, _ := request(t, f.http.Client(), http.MethodDelete, f.http.URL+"/api/master/queue-connections/"+conn.ID, f.admin, nil); status != 409 {
		t.Fatal(status)
	}
}

func TestQueueErrorsAreTranslatedAndSafe(t *testing.T) {
	for _, e := range []error{q.ErrConnection, q.ErrName, q.ErrMissing, q.ErrBinding, q.ErrInUse, q.ErrUnavailable, q.ErrProbe, q.ErrFull, errors.New("sensitive-test-value")} {
		text := q.PublicError(e)
		if strings.Contains(text, "sensitive") || localizeMessage("zh-CN", text) == text || localizeMessage("ja-JP", text) == text {
			t.Fatal("raw or untranslated error")
		}
	}
}
