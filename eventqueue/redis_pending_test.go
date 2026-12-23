package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestRedisDeletedPendingDoesNotStrandLaterDeliveries(t *testing.T) {
	r, addr := startRedis(t, "yes")
	ctx := t.Context()
	const stream = "pending"
	d := redisForTest(t, addr, stream, true)
	if err := r.XGroupCreateMkStream(ctx, stream, "task", "0").Err(); err != nil {
		t.Fatal(err)
	}
	add := func(field, body string) string {
		t.Helper()
		id, err := r.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{field: body}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	deleted := add("body", "removed")
	add("body", "pending")
	deliveries, err := r.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "task", Consumer: "worker", Streams: []string{stream, ">"}, Count: 2, Block: -1,
	}).Result()
	if err != nil || len(deliveries) != 1 || len(deliveries[0].Messages) != 2 {
		t.Fatal("failed to stage pending entries", err)
	}
	if err := r.XDel(ctx, stream, deleted).Err(); err != nil {
		t.Fatal(err)
	}
	fresh := add("body", "fresh")
	var seen []string
	stop := errors.New("keep fresh event pending")
	err = d.consume(ctx, func(_ context.Context, b []byte) error {
		seen = append(seen, string(b))
		if string(b) == "pending" {
			return nil
		}
		return stop
	})
	if !errors.Is(err, stop) || !slices.Equal(seen, []string{"pending", "fresh"}) {
		t.Fatal("bad replay order", seen, err)
	}
	rows, err := r.XRange(ctx, stream, "-", "+").Result()
	if err != nil || len(rows) != 1 || rows[0].ID != fresh {
		t.Fatal("a live entry was lost", err)
	}
	// A mismatched field may still contain a valid notification and
	// must be left pending until the configuration is corrected.
	bad := add("different-field", hint)
	err = d.consume(ctx, func(_ context.Context, b []byte) error {
		if string(b) != "fresh" {
			t.Fatal("unexpected delivery")
		}
		return nil
	})
	if !errors.Is(err, errMalformed) {
		t.Fatal("malformed entry treated as a tombstone", err)
	}
	active, err := r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: "task", Start: bad, End: bad, Count: 1}).Result()
	if err != nil || len(active) != 1 || active[0].ID != bad {
		t.Fatal("malformed message no longer pending", err)
	}
}
