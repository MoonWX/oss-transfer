package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type gapProbe func(context.Context, kmsg.Request) (kmsg.Response, error)

func (p gapProbe) Request(ctx context.Context, r kmsg.Request) (kmsg.Response, error) {
	return p(ctx, r)
}

func assignedOffsets(parts ...kmsg.OffsetFetchResponseGroupTopicPartition) *kmsg.OffsetFetchResponse {
	t := kmsg.OffsetFetchResponseGroupTopic{Topic: "objects", Partitions: parts}
	g := kmsg.OffsetFetchResponseGroup{Group: "transfer", Topics: []kmsg.OffsetFetchResponseGroupTopic{t}}
	return &kmsg.OffsetFetchResponse{Groups: []kmsg.OffsetFetchResponseGroup{g}}
}

func TestKafkaGapAssignmentProbe(t *testing.T) {
	ctx := context.Background()
	var reports []q.QueueGap
	w := newKafkaGapWatch("objects", "transfer", func(_ context.Context, gap q.QueueGap) error {
		reports = append(reports, gap)
		return nil
	})
	poll := w.arm(ctx)
	defer w.stop()
	calls := 0
	probe := gapProbe(func(ctx context.Context, req kmsg.Request) (kmsg.Response, error) {
		calls++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Second {
			t.Fatal("unbounded probe")
		}
		r, ok := req.(*kmsg.ListOffsetsRequest)
		if !ok || len(r.Topics) != 1 || r.Topics[0].Topic != "objects" || len(r.Topics[0].Partitions) != 5 {
			t.Fatalf("unexpected probe %+v", req)
		}
		seen := make(map[int32]bool)
		for _, p := range r.Topics[0].Partitions {
			if p.Partition < 0 || p.Partition > 4 || seen[p.Partition] || p.Timestamp != -2 || p.CurrentLeaderEpoch != -1 {
				t.Fatalf("unexpected offset query %+v", p)
			}
			seen[p.Partition] = true
		}
		parts := []kmsg.ListOffsetsResponseTopicPartition{
			{Partition: 0, Offset: 7}, // committed at offset zero
			{Partition: 1, Offset: 7}, // caught up
			{Partition: 2, Offset: 10, ErrorCode: 1},
			{Partition: 3, Offset: -1},
			{Partition: 4, Offset: 20}, {Partition: 4, Offset: 21}, // ambiguous
			{Partition: 5, Offset: 10},  // never committed
			{Partition: 6, Offset: 10},  // fetch error
			{Partition: 17, Offset: 10}, // unassigned
		}
		return &kmsg.ListOffsetsResponse{Version: 2, Topics: []kmsg.ListOffsetsResponseTopic{{Topic: "objects", Partitions: parts}}}, nil
	})
	type part = kmsg.OffsetFetchResponseGroupTopicPartition
	w.assigned(ctx, probe, assignedOffsets(part{Partition: 5, Offset: -1}))
	w.assigned(ctx, probe, assignedOffsets(part{Partition: 6, Offset: 1, ErrorCode: 1}))
	w.assigned(ctx, probe, assignedOffsets(part{Partition: 0, Offset: 0}, part{Partition: 0, Offset: 1}))
	foreign := assignedOffsets(part{Partition: 0, Offset: 1})
	foreign.Groups[0].Group = "someone-else"
	w.assigned(ctx, probe, foreign)
	if calls != 0 || poll.Err() != nil {
		t.Fatalf("invalid assignment triggered %d requests or wake-up", calls)
	}
	r := assignedOffsets(part{Partition: 0, Offset: 0}, part{Partition: 1, Offset: 7}, part{Partition: 2, Offset: 5},
		part{Partition: 3, Offset: 2}, part{Partition: 4, Offset: 12}, part{Partition: 5, Offset: -1}, part{Partition: 6, Offset: 1, ErrorCode: 1})
	w.assigned(ctx, probe, r)
	if calls != 1 || poll.Err() != context.Canceled || len(reports) != 0 {
		t.Fatalf("callback performed a hand-off or failed to wake empty poll: calls=%d, canceled=%v, reports=%v", calls, poll.Err(), reports)
	}
	poll = w.arm(ctx)
	if err := w.flush(ctx); err != nil || !reflect.DeepEqual(reports, []q.QueueGap{{Partition: 0, Offset: 7}}) {
		t.Fatalf("reports=%v, err=%v", reports, err)
	}
	w.assigned(ctx, probe, r)
	if poll.Err() != nil {
		t.Fatal("rebalance repeated an accepted gap")
	}
}

