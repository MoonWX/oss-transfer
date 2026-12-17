package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestReceiverOnlyNeverStartsDelivery(t *testing.T) {
	exampleSecrets(t)
	examples, err := filepath.Glob("examples/*.json")
	if err != nil || len(examples) != len(drivers) {
		t.Fatal(err, len(examples))
	}
	for _, path := range examples {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := configureReceiver(raw); err == nil {
			t.Fatal("receiver accepted a delivery worker", path)
		}
		var source map[string]any
		if err := json.Unmarshal(raw, &source); err != nil {
			t.Fatal(err)
		}
		delete(source, "delivery")
		delete(source, "quarantine")
		source["ingress"] = map[string]string{"listen": "127.0.0.1:3001", "prefix": "images/", "provider": "webhook", "tokenEnv": "SOURCE_TOKEN"}
		raw, _ = json.Marshal(source)
		s, err := configureReceiver(raw)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if s.receiver == nil || s.cfg.Delivery != nil || s.managed != nil || s.producer.writer != nil {
			t.Fatalf("not an offline, producer-only configuration: %s", path)
		}
	}
	raw, err := os.ReadFile("receiver/kafka-webhook.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := configureReceiver(raw)
	if err != nil || !s.driver.groupCommits {
		t.Fatal(err)
	}
	for _, edit := range [][2]string{
		{"photos-incoming", ".."}, {"photos-incoming", "bad/name"}, {"incoming/", strings.Repeat("é", 513)},
		{`"queueFormat": "webhook"`, `"queueFormat": "jdcloud"`},
		{`"provider": "webhook"`, `"provider": "webhook", "clientCAFile":"secret"`},
		{"127.0.0.1:9080", "0.0.0.0:9080"},
		{`"prefix":`, `"Prefix":"oops","prefix":`},
	} {
		if _, err := configureReceiver([]byte(strings.Replace(string(raw), edit[0], edit[1], 1))); err == nil {
			t.Fatal("accepted", edit[0])
		}
	}
	if err := runReceiver([]string{"-check", "-probe", "-config", "receiver/kafka-webhook.json"}); err == nil {
		t.Fatal("offline check may not probe")
	}
}

func receiverStatus(s *service, path string) int {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	s.receive(w, r)
	return w.Code
}

func TestReceiverHealthDoesNotPublishOrMaskFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := testService(func(context.Context, []byte) error { return errUnconfirmed })
		defer s.producer.close()
		s.receiver = &receiverHealth{ingress: s.cfg.Ingress, probe: func(context.Context) error { calls++; return nil }}
		h := s.receiver
		ready := func(want int) {
			t.Helper()
			if got := receiverStatus(s, "/readyz"); got != want || receiverStatus(s, "/healthz") != 200 {
				t.Fatalf("ready=%d want=%d", got, want)
			}
		}
		ready(503)
		if !h.refresh(t.Context()) {
			t.Fatal("probe failed")
		}
		for range 5 {
			ready(200)
		}
		if calls != 1 || s.producer.writer != nil || receiverStatus(s, "/readyz?x") != 404 || receiverStatus(s, "/%68ealthz") != 404 {
			t.Fatal("probe caused a side effect or accepted an alias")
		}
		time.Sleep(probeMaxAge)
		ready(503)
		h.refresh(t.Context())
		start, release := make(chan struct{}), make(chan struct{})
		h.probe = func(context.Context) error { close(start); <-release; return nil }
		finished := make(chan bool, 1)
		go func() { finished <- h.refresh(t.Context()) }()
		<-start
		reply := s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret)
		if reply.Code != 503 || reply.Header().Get("Retry-After") == "" {
			t.Fatal("acknowledged unconfirmed event")
		}
		ready(503)
		close(release)
		if <-finished {
			t.Fatal("stale check overwrote a failed publish")
		}
		ready(503)
		h.probe = func(context.Context) error { return nil }
		h.refresh(t.Context())
		ready(200)
		h.drain()
		ready(503)
		if h.refresh(t.Context()) || s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret).Code != 503 {
			t.Fatal("draining replica accepted traffic")
		}
	})
}

func TestReceiverFinishesAcceptedNotificationAfterDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		written := make(chan string, 1)
		confirm := make(chan struct{})
		s := testService(func(ctx context.Context, b []byte) error {
			written <- string(b)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-confirm:
				return nil
			}
		})
		defer s.producer.close()
		s.cfg.Ingress.Provider = "webhook"
		s.cfg.Ingress.Prefix = "incoming/"
		s.receiver = &receiverHealth{ingress: s.cfg.Ingress}
		const auth = "X-Oss-Transfer-Token"
		if s.request("/events", `{"bucket":"photos","keys":["other/key"]}`, auth, ingressSecret).Code != 200 || s.stats.ignored.Load() != 1 {
			t.Fatal("prefix rejection was not a no-op")
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, "POST", "/events", strings.NewReader(`{"bucket":"photos","keys":["other/secret","incoming/a +%2F"],"url":"sensitive"}`))
		r.Header.Set(auth, ingressSecret)
		result := make(chan int, 1)
		go func() {
			out := httptest.NewRecorder()
			s.receive(out, r)
			result <- out.Code
		}()
		if got := <-written; got != `{"bucket":"photos","keys":["incoming/a +%2F"]}` {
			t.Fatalf("bad scope: %s", got)
		}
		cancel()
		s.receiver.drain()
		synctest.Wait()
		if len(result) != 0 {
			t.Fatal("request finished before confirmation")
		}
		close(confirm)
		if <-result != 200 || s.stats.published.Load() != 1 {
			t.Fatal("disconnect lost an accepted notification")
		}
	})
}

