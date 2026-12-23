package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

func kafkaTestRecords(partitions ...int32) []*kgo.Record {
	rows := make([]*kgo.Record, len(partitions))
	for i, p := range partitions {
		rows[i] = &kgo.Record{Topic: "objects", Partition: p, Offset: 2*int64(i) + 8, Value: []byte{byte(i)}}
	}
	return rows
}

func TestKafkaCommitsBoundedByPollAndDurableReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sizes []int
		var committed []*kgo.Record
		accepted := 0
		k := kafkaCommits{topic: "objects", seen: map[int32]bool{}, commit: func(ctx context.Context, rs ...*kgo.Record) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("unbounded commit")
			}
			if len(committed)+len(rs) != accepted {
				t.Fatal("commit preceded delivery or skipped confirmed records")
			}
			sizes = append(sizes, len(rs))
			committed = append(committed, rs...)
			return nil
		}}
		accept := func(_ context.Context, b []byte) error { accepted++; return nil }
		first := kafkaTestRecords(0, 0, 1, 1, 0, 1)
		if err := k.deliver(t.Context(), first, accept); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(sizes, []int{1, 2, 3}) || !slices.Equal(first, committed) {
			t.Fatalf("first position per partition or sparse offsets lost: %v", sizes)
		}
		sizes = nil
		committed = nil
		accepted = 0
		rows := kafkaTestRecords(make([]int32, 2*kafkaPollLimit+1)...)
		if err := k.deliver(t.Context(), rows, accept); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(sizes, []int{kafkaPollLimit, kafkaPollLimit, 1}) || !slices.Equal(rows, committed) {
			t.Fatalf("unexpected commit boundaries %v", sizes)
		}
		begin := time.Now()
		if err := k.deliver(t.Context(), kafkaTestRecords(2), accept); err != nil {
			t.Fatal(err)
		}
		if time.Since(begin) != 0 || len(sizes) != 4 || sizes[3] != 1 {
			t.Fatal("single record waited for another poll")
		}
	})
}

func TestKafkaCommitsOnlyConfirmedPrefixOnFailure(t *testing.T) {
	// Exercise every cut across a poll split between multiple partitions.
	for _, reason := range []error{errDelivery, errQuarantine, errMalformed} {
		for cut := 0; cut < kafkaPollLimit; cut++ {
			rows := kafkaTestRecords(0, 1, 2, 0, 2, 2, 1, 0, 1, 0, 0, 2, 0, 2, 1, 2)
			var committed []*kgo.Record
			calls := 0
			k := kafkaCommits{topic: "objects", seen: map[int32]bool{}, commit: func(_ context.Context, rs ...*kgo.Record) error {
				committed = append(committed, rs...)
				return nil
			}}
			wantCalls := cut + 1
			if reason == errMalformed {
				rows[cut].Topic = "foreign"
				wantCalls = cut
			}
			err := k.deliver(t.Context(), rows, func(_ context.Context, b []byte) error {
				calls++
				if int(b[0]) == cut {
					return reason
				}
				return nil
			})
			if !errors.Is(err, reason) || calls != wantCalls || !slices.Equal(committed, rows[:cut]) {
				t.Fatalf("failure %v at %d: sent %d committed %d err %v", reason, cut, calls, len(committed), err)
			}
		}
	}
}

func TestKafkaCommitTimeoutAndCancellationStopThePoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rows := kafkaTestRecords(0, 0, 0, 0)
		calls, commits := 0, 0
		k := kafkaCommits{topic: "objects", seen: map[int32]bool{0: true}, commit: func(ctx context.Context, rs ...*kgo.Record) error {
			commits++
			if !slices.Equal(rs, rows[:2]) {
				t.Fatal("wrong prefix on slow handoff")
			}
			<-ctx.Done()
			return ctx.Err()
		}}
		err := k.deliver(t.Context(), rows, func(_ context.Context, b []byte) error {
			calls++
			if calls == 2 {
				time.Sleep(51 * time.Millisecond)
			}
			return nil
		})
		if !errors.Is(err, context.DeadlineExceeded) || calls != 2 || commits != 1 {
			t.Fatalf("continued after an ambiguous commit: calls %d commits %d err %v", calls, commits, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls = 0
		err = k.deliver(ctx, rows, func(context.Context, []byte) error {
			calls++
			if calls == 2 {
				cancel()
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) || calls != 2 || commits != 1 {
			t.Fatal("committed or delivered after shutdown")
		}
	})
}
