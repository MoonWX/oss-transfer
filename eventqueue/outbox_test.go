package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func testJournalReceiver(t *testing.T, path string, send deliver) *service {
	t.Helper()
	s := testService(send)
	s.cfg.Ingress.OutboxFile = path
	s.cfg.Delivery = nil
	s.driver.name = "redis"
	s.driver.identity = "redis:broker/photos"
	s.receiver = &receiverHealth{ingress: s.cfg.Ingress, probe: func(context.Context) error { return nil }}
	if err := s.openJournal("receiver.json"); err != nil {
		t.Fatal(err)
	}
	return s
}

func runTestPump(t *testing.T, s *service) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.outbox.Run(ctx) }()
	return func() {
		cancel()
		<-done
		s.producer.close()
		if err := s.journal.DB.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReceiverJournalOnlyVerifiedHintsSurviveOutage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "events.db")
	s := testJournalReceiver(t, path, func(ctx context.Context, b []byte) error { return errUnconfirmed })
	s.driver.name = "kafka"
	stop := runTestPump(t, s)
	if receiverStatus(s, "/readyz") != 503 || receiverStatus(s, "/acceptz") != 200 || receiverStatus(s, "/acceptz?x") != 404 {
		t.Fatal("incorrect readiness during outage")
	}
	send := func(secret, raw string) int { return s.request("/events", raw, "X-Oss-Transfer-Token", secret).Code }
	if send(masterSecret, input) != 404 || send(ingressSecret, strings.Replace(input, "photos", "wrong", 1)) != 400 {
		t.Fatal("invalid source accepted")
	}
	s.cfg.Ingress.Prefix = "elsewhere/"
	if send(ingressSecret, input) != 200 {
		t.Fatal("filtered notice")
	}
	s.cfg.Ingress.Prefix = ""
	if st, err := s.journal.Stats(); err != nil || st.Pending != 0 {
		t.Fatal(st, err)
	}
	if got := send(ingressSecret, input); got != http.StatusServiceUnavailable {
		t.Fatal("broker down", got)
	}
	if st, err := s.journal.Stats(); err != nil || st.Pending != 1 {
		t.Fatal(st, err)
	}
	s.receiver.drain()
	if receiverStatus(s, "/acceptz") != 503 {
		t.Fatal("draining receiver admitted")
	}
	stop()
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte(ingressSecret)) || bytes.Contains(raw, []byte("stale")) {
		t.Fatal("request data in journal", err)
	}
	s.cfg.Bucket = "wrong"
	if err := s.openJournal("receiver.json"); err == nil {
		t.Fatal("replayed after bucket change")
	}
	s.cfg.Bucket = "photos"
	s.driver.identity = "redis:another-broker/photos"
	if err := s.openJournal("receiver.json"); err == nil {
		t.Fatal("replayed to another broker")
	}
	got := make(chan string, 2)
	s = testJournalReceiver(t, path, func(_ context.Context, b []byte) error { got <- string(b); return nil })
	stop = runTestPump(t, s)
	defer stop()
	if err := s.outbox.Wait(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if v := <-got; v != hint {
		t.Fatal(v)
	}
	if st, err := s.journal.Stats(); err != nil || st.Pending != 0 {
		t.Fatal(st, err)
	}
}

func TestReceiverJournalRetryWhileSourceIsSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := testJournalReceiver(t, filepath.Join(t.TempDir(), "private", "events.db"), func(ctx context.Context, b []byte) error {
			calls++
			if calls == 1 {
				return errors.New("uncertain receipt")
			}
			return nil
		})
		defer runTestPump(t, s)()
		resp := s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret)
		if resp.Code != 503 || resp.Header().Get("Retry-After") == "" {
			t.Fatal(resp.Code)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if calls != 2 || s.stats.published.Load() != 1 {
			t.Fatal(calls)
		}
		if st, err := s.journal.Stats(); err != nil || st.Pending != 0 {
			t.Fatal(st, err)
		}
		if s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret).Code != 200 {
			t.Fatal("recovered broker did not confirm")
		}
	})
}

func TestReceiverJournalRequiresHealthyDiskForBothPools(t *testing.T) {
	s := testJournalReceiver(t, filepath.Join(t.TempDir(), "private", "events.db"), nil)
	defer s.producer.close()
	check := func(want int) {
		t.Helper()
		if receiverStatus(s, "/readyz") != want || receiverStatus(s, "/acceptz") != want {
			t.Fatalf("expected both pools to return %d", want)
		}
	}
	s.receiver.refresh(t.Context())
	check(200)
	s.receiver.journalFailure()
	check(503)
	s.receiver.refresh(t.Context())
	check(200)
	if err := s.journal.DB.Close(); err != nil {
		t.Fatal(err)
	}
	if got := s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret); got.Code != 503 {
		t.Fatal(got.Code)
	}
	s.receiver.refresh(t.Context())
	check(503)
}