func TestKafkaGapRuntimeAfterUnavailableProbe(t *testing.T) {
	ctx := context.Background()
	var reports []q.QueueGap
	w := newKafkaGapWatch("objects", "transfer", func(_ context.Context, g q.QueueGap) error {
		reports = append(reports, g)
		return nil
	})
	poll := w.arm(ctx)
	defer w.stop()
	probe := gapProbe(func(context.Context, kmsg.Request) (kmsg.Response, error) { return nil, context.DeadlineExceeded })
	w.assigned(ctx, probe, assignedOffsets(kmsg.OffsetFetchResponseGroupTopicPartition{Partition: 0, Offset: 10}))
	if poll.Err() != context.Canceled || len(reports) != 0 {
		t.Fatal("failed probe must schedule a retry without reporting loss")
	}
	poll = w.arm(ctx)
	reads := 0
	commits := func() map[string]map[int32]kgo.EpochOffset {
		reads++
		return map[string]map[int32]kgo.EpochOffset{"objects": {0: {Offset: 10}, 2: {Offset: -1}}}
	}
	parts := []kgo.FetchPartition{
		{Partition: 0, LogStartOffset: 10, Records: []*kgo.Record{{Offset: 1000}}}, // record number alone cannot prove loss
		{Partition: 1, LogStartOffset: 20},                                         // absent
		{Partition: 2, LogStartOffset: 10},                                         // not committed
		{Partition: 3, LogStartOffset: 50, Err: errMalformed},
	}
	fetch := kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "objects", Partitions: parts}}}}
	for range 100 {
		w.inspect(fetch, commits)
	}
	if reads != 1 || poll.Err() != nil {
		t.Fatalf("stable watermarks: snapshots=%d, wake=%v", reads, poll.Err())
	}
	parts[0].LogStartOffset = 11
	w.inspect(fetch, commits)
	if reads != 2 || poll.Err() != context.Canceled {
		t.Fatalf("trimmed log: snapshots=%d, wake=%v", reads, poll.Err())
	}
	if err := w.flush(ctx); err != nil || !reflect.DeepEqual(reports, []q.QueueGap{{Partition: 0, Offset: 11}}) {
		t.Fatalf("reports=%v, err=%v", reports, err)
	}
}

