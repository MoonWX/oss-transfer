package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/redis/go-redis/v9"
)

func TestRedisDeletedPosition(t *testing.T) {
	for _, tc := range []struct {
		ids  []string
		want q.QueueGap
	}{
		{[]string{"0-1"}, q.QueueGap{Partition: -1, Sequence: 1}},
		{[]string{"12-9", "12-10", "8-15"}, q.QueueGap{Partition: -1, Offset: 12, Sequence: 10}},
		{[]string{"18446744073709551615-18446744073709551615"}, q.QueueGap{Partition: -1, Offset: ^uint64(0), Sequence: ^uint64(0)}},
	} {
		got, err := redisDeletedPosition(tc.ids)
		if err != nil || got != tc.want {
			t.Fatal(tc.ids, got, err)
		}
	}
	for _, ids := range [][]string{nil, {""}, {"0-0"}, {"4"}, {"5-"}, {"-1-0"}, {"1-2-3"}, {"1-1", "2-x"}, {"18446744073709551616-0"}, {"1-18446744073709551616"}} {
		if _, err := redisDeletedPosition(ids); !errors.Is(err, errMalformed) {
			t.Fatal("invalid deleted position", ids, err)
		}
	}
}

func TestRedisTrimmedPosition(t *testing.T) {
	s := redis.XInfoStream{
		EntriesAdded: 3, Length: 1, LastGeneratedID: "20-1", MaxDeletedEntryID: "0-0",
		RecordedFirstEntryID: "20-1", FirstEntry: redis.XMessage{ID: "20-1"},
	}
	g := redis.XInfoGroup{EntriesRead: 1, Lag: 1, LastDeliveredID: "10-18446744073709551615"}
	if id := redisTrimmedPosition(&s, g); id != "20-0" {
		t.Fatal("expected predecessor of the first retained entry", id)
	}
	for _, change := range []func(*redis.XInfoStream, *redis.XInfoGroup){
		func(s *redis.XInfoStream, _ *redis.XInfoGroup) { s.MaxDeletedEntryID = "" },
		func(s *redis.XInfoStream, _ *redis.XInfoGroup) { s.EntriesAdded = 0 },
		func(s *redis.XInfoStream, _ *redis.XInfoGroup) { s.RecordedFirstEntryID = "10-1" },
		func(_ *redis.XInfoStream, g *redis.XInfoGroup) { g.EntriesRead = 0 },
		func(_ *redis.XInfoStream, g *redis.XInfoGroup) { g.EntriesRead = 2 },
		func(_ *redis.XInfoStream, g *redis.XInfoGroup) { g.Lag = -1 },
		func(_ *redis.XInfoStream, g *redis.XInfoGroup) { g.LastDeliveredID = "20-0" },
		func(_ *redis.XInfoStream, g *redis.XInfoGroup) { g.LastDeliveredID = "0-0" },
	} {
		stream, group := s, g
		change(&stream, &group)
		if id := redisTrimmedPosition(&stream, group); id != "" {
			t.Fatal("reported ambiguous loss", id, stream, group)
		}
	}
}

func TestRedisGapProbeOnlyChecksStalls(t *testing.T) {
	now := time.Unix(1000, 0)
	p := redisGapProbe{lastRead: now}
	for i := 0; i < 100; i++ {
		now = now.Add(2 * time.Second)
		if p.due(now) {
			t.Fatal("ordinary polling or a sweep must not probe")
		}
	}
	now = now.Add(15*time.Second - 1)
	if p.due(now) || !p.due(now.Add(15*time.Second)) {
		t.Fatal("unexpected stall threshold")
	}
	p.retryAt = now.Add(time.Minute)
	if p.due(now.Add(30*time.Second)) || !p.due(p.retryAt) {
		t.Fatal("transient error did not back off")
	}
	p.disabled = true
	if p.due(now.Add(time.Hour)) {
		t.Fatal("retrying an unsupported command")
	}
}

