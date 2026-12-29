package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type recoveringJetStream struct {
	jetstream.Consumer
	pending, queries int
	err              error
}

func (s *recoveringJetStream) CachedInfo() *jetstream.ConsumerInfo {
	return &jetstream.ConsumerInfo{NumAckPending: s.pending}
}

func (s *recoveringJetStream) Info(context.Context) (*jetstream.ConsumerInfo, error) {
	s.queries++
	return s.CachedInfo(), s.err
}

func TestJetStreamRecoveryWaitsForEarlierReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		sub := &recoveringJetStream{pending: 1}
		health := &consumerHealth{changes: make(chan q.Availability, 1)}
		progress := jetStreamProgress(ctx, sub, health)
		if len(health.changes) != 1 || (<-health.changes).Online {
			t.Fatal("previous unacknowledged delivery hidden")
		}
		progress() // B acknowledged while A still pending
		progress()
		if sub.queries != 1 || len(health.changes) != 0 {
			t.Fatal("retried metadata for every delivery or cleared A")
		}
		sub.pending = 0
		sub.err = errors.New("unavailable")
		time.Sleep(2 * time.Second)
		progress()
		if len(health.changes) != 0 {
			t.Fatal("failed status query erased pending delivery")
		}
		sub.err = nil
		time.Sleep(2 * time.Second)
		progress()
		if len(health.changes) != 1 || !(<-health.changes).Online {
			t.Fatal("not recovered after server confirmed no more pending receipts")
		}
		time.Sleep(3 * time.Second)
		progress()
		if sub.queries != 3 || len(health.changes) != 0 {
			t.Fatal("normal pulls must not recheck consumer metadata")
		}
	})
}

func TestJetStreamRetentionChecks(t *testing.T) {
	for _, c := range []jetstream.StreamConfig{
		{Storage: jetstream.MemoryStorage},
		{NoAck: true},
		{Sealed: true},
		{MaxMsgs: 20, Discard: jetstream.DiscardOld},
		{MaxBytes: 1000, Discard: jetstream.DiscardOld},
		{MaxMsgsPerSubject: 1, Discard: jetstream.DiscardNew},
	} {
		if jetStreamPublishRisk(c) == "" {
			t.Errorf("unsafe stream accepted: %+v", c)
		}
	}
	for _, c := range []jetstream.StreamConfig{
		{MaxMsgs: -1, MaxBytes: -1, MaxMsgsPerSubject: -1, Discard: jetstream.DiscardOld},
		{MaxAge: 24 * time.Hour, MaxBytes: 1024, Discard: jetstream.DiscardNew},
		{MaxMsgsPerSubject: 1, Discard: jetstream.DiscardNew, DiscardNewPerSubject: true},
	} {
		if why := jetStreamPublishRisk(c); why != "" {
			t.Errorf("safe stream refused: %s", why)
		}
	}
	o := natsSettings{Subject: "events", Durable: "relay"}
	c := jetstream.ConsumerConfig{FilterSubject: o.Subject, Durable: o.Durable, AckPolicy: jetstream.AckExplicitPolicy,
		AckWait: 30 * time.Second, BackOff: []time.Duration{2 * time.Second}, MaxDeliver: -1}
	if wait, why := o.pullSettings(c); why != "" || wait != c.BackOff[0] || jetStreamRecoveryRisk(c) != "" {
		t.Fatalf("valid durable consumer refused: %s", why)
	}
	c.MaxDeliver = 1
	if _, why := o.pullSettings(c); why != "" || jetStreamRecoveryRisk(c) == "" {
		t.Fatal("draining must be allowed, but a delivery cap risks losing failed handoffs")
	}
	c.MaxDeliver, c.InactiveThreshold = -1, time.Hour
	if _, why := o.pullSettings(c); why != "" || jetStreamRecoveryRisk(c) == "" {
		t.Fatal("draining must be allowed, but an auto-expiring consumer is unsafe for publication")
	}
	c.HeadersOnly = true
	if _, why := o.pullSettings(c); why == "" {
		t.Fatal("headers-only delivery would quarantine an empty body")
	}
}

// Never use a running broker. Spawn a temporary server with a random
// loopback port and a private store when the test binary is available.
func startTestJetStream(t *testing.T) (jetstream.JetStream, string) {
	t.Helper()
	exe := os.Getenv("OSS_TRANSFER_TEST_NATS_SERVER")
	if exe == "" {
		t.Skip("set OSS_TRANSFER_TEST_NATS_SERVER for isolated JetStream integration tests")
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), exe, "-a", "127.0.0.1", "-p", "-1", "-js", "-sd", dir)
	cmd.Dir = dir
	logs, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	scanner := bufio.NewScanner(logs)
	var addr string
	for scanner.Scan() {
		line := scanner.Text()
		if _, found, ok := strings.Cut(line, "Listening for client connections on "); ok {
			addr = strings.TrimSpace(found)
		}
		if strings.Contains(line, "Server is ready") {
			go func() { _, _ = io.Copy(io.Discard, logs) }()
			break
		}
	}
	if host, _, err := net.SplitHostPort(addr); err != nil || host != "127.0.0.1" {
		t.Fatal("JetStream startup failed")
	}
	url := "nats://" + addr
	c, err := nats.Connect(url, nats.NoReconnect(), nats.IgnoreDiscoveredServers())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	js, err := jetstream.New(c)
	if err != nil {
		t.Fatal(err)
	}
	return js, url
}