func TestReceiverRequiresPublishConfirmationEvenIfProbeSucceeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "private", "events.db")
		newReceiver := func(send deliver) *service {
			s := testJournalReceiver(t, path, send)
			s.driver.name = "kafka"
			return s
		}
		s := newReceiver(func(context.Context, []byte) error { return errUnconfirmed })
		stop := runTestPump(t, s)
		if !s.receiver.refresh(t.Context()) {
			t.Fatal("initial readiness")
		}
		if got := s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret); got.Code != 503 {
			t.Fatal(got.Code)
		}
		assertStandby := func() {
			t.Helper()
			if s.receiver.refresh(t.Context()) || receiverStatus(s, "/readyz") != 503 || receiverStatus(s, "/acceptz") != 200 {
				t.Fatal("positive probe concealed an unconfirmed publication")
			}
		}
		assertStandby()
		stop()
		// The process has lost its health flags. Its journal still has a
		// receipt to establish before the normal pool can use it again.
		s = newReceiver(func(context.Context, []byte) error { return nil })
		assertStandby()
		defer runTestPump(t, s)()
		synctest.Wait()
		if !s.receiver.refresh(t.Context()) || receiverStatus(s, "/readyz") != 200 || s.stats.published.Load() != 1 {
			t.Fatal("retry without another incoming event did not recover readiness")
		}
	})
}

func TestReceiverJournalSplitsBatchAtObjectBoundaries(t *testing.T) {
	msg := q.Envelope{Bucket: "photos", RouteID: strings.Repeat("a", 32), CallbackID: strings.Repeat("b", 32)}
	var rows []string
	for i := range 200 {
		k := fmt.Sprintf("中文 & +%%2F/%d/%s", i, strings.Repeat("x", 640))
		msg.Keys = append(msg.Keys, k)
		rows = append(rows, fmt.Sprintf(`{"eventSource":"oss","eventName":"s3:ObjectCreated:Copy","s3":{"configurationId":"watch","bucket":{"name":"photos"},"object":{"key":%q}}}`, k))
	}
	run := func(raw []byte, jd bool) {
		t.Helper()
		parts, err := journalBodies(raw)
		if err != nil || len(parts) < 2 {
			t.Fatal(err, len(parts))
		}
		var got []string
		for _, part := range parts {
			if len(part) > 60<<10 {
				t.Fatal("oversized message", len(part))
			}
			if jd {
				id, events, err := objectevent.DecodeJDCloud(part)
				if err != nil || id != "watch" {
					t.Fatal(id, err)
				}
				for _, evt := range events {
					got = append(got, evt.Key)
				}
			} else {
				var decoded q.Envelope
				if err := json.Unmarshal(part, &decoded); err != nil || decoded.RouteID != msg.RouteID || decoded.CallbackID != msg.CallbackID || decoded.Bucket != msg.Bucket {
					t.Fatal(err)
				}
				got = append(got, decoded.Keys...)
			}
		}
		if len(got) != len(msg.Keys) || strings.Join(got, "\n") != strings.Join(msg.Keys, "\n") {
			t.Fatal("changed, lost or reordered a key")
		}
	}
	body, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	run(body, false)
	run([]byte(`{"Records":[`+strings.Join(rows, ",")+`]}`), true)
	var delivered int
	s := testJournalReceiver(t, filepath.Join(t.TempDir(), "private", "events.db"), func(_ context.Context, b []byte) error {
		var part q.Envelope
		if err := json.Unmarshal(b, &part); err != nil {
			return err
		}
		delivered += len(part.Keys)
		return nil
	})
	defer runTestPump(t, s)()
	if err := s.publishNotice(t.Context(), body); err != nil || delivered != len(msg.Keys) {
		t.Fatal("early receipt", delivered, err)
	}
}

func TestReceiverJournalConfigAndLocation(t *testing.T) {
	s := testService(nil)
	i := s.cfg.Ingress
	i.Listen = "127.0.0.1:1234"
	i.OutboxFile = "relative.db"
	if i.validate() == nil {
		t.Fatal("accepted relative journal")
	}
	dir := t.TempDir()
	i.OutboxFile = ""
	t.Setenv("STATE_DIRECTORY", dir)
	path, err := s.journalPath("source.json")
	if err != nil || path != filepath.Join(dir, "events.db") {
		t.Fatal(path, err)
	}
	s.cfg.Console = &consoleConfig{StateFile: filepath.Join(dir, "grants")}
	if file, err := s.journalPath("source.json"); err != nil || file == path || file == s.cfg.Console.StateFile {
		t.Fatal(file, err)
	}
	i.OutboxFile = filepath.Join(dir, "override.db")
	if file, err := s.journalPath("source.json"); err != nil || file != i.OutboxFile {
		t.Fatal(file, err)
	}
}