func TestKafkaGapFailedReceiptAndConcurrentTrim(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	rejected := errors.New("cannot persist")
	var reports []q.QueueGap
	var w *kafkaGapWatch
	w = newKafkaGapWatch("objects", "transfer", func(ctx context.Context, g q.QueueGap) error {
		reports = append(reports, g)
		switch len(reports) {
		case 1:
			return rejected
		case 2:
			// No lock or rebalance callback may wait on the Master receipt.
			done := make(chan struct{})
			go func() { w.check(5, 9, 15); close(done) }()
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	w.check(5, 9, 12)
	if err := w.flush(ctx); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if err := w.flush(ctx); err != nil {
		t.Fatal(err)
	}
	want := []q.QueueGap{{Partition: 5, Offset: 12}, {Partition: 5, Offset: 12}, {Partition: 5, Offset: 15}}
	if !reflect.DeepEqual(reports, want) {
		t.Fatalf("lost retry or concurrent report: %+v", reports)
	}
}

func TestKafkaGapRecheckUsesCurrentAssignment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		var reports []q.QueueGap
		w := newKafkaGapWatch("objects", "transfer", func(_ context.Context, g q.QueueGap) error {
			reports = append(reports, g)
			return nil
		})
		poll := w.arm(ctx)
		defer w.stop()
		calls := 0
		probe := gapProbe(func(ctx context.Context, r kmsg.Request) (kmsg.Response, error) {
			calls++
			if calls == 1 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			parts := r.(*kmsg.ListOffsetsRequest).Topics[0].Partitions
			if len(parts) != 2 || parts[0].Partition+parts[1].Partition != 3 {
				t.Fatalf("queried stale assignment: %+v", parts)
			}
			low := []kmsg.ListOffsetsResponseTopicPartition{
				{Partition: 0, Offset: 20}, // revoked
				{Partition: 1, Offset: 14}, // committed since the failed request
				{Partition: 2, Offset: 4},  // newly assigned
			}
			return &kmsg.ListOffsetsResponse{Version: 2, Topics: []kmsg.ListOffsetsResponseTopic{{Topic: "objects", Partitions: low}}}, nil
		})
		type part = kmsg.OffsetFetchResponseGroupTopicPartition
		w.assigned(ctx, probe, assignedOffsets(part{Partition: 0, Offset: 1}, part{Partition: 1, Offset: 1}))
		if poll.Err() != context.Canceled || len(reports) != 0 {
			t.Fatalf("retry was not scheduled: %v %+v", poll.Err(), reports)
		}
		snapshots := 0
		current := func() map[string]map[int32]kgo.EpochOffset {
			snapshots++
			return map[string]map[int32]kgo.EpochOffset{"objects": {1: {Offset: 14}, 2: {Offset: 1}}}
		}
		w.recheck(ctx, probe, current)
		poll = w.arm(ctx)
		<-poll.Done()
		if poll.Err() != context.DeadlineExceeded || snapshots != 0 {
			t.Fatal("probe ran before the retry deadline")
		}
		w.recheck(ctx, probe, current)
		poll = w.arm(ctx)
		if err := w.flush(ctx); err != nil || calls != 2 || snapshots != 1 || !reflect.DeepEqual(reports, []q.QueueGap{{Partition: 2, Offset: 4}}) {
			t.Fatalf("after rebalance: calls=%d snapshots=%d reports=%v err=%v", calls, snapshots, reports, err)
		}
		if _, ok := poll.Deadline(); ok {
			t.Fatal("healthy idle poll kept a timer")
		}
	})
}

func TestKafkaGapBoundedRechecksAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := newKafkaGapWatch("objects", "transfer", func(context.Context, q.QueueGap) error {
			t.Fatal("unavailable probe reported loss")
			return nil
		})
		w.arm(ctx)
		defer w.stop()
		current := func() map[string]map[int32]kgo.EpochOffset {
			return map[string]map[int32]kgo.EpochOffset{"objects": {0: {Offset: 1}}}
		}
		calls := 0
		probe := gapProbe(func(ctx context.Context, _ kmsg.Request) (kmsg.Response, error) {
			calls++
			return nil, context.DeadlineExceeded
		})
		w.assigned(ctx, probe, assignedOffsets(kmsg.OffsetFetchResponseGroupTopicPartition{Partition: 0, Offset: 1}))
		for _, d := range []time.Duration{2 * time.Second, 15 * time.Second} {
			poll := w.arm(ctx)
			start := time.Now()
			<-poll.Done()
			if time.Since(start) != d {
				t.Fatal("unexpected retry interval")
			}
			w.recheck(ctx, probe, current)
		}
		if _, ok := w.arm(ctx).Deadline(); ok || calls != 3 {
			t.Fatalf("permanent error left a probe loop: %d calls", calls)
		}
		// Repeated slow messages may request a trailing check, never a
		// continuous probe loop. The next request is canceled on shutdown.
		w.schedule(0, true)
		poll := w.arm(ctx)
		<-poll.Done()
		start := time.Now()
		w.recheck(ctx, probe, func() map[string]map[int32]kgo.EpochOffset { return nil })
		w.arm(ctx)
		w.schedule(0, true)
		poll = w.arm(ctx)
		<-poll.Done()
		if time.Since(start) < time.Minute || calls != 3 {
			t.Fatal("slow consumer probes were not throttled")
		}
		done := make(chan struct{})
		go func() {
			w.recheck(ctx, gapProbe(func(probe context.Context, _ kmsg.Request) (kmsg.Response, error) {
				<-probe.Done()
				return nil, probe.Err()
			}), current)
			close(done)
		}()
		synctest.Wait()
		stopped := time.Now()
		cancel()
		<-done
		if !time.Now().Equal(stopped) || !w.retryAt.IsZero() {
			t.Fatal("shutdown blocked on a probe or left another retry")
		}
	})
}
