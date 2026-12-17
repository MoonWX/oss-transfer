package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func consoleTestGrant(secret string) q.Grant {
	sum := sha256.Sum256([]byte(secret))
	hash := hex.EncodeToString(sum[:])
	id := sha256.Sum256([]byte(hash))
	return q.Grant{ID: hex.EncodeToString(id[:16]), Hash: hash, Route: strings.Repeat("a", 32), ObjectKey: "incoming/one", Group: "test", Active: true}
}

func testConsole(t *testing.T) *receiverConsole {
	t.Helper()
	t.Setenv("TEST_REPLICA_CREDENTIAL", strings.Repeat("d", 43))
	c, err := newReceiverConsole(config{Bucket: "photos", Ingress: &ingressConfig{Provider: "webhook", Prefix: "incoming/"}, Queue: json.RawMessage(`{"type":"redis","url":"rediss://example.net:6380","stream":"photos"}`),
		Console: &consoleConfig{MasterURL: "https://master.example.com", ReceiverID: strings.Repeat("f", 32), Replica: "one", TokenEnv: "TEST_REPLICA_CREDENTIAL", StateFile: filepath.Join(t.TempDir(), "lease.cache")}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func snapshotFor(c *receiverConsole, now time.Time) q.ReceiverSnapshot {
	return q.ReceiverSnapshot{ReceiverID: c.config.ReceiverID, Until: now.Add(q.ReceiverLease).UnixMilli(), Grants: []q.Grant{consoleTestGrant(ingressSecret)}}
}

func TestReceiverOfflineLeaseIntegrityAndRotation(t *testing.T) {
	c := testConsole(t)
	now := time.Unix(1760000000, 0)
	snapshot := snapshotFor(c, now)
	if !c.acceptable(snapshot, now) || c.valid(now) {
		t.Fatal("initial authorization")
	}
	for _, change := range []func(*q.ReceiverSnapshot){
		func(s *q.ReceiverSnapshot) { s.Until = now.UnixMilli() },
		func(s *q.ReceiverSnapshot) { s.ReceiverID = "" }, func(s *q.ReceiverSnapshot) { s.Grants = nil },
		func(s *q.ReceiverSnapshot) { s.Grants = append(s.Grants, s.Grants[0]) },
		func(s *q.ReceiverSnapshot) { s.Grants[0].Hash = strings.Repeat("0", 64) },
		func(s *q.ReceiverSnapshot) { s.Grants[0].ObjectKey = "private/one" },
		func(s *q.ReceiverSnapshot) { s.Grants[0].Active = false },
	} {
		candidate := snapshotFor(c, now)
		change(&candidate)
		if c.acceptable(candidate, now) {
			t.Fatal("untrusted or expanded cached grant")
		}
	}
	if e := c.update(snapshot); e != nil {
		t.Fatal(e)
	}
	path := c.config.StateFile
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte(c.token)) || bytes.Contains(raw, []byte(ingressSecret)) {
		t.Fatal("cache contains credentials", err)
	}
	stat, _ := os.Stat(path)
	if runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
		t.Fatal("readable by other users")
	}
	later := snapshot
	later.Until += 10000
	if err := c.update(later); err != nil {
		t.Fatal(err)
	}
	checked, _ := os.Stat(path)
	if !os.SameFile(stat, checked) {
		t.Fatal("unchanged grants caused a disk write")
	}
	reloaded := testConsole(t)
	reloaded.config = c.config
	if !reloaded.load(now) || reloaded.lookup(ingressSecret, now) == nil || reloaded.lookup(ingressSecret, now.Add(q.ReceiverLease)) != nil {
		t.Fatal("lease boundary")
	}
	for _, modify := range []func(*receiverConsole){
		func(r *receiverConsole) { r.report.Channel = "other" }, func(r *receiverConsole) { r.config.Replica = "b" }, func(r *receiverConsole) { r.token = "different" },
	} {
		invalid := testConsole(t)
		invalid.config = c.config
		modify(invalid)
		if invalid.load(now) {
			t.Fatal("reused cache from another setup")
		}
	}
	raw[len(raw)-1] ^= 1
	if os.WriteFile(path, raw, 0600) != nil || reloaded.load(now) {
		t.Fatal("tampered cache accepted")
	}
	next := snapshotFor(c, now)
	next.Grants[0] = consoleTestGrant(masterSecret)
	next.Grants[0].Active = false
	next.Grants[0].Expires = now.Add(time.Hour).UnixMilli()
	if e := c.update(next); e != nil || c.lookup(ingressSecret, now) != nil || c.lookup(masterSecret, now) == nil || c.lookup(masterSecret, now.Add(time.Hour)) != nil {
		t.Fatal("rotation or expiry", e)
	}
	if err := c.update(q.ReceiverSnapshot{}); err != nil || c.valid(now) || reloaded.load(now) {
		t.Fatal("revoked credential survived", err)
	}
	stat, _ = os.Stat(path)
	if e := c.update(q.ReceiverSnapshot{}); e != nil {
		t.Fatal(e)
	}
	checked, _ = os.Stat(path)
	if !os.SameFile(stat, checked) {
		t.Fatal("repeated revocation caused disk writes")
	}
	if err := os.WriteFile(path, []byte("private unrelated file"), 0600); err != nil {
		t.Fatal(err)
	}
	if c.update(snapshot) == nil || c.valid(now) {
		t.Fatal("overwrote unrelated file")
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != "private unrelated file" {
		t.Fatal("cache path clobbered")
	}
}

func TestReceiverConsoleHandshakeAndCredentialIsolation(t *testing.T) {
	c := testConsole(t)
	now := time.Now()
	snap := snapshotFor(c, now)
	value := snap.Grants[0]
	var status atomic.Int32
	status.Store(200)
	reports := make(chan q.ReplicaReport, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/receivers/"+c.config.ReceiverID+"/replicas/one/sync" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+c.token {
			t.Error("wrong control request")
			w.WriteHeader(400)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var reported q.ReplicaReport
		if !strict(raw, &reported) || bytes.Contains(raw, []byte(ingressSecret)) || reported.BrokerKey == "" {
			t.Error("insecure heartbeat")
		}
		reports <- reported
		w.WriteHeader(int(status.Load()))
		json.NewEncoder(w).Encode(snap)
	}))
	defer server.Close()
	c.config.MasterURL = server.URL
	defer c.client.CloseIdleConnections()
	if err := c.heartbeat(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if (<-reports).Ready {
		t.Fatal("advertised before cache was persisted")
	}
	var writes []q.Envelope
	s := testService(func(_ context.Context, raw []byte) error {
		var msg q.Envelope
		if !strict(raw, &msg) || bytes.Contains(raw, []byte(ingressSecret)) {
			return errMalformed
		}
		writes = append(writes, msg)
		return nil
	})
	defer s.producer.close()
	s.cfg.Ingress.Provider = "webhook"
	s.cfg.Ingress.Prefix = "incoming/"
	s.console = c
	const body = `{"bucket":"photos","keys":["incoming/one","incoming/one/extra","private","incoming/other"]}`
	const key = "X-Oss-Transfer-Token"
	if s.request("/events", body, key, c.token).Code != 404 || s.request("/events", body, key, ingressSecret, "Authorization", "Bearer "+ingressSecret).Code != 404 {
		t.Fatal("accepted invalid credentials")
	}
	if s.request("/events", body, key, ingressSecret).Code != 200 || len(writes) != 1 {
		t.Fatal("no delivery")
	}
	if got := writes[0]; got.RouteID != value.Route || got.CallbackID != value.ID || !slices.Equal(got.Keys, []string{"incoming/one"}) {
		t.Fatal("cross-scope notification")
	}
	if e := c.heartbeat(t.Context(), true); e != nil {
		t.Fatal(e)
	}
	if r := <-reports; !r.Ready || !slices.Equal(r.Applied, []string{value.ID}) || !slices.Equal(r.Confirmed, r.Applied) {
		t.Fatal("missing acknowledgement")
	}
	status.Store(503)
	if c.heartbeat(t.Context(), true) == nil || !c.valid(now) {
		t.Fatal("outage erased lease")
	}
	status.Store(403)
	if c.heartbeat(t.Context(), true) == nil || c.valid(now) || s.request("/events", body, key, ingressSecret).Code != 404 {
		t.Fatal("accepted after revocation")
	}
}

func TestReceiverHistoryIsBoundedAndIndependent(t *testing.T) {
	c := testConsole(t)
	synctest.Test(t, func(t *testing.T) {
		s := snapshotFor(c, time.Now())
		c.current = s
		route := s.Grants[0].Route
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		n := 0
		var wg sync.WaitGroup
		wg.Go(func() {
			c.sample(ctx, func(ctx context.Context, grants []q.Grant, dlq string) map[string]q.QueueSample {
				n++
				return map[string]q.QueueSample{route: {Lag: int64(n)}, "foreign": {Lag: 60}}
			})
		})
		synctest.Wait()
		for range q.MaxSamples + 3 {
			time.Sleep(5 * time.Second)
			synctest.Wait()
		}
		cancel()
		wg.Wait()
		h := c.history[route]
		if len(c.history) != 1 || len(h) != q.MaxSamples || h[0].Lag != 4 || h[len(h)-1].Lag != q.MaxSamples+3 {
			t.Fatal("incorrect history", len(h))
		}
	})
}

func TestReceiverLagIsUnknownForPartialOrTruncatedInput(t *testing.T) {
	parts := map[int32]watermark{0: {4, 9}, 1: {5, 31}}
	point, ok := kafkaLag(parts, map[int32]int64{0: -1, 1: 10})
	if !ok || point.Lag != 26 || *point.End != 40 || *point.Committed != 14 {
		t.Fatal("uninitialized offsets")
	}
	for _, bad := range []map[int32]int64{{0: 6}, {0: 6, 2: 8}, {0: 3, 1: 8}, {0: 10, 1: 8}, {0: 6, 1: -2}} {
		if _, ok := kafkaLag(parts, bad); ok {
			t.Fatal("accepted partial observation", bad)
		}
	}
	parts[1] = watermark{0, math.MaxInt64}
	if _, ok = kafkaLag(parts, map[int32]int64{0: 5, 1: 9}); ok {
		t.Fatal("overflow")
	}
	read := queueDepth(func(context.Context) (int64, error) { return 0, errors.New("permission denied") })
	if read(t.Context(), []q.Grant{{Route: "only"}}, "") != nil {
		t.Fatal("zero on denied observation")
	}
}

func TestReceiverConsoleAllQueueConfigurations(t *testing.T) {
	exampleSecrets(t)
	t.Setenv("OT_RECEIVER_TOKEN", masterSecret)
	raw, e := os.ReadFile("receiver/kafka-console.json")
	if e != nil {
		t.Fatal(e)
	}
	var sample map[string]any
	if e = json.Unmarshal(raw, &sample); e != nil {
		t.Fatal(e)
	}
	sample["console"].(map[string]any)["stateFile"] = filepath.Join(t.TempDir(), "route.cache")
	for kind := range drivers {
		raw, e = os.ReadFile("examples/" + kind + ".json")
		if e != nil {
			t.Fatal(e)
		}
		var options map[string]any
		if e = json.Unmarshal(raw, &options); e != nil {
			t.Fatal(e)
		}
		sample["queue"] = options["queue"]
		raw, e = json.Marshal(sample)
		if e != nil {
			t.Fatal(e)
		}
		s, e := configureReceiver(raw)
		if e != nil || s.console == nil || s.console.report.Type != kind || s.console.report.BrokerKey == "" || s.cfg.Delivery != nil {
			t.Fatal("receiver config", kind, e)
		}
		if _, err := configure(raw); err == nil {
			t.Fatal("console credentials accepted outside receiver")
		}
	}
}
func TestReceiverAdminEnrollmentOnlyWritesPrivateFiles(t *testing.T) {
	admin := strings.Repeat("a", 43)
	t.Setenv("OSS_TRANSFER_ADMIN_TOKEN", admin)
	dest := filepath.Join(t.TempDir(), "out")
	tokens := map[string]string{"a": strings.Repeat("b", 43), "b": strings.Repeat("c", 43)}
	connID := strings.Repeat("1", 32)
	registered := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+admin {
			t.Error("missing admin authorization")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/master/queue-connections":
			json.NewEncoder(w).Encode(map[string]any{"success": true, "available": true, "data": []q.Profile{{ID: connID, Name: "photos-kafka", Type: "kafka"}}})
		case "/api/master/receivers":
			registered.Add(1)
			var group q.ReceiverGroup
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&group) != nil || group.Queue.ConnectionID != connID {
				t.Error("incorrect connection binding")
				w.WriteHeader(400)
				return
			}
			group.ID = strings.Repeat("2", 32)
			group.Queue.Mode = q.Receiver
			group.Queue.ReceiverID = group.ID
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": group, "replicaTokens": tokens})
		default:
			t.Error("unexpected target")
		}
	}))
	defer server.Close()
	args := []string{"register", "-master", server.URL, "-out", dest, "-config", "receiver/register-kafka.json"}
	if err := runReceiver(args); err != nil {
		t.Fatal(err)
	}
	if err := runReceiver(args); err == nil || registered.Load() != 1 {
		t.Fatal("enrollment could replace credentials")
	}
	for _, name := range []string{"a", "b"} {
		file := filepath.Join(dest, "replica-"+name+".env")
		data, err := os.ReadFile(file)
		if err != nil || string(data) != "OT_RECEIVER_TOKEN="+tokens[name]+"\n" {
			t.Fatal("credentials", err)
		}
		stat, err := os.Stat(file)
		if err != nil || runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
			t.Fatal("exposed file")
		}
	}
	raw, err := os.ReadFile(filepath.Join(dest, "group.json"))
	if err != nil || bytes.Contains(raw, []byte(admin)) || bytes.Contains(raw, []byte(tokens["a"])) {
		t.Fatal("public metadata leaked credentials")
	}
}

func TestReceiverControlDoesNotFollowRedirects(t *testing.T) {
	c := testConsole(t)
	redirected := atomic.Bool{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Store(true) }))
	defer other.Close()
	master := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 307) }))
	defer master.Close()
	c.config.MasterURL = master.URL
	if c.heartbeat(t.Context(), true) == nil || redirected.Load() {
		t.Fatal("followed redirect")
	}
}

func TestReceiverDisabledCallbackMonitorsWithoutGrant(t *testing.T) {
	c := testConsole(t)
	now := time.Now()
	s := snapshotFor(c, now)
	s.Grants[0] = q.Grant{Route: s.Grants[0].Route, Active: true, Group: "consumer", MonitorOnly: true}
	if !c.acceptable(s, now) || c.update(s) != nil || c.lookup(ingressSecret, now) != nil {
		t.Fatal("disabled grant")
	}
	bad := snapshotFor(c, now)
	bad.Grants[0].MonitorOnly = true
	if c.acceptable(bad, now) {
		t.Fatal("monitor can authenticate")
	}
}