func TestReceiverKafkaReadyChecksEveryPartition(t *testing.T) {
	name := "photos"
	valid := kmsg.MetadataResponseTopicPartition{Leader: 2, ISR: []int32{1, 2}}
	r := &kmsg.MetadataResponse{Topics: []kmsg.MetadataResponseTopic{{Topic: &name, Partitions: []kmsg.MetadataResponseTopicPartition{valid}}}}
	if topicReady(r, name) != nil || topicReady(nil, name) == nil || topicReady(r, "elsewhere") == nil {
		t.Fatal("topic identity check failed")
	}
	r.Version = 8
	r.Topics[0].AuthorizedOperations = 1 << kmsg.ACLOperationDescribe
	if topicReady(r, name) == nil {
		t.Fatal("describe-only topic was ready")
	}
	r.Topics[0].AuthorizedOperations |= 1 << kmsg.ACLOperationWrite
	if topicReady(r, name) != nil {
		t.Fatal("write permission was ignored")
	}
	r.Topics[0].AuthorizedOperations = kmsg.NewMetadataResponseTopic().AuthorizedOperations
	if topicReady(r, name) != nil {
		t.Fatal("missing optional permissions should use metadata checks")
	}
	for _, bad := range []kmsg.MetadataResponseTopicPartition{{Leader: -1}, {Leader: 1, ISR: []int32{2}}, {ErrorCode: 5, Leader: 1, ISR: []int32{1}}} {
		r.Topics[0].Partitions = []kmsg.MetadataResponseTopicPartition{valid, bad}
		if topicReady(r, name) == nil {
			t.Fatal("unusable partition was ready")
		}
	}
	r.Topics[0].Partitions = nil
	if topicReady(r, name) == nil {
		t.Fatal("empty topic metadata was ready")
	}
}

func TestReceiverKafkaFailoverBeforeNextHealthCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		opened := 0
		started := make(chan context.Context, 2)
		late := make(chan struct{})
		s := testService(nil)
		s.driver.name = "kafka"
		s.producer = newPublisher(driver{publish: func(context.Context) (*sender, error) {
			opened++
			first := opened == 1
			return &sender{close: func() {}, sendMany: func(ctx context.Context, b [][]byte) error {
				started <- ctx
				if first {
					<-late // Simulate an ambiguous, late broker confirmation.
				}
				return nil
			}}, nil
		}})
		defer s.producer.close()
		s.receiver = &receiverHealth{ingress: s.cfg.Ingress, probe: func(context.Context) error { return nil }}
		s.commits = make(chan pendingWrite, cap(s.slots))
		go s.commitLoop(ctx)
		post := func() int {
			return s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret).Code
		}
		if post() != 503 || !s.receiver.refresh(ctx) {
			t.Fatal("must wait for the first successful topic probe")
		}
		responses := make(chan int, 2)
		go func() { responses <- post() }()
		batch := <-started
		go func() { responses <- post() }()
		synctest.Wait()
		if len(responses) != 0 {
			t.Fatal("ack before the broker confirmed")
		}
		time.Sleep(kafkaReceiverAckTimeout)
		synctest.Wait()
		if len(responses) != 2 || <-responses != 503 || <-responses != 503 || batch.Err() == nil {
			t.Fatal("in-flight and queued requests must both be retryable")
		}
		if s.receiver.ready() || post() != 503 || s.stats.published.Load() != 0 {
			t.Fatal("failed replica continued accepting events")
		}
		close(late)
		synctest.Wait()
		if len(started) != 0 || !s.receiver.refresh(ctx) || post() != 200 || s.stats.published.Load() != 1 {
			t.Fatal("expired queue entry replayed or replica failed to recover")
		}
	})
}

func TestReceiverMutualTLS(t *testing.T) {
	source := httptest.NewTLSServer(http.NotFoundHandler())
	defer source.Close()
	pair := source.TLS.Certificates[0]
	dir := t.TempDir()
	save := func(name, typ string, b []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	der, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	crt := save("cert.pem", "CERTIFICATE", pair.Certificate[0])
	key := save("key.pem", "PRIVATE KEY", der)
	i := ingressConfig{CertFile: crt, KeyFile: key, ClientCAFile: crt}
	if err := i.loadTLS(); err != nil {
		t.Fatal(err)
	}
	if i.tlsConfig.ClientAuth != tls.RequireAndVerifyClientCert || i.tlsConfig.ClientCAs == nil || !i.validAt(source.Certificate().NotBefore) || i.validAt(source.Certificate().NotAfter.Add(time.Hour)) {
		t.Fatal("client certificate not enforced or expired server certificate was accepted")
	}
	i.ClientCAFile = key
	if err := i.loadTLS(); err == nil {
		t.Fatal("accepted key as CA")
	}
}