func TestRedisUnreadTrimOnReconnect(t *testing.T) {
	r, addr := startRedis(t, "yes")
	for _, mode := range []string{"empty", "partial", "deleted", "sparse", "acked", "zero", "new", "legacy", "denied"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if mode != "new" {
				if err := r.XGroupCreateMkStream(ctx, mode, "task", "0").Err(); err != nil {
					t.Fatal(err)
				}
			}
			add := func(id string) {
				t.Helper()
				if err := r.XAdd(ctx, &redis.XAddArgs{Stream: mode, ID: id, Values: map[string]any{"body": id}}).Err(); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "new" && mode != "zero" {
				add("2-7")
				if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{
					Group: "task", Consumer: "worker", Streams: []string{mode, ">"}, Count: 1, Block: -1,
				}).Err(); err != nil {
					t.Fatal(err)
				}
				if err := r.XAck(ctx, mode, "task", "2-7").Err(); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "sparse" && mode != "acked" {
				add("1000-3")
			}
			if mode != "empty" {
				add("99999-4")
			}
			var err error
			var want q.QueueGap
			switch mode {
			case "empty":
				err = r.XTrimMaxLen(ctx, mode, 0).Err()
				want = q.QueueGap{Partition: -1, Offset: 1000, Sequence: 3}
			case "partial", "sparse":
				err = r.XTrimMaxLen(ctx, mode, 1).Err()
				if mode == "partial" {
					want = q.QueueGap{Partition: -1, Offset: 99999, Sequence: 3}
				}
			case "acked":
				err = r.XDel(ctx, mode, "2-7").Err()
			default:
				err = r.XDel(ctx, mode, "1000-3").Err()
				if mode == "deleted" {
					want = q.QueueGap{Partition: -1, Offset: 1000, Sequence: 3}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "denied" {
				if err := r.Do(ctx, "ACL", "SETUSER", "default", "-xinfo").Err(); err != nil {
					t.Fatal(err)
				}
				var probe redisGapProbe
				if probe.unreadGap(ctx, r, mode, "task", "worker") != "" || !probe.disabled {
					t.Fatal("denied XINFO must disable further probes")
				}
			}
			d := redisForTest(t, addr, mode, false)
			offline, stop := errors.New("report failed"), errors.New("do not settle")
			var seen []string
			if mode != "legacy" {
				d.watchGaps(func(_ context.Context, gap q.QueueGap) error {
					if gap != want {
						t.Fatal("wrong loss evidence", gap)
					}
					seen = append(seen, "gap")
					if len(seen) == 1 {
						return offline
					}
					return nil
				})
			}
			accept := func(_ context.Context, body []byte) error {
				seen = append(seen, string(body))
				return stop
			}
			wantSeen := []string{"99999-4"}
			if want.Partition == -1 {
				if err := d.consume(ctx, accept); !errors.Is(err, offline) {
					t.Fatal("missing initial report", seen, err)
				}
				if p, err := r.XPending(ctx, mode, "task").Result(); err != nil || p.Count != 0 {
					t.Fatal("read a new entry before reporting", p, err)
				}
				if mode == "empty" {
					add("99999-4")
				}
				wantSeen = []string{"gap", "gap", "99999-4"}
			}
			if err := d.consume(ctx, accept); !errors.Is(err, stop) || !slices.Equal(seen, wantSeen) {
				t.Fatal("wrong delivery order", seen, err)
			}
		})
	}
}

func TestRedisRepeatedTrimWithStationaryGroup(t *testing.T) {
	r, _ := startRedis(t, "yes")
	ctx := t.Context()
	const stream = "stationary"
	if err := r.XGroupCreateMkStream(ctx, stream, "task", "0").Err(); err != nil {
		t.Fatal(err)
	}
	var probe redisGapProbe
	for i := 1; i <= 5; i++ {
		id := strconv.Itoa(i) + "-0"
		if err := r.XAdd(ctx, &redis.XAddArgs{Stream: stream, ID: id, Values: map[string]any{"body": id}}).Err(); err != nil {
			t.Fatal(err)
		}
		switch i {
		case 1:
			if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "task", Consumer: "old", Streams: []string{stream, ">"}, Count: 1, Block: -1}).Err(); err != nil {
				t.Fatal(err)
			}
		case 3, 5:
			if err := r.XTrimMaxLen(ctx, stream, 1).Err(); err != nil {
				t.Fatal(err)
			}
			want := strconv.Itoa(i-1) + "-18446744073709551615"
			if got := probe.unreadGap(ctx, r, stream, "task", "worker"); got != want {
				t.Fatal("trimmed range collapsed or covered the live entry", got, want)
			}
		}
	}
}

