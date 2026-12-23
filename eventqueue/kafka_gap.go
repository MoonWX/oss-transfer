package main

import (
	"context"
	"sync"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// Kafka can reset an expired group offset to the beginning of the retained
// log without surfacing an error. Only compare the actual committed *next*
// offset with the broker's log start. Record numbers may legitimately skip
// due to compacted keys, transactions, or control records.
type kafkaGapWatch struct {
	topic, group string
	report       gapReporter

	mu       sync.Mutex
	wake     context.CancelFunc
	checked  map[int32]int64 // last log start checked in the current assignment
	pending  map[int32]int64 // highest unacknowledged loss per partition
	reported map[int32]int64
	retryAt  time.Time
	attempt  int
	nextSlow time.Time
}

func newKafkaGapWatch(topic, group string, report gapReporter) *kafkaGapWatch {
	if report == nil {
		return nil
	}
	return &kafkaGapWatch{topic: topic, group: group, report: report,
		checked: make(map[int32]int64), pending: make(map[int32]int64), reported: make(map[int32]int64)}
}

func (w *kafkaGapWatch) arm(ctx context.Context) context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	var poll context.Context
	if w.retryAt.IsZero() {
		poll, w.wake = context.WithCancel(ctx)
	} else {
		poll, w.wake = context.WithDeadline(ctx, w.retryAt)
	}
	return poll
}

func (w *kafkaGapWatch) stop() {
	w.mu.Lock()
	w.wake()
	w.wake = nil
	w.retryAt = time.Time{}
	w.mu.Unlock()
}

// Only interrupt a waiting poll on a failed lookup or after a long
// delivery stall. A healthy idle consumer has no timer or probe loop.
func (w *kafkaGapWatch) schedule(attempt int, slow bool) {
	delays := [...]time.Duration{2 * time.Second, 15 * time.Second}
	if attempt >= len(delays) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	at := time.Now().Add(delays[attempt])
	if slow && at.Before(w.nextSlow) {
		at = w.nextSlow
	}
	if w.wake == nil || !w.retryAt.IsZero() && !at.Before(w.retryAt) {
		return
	}
	if slow {
		w.nextSlow = at.Add(time.Minute)
	}
	w.retryAt, w.attempt = at, attempt
	w.wake() // re-arm the poll with the new deadline
}

// PollRecords is blocking rebalances here. Read a fresh snapshot so a
// delayed retry cannot use a revoked partition or a stale pre-stall commit.
func (w *kafkaGapWatch) recheck(ctx context.Context, c kmsg.Requestor, committed func() map[string]map[int32]kgo.EpochOffset) {
	w.mu.Lock()
	if w.retryAt.IsZero() || time.Now().Before(w.retryAt) {
		w.mu.Unlock()
		return
	}
	attempt := w.attempt
	w.retryAt = time.Time{}
	w.mu.Unlock()
	if !w.probe(ctx, c, committed()[w.topic]) && ctx.Err() == nil {
		w.schedule(attempt+1, false)
	}
}

// Probe only assigned partitions with a real commit. A completely trimmed
// log may never produce a record to wake PollRecords. Bound the extra
// ListOffsets request and keep checking normal fetch metadata on failure.
func (w *kafkaGapWatch) assigned(ctx context.Context, c kmsg.Requestor, r *kmsg.OffsetFetchResponse) {
	w.mu.Lock()
	clear(w.checked)
	w.mu.Unlock()
	// franz-go normalizes older OffsetFetch versions into Groups, too.
	if r == nil || r.ErrorCode != 0 || len(r.Groups) != 1 {
		return
	}
	g := r.Groups[0]
	if g.Group != w.group || g.ErrorCode != 0 || len(g.Topics) != 1 || g.Topics[0].Topic != w.topic {
		return
	}
	commits := make(map[int32]kgo.EpochOffset)
	for _, p := range g.Topics[0].Partitions {
		if _, duplicate := commits[p.Partition]; duplicate {
			return
		}
		if p.ErrorCode != 0 {
			p.Offset = -1
		}
		commits[p.Partition] = kgo.EpochOffset{Offset: p.Offset}
	}
	// A cooperative rebalance can cancel this callback while retaining
	// some partitions. The delayed lookup uses the new ownership snapshot.
	if !w.probe(ctx, c, commits) {
		w.schedule(0, false)
	}
}

