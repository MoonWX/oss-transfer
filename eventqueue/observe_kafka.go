package main

import (
	"context"
	"math"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/kversion"
)

type watermark struct{ low, high int64 }

// Topic discovery must never auto-create a missing DLQ. Read the low
// watermark too: uncommitted partitions start there, not at offset zero.
func kafkaWatermarks(ctx context.Context, c *kgo.Client, topic string) (map[int32]watermark, error) {
	metadata := kmsg.NewPtrMetadataRequest()
	metadata.AllowAutoTopicCreation = false
	metadata.Topics = []kmsg.MetadataRequestTopic{{Topic: &topic}}
	m, err := metadata.RequestWith(ctx, c)
	if err != nil || topicReady(m, topic) != nil {
		return nil, errUnconfirmed
	}
	parts := m.Topics[0].Partitions
	out := make(map[int32]watermark, len(parts))
	for _, which := range []int64{-2, -1} {
		query := kmsg.NewPtrListOffsetsRequest()
		t := kmsg.NewListOffsetsRequestTopic()
		t.Topic = topic
		for _, p := range parts {
			item := kmsg.NewListOffsetsRequestTopicPartition()
			item.Partition, item.Timestamp = p.Partition, which
			t.Partitions = append(t.Partitions, item)
		}
		query.Topics = []kmsg.ListOffsetsRequestTopic{t}
		resp, err := query.RequestWith(ctx, c)
		if err != nil {
			return nil, err
		}
		seen := make(map[int32]bool)
		for _, item := range resp.Topics {
			if item.Topic != topic {
				return nil, errUnconfirmed
			}
			for _, p := range item.Partitions {
				if p.ErrorCode != 0 || p.Offset < 0 || seen[p.Partition] {
					return nil, errUnconfirmed
				}
				seen[p.Partition] = true
				w := out[p.Partition]
				if which == -2 {
					w.low = p.Offset
				} else {
					w.high = p.Offset
					if w.high < w.low {
						return nil, errUnconfirmed
					}
				}
				out[p.Partition] = w
			}
		}
		for _, p := range parts {
			if !seen[p.Partition] {
				return nil, errUnconfirmed
			}
		}
		if len(seen) != len(parts) {
			return nil, errUnconfirmed
		}
	}
	return out, nil
}

func fetchGroup(ctx context.Context, c *kgo.Client, group, topic string, parts map[int32]watermark) (map[int32]int64, error) {
	partitions := make([]int32, 0, len(parts))
	for id := range parts {
		partitions = append(partitions, id)
	}
	req := kmsg.NewPtrOffsetFetchRequest()
	req.Group = group
	req.Topics = []kmsg.OffsetFetchRequestTopic{{Topic: topic, Partitions: partitions}}
	g := kmsg.NewOffsetFetchRequestGroup()
	g.Group = group
	g.Topics = []kmsg.OffsetFetchRequestGroupTopic{{Topic: topic, Partitions: partitions}}
	req.Groups = []kmsg.OffsetFetchRequestGroup{g}
	r, err := req.RequestWith(ctx, c)
	if err != nil || r.ErrorCode != 0 {
		return nil, errUnconfirmed
	}
	out := make(map[int32]int64, len(parts))
	add := func(name string, id int32, offset int64, code int16) bool {
		_, seen := out[id]
		_, known := parts[id]
		if name != topic || seen || !known || code != 0 || offset < -1 {
			return false
		}
		out[id] = offset
		return true
	}
	if len(r.Groups) > 0 {
		for _, groupResult := range r.Groups {
			if groupResult.Group != group || groupResult.ErrorCode != 0 {
				return nil, errUnconfirmed
			}
			for _, t := range groupResult.Topics {
				for _, p := range t.Partitions {
					if !add(t.Topic, p.Partition, p.Offset, p.ErrorCode) {
						return nil, errUnconfirmed
					}
				}
			}
		}
	} else {
		for _, t := range r.Topics {
			for _, p := range t.Partitions {
				if !add(t.Topic, p.Partition, p.Offset, p.ErrorCode) {
					return nil, errUnconfirmed
				}
			}
		}
	}
	if len(out) != len(parts) {
		return nil, errUnconfirmed
	}
	return out, nil
}

// Reject partial, truncated or inconsistent snapshots. An unavailable
// metric is different from an observed empty queue.
func kafkaLag(parts map[int32]watermark, offsets map[int32]int64) (q.QueueSample, bool) {
	var end, committed int64
	if len(parts) == 0 || len(offsets) != len(parts) {
		return q.QueueSample{}, false
	}
	for id, w := range parts {
		cursor, ok := offsets[id]
		if cursor == -1 {
			cursor = w.low
		}
		if !ok || w.low < 0 || cursor < w.low || cursor > w.high || end > math.MaxInt64-w.high {
			return q.QueueSample{}, false
		}
		end += w.high
		committed += cursor
	}
	return q.QueueSample{Lag: end - committed, End: &end, Committed: &committed}, true
}

func kafkaObserver(base []kgo.Opt, topic string) queueObserver {
	return func(ctx context.Context, grants []q.Grant, dlq string) map[string]q.QueueSample {
		client, err := kgo.NewClient(append(base, kgo.MinVersions(kversion.V0_11_0()))...)
		if err != nil {
			return nil
		}
		defer client.Close()
		marks, err := kafkaWatermarks(ctx, client, topic)
		if err != nil {
			return nil
		}
		result := make(map[string]q.QueueSample)
		for _, a := range grants {
			if a.Group == "" || ctx.Err() != nil {
				continue
			}
			offsets, e := fetchGroup(ctx, client, a.Group, topic, marks)
			if e != nil {
				continue
			}
			if point, ok := kafkaLag(marks, offsets); ok {
				result[a.Route] = point
			}
		}
		if len(result) > 0 && dlq != "" && validTopic(dlq) {
			if marks, e := kafkaWatermarks(ctx, client, dlq); e == nil {
				cursors := make(map[int32]int64)
				for k, v := range marks {
					cursors[k] = v.low
				}
				if total, ok := kafkaLag(marks, cursors); ok {
					for id, sample := range result {
						sample.Quarantine = &total.Lag
						result[id] = sample
					}
				}
			}
		}
		return result
	}
}
