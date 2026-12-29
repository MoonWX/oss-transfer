package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/redis/go-redis/v9"
)

func init() { drivers["redis"] = redisDriver }

type redisSettings struct {
	options
	URL            string `json:"url"`
	Username       string `json:"username"`
	PasswordEnv    string `json:"passwordEnv"`
	Stream         string `json:"stream"`
	Group          string `json:"group"`
	Consumer       string `json:"consumer"`
	Field          string `json:"field"`
	DeleteAfterAck bool   `json:"deleteAfterAck,omitempty"`
}

// One consumer serializes delivery, but a different consumer can claim a
// pending ID during a reconnect. A later XACK for B cannot settle A.
type redisConsumerHealth struct {
	consumerHealth
	failedID     string
	checkPending bool
	retryAt      time.Time
}

func (h *redisConsumerHealth) failed(id string, accepted bool, err error) {
	if h.changes == nil {
		return
	}
	var serverError redis.Error
	// A transport failure after the handoff can lose the reply to a
	// successful XACK or XACKDEL. A rejection is not such a reply.
	unknown := accepted && !errors.Is(err, errUnconfirmed) && !errors.As(err, &serverError)
	if h.unsettled && h.failedID != id {
		// Multiple failures: bound memory and require an empty group.
		h.failedID = ""
		h.checkPending = h.checkPending && unknown
	} else {
		h.failedID, h.checkPending = id, unknown
	}
	h.unsettled = true
}

// Called after a confirmed ACK or a successful idle read. This is advisory:
// it never acknowledges, deletes or claims a record, or advances the cursor.
func (h *redisConsumerHealth) progress(ctx context.Context, c redis.StreamCmdable, o *redisSettings, acked string) {
	if h.changes == nil || ctx.Err() != nil {
		return
	}
	if !h.unsettled {
		h.report(true)
		return
	}
	if acked == "" || h.failedID != acked {
		if acked != "" && h.failedID == "" {
			h.checkPending = true
		}
		if !h.checkPending || time.Now().Before(h.retryAt) {
			return
		}
		// A single bounded lookup includes claims by other consumers.
		// Lack of permission must not block delivery or clear the warning.
		query, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		rows, err := c.XPendingExt(query, &redis.XPendingExtArgs{Stream: o.Stream, Group: o.Group, Start: "-", End: "+", Count: 1}).Result()
		cancel()
		if err != nil || len(rows) != 0 || ctx.Err() != nil {
			h.retryAt = time.Now().Add(2 * time.Second)
			return
		}
	}
	h.failedID, h.checkPending, h.retryAt = "", false, time.Time{}
	h.settled()
}

func redisDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o redisSettings
	if !strict(raw, &o) || o.Stream == "" || read && (o.Group == "" || o.Consumer == "") {
		return driver{}, errSettings
	}
	u, err := endpoint(o.URL, "rediss", "redis")
	if err != nil || u.Path != "" || u.Port() == "" {
		return driver{}, errSettings
	}
	pass, err := secret(o.PasswordEnv)
	if err != nil || o.Username != "" && pass == "" {
		return driver{}, errSettings
	}
	if o.Field == "" {
		o.Field = "body"
	}
	client := func() *redis.Client {
		opts := &redis.Options{Addr: u.Host, Username: o.Username, Password: pass, ContextTimeoutEnabled: true, MaxRetries: -1, DialTimeout: 5 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 5 * time.Second}
		if u.Scheme == "rediss" {
			opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
		}
		return redis.NewClient(opts)
	}
	var report gapReporter
	var probe redisGapProbe
	// The relay runs one consumer at a time. XAUTOCLAIM already removed
	// its deleted IDs from Redis's PEL. Keep one unreported batch across relay
	// reconnects. A process loss in this window still needs periodic repair.
	var unreported []string
	var health redisConsumerHealth
	return driver{identity: u.Host + "/" + o.Stream, groupCommits: true, consumer: &health.consumerHealth,
		watchGaps: func(fn gapReporter) { report = fn },
		observe: func(ctx context.Context, grants []q.Grant, dlq string) map[string]q.QueueSample {
			c := client()
			defer c.Close()
			rows, err := c.XInfoGroups(ctx, o.Stream).Result()
			if err != nil {
				return nil
			}
			var depth *int64
			if dlq != "" {
				if n, e := c.XLen(ctx, dlq).Result(); e == nil {
					depth = &n
				}
			}
			out := make(map[string]q.QueueSample)
			for _, a := range grants {
				for _, row := range rows {
					if row.Name == a.Group && row.Lag >= 0 && row.Pending >= 0 && row.Lag+row.Pending >= 0 {
						out[a.Route] = q.QueueSample{Lag: row.Lag + row.Pending, Quarantine: depth}
					}
				}
			}
			return out
		},
		probe: func(ctx context.Context) error { c := client(); defer c.Close(); return c.Ping(ctx).Err() },
		publish: func(ctx context.Context) (*sender, error) {
			c := client()
			// Fail before XADD on a server without AOF or WAITAOF support.
			counts, err := c.WaitAOF(ctx, 1, 0, time.Second).Result()
			if err != nil || len(counts) < 1 || counts[0] != 1 {
				_ = c.Close()
				return nil, errUnconfirmed
			}
			return &sender{close: func() { _ = c.Close() }, sendMany: func(ctx context.Context, records [][]byte) error {
				// A non-transactional pipeline pins all XADDs and their WAITAOF
				// to one connection. A write error fails the entire group.
				// Never trim the stream on publish: that can remove pending payloads.
				p := c.Pipeline()
				ids := make([]*redis.StringCmd, 0, len(records))
				for _, b := range records {
					ids = append(ids, p.XAdd(ctx, &redis.XAddArgs{Stream: o.Stream, Values: map[string]any{o.Field: b}}))
				}
				durable := redis.NewIntSliceCmd(ctx, "WAITAOF", 1, 0, 5000)
				if err := p.Process(ctx, durable); err != nil {
					return err
				}
				if _, err := p.Exec(ctx); err != nil {
					return err
				}
				n := durable.Val()
				for _, id := range ids {
					if id.Err() != nil || id.Val() == "" {
						return errUnconfirmed
					}
				}
				if len(n) < 1 || n[0] != 1 {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			var last q.QueueGap
			reportDeleted := func(ids ...string) error {
				if report == nil || len(ids) == 0 {
					return nil
				}
				unreported = ids
				gap, err := redisDeletedPosition(ids)
				if err != nil {
					return err
				}
				// The first reclaim sweep can return the same tombstones
				// as the pending replay, in smaller batches.
				if redisLater(gap, last) {
					if err := report(ctx, gap); err != nil {
						return err
					}
					last = gap
				}
				unreported = nil
				return nil
			}
			if err := reportDeleted(unreported...); err != nil {
				return err
			}
			c := client()
			defer c.Close()
			err := c.XGroupCreateMkStream(ctx, o.Stream, o.Group, "0").Err()
			if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP ") {
				return err
			}
			if err == nil {
				probe = redisGapProbe{lastRead: time.Now()}
			} else {
				probe.lastRead = time.Time{}
			}
			checkUnread := func() error {
				if lost := probe.unreadGap(ctx, c, o.Stream, o.Group, o.Consumer); lost != "" {
					return reportDeleted(lost)
				}
				return nil
			}
			if report != nil && probe.due(time.Now()) {
				if err := checkUnread(); err != nil {
					return err
				}
			}
			handle := func(m redis.XMessage) (err error) {
				accepted := false
				defer func() {
					if err != nil {
						health.failed(m.ID, accepted, err)
					} else {
						health.progress(ctx, c, &o, m.ID)
					}
				}()
				payload, ok := m.Values[o.Field].(string)
				if !ok {
					return errMalformed
				}
				if err := accept(ctx, []byte(payload)); err != nil {
					return err
				}
				accepted = true
				if o.DeleteAfterAck {
					// Redis 8.2+ performs the check against all groups and
					// deletion atomically. Never substitute XACK then XDEL.
					replies, err := c.XAckDel(ctx, o.Stream, o.Group, "ACKED", m.ID).Result()
					if err != nil {
						return err
					}
					if len(replies) != 1 || (replies[0] != int64(1) && replies[0] != int64(2)) {
						return errUnconfirmed
					}
					return nil
				}
				n, err := c.XAck(ctx, o.Stream, o.Group, m.ID).Result()
				if err != nil {
					return err
				}
				if n != 1 {
					return errUnconfirmed
				}
				return nil
			}
			// Replay this consumer's own pending entries immediately after a
			// reconnect. Periodically reclaim abandoned entries of other workers.
			pending := true
			after := "0"
			flushPending := func() error {
				if len(unreported) == 0 {
					return nil
				}
				slog.Error("pending stream entry has no payload; reconcile source", "missing", len(unreported))
				return reportDeleted(unreported...)
			}
			var nextSweep time.Time
			for ctx.Err() == nil {
				now := time.Now()
				if !pending && !now.Before(nextSweep) {
					cursor := "0-0"
					for {
						msgs, next, lost, err := c.XAutoClaimWithDeleted(ctx, &redis.XAutoClaimArgs{Stream: o.Stream, Group: o.Group, Consumer: o.Consumer, Start: cursor, MinIdle: time.Minute, Count: redisClaimBatch}).Result()
						if err != nil {
							return err
						}
						if len(lost) > 0 {
							slog.Error("stream trimmed before delivery; reconcile source", "missing", len(lost))
							if err := reportDeleted(lost...); err != nil {
								return err
							}
						}
						for _, m := range msgs {
							if err := handle(m); err != nil {
								return err
							}
						}
						if next == "0-0" {
							break
						}
						cursor = next
					}
					now = time.Now()
					nextSweep = now.Add(redisSweepInterval)
				}
				id, block := ">", 2*time.Second
				if pending {
					id, block = after, -1
				} else if report != nil && probe.due(now) {
					// Pending replay, reclamation, or a slow delivery may
					// have blocked us. Reading > can erase the evidence.
					if err := checkUnread(); err != nil {
						return err
					}
				}
				streams, err := c.XReadGroup(ctx, &redis.XReadGroupArgs{Group: o.Group, Consumer: o.Consumer, Streams: []string{o.Stream, id}, Count: 1, Block: block}).Result()
				if err != nil && err != redis.Nil {
					return err
				}
				if len(streams) == 0 || len(streams[0].Messages) == 0 {
					if err := flushPending(); err != nil {
						return err
					}
					if !pending {
						health.progress(ctx, c, &o, "")
					}
					pending = false
					continue
				}
				m := streams[0].Messages[0]
				if pending && len(m.Values) == 0 {
					// XREADGROUP returns the ID but no fields after XDEL or
					// trimming. Do not ACK or report a delivery. Advance only
					// this replay cursor and let XAUTOCLAIM remove tombstones.
					if report == nil {
						slog.Error("pending stream entry has no payload; reconcile source")
					} else {
						unreported = append(unreported, m.ID)
						if len(unreported) == 64 {
							if err := flushPending(); err != nil {
								return err
							}
						}
					}
					after = m.ID
					continue
				}
				if err := flushPending(); err != nil {
					return err
				}
				if err := handle(m); err != nil {
					return err
				}
			}
			return ctx.Err()
		},
	}, nil
}