func TestRedisBatchPendingGaps(t *testing.T) {
	r, addr := startRedis(t, "yes")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const stream = "batch"
	if err := r.XGroupCreateMkStream(ctx, stream, "task", "0").Err(); err != nil {
		t.Fatal(err)
	}
	var deleted []string
	p := r.Pipeline()
	for i := 1; i <= 69; i++ {
		id := strconv.Itoa(i) + "-0"
		p.XAdd(ctx, &redis.XAddArgs{Stream: stream, ID: id, Values: map[string]any{"body": id}})
		if i != 66 && i != 69 {
			deleted = append(deleted, id)
		}
	}
	p.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "task", Consumer: "worker", Streams: []string{stream, ">"}, Count: 68, Block: -1})
	p.XDel(ctx, stream, deleted...)
	if _, err := p.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	d := redisForTest(t, addr, stream, false)
	var seen []string
	offline, stop := errors.New("retry gap"), errors.New("keep pending")
	d.watchGaps(func(_ context.Context, gap q.QueueGap) error {
		seen = append(seen, strconv.FormatUint(gap.Offset, 10))
		if len(seen) == 2 {
			return offline
		}
		return nil
	})
	accept := func(_ context.Context, b []byte) error {
		seen = append(seen, string(b))
		if string(b) == "66-0" {
			return nil
		}
		return stop
	}
	if err := d.consume(ctx, accept); !errors.Is(err, offline) || !slices.Equal(seen, []string{"64", "65"}) {
		t.Fatal("expected two batches before first live event", seen, err)
	}
	if pending, err := r.XPending(ctx, stream, "task").Result(); err != nil || pending.Count != 68 {
		t.Fatal("ACK before reporting", pending, err)
	}
	if err := d.consume(ctx, accept); !errors.Is(err, stop) || !slices.Equal(seen, []string{"64", "65", "65", "66-0", "68", "69-0"}) {
		t.Fatal("expected flush before each delivery", seen, err)
	}
}

func TestRedisReportsConfirmedGapsBeforeLaterDeliveries(t *testing.T) {
	r, addr := startRedis(t, "yes")
	for _, tc := range []struct {
		stream, owner string
		removed       []string
		want          q.QueueGap
	}{
		{"replay", "worker", []string{"9007199254740993-9"}, q.QueueGap{Partition: -1, Offset: 9007199254740993, Sequence: 9}},
		{"claim", "old", []string{"23-9", "23-10"}, q.QueueGap{Partition: -1, Offset: 23, Sequence: 10}},
		{"noinfo", "old", []string{"23-9", "23-10"}, q.QueueGap{Partition: -1, Offset: 23, Sequence: 10}},
	} {
		t.Run(tc.stream, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			d := redisForTest(t, addr, tc.stream, true)
			if err := r.XGroupCreateMkStream(ctx, tc.stream, "task", "0").Err(); err != nil {
				t.Fatal(err)
			}
			add := func(id, body string) string {
				t.Helper()
				got, err := r.XAdd(ctx, &redis.XAddArgs{Stream: tc.stream, ID: id, Values: map[string]any{"body": body}}).Result()
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			for _, id := range tc.removed {
				add(id, "deleted")
			}
			pending := add("*", "pending")
			count := int64(len(tc.removed) + 1)
			rows, err := r.XReadGroup(ctx, &redis.XReadGroupArgs{
				Group: "task", Consumer: tc.owner, Streams: []string{tc.stream, ">"}, Count: count, Block: -1,
			}).Result()
			if err != nil || len(rows) != 1 || len(rows[0].Messages) != int(count) {
				t.Fatal("missing staged deliveries", err)
			}
			if tc.owner != "worker" {
				for _, msg := range rows[0].Messages {
					if err := r.Do(ctx, "XCLAIM", tc.stream, "task", tc.owner, 0, msg.ID, "IDLE", 120000, "JUSTID").Err(); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.owner == "worker" {
				if err := r.XTrimMaxLen(ctx, tc.stream, 1).Err(); err != nil {
					t.Fatal(err)
				}
			} else if err := r.XDel(ctx, tc.stream, tc.removed...).Err(); err != nil {
				t.Fatal(err)
			}
			fresh := add("*", "fresh")
			var seen []string
			offline := errors.New("Master did not persist the gap")
			stop := errors.New("leave the fresh message outstanding")
			observe := func(_ context.Context, gap q.QueueGap) error {
				if gap != tc.want {
					t.Fatal("wrong trimmed position", gap)
				}
				seen = append(seen, "gap")
				if len(seen) <= 2 {
					return offline
				}
				return nil
			}
			d.watchGaps(observe)
			if tc.stream == "noinfo" {
				if err := r.Do(ctx, "ACL", "SETUSER", "default", "-xinfo").Err(); err != nil {
					t.Fatal(err)
				}
				defer r.Do(context.Background(), "ACL", "SETUSER", "default", "+xinfo")
			}
			accept := func(_ context.Context, body []byte) error {
				seen = append(seen, string(body))
				if string(body) != "pending" {
					return stop
				}
				return nil
			}
			// A new process must see the pending tombstone after a rejected
			// report. Without XINFO the same process must preserve the
			// XAUTOCLAIM reply even though the server removed those IDs.
			for i := 1; i <= 2; i++ {
				if err := d.consume(ctx, accept); !errors.Is(err, offline) || len(seen) != i {
					t.Fatal("skipped an unreported gap", seen, err)
				}
				left, err := r.XPending(ctx, tc.stream, "task").Result()
				want := count
				if tc.stream == "noinfo" {
					want = 1
				} else {
					d = redisForTest(t, addr, tc.stream, true)
					d.watchGaps(observe)
				}
				if err != nil || left.Count != want || left.Higher != pending {
					t.Fatal("premature settlement", left, err)
				}
			}
			if err := d.consume(ctx, accept); !errors.Is(err, stop) || !slices.Equal(seen, []string{"gap", "gap", "gap", "pending", "fresh"}) {
				t.Fatal("bad recovery order", seen, err)
			}
			left, err := r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: tc.stream, Group: "task", Start: pending, End: "+", Count: 2}).Result()
			if err != nil || len(left) != 1 || left[0].ID != fresh {
				t.Fatal("unexpected ACK", left, err)
			}
		})
	}
}

