package master

import (
	"bytes"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/jdnotify"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
)

type testJDSigner struct {
	key *rsa.PrivateKey
	now time.Time
}

func installTestJDSigner(t *testing.T, f *agentHTTPFixture) testJDSigner {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := f.master.options.Now().UTC()
	meta := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, meta, meta, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	f.master.jdVerifier, err = jdnotify.NewVerifier(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	return testJDSigner{k, now}
}

// Sign independently of the application canonicalizer. Like the live JD
// traffic, the message has literal keys, a hex MD5 and an RSA signature.
func (s testJDSigner) post(t *testing.T, f *agentHTTPFixture, path, kind, body string, mutate func(*http.Request)) (int, string) {
	t.Helper()
	req, err := http.NewRequest("POST", f.http.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	md := md5.Sum([]byte(body))
	digest := hex.EncodeToString(md[:])
	if kind == "SubscriptionConfiguration" {
		digest = base64.StdEncoding.EncodeToString([]byte(digest))
	}
	req.Header.Set("content-MD5", digest)
	req.Header.Set("Content-Type", "text/plain;charset=utf-8")
	date := s.now.Format(http.TimeFormat)
	req.Header.Set("Date", date)
	// A URL in the signed headers is untrusted and must never be fetched.
	cert := base64.StdEncoding.EncodeToString([]byte("https://example.invalid/cert"))
	req.Header.Set("X-Jdcloud-Signing-Cert-Url", cert)
	req.Header.Set("X-Jdcloud-Request-Id", "test-req")
	req.Header.Set("X-Jdcloud-Message-Type", kind)
	req.Header.Set("X-Jdcloud-Message-Id", "test")
	req.Header.Set("X-Jdcloud-Message-Tag", "")
	text := strings.Join([]string{"POST", digest, "text/plain;charset=utf-8", date,
		"x-jdcloud-message-id:test", "x-jdcloud-message-tag:", "x-jdcloud-message-type:" + kind, "x-jdcloud-request-id:test-req", "x-jdcloud-signing-cert-url:" + cert, req.URL.Path}, "\n")
	sum := sha1.Sum([]byte(text))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA1, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", base64.StdEncoding.EncodeToString(signature))
	if mutate != nil {
		mutate(req)
	}
	resp, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	result, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal(resp.Header)
	}
	return resp.StatusCode, string(result)
}

func jdEnvelope(bucket, rule, key string) string {
	return fmt.Sprintf(`{"Records":[{"eventSource":"oss","eventName":"s3:ObjectCreated:Put","s3":{"configurationId":%q,"bucket":{"name":%q},"object":{"key":%q,"size":999,"versionId":"stale"}}}]}`, rule, bucket, key)
}

func TestCallbackSignedIngressAuthorizationAndRotation(t *testing.T) {
	f := newAgentHTTPFixture(t)
	signer := installTestJDSigner(t, f)
	spec := task.Spec{Direction: "OSS_TO_OSS", Source: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "source"}, Destination: execution.Endpoint{Kind: "S3", Ref: "qa", Bucket: "target"}, Nodes: []task.Node{{ID: "a", EnrollmentID: "a1"}}, DistributionMode: "BALANCED", ConflictPolicy: execution.ConflictOverwriteChanged, Prefix: "input/", Filters: []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "*.tmp"}}, Sync: &task.SyncOptions{ReconcileMinutes: 15}}
	parent, _, err := f.master.tasks.repo.Create(spec, "signed")
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("%s/api/master/tasks/%d/callback", f.http.URL, parent.ID)
	admin := func(status int, change map[string]string) map[string]any {
		t.Helper()
		method := "POST"
		if change == nil {
			method = "GET"
		}
		code, body := request(t, f.http.Client(), method, url, f.admin, change)
		if code != status {
			t.Fatalf("admin %d, expected %d", code, status)
		}
		data, _ := body["data"].(map[string]any)
		return data
	}
	create := map[string]string{"action": "create", "ruleId": "test"}
	if code, _ := request(t, f.http.Client(), "POST", url, "", create); code != 401 {
		t.Fatal(code)
	}
	if code, _ := request(t, f.http.Client(), "GET", url, "", nil); code != 401 {
		t.Fatal(code)
	}
	if admin(200, nil)["enabled"] != false {
		t.Fatal("enabled by default")
	}
	admin(400, map[string]string{"action": "create", "ruleId": "name/x"})
	admin(400, map[string]string{"action": "rotate", "ruleId": "test"})
	data := admin(200, create)
	admin(409, create)
	id := data["callback"].(map[string]any)["id"].(string)
	path := data["path"].(string)
	if !strings.HasPrefix(path, fmt.Sprintf("/api/hooks/jdcloud/%d/", parent.ID)) {
		t.Fatal("invalid callback path")
	}
	for _, kind := range []string{"SubscriptionConfirmation", "SubscriptionConfiguration"} {
		const challenge = "proof/+/="
		code, response := signer.post(t, f, path, kind, challenge, nil)
		if code != 200 || response != base64.StdEncoding.EncodeToString([]byte(challenge)) {
			t.Fatal(code, response)
		}
	}
	const key = "input/probe +中文%2F.bin"
	good := jdEnvelope("source", "test", key)
	post := func(code int, path, body string, mutate func(*http.Request)) {
		t.Helper()
		status, response := signer.post(t, f, path, "Notification", body, mutate)
		if status != code || response != "" {
			t.Fatal(status, code, response)
		}
	}
	post(403, path, good, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+f.admin) })
	post(403, path, good, func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(strings.Replace(good, "probe", "other", 1)))
	})
	post(403, path, good, func(r *http.Request) { r.Header.Add("X-Jdcloud-Request-Id", "second") })
	post(403, path, good, func(r *http.Request) { r.URL.RawQuery = "extra=1" })
	post(403, path, good, func(r *http.Request) { r.Header.Del("Content-MD5") })
	stale := signer
	stale.now = stale.now.Add(-time.Hour)
	if c, _ := stale.post(t, f, path, "Notification", good, nil); c != 403 {
		t.Fatal(c)
	}
	post(400, path, `{"bucket":"source","keys":["input/key"]}`, nil)
	post(400, path, jdEnvelope("other", "test", key), nil)
	post(404, path, jdEnvelope("source", "another", key), nil)
	post(413, path, strings.Repeat("a", (2<<20)+1), nil)
	post(200, path, jdEnvelope("source", "test", "input/ignored.tmp"), nil)
	post(200, path, jdEnvelope("source", "test", "elsewhere/key"), nil)
	post(200, path, strings.Replace(good, "s3:ObjectCreated:Put", "s3:ObjectRemoved:Delete", 1), nil)
	post(200, path, good, nil)
	post(200, path, good, nil)
	state := admin(200, nil)
	public := state["callback"].(map[string]any)
	if state["path"] != nil || public["accepted"] != float64(2) || public["ignored"] != float64(3) || public["confirmedAt"] == nil || public["lastReceived"] == nil {
		t.Fatal("callback status")
	}
	for _, suffix := range []string{"", "/template", "/callback"} {
		code, v := request(t, f.http.Client(), "GET", strings.TrimSuffix(url, "/callback")+suffix, f.admin, nil)
		raw, _ := json.Marshal(v)
		if code != 200 || bytes.Contains(raw, []byte(path[len(path)-43:])) {
			t.Fatalf("unexpected view %s %d", suffix, code)
		}
	}
	next := admin(200, map[string]string{"action": "rotate", "ruleId": "test", "expectedId": id})
	post(404, path, good, nil)
	admin(409, map[string]string{"action": "disable", "expectedId": id})
	nextPath := next["path"].(string)
	post(403, path, good, func(r *http.Request) { r.URL.Path = nextPath })
	post(200, nextPath, good, nil)
	admin(200, map[string]string{"action": "disable", "expectedId": next["callback"].(map[string]any)["id"].(string)})
	post(404, nextPath, good, nil)
	parent, err = f.master.tasks.repo.Get(parent.ID)
	if err != nil || parent.Sync.Callback != nil || parent.Sync.Received != 3 || parent.Sync.Pending != 1 {
		t.Fatal(parent.Sync, err)
	}
	if err = f.master.tasks.repo.ScanProgress(parent.ID, 1, 0, 0, 0, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = f.master.tasks.repo.FinishIfReady(parent.ID, 1); err != nil {
		t.Fatal(err)
	}
	plan, err := f.master.tasks.repo.PlanChanges(parent.ID, 1, 8)
	if err != nil || len(plan.Request.Keys) != 1 || plan.Request.Keys[0] != key {
		t.Fatal(plan, err)
	}
}