func TestJetStreamReportsIdlePullWithoutTraffic(t *testing.T) {
	js, url := startTestJetStream(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const topic = "IDLE"
	stream, err := js.CreateStream(ctx, jetstream.StreamConfig{
		Name: topic, Subjects: []string{topic}, Storage: jetstream.FileStorage,
	})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := stream.CreateConsumer(ctx, jetstream.ConsumerConfig{
		Durable: "idle", FilterSubject: topic, AckPolicy: jetstream.AckExplicitPolicy, MaxDeliver: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(natsSettings{URL: url, Stream: topic, Subject: topic, Durable: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := natsDriver(raw, true, false)
	if err != nil {
		t.Fatal(err)
	}
	d.consumer.changes = make(chan q.Availability, 1)
	d.consumer.report(false)
	<-d.consumer.changes
	done := make(chan error, 1)
	go func() {
		done <- d.consume(ctx, func(context.Context, []byte) error {
			return errors.New("idle recovery must not publish a probe")
		})
	}()
	select {
	case err := <-done:
		t.Fatal("consumer exited before an empty pull", err)
	case state := <-d.consumer.changes:
		if !state.Online {
			t.Fatal("consumer did not recover")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	info, err := sub.Info(t.Context())
	if err != nil || info.Delivered.Consumer != 0 || info.AckFloor.Consumer != 0 {
		t.Fatal(info, err)
	}
}

func TestJetStreamPublicationAndRecovery(t *testing.T) {
	js, url := startTestJetStream(t)
	ctx := t.Context()
	open := func(name string, read bool) driver {
		t.Helper()
		raw, err := json.Marshal(natsSettings{options: options{Type: "jetstream"}, URL: url, Stream: name, Subject: name, Durable: "relay"})
		if err != nil {
			t.Fatal(err)
		}
		d, err := natsDriver(raw, read, true)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	const topic = "TRANSFER"
	cfg := jetstream.StreamConfig{Name: topic, Subjects: []string{topic}, Storage: jetstream.FileStorage, MaxMsgs: 1, Discard: jetstream.DiscardNew}
	stream, err := js.CreateStream(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	d := open(topic, false)
	p := newPublisher(d)
	defer p.close()
	other := newPublisher(d)
	defer other.close()
	if d.ready(ctx) != nil || p.write(ctx, []byte(hint)) != nil || other.write(ctx, []byte("overflow")) == nil {
		t.Fatal("full stream must reject only the new message")
	}
	cfg.Discard = jetstream.DiscardOld
	if _, err := js.UpdateStream(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if d.ready(ctx) == nil || p.write(ctx, []byte("unsafe")) == nil || other.write(ctx, []byte("unsafe")) == nil {
		t.Fatal("unsafe stream accepted")
	}
	consumer := jetstream.ConsumerConfig{Durable: "relay", FilterSubject: topic, AckPolicy: jetstream.AckExplicitPolicy, MaxDeliver: -1}
	if _, err := stream.CreateConsumer(ctx, consumer); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop after receiving the retained message")
	if err := open(topic, true).consume(ctx, func(_ context.Context, b []byte) error {
		if string(b) != hint {
			t.Fatal("lost original message")
		}
		return stop
	}); !errors.Is(err, stop) {
		t.Fatalf("previously accepted messages must remain readable: %v", err)
	}
	// An interest stream can return a successful publish receipt with no
	// stored record until a real consumer exists.
	for _, test := range []struct {
		name   string
		change func(*jetstream.ConsumerConfig)
	}{
		{"GOOD", func(*jetstream.ConsumerConfig) {}},
		{"HEADERS", func(c *jetstream.ConsumerConfig) { c.HeadersOnly = true }},
		{"FINITE", func(c *jetstream.ConsumerConfig) { c.MaxDeliver = 1 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: test.name, Subjects: []string{test.name}, Retention: jetstream.InterestPolicy, Storage: jetstream.FileStorage})
			if err != nil {
				t.Fatal(err)
			}
			d := open(test.name, false)
			p := newPublisher(d)
			defer p.close()
			if d.ready(ctx) == nil || p.write(ctx, []byte(hint)) == nil {
				t.Fatal("published before durable consumer existed")
			}
			c := consumer
			c.FilterSubject = test.name
			test.change(&c)
			if _, err := s.CreateConsumer(ctx, c); err != nil {
				t.Fatal(err)
			}
			good := test.name == "GOOD"
			if (d.ready(ctx) == nil) != good || (p.write(ctx, []byte(hint)) == nil) != good {
				t.Fatal("unexpected publication result")
			}
			if c.HeadersOnly {
				err := open(test.name, true).consume(ctx, func(context.Context, []byte) error {
					t.Fatal("headers-only message reached quarantine")
					return stop
				})
				if !errors.Is(err, errSettings) {
					t.Fatalf("unsafe consumer accepted: %v", err)
				}
			}
			info, err := s.Info(ctx)
			if err != nil || (info.State.Msgs == 1) != good || info.State.LastSeq != info.State.Msgs {
				t.Fatal("publish did not match retained data", err)
			}
		})
	}
}