func TestRedisManagedGapNegotiation(t *testing.T) {
	r, addr := startRedis(t, "yes")
	for _, stream := range []string{"legacy", "managed"} {
		t.Run(stream, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if err := r.XGroupCreateMkStream(ctx, stream, "task", "0").Err(); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"4-2", "8000-0"} {
				if err := r.XAdd(ctx, &redis.XAddArgs{Stream: stream, ID: id, Values: map[string]any{"body": hint}}).Err(); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "task", Consumer: "worker", Streams: []string{stream, ">"}, Count: 1, Block: -1}).Err(); err != nil {
				t.Fatal(err)
			}
			if err := r.XDel(ctx, stream, "4-2").Err(); err != nil {
				t.Fatal(err)
			}
			conn := q.Connection{Profile: q.Profile{ID: strings.Repeat("1", 32), Name: "test", Type: "redis", Address: addr}}
			route := q.Route{ID: strings.Repeat("2", 32), TaskID: 1, Bucket: "photos", Binding: q.Binding{
				ConnectionID: conn.ID, Mode: q.Direct, Channel: stream, Group: "task", Consumer: "worker", Format: "webhook",
			}}
			m := &managedQueue{ctx: ctx, messages: make(chan q.Message)}
			in := q.Launch{Version: q.Protocol, ReportGaps: stream == "managed", Connection: conn, Route: route}
			var result q.Result
			if err := m.Open(in, &result); err != nil || !result.OK {
				t.Fatal("managed Redis unavailable", result, err)
			}
			if in.ReportGaps {
				var msg q.Message
				if err := m.Next(struct{}{}, &msg); err != nil || msg.Gap == nil || *msg.Gap != (q.QueueGap{Partition: -1, Offset: 4, Sequence: 2}) || len(msg.Body) != 0 {
					t.Fatal("missing gap notification", msg, err)
				}
				var ok bool
				if err := m.Settle(q.Receipt{Sequence: msg.Sequence, Success: true}, &ok); err != nil || !ok {
					t.Fatal("gap settlement failed", err)
				}
			}
			var next q.Message
			if err := m.Next(struct{}{}, &next); err != nil || next.Gap != nil || string(next.Body) != hint {
				t.Fatal("expected a normal notification", next, err)
			}
			if pending, err := r.XPending(ctx, stream, "task").Result(); err != nil || pending.Count != 1 || pending.Lower != "8000-0" {
				t.Fatal("settling the gap acknowledged a live notification", pending, err)
			}
		})
	}
}