func TestCallbackWakeDuringStepIsNotLost(t *testing.T) {
	run := &taskRun{done: make(chan struct{})}
	runtime := &taskRuntime{active: map[int64]*taskRun{1: run}, wake: make(chan struct{}, 1)}
	for range 50 {
		runtime.signalEvents(1)
	}
	if len(runtime.wake) != 0 {
		t.Fatal("unnecessary tick")
	}
	runtime.finishRun(1, run)
	if len(runtime.wake) != 1 || len(runtime.active) != 0 {
		t.Fatal("missed wake")
	}
}

func TestCallbackLiveAgentDifferentKeysOverlapSameKeyOrdered(t *testing.T) {
	testCallbackLiveAgentOrdering(t, false)
}

func TestCallbackLiveAgentMultipartOrdering(t *testing.T) {
	testCallbackLiveAgentOrdering(t, true)
}

func testCallbackLiveAgentOrdering(t *testing.T, multipart bool) {
	f := newAgentHTTPFixture(t)
	signer := installTestJDSigner(t, f)
	agent := takeoverTestAgent(t, f, "ordered")
	waitOnline(t, f, agent.node)
	store := &takeoverStorage{source: map[string][]byte{}, target: map[string][]byte{}, reads: map[string]int{}, writes: map[string]int{}}
	started, release, other := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once, otherOnce sync.Once
	var active, overlap atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && r.URL.Path == "/target/objects/000" {
			if active.Add(1) != 1 {
				overlap.Add(1)
			}
			defer active.Add(-1)
			once.Do(func() {
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
				}
			})
		}
		if multipart && r.URL.Path == "/target/objects/000" {
			// Source and destination share a timestamp, but the target exposes
			// an opaque multipart ETag on both the write receipt and later HEADs.
			response := httptest.NewRecorder()
			store.ServeHTTP(response, r)
			if tag := response.Header().Get("ETag"); tag != "" {
				response.Header().Set("ETag", strings.TrimSuffix(tag, `"`)+`-17"`)
			}
			for name, values := range response.Header() {
				w.Header()[name] = values
			}
			w.WriteHeader(response.Code)
			return
		}
		store.ServeHTTP(w, r)
		if r.Method == "PUT" && r.URL.Path == "/target/objects/001" {
			otherOnce.Do(func() { close(other) })
		}
	}))
	t.Cleanup(server.Close)
	var unlock sync.Once
	defer unlock.Do(func() { close(release) })
	code, body := request(t, f.http.Client(), "POST", f.http.URL+"/api/master/s3-config", f.admin, map[string]any{"alias": "qa", "endpoint": server.URL, "accessKey": "test", "secretKey": "test", "region": "test", "pathStyleEnable": true, "validate": false})
	if code != 200 {
		t.Fatal(code, body)
	}
	row := ossTaskRequest()
	row.DestBucket = "target"
	row.Prefix = "objects/"
	row.EligibleWorkerNodes = []string{agent.node.Address}
	row.Sync = &task.SyncOptions{ReconcileMinutes: 60}
	row.ConflictPolicy = execution.ConflictOverwriteChanged
	id := createRemoteTestTask(t, f, row)
	code, body = request(t, f.http.Client(), "POST", fmt.Sprintf("%s/api/master/tasks/%d/callback", f.http.URL, id), f.admin, map[string]string{"action": "create", "ruleId": "native"})
	if code != 200 {
		t.Fatal(code)
	}
	path := body["data"].(map[string]any)["path"].(string)
	runtime := f.master.tasks
	startTakeoverLeaseLoop(t, t.Context(), runtime)
	driveTransfer(t, f, id, task.Parent.Listening)
	change := func(k, value string) {
		t.Helper()
		store.mu.Lock()
		store.source[k] = []byte(value)
		store.mu.Unlock()
		if code, _ := signer.post(t, f, path, "Notification", jdEnvelope("source", "native", k), nil); code != 200 {
			t.Fatal(code)
		}
	}
	change("objects/000", "first")
	if err := runtime.step(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	change("objects/000", "older")
	change("objects/000", "final")
	change("objects/001", "other")
	if err := runtime.step(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	p, err := runtime.repo.Get(id)
	if err != nil || p.Sync.Scheduled != 2 || p.Sync.Pending != 1 || p.ChildCount != 2 {
		t.Fatal(p.Sync, err)
	}
	select {
	case <-other:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	unlock.Do(func() { close(release) })
	p = driveTransfer(t, f, id, func(p task.Parent) bool { return p.Sync.Pending == 0 && p.FinishedChildren == p.ChildCount })
	if p.Sync.HasCopyTags != multipart || p.Sync.Received != 4 || p.Sync.Scheduled != 3 || p.Sync.Rounds != 0 || overlap.Load() != 0 {
		t.Fatal(p.Sync, overlap.Load())
	}
	// Replay the original envelope after the last update. Only the current
	// source is authoritative, so this cannot restore the first version.
	if code, _ := signer.post(t, f, path, "Notification", jdEnvelope("source", "native", "objects/000"), nil); code != 200 {
		t.Fatal(code)
	}
	p = driveTransfer(t, f, id, func(p task.Parent) bool { return p.Sync.Pending == 0 && p.FinishedChildren == p.ChildCount })
	store.mu.Lock()
	defer store.mu.Unlock()
	if string(store.target["objects/000"]) != "final" || store.writes["objects/000"] != 2 || string(store.target["objects/001"]) != "other" || p.Sync.Scheduled != 3 {
		t.Fatal(store.target, store.writes, p.Sync)
	}
}
