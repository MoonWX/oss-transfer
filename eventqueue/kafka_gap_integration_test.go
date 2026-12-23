package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/twmb/franz-go/pkg/kgo"
)

// Opt in only against a disposable loopback broker. Prepare an empty,
// single-partition driver-gap-probe topic with retention.ms=5000,
// segment.ms=300 and a short log.retention.check.interval.ms.
func TestKafkaGapRetention(t *testing.T) {
	broker := os.Getenv("OSS_TRANSFER_TEST_KAFKA_GAP_BROKER")
	if broker == "" {
		t.Skip("requires an isolated Kafka with short retention")
	}
	host, _, err := net.SplitHostPort(broker)
	if err != nil || !loopback(host) {
		t.Fatal("requires a loopback broker")
	}
	const topic, group = "driver-gap-probe", "driver-gap-watch"
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	client, err := kgo.NewClient(kgo.SeedBrokers(broker), kgo.Dialer(func(ctx context.Context, _ string, addr string) (net.Conn, error) {
		return localDial(ctx, addr)
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	marks := func() watermark {
		all, err := kafkaWatermarks(ctx, client, topic)
		if err != nil || len(all) != 1 {
			t.Fatalf("watermarks = %v, %v", all, err)
		}
		return all[0]
	}
	if got := marks(); got != (watermark{}) {
		t.Fatalf("refusing a nonempty topic: %+v", got)
	}
	checkCommit := func(want int64) {
		offset, err := fetchGroup(ctx, client, group, topic, map[int32]watermark{0: {}})
		if err != nil || offset[0] != want {
			t.Fatalf("committed = %v, %v; expected %d", offset, err, want)
		}
	}
	newDriver := func(name string) driver {
		raw, _ := json.Marshal(kafkaSettings{Brokers: []string{broker}, Topic: topic, Group: name, Plaintext: true})
		d, err := kafkaDriver(raw, true, false)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	produce := func(value string) {
		if err := client.ProduceSync(ctx, &kgo.Record{Topic: topic, Value: []byte(value)}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	produce("first")
	resume := holdKafkaDelivery(t, ctx, newDriver(group+"-busy"))
	// Fill the consumer's single prefetched batch while the first
	// delivery is blocked. Later batches must expire on the broker.
	produce("expired-1")
	time.Sleep(time.Second)
	produce("expired-2")
	produce("expired-3")
	stop := errors.New("stop before committing another record")
	err = newDriver(group).consume(ctx, func(_ context.Context, data []byte) error {
		if string(data) == "first" {
			return nil
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	checkCommit(1)
	for {
		if got := marks(); got == (watermark{low: 4, high: 4}) {
			t.Log("Kafka trimmed the entire log: committed=1, low=high=4")
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	resume()
	d := newDriver(group)
	var attempts int
	rejected := errors.New("Master refused repair hand-off")
	d.watchGaps(func(_ context.Context, gap q.QueueGap) error {
		if gap != (q.QueueGap{Partition: 0, Offset: 4}) {
			t.Fatalf("unexpected gap %+v", gap)
		}
		attempts++
		if attempts == 1 {
			return rejected
		}
		return nil
	})
	err = d.consume(ctx, func(context.Context, []byte) error {
		t.Fatal("delivery before gap acknowledged")
		return stop
	})
	if !errors.Is(err, rejected) || attempts != 1 {
		t.Fatalf("empty partition report: attempts=%d, err=%v", attempts, err)
	}
	checkCommit(1)
	t.Log("empty partition reported; negative receipt left commit at 1")
	produce("survivor")
	produce("next")
	err = d.consume(ctx, func(_ context.Context, body []byte) error {
		if attempts != 2 {
			t.Fatalf("gap hand-offs before next delivery: %d", attempts)
		}
		if string(body) == "survivor" {
			return nil
		}
		return stop
	})
	if !errors.Is(err, stop) || attempts != 2 {
		t.Fatalf("retry: attempts=%d, err=%v", attempts, err)
	}
	checkCommit(5)
	t.Log("repair accepted before next delivery; commit advanced to 5")
	for name, want := range map[string]string{group: "next", group + "-new": "survivor"} {
		d := newDriver(name)
		d.watchGaps(func(_ context.Context, gap q.QueueGap) error {
			t.Fatalf("unexpected gap for %s: %+v", name, gap)
			return stop
		})
		err = d.consume(ctx, func(_ context.Context, body []byte) error {
			if string(body) != want {
				t.Fatalf("%s delivered %q, expected %s", name, body, want)
			}
			return stop
		})
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
	}
}

// Keep a second, independently committed group online during the trim.
// It must report the lost tail without a new record to wake its poll.
func holdKafkaDelivery(t *testing.T, ctx context.Context, d driver) func() {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	stop := errors.New("observed gap")
	var gap q.QueueGap
	d.watchGaps(func(_ context.Context, g q.QueueGap) error {
		gap = g
		return stop
	})
	go func() {
		done <- d.consume(ctx, func(ctx context.Context, body []byte) error {
			if string(body) == "first" {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		})
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("consumer stopped before first delivery: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return func() {
		close(release)
		select {
		case err := <-done:
			if !errors.Is(err, stop) || gap != (q.QueueGap{Partition: 0, Offset: 4}) {
				t.Fatalf("active group gap: %+v, %v", gap, err)
			}
			t.Log("active group reported the trimmed tail without new records")
		case <-time.After(10 * time.Second):
			t.Fatal("active group missed the trimmed tail")
		}
	}
}
