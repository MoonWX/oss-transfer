package main

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/redis/go-redis/v9"
)

func redisLater(a, b q.QueueGap) bool {
	return a.Offset > b.Offset || a.Offset == b.Offset && a.Sequence > b.Sequence
}

func redisPosition(id string) (q.QueueGap, bool) {
	ms, seq, ok := strings.Cut(id, "-")
	offset, err1 := strconv.ParseUint(ms, 10, 64)
	sequence, err2 := strconv.ParseUint(seq, 10, 64)
	return q.QueueGap{Partition: -1, Offset: offset, Sequence: sequence}, ok && err1 == nil && err2 == nil
}

func redisDeletedPosition(ids []string) (q.QueueGap, error) {
	var latest q.QueueGap
	for _, id := range ids {
		pos, ok := redisPosition(id)
		if !ok || pos.Offset == 0 && pos.Sequence == 0 {
			return q.QueueGap{}, errMalformed
		}
		if redisLater(pos, latest) {
			latest = pos
		}
	}
	if len(ids) == 0 {
		return q.QueueGap{}, errMalformed
	}
	return latest, nil
}

const (
	redisSweepInterval = 15 * time.Second
	redisClaimBatch    = 4
)

type redisGapProbe struct {
	lastRead, retryAt time.Time
	disabled          bool
	cursor, position  string
	removed           int64
}

// XINFO STREAM also returns the first and last payloads. Only probe on
// reconnect or a real stall, never at every sweep of a healthy consumer.
func (p *redisGapProbe) due(now time.Time) bool {
	stalled := now.Sub(p.lastRead) >= redisSweepInterval
	p.lastRead = now
	return stalled && !p.disabled && !now.Before(p.retryAt)
}

// Read the stream first so a concurrently advancing group can only make
// the evidence more conservative. Missing ACLs, old servers and timeouts
// must not block normal delivery.
func (p *redisGapProbe) unreadGap(ctx context.Context, c *redis.Client, stream, group, consumer string) string {
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	pipe := c.Pipeline()
	info := pipe.XInfoStream(ctx, stream)
	groups := pipe.XInfoGroups(ctx, stream)
	if _, err := pipe.Exec(ctx); err != nil {
		if redis.IsPermissionError(err) || redis.HasErrorPrefix(err, "unknown") || redis.HasErrorPrefix(err, "Unknown") {
			p.disabled = true
		} else {
			p.retryAt = time.Now().Add(time.Minute)
		}
		return ""
	}
	if info.Val() == nil || info.Val().MaxDeletedEntryID == "" {
		p.disabled = true
		return ""
	}
	for _, g := range groups.Val() {
		if g.Name != group {
			continue
		}
		s := info.Val()
		id := redisTrimmedPosition(s, g)
		if id == "" {
			return redisMissingPending(ctx, c, stream, g, consumer, s)
		}
		// Appending after a full trim changes the first retained ID,
		// not the loss. Keep the original position across a relay retry.
		removed := s.EntriesAdded - s.Length
		if p.cursor != g.LastDeliveredID || p.removed != removed {
			p.cursor, p.removed, p.position = g.LastDeliveredID, removed, id
		}
		return p.position
	}
	return ""
}

// XAUTOCLAIM clears deleted entries from other consumers' pending lists
// before the caller can report them. On reconnect or after a long stall,
// inspect one bounded page of pending IDs first. No payloads are fetched.
// The normal replay path already handles the current consumer's entries.
// A denied XPENDING or deletion racing this read still uses XAUTOCLAIM.
func redisMissingPending(ctx context.Context, c *redis.Client, stream string, g redis.XInfoGroup, consumer string, s *redis.XInfoStream) string {
	if g.Pending <= 0 || s.Length < 0 || s.EntriesAdded <= s.Length {
		return ""
	}
	end, ok := redisPosition(s.LastGeneratedID)
	if !ok {
		return ""
	}
	first, known := redisPosition(s.RecordedFirstEntryID)
	if s.Length > 0 && (!known || s.FirstEntry.ID != s.RecordedFirstEntryID || redisLater(first, end)) {
		return ""
	}
	// XAUTOCLAIM scans up to ten times its count in a single pass.
	rows, err := c.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: g.Name, Start: "-", End: "+", Count: 10 * redisClaimBatch}).Result()
	if err != nil {
		return ""
	}
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		if row.Consumer == consumer {
			continue
		}
		pos, ok := redisPosition(row.ID)
		if !ok || redisLater(pos, end) {
			continue
		}
		if s.Length == 0 || redisLater(first, pos) || row.ID == s.MaxDeletedEntryID {
			return row.ID
		}
	}
	return ""
}

func redisTrimmedPosition(s *redis.XInfoStream, g redis.XInfoGroup) string {
	if s == nil || s.Length < 0 || s.EntriesAdded <= s.Length {
		return ""
	}
	cursor, ok := redisPosition(g.LastDeliveredID)
	if !ok || cursor.Offset == 0 && cursor.Sequence == 0 {
		return ""
	}
	end, ok := redisPosition(s.LastGeneratedID)
	if !ok || !redisLater(end, cursor) {
		return ""
	}
	deleted, ok := redisPosition(s.MaxDeletedEntryID)
	if !ok || redisLater(deleted, end) {
		return ""
	}
	if s.Length == 0 {
		return s.LastGeneratedID
	}
	var evidence string
	if redisLater(deleted, cursor) {
		evidence = s.MaxDeletedEntryID
	}
	// XTRIM can discard a prefix without increasing max-deleted-entry-id.
	// Only a known logical read count smaller than the discarded count
	// proves an unread deletion. A gap between sparse IDs proves nothing.
	if g.EntriesRead <= 0 || s.EntriesAdded-s.Length <= g.EntriesRead ||
		g.Lag != s.Length || s.FirstEntry.ID != s.RecordedFirstEntryID {
		return evidence
	}
	first, ok := redisPosition(s.FirstEntry.ID)
	if !ok || redisLater(first, end) || !redisLater(first, cursor) {
		return evidence
	}
	// Advance with the trimmed prefix even if the reader stayed put.
	// The first retained entry can still be lost later, so never mark it.
	if first.Sequence == 0 {
		first.Offset--
		first.Sequence = math.MaxUint64
	} else {
		first.Sequence--
	}
	if !redisLater(first, cursor) || !redisLater(first, deleted) {
		return evidence
	}
	return strconv.FormatUint(first.Offset, 10) + "-" + strconv.FormatUint(first.Sequence, 10)
}
