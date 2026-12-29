package main

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/redis/go-redis/v9"
)

type redisPendingProbe struct {
	redis.StreamCmdable
	calls int
	last  redis.XPendingExtArgs
	rows  []redis.XPendingExt
	err   error
}

func (s *redisPendingProbe) XPendingExt(ctx context.Context, a *redis.XPendingExtArgs) *redis.XPendingExtCmd {
	s.calls++
	s.last = *a
	cmd := redis.NewXPendingExtCmd(ctx)
	cmd.SetVal(s.rows)
	cmd.SetErr(s.err)
	return cmd
}

func TestRedisLostReplyKeepsClaimsAndChecksAgainWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		opt := &redisSettings{Stream: "events", Group: "task", Consumer: "worker"}
		c := &redisPendingProbe{rows: []redis.XPendingExt{{ID: "1-0", Consumer: "peer"}}}
		h := redisConsumerHealth{}
		h.changes = make(chan q.Availability, 1)
		h.failed("1-0", true, io.EOF)
		h.report(false)
		if (<-h.changes).Online {
			t.Fatal("lost acknowledgement marked successful")
		}
		h.progress(ctx, c, opt, "2-0") // B received while a peer holds A
		h.progress(ctx, c, opt, "")
		if c.last != (redis.XPendingExtArgs{Stream: "events", Group: "task", Start: "-", End: "+", Count: 1}) ||
			c.calls != 1 || len(h.changes) != 0 || !h.unsettled {
			t.Fatal("pending claim hidden or probed for every message", c.calls, c.last)
		}
		c.rows = nil
		c.err = errors.New("XPENDING not allowed")
		time.Sleep(2 * time.Second)
		h.progress(ctx, c, opt, "")
		if c.calls != 2 || len(h.changes) != 0 {
			t.Fatal("failed probe cleared warning")
		}
		c.err = nil
		time.Sleep(2 * time.Second)
		h.progress(ctx, c, opt, "")
		if c.calls != 3 || len(h.changes) != 1 || !(<-h.changes).Online || h.unsettled {
			t.Fatal("empty group after lost reply left consumer stuck")
		}
		time.Sleep(10 * time.Second)
		h.progress(ctx, c, opt, "3-0")
		h.progress(ctx, c, opt, "")
		if c.calls != 3 || len(h.changes) > 0 {
			t.Fatal("healthy reads must not poll group state")
		}
	})
}

func TestRedisReceiptRequiresAcceptedDelivery(t *testing.T) {
	ctx := t.Context()
	opt := &redisSettings{}
	for _, test := range []struct {
		accepted bool
		err      error
	}{
		{false, io.EOF}, {false, errMalformed}, {true, errUnconfirmed}, {true, redis.Nil},
	} {
		c := &redisPendingProbe{}
		h := redisConsumerHealth{}
		h.changes = make(chan q.Availability, 1)
		h.failed("1-0", test.accepted, test.err)
		h.report(false)
		h.progress(ctx, c, opt, "")
		h.progress(ctx, c, opt, "2-0")
		if c.calls != 0 || len(h.changes) != 1 || (<-h.changes).Online {
			t.Fatal("empty read or unrelated success masked a rejected delivery", test)
		}
		h.progress(ctx, c, opt, "1-0")
		if c.calls != 0 || len(h.changes) != 1 || !(<-h.changes).Online {
			t.Fatal("same ID confirmed on replay but not cleared", test)
		}
	}
}

func TestRedisOverlappingLostRepliesRequireGroupCheck(t *testing.T) {
	ctx := t.Context()
	c := &redisPendingProbe{rows: []redis.XPendingExt{{ID: "1-0"}}}
	h := redisConsumerHealth{}
	h.failed("1-0", true, io.EOF)
	h.progress(ctx, c, &redisSettings{}, "")
	if c.calls != 0 {
		t.Fatal("legacy protocol requested extra permissions")
	}
	h.changes = make(chan q.Availability, 1)
	h.failed("1-0", true, io.EOF)
	h.failed("2-0", true, io.EOF)
	h.progress(ctx, c, &redisSettings{}, "2-0")
	if c.calls != 1 || !h.unsettled || len(h.changes) > 0 {
		t.Fatal("first lost acknowledgement overwritten by second")
	}
}

// Exercise both wire commands with a private Redis. Discard a successful
// reply at the caller boundary, then let the next idle read verify the PEL.
func TestRedisConfirmedAckWithLostResponse(t *testing.T) {
	r, _ := startRedis(t, "yes")
	ctx := t.Context()
	for _, remove := range []bool{false, true} {
		opt := &redisSettings{Stream: "ack-recovery", Group: "task", Consumer: "worker", DeleteAfterAck: remove}
		if !remove {
			if err := r.XGroupCreateMkStream(ctx, opt.Stream, opt.Group, "0").Err(); err != nil {
				t.Fatal(err)
			}
		}
		id, err := r.XAdd(ctx, &redis.XAddArgs{Stream: opt.Stream, Values: map[string]any{"body": hint}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: opt.Group, Consumer: opt.Consumer, Streams: []string{opt.Stream, ">"}, Block: -1, Count: 1}).Err(); err != nil {
			t.Fatal(err)
		}
		if remove {
			res, err := r.XAckDel(ctx, opt.Stream, opt.Group, "ACKED", id).Result()
			if err != nil || len(res) != 1 || res[0] != int64(1) {
				t.Fatal(res, err)
			}
		} else if n, err := r.XAck(ctx, opt.Stream, opt.Group, id).Result(); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		h := redisConsumerHealth{}
		h.changes = make(chan q.Availability, 1)
		h.failed(id, true, io.EOF)
		h.report(false)
		h.progress(ctx, r, opt, "")
		if len(h.changes) != 1 || !(<-h.changes).Online || h.unsettled {
			t.Fatal("stale retry after server confirmed an empty group", remove)
		}
	}
}
