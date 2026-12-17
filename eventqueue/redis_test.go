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

	"github.com/redis/go-redis/v9"
)

// An opt-in real Redis 8.2+ test. It never accepts an existing server's
// address or inherited Redis configuration. The directory is disposable.
func startRedis(t *testing.T, aof string) (*redis.Client, string) {
	t.Helper()
	exe := os.Getenv("OSS_TRANSFER_TEST_REDIS_SERVER")
	if exe == "" {
		t.Skip("set OSS_TRANSFER_TEST_REDIS_SERVER for isolated Redis integration tests")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	dir := t.TempDir()
	p := exec.CommandContext(t.Context(), exe, "--bind", "127.0.0.1", "--port", port, "--dir", dir, "--save", "", "--appendonly", aof, "--appendfsync", "always", "--daemonize", "no", "--loglevel", "notice")
	p.Dir = dir
	out, err := p.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	if err = p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Process.Kill(); _ = p.Wait() })
	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		if strings.Contains(strings.ToLower(scanner.Text()), "ready to accept connections") {
			go func() { _, _ = io.Copy(io.Discard, out) }()
			r := redis.NewClient(&redis.Options{Addr: addr})
			t.Cleanup(func() { _ = r.Close() })
			return r, "redis://" + addr
		}
	}
	t.Fatal("Redis startup failed")
	return nil, ""
}
func redisForTest(t *testing.T, addr, stream string, remove bool) driver {
	t.Helper()
	raw, err := json.Marshal(redisSettings{options: options{Type: "redis"}, URL: addr, Stream: stream, Group: "task", Consumer: "worker", DeleteAfterAck: remove})
	if err != nil {
		t.Fatal(err)
	}
	d, err := redisDriver(raw, true, true)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func TestRedisRefusesVolatileProducer(t *testing.T) {
	r, addr := startRedis(t, "no")
	pub := newPublisher(redisForTest(t, addr, "volatile", false))
	defer pub.close()
	if err := pub.write(t.Context(), []byte(hint)); err == nil {
		t.Fatal("accepted without AOF")
	}
	if n, err := r.XLen(t.Context(), "volatile").Result(); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
func TestRedisAbandonedDeliveryAndRetention(t *testing.T) {
	r, addr := startRedis(t, "yes")
	ctx := t.Context()
	for _, test := range []struct {
		stream         string
		remove, shared bool
		remaining      int64
	}{
		{"keep", false, false, 2}, {"private", true, false, 1}, {"shared", true, true, 2},
	} {
		t.Run(test.stream, func(t *testing.T) {
			stream := test.stream
			d := redisForTest(t, addr, stream, test.remove)
			pub := newPublisher(d)
			defer pub.close()
			if test.shared {
				if err := r.XGroupCreateMkStream(ctx, stream, "audit", "0").Err(); err != nil {
					t.Fatal(err)
				}
			}
			for _, msg := range []string{hint, "next"} {
				if err := pub.write(ctx, []byte(msg)); err != nil {
					t.Fatal(err)
				}
			}
			rows, err := r.XRange(ctx, stream, "-", "+").Result()
			if err != nil || len(rows) != 2 {
				t.Fatal(err)
			}
			offline := errors.New("simulated outage")
			err = d.consume(ctx, func(ctx context.Context, b []byte) error {
				if string(b) != hint {
					t.Fatal("unexpected first record")
				}
				return offline
			})
			if !errors.Is(err, offline) {
				t.Fatal(err)
			}
			pending, err := r.XPending(ctx, stream, "task").Result()
			if err != nil || pending.Count != 1 || pending.Lower != rows[0].ID {
				t.Fatal("did not retain failed record", err)
			}
			if test.shared {
				// Inject the previous consumer's idle age; do not wait for a TTL.
				if err := r.Do(ctx, "XCLAIM", stream, "task", "old", 0, rows[0].ID, "IDLE", 120000, "JUSTID").Err(); err != nil {
					t.Fatal(err)
				}
			}
			var seen []string
			err = d.consume(ctx, func(ctx context.Context, b []byte) error {
				seen = append(seen, string(b))
				if len(seen) == 1 {
					return nil
				}
				return offline
			})
			if !errors.Is(err, offline) || len(seen) != 2 || seen[0] != hint || seen[1] != "next" {
				t.Fatal("wrong replay order", seen, err)
			}
			if n, err := r.XLen(ctx, stream).Result(); err != nil || n != test.remaining {
				t.Fatal(n, err)
			}
			pending, err = r.XPending(ctx, stream, "task").Result()
			if err != nil || pending.Count != 1 || pending.Lower != rows[1].ID {
				t.Fatal("unexpected ACK", err)
			}
			if test.shared {
				page, err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "audit", Consumer: "auditor", Streams: []string{stream, ">"}, Count: 1, Block: -1}).Result()
				if err != nil || len(page) != 1 || len(page[0].Messages) != 1 || page[0].Messages[0].ID != rows[0].ID {
					t.Fatal("audit group lost its message", err)
				}
			}
		})
	}
}