func (w *kafkaGapWatch) probe(ctx context.Context, c kmsg.Requestor, commits map[int32]kgo.EpochOffset) bool {
	t := kmsg.NewListOffsetsRequestTopic()
	t.Topic = w.topic
	for id, off := range commits {
		if id < 0 || off.Offset < 0 {
			continue
		}
		item := kmsg.NewListOffsetsRequestTopicPartition()
		item.Partition, item.Timestamp = id, -2
		t.Partitions = append(t.Partitions, item)
	}
	if len(t.Partitions) == 0 {
		return true
	}
	query := kmsg.NewPtrListOffsetsRequest()
	query.Topics = []kmsg.ListOffsetsRequestTopic{t}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	resp, err := query.RequestWith(ctx, c)
	if err != nil || resp == nil || resp.Version < 1 || len(resp.Topics) != 1 || resp.Topics[0].Topic != w.topic {
		return false
	}
	lows := make(map[int32]int64)
	for _, p := range resp.Topics[0].Partitions {
		if off, known := commits[p.Partition]; !known || off.Offset < 0 || p.Partition < 0 {
			continue
		}
		if _, duplicate := lows[p.Partition]; duplicate || p.ErrorCode != 0 {
			lows[p.Partition] = -1
			continue
		}
		lows[p.Partition] = p.Offset
	}
	complete := len(lows) == len(t.Partitions)
	for id, low := range lows {
		if low < 0 {
			complete = false
			continue
		}
		w.check(id, commits[id].Offset, low)
	}
	return complete
}

// CommittedOffsets copies the entire group. Avoid that on the hot path
// unless a partition's log start advances or ownership changes.
func (w *kafkaGapWatch) inspect(fetch kgo.Fetches, committed func() map[string]map[int32]kgo.EpochOffset) {
	var snapshot map[string]map[int32]kgo.EpochOffset
	var loaded bool
	fetch.EachPartition(func(p kgo.FetchTopicPartition) {
		if p.Topic != w.topic || p.Partition < 0 || p.Err != nil || p.LogStartOffset <= 0 {
			return
		}
		w.mu.Lock()
		stale := p.LogStartOffset <= w.checked[p.Partition]
		w.mu.Unlock()
		if stale {
			return
		}
		if !loaded {
			snapshot = committed()
			loaded = true
		}
		off, ok := snapshot[w.topic][p.Partition]
		if !ok {
			off.Offset = -1
		}
		w.check(p.Partition, off.Offset, p.LogStartOffset)
	})
}

// Never call the Master inside a group callback. Cancel only the current
// poll so the normal single delivery loop can serialize reports and data.
func (w *kafkaGapWatch) check(id int32, commit, low int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.checked[id] = max(w.checked[id], low)
	if commit < 0 || low <= commit || low <= w.reported[id] || low <= w.pending[id] {
		return
	}
	w.pending[id] = low
	if w.wake != nil {
		w.wake()
	}
}

func (w *kafkaGapWatch) flush(ctx context.Context) error {
	for {
		w.mu.Lock()
		var id int32
		var low int64
		for id, low = range w.pending {
			break
		}
		w.mu.Unlock()
		if low == 0 {
			return nil
		}
		if err := w.report(ctx, q.QueueGap{Partition: id, Offset: uint64(low)}); err != nil {
			return err
		}
		w.mu.Lock()
		w.reported[id] = low
		if w.pending[id] == low {
			delete(w.pending, id)
		}
		w.mu.Unlock()
	}
}
