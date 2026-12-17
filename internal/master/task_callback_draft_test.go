package master

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
)

const draftsURL = "/api/master/callback-drafts"

func TestCallbackDownloadPreflightDoesNotClaimDraft(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	agent := connectTestAgent(t, f, 1, func(s *agentservice.Service) agenttransport.Executor {
		return takeoverExecutor{s}
	})
	root := t.TempDir()
	const key = "one/文 件+%2F.txt"
	cfg := map[string]string{"sourceS3Alias": "qa", "sourceBucket": "source", "provider": "webhook", "objectKey": key}
	status, reply := request(t, f.http.Client(), "POST", f.http.URL+draftsURL, f.admin, cfg)
	if status != 200 {
		t.Fatal(status)
	}
	data := reply["data"].(map[string]any)
	id := data["callback"].(map[string]any)["id"].(string)
	h := make(http.Header)
	h.Set(objectevent.TokenHeader, data["headerValue"].(string))
	postTestHook(t, f, data["path"].(string), fmt.Sprintf(`{"bucket":"source","keys":[%q,%q]}`, key, key+".extra"), h, 200)
	row := taskCreateRequest{
		Direction: "OSS_TO_LOCAL", CallbackDraftID: id, Sync: &task.SyncOptions{ReconcileMinutes: 60},
		SourceEndpoint:      &taskEndpoint{Type: "OSS", S3Alias: "qa", Bucket: "source", ObjectKey: key},
		DestinationEndpoint: &taskEndpoint{Type: "LOCAL", NodeBindings: []taskBinding{{agent.Address, root}}},
	}
	endpoint := f.http.URL + "/api/master/local-transfers"
	for _, test := range []struct {
		object string
		valid  bool
	}{{"other", false}, {key, true}, {key, true}} {
		row.SourceEndpoint.ObjectKey = test.object
		code, resp := request(t, f.http.Client(), "POST", endpoint+"/validate", f.admin, []taskCreateRequest{row})
		if code != 200 || resp["data"].(map[string]any)["valid"] != test.valid {
			t.Fatal(code, resp)
		}
		d, err := f.master.tasks.repo.CallbackDraft(id)
		if err != nil || d.TaskID != 0 || d.Pending != 1 || d.Callback.Ignored != 1 {
			t.Fatal(d, err)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("files left by preflight", err)
	}
	code, resp := request(t, f.http.Client(), "POST", endpoint, f.admin, []taskCreateRequest{row})
	if code != 200 || resp["data"].(map[string]any)["acceptedCount"] != float64(1) {
		t.Fatal(code, resp)
	}
	p, err := f.master.tasks.repo.Get(1)
	if err != nil || p.Sync == nil || p.Sync.Pending != 1 || p.Sync.Callback.ID != id || p.Spec.ObjectKey != key {
		t.Fatal(p.Sync, err)
	}
}

func issueTestDraft(t *testing.T, f *agentHTTPFixture, provider, bucket string) map[string]any {
	t.Helper()
	code, resp := request(t, f.http.Client(), "POST", f.http.URL+draftsURL, f.admin, map[string]string{"provider": provider, "sourceS3Alias": "qa", "sourceBucket": bucket, "prefix": "objects/"})
	if code != 200 {
		t.Fatal(code, resp)
	}
	data := resp["data"].(map[string]any)
	id := data["callback"].(map[string]any)["id"].(string)
	if len(id) != 32 || data["provider"] != provider || data["expiresAt"] == nil || !strings.HasPrefix(data["path"].(string), "/api/hooks/"+provider+"/r"+id) {
		t.Fatal("invalid draft")
	}
	return data
}

func postTestHook(t *testing.T, f *agentHTTPFixture, path, body string, headers http.Header, want int) string {
	t.Helper()
	req, err := http.NewRequest("POST", f.http.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("delivery: %d expected %d, %v", resp.StatusCode, want, err)
	}
	return string(raw)
}

func TestCallbackAllProviderEndpoints(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	signer := installTestJDSigner(t, f)
	const ref = `{"bucket":{"name":"source"},"object":{"key":"objects/000"}}`
	const s3 = `{"Records":[{"eventSource":"aws:s3","eventName":"ObjectCreated:Put","s3":` + ref + `}]}`
	for _, tc := range []struct{ provider, body string }{
		{"jdcloud", ""},
		{"aws", `{"source":"aws.s3","detail-type":"Object Created","detail":` + ref + `}`},
		{"aliyun", `{"events":[{"eventName":"ObjectCreated:PutObject","eventSource":"acs:oss","oss":` + ref + `}]}`},
		{"volcengine", `{"events":[{"eventName":"tos:ObjectCreated:Put","eventSource":"tos","tos":` + ref + `}]}`},
		{"tencent", `{"Records":[{"event":{"eventName":"cos:ObjectCreated:Put","eventSource":"qcs::cos"},"cos":{"cosBucket":{"name":"source","appid":"123"},"cosObject":{"key":"/123/source/objects/000"}}}]}`},
		{"huawei", `{"Records":[{"eventSource":"OBS","eventName":"ObjectCreated:Put","obs":` + ref + `}]}`},
		{"baidu", `{"events":[{"eventType":"PutObject","content":{"bucket":"source","object":"objects/000"}}]}`},
		{"ksyun", `{"source":"kcs:ks3","type":"ks3:ObjectCreated:PutObject","data":{"ks3":` + ref + `}}`},
		{"qiniu", `{"event":"put","bucket":"source","key":"objects/000"}`},
		{"ceph", strings.Replace(s3, "aws:s3", "ceph:s3", 1)},
		{"seaweedfs", `{"key":"/buckets/source/objects/000","event_type":"create","message":{"new_entry":{"name":"000"}}}`},
		{"minio", strings.Replace(s3, "aws:s3", "minio:s3", 1)},
		{"s3", s3},
		{"gcs", `{"message":{"attributes":{"eventType":"OBJECT_FINALIZE","bucketId":"source","objectId":"objects/000"}}}`},
		{"azure", `[{"eventType":"Microsoft.Storage.BlobCreated","data":{"url":"https://example.invalid/source/objects/000"}}]`},
		{"cloudflare", `{"action":"PutObject","bucket":"source","object":{"key":"objects/000"}}`},
		{"backblaze", `{"events":[{"eventType":"b2:ObjectCreated:Upload","bucketName":"source","objectName":"objects/000"}]}`},
		{"oracle", `{"eventType":"com.oraclecloud.objectstorage.createobject","source":"objectstorage","data":{"resourceName":"objects/000","additionalDetails":{"bucketName":"source"}}}`},
		{"webhook", `{"bucket":"source","keys":["objects/000"]}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			bucket := "source"
			if tc.provider == "tencent" {
				bucket += "-123"
			}
			data := issueTestDraft(t, f, tc.provider, bucket)
			info := data["callback"].(map[string]any)
			url := f.http.URL + draftsURL + "/" + info["id"].(string)
			path := data["path"].(string)
			header := http.Header{}
			secret := ""
			switch objectevent.Auth(tc.provider) {
			case objectevent.Header:
				secret = data["headerValue"].(string)
				if len(secret) != 43 || strings.Contains(path, secret) || data["headerName"] != objectevent.TokenHeader {
					t.Fatal("header not isolated")
				}
				postTestHook(t, f, path, tc.body, nil, 404)
				postTestHook(t, f, path+"/"+secret, tc.body, nil, 404)
				header.Add(objectevent.TokenHeader, strings.Repeat("x", 43))
				postTestHook(t, f, path, tc.body, header, 404)
				header.Add(objectevent.TokenHeader, secret)
				postTestHook(t, f, path, tc.body, header, 404)
				header.Set(objectevent.TokenHeader, secret)
				header.Set("Authorization", "Bearer "+secret)
				postTestHook(t, f, path, tc.body, header, 404)
				if tc.provider == "minio" || tc.provider == "seaweedfs" {
					header.Del(objectevent.TokenHeader)
				} else {
					header.Del("Authorization")
				}
			case objectevent.Link, objectevent.Signed:
				secret = path[strings.LastIndex(path, "/")+1:]
				if len(secret) != 43 || data["headerValue"] != nil {
					t.Fatal("invalid link credential")
				}
				postTestHook(t, f, strings.TrimSuffix(path, secret)+strings.Repeat("x", 43), tc.body, nil, 404)
			default:
				t.Fatal("missing authentication mode")
			}
			if tc.provider == "jdcloud" {
				if code, raw := signer.post(t, f, path, "SubscriptionConfirmation", "challenge", nil); code != 200 || raw != base64.StdEncoding.EncodeToString([]byte("challenge")) {
					t.Fatal(code)
				}
				if code, _ := signer.post(t, f, path, "Notification", jdEnvelope(bucket, info["ruleId"].(string), "objects/000"), nil); code != 200 {
					t.Fatal(code)
				}
			} else {
				if tc.provider == "azure" {
					challenge := `[{"eventType":"Microsoft.EventGrid.SubscriptionValidationEvent","data":{"validationCode":"proof","validationUrl":"https://unused.invalid"}}]`
					h := http.Header{"Aeg-Event-Type": {"SubscriptionValidation"}}
					if raw := postTestHook(t, f, path, challenge, h, 200); strings.TrimSpace(raw) != `{"validationResponse":"proof"}` {
						t.Fatal("wrong challenge")
					}
					postTestHook(t, f, path, tc.body, h, 400)
				}
				postTestHook(t, f, path, `{}`, header, 400)
				postTestHook(t, f, path, strings.ReplaceAll(tc.body, "source", "other"), header, 400)
				postTestHook(t, f, path+"?x=1", tc.body, header, 403)
				postTestHook(t, f, path, tc.body, header, 200)
				other := "volcengine"
				if tc.provider == other {
					other = "aws"
				}
				postTestHook(t, f, strings.Replace(path, "/"+tc.provider+"/", "/"+other+"/", 1), tc.body, header, 404)
			}
			code, status := request(t, f.http.Client(), "GET", url, f.admin, nil)
			raw, _ := json.Marshal(status)
			if code != 200 || bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, []byte("headerValue")) || bytes.Contains(raw, []byte("path")) || status["data"].(map[string]any)["pending"] != float64(1) {
				t.Fatal("draft did not retain exactly one notification or exposed its key")
			}
			if code, _ := request(t, f.http.Client(), "DELETE", url, f.admin, nil); code != 200 {
				t.Fatal(code)
			}
			if code, _ := request(t, f.http.Client(), "GET", url, f.admin, nil); code != 404 {
				t.Fatal(code)
			}
			if tc.provider != "jdcloud" {
				postTestHook(t, f, path, tc.body, header, 404)
			}
		})
	}
}

func TestCallbackDraftThroughCreateAndAgent(t *testing.T) {
	f := newAgentHTTPFixture(t)
	agent := takeoverTestAgent(t, f, "prepare")
	waitOnline(t, f, agent.node)
	store := &takeoverStorage{source: map[string][]byte{"objects/000": []byte("first")}, target: map[string][]byte{}, reads: map[string]int{}, writes: map[string]int{}}
	// Empty listing simulates a write that was absent from the scan snapshot.
	empty := &takeoverStorage{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.TrimSuffix(r.URL.Path, "/") == "/source" {
			empty.ServeHTTP(w, r)
			return
		}
		store.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{"alias": "qa", "endpoint": server.URL, "accessKey": "test", "secretKey": "test", "region": "test", "pathStyleEnable": true, "validate": false})
	if code != 200 {
		t.Fatal(code, body)
	}
	for _, x := range []struct {
		auth, alias, provider string
		status                int
	}{{"", "qa", "aws", 401}, {f.admin, "missing", "aws", 400}, {f.admin, "qa", "unknown", 400}} {
		if code, _ := request(t, f.http.Client(), "POST", f.http.URL+draftsURL, x.auth, map[string]string{"sourceS3Alias": x.alias, "sourceBucket": "source", "provider": x.provider}); code != x.status {
			t.Fatal(code)
		}
	}
	d := issueTestDraft(t, f, "aws", "source")
	draft := d["callback"].(map[string]any)["id"].(string)
	path := d["path"].(string)
	headers := http.Header{}
	headers.Set(objectevent.TokenHeader, d["headerValue"].(string))
	const body1 = `{"Records":[{"eventName":"ObjectCreated:Put","eventSource":"aws:s3","s3":{"bucket":{"name":"source"},"object":{"key":"objects%2F000"}}}]}`
	postTestHook(t, f, path, body1, headers, 200)
	postTestHook(t, f, path, strings.Replace(body1, "000", "ignore.tmp", 1), headers, 200)
	if _, err := f.master.tasks.repo.Get(1); err != task.ErrNotFound {
		t.Fatal("generating an address created a task", err)
	}
	row := ossTaskRequest()
	row.DestBucket = "target"
	row.Prefix = "objects/"
	row.EligibleWorkerNodes = []string{agent.node.Address}
	row.Sync = &task.SyncOptions{ReconcileMinutes: 60}
	row.Filters = []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "*.tmp"}}
	row.ConflictPolicy = execution.ConflictOverwriteChanged
	row.CallbackDraftID = draft
	for key, rows := range map[string][]taskCreateRequest{"add-buckets": {row, row}, "import": {row}} {
		if code, _ := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/"+key, f.admin, rows); code != 400 {
			t.Fatalf("accepted draft with %s", key)
		}
	}
	bad := row
	bad.Prefix = "another/"
	code, body = request(t, f.http.Client(), "POST", f.http.URL+"/api/master/add-buckets", f.admin, []taskCreateRequest{bad})
	if code != 200 || body["addedCount"] != float64(0) {
		t.Fatal(code, body)
	}
	id := createRemoteTestTask(t, f, row)
	if id != 1 {
		t.Fatal(id)
	}
	code, body = request(t, f.http.Client(), "GET", f.http.URL+draftsURL+"/"+draft, f.admin, nil)
	recovered := body["data"].(map[string]any)
	if code != 200 || recovered["taskId"] != float64(id) || recovered["headerValue"] != nil || recovered["path"] != nil || recovered["expiresAt"] != nil {
		t.Fatal("lost creation response could not be recovered")
	}
	if code, _ := request(t, f.http.Client(), "DELETE", f.http.URL+draftsURL+"/"+draft, f.admin, nil); code != 200 {
		t.Fatal(code)
	}
	startTakeoverLeaseLoop(t, t.Context(), f.master.tasks)
	drained := func(p task.Parent) bool {
		return p.Listening() && p.Sync.Pending == 0 && p.FinishedChildren == p.ChildCount
	}
	p := driveTransfer(t, f, id, drained)
	if p.Sync.Callback == nil || p.Sync.Callback.Accepted != 1 || p.Sync.Callback.Ignored != 1 || p.Sync.Scheduled != 1 {
		t.Fatal(p.Sync)
	}
	store.mu.Lock()
	first := string(store.target["objects/000"])
	store.source["objects/000"] = []byte("final")
	store.mu.Unlock()
	if first != "first" {
		t.Fatal("did not copy buffered object")
	}
	postTestHook(t, f, path, body1, headers, 200)
	p = driveTransfer(t, f, id, drained)
	store.mu.Lock()
	final := string(store.target["objects/000"])
	store.mu.Unlock()
	if final != "final" || p.Sync.Scheduled != 2 || p.Sync.Rounds != 0 {
		t.Fatal("new update did not converge", p.Sync)
	}
	callback := fmt.Sprintf("%s/api/master/tasks/%d/callback", f.http.URL, id)
	code, body = request(t, f.http.Client(), "POST", callback, f.admin, map[string]string{"action": "rotate", "provider": "aws", "expectedId": draft})
	if code != 200 {
		t.Fatal(code)
	}
	next := body["data"].(map[string]any)
	postTestHook(t, f, path, body1, headers, 404)
	headers.Set(objectevent.TokenHeader, next["headerValue"].(string))
	postTestHook(t, f, next["path"].(string), body1, headers, 200)
	code, _ = request(t, f.http.Client(), "POST", callback, f.admin, map[string]string{"action": "disable", "expectedId": next["callback"].(map[string]any)["id"].(string)})
	if code != 200 {
		t.Fatal(code)
	}
	postTestHook(t, f, next["path"].(string), body1, headers, 404)
}

func TestCallbackAdminBridgeUsesSameProviderDecoder(t *testing.T) {
	f := newAgentHTTPFixture(t)
	spec := task.Spec{Direction: "OSS_TO_OSS", Source: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "source"}, Destination: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "target"}, Nodes: []task.Node{{ID: "a", EnrollmentID: "a1"}}, DistributionMode: "BALANCED", ConflictPolicy: execution.ConflictOverwriteChanged, Prefix: "objects/", Sync: &task.SyncOptions{ReconcileMinutes: 15}}
	p, _, err := f.master.tasks.repo.Create(spec, "admin")
	if err != nil {
		t.Fatal(err)
	}
	addr := fmt.Sprintf("%s/api/master/tasks/%d/events?provider=", f.http.URL, p.ID)
	body := json.RawMessage(`{"Records":[{"eventSource":"OBS","eventName":"ObjectCreated:Put","obs":{"bucket":{"name":"source"},"object":{"key":"objects%2Fabc+%2B"}}}]}`)
	for _, c := range []struct {
		auth, provider string
		code           int
	}{{"", "huawei", 401}, {f.admin, "aws", 400}, {f.admin, "huawei&provider=aws", 400}, {f.admin, "unsupported", 400}, {f.admin, "huawei", 200}} {
		code, _ := request(t, f.http.Client(), "POST", addr+c.provider, c.auth, body)
		if code != c.code {
			t.Fatal(c.provider, code)
		}
	}
	if code, _ := request(t, f.http.Client(), "POST", addr+"jdcloud", f.admin, json.RawMessage(jdEnvelope("source", "rule", "objects/jd"))); code != 200 {
		t.Fatal(code)
	}
	if code, resp := request(t, f.http.Client(), "POST", addr+"aliyun", f.admin, json.RawMessage(`{"events":[{"eventSource":"acs:oss","eventName":"ObjectCreated:UploadPart","oss":{"bucket":{"name":"source"},"object":{"key":"objects/partial"}}}]}`)); code != 200 || resp["data"].(map[string]any)["ignored"] != float64(1) {
		t.Fatal(code, resp)
	}
	p, err = f.master.tasks.repo.Get(p.ID)
	if err != nil || p.Sync.Pending != 2 || p.Sync.Received != 2 || p.Sync.Callback != nil {
		t.Fatal(p.Sync, err)
	}
}
