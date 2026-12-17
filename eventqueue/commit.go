package main

import (
	"context"
	"time"
)

type pendingWrite struct {
	ctx    context.Context
	body   []byte
	result chan error
}

// Bound the entire wait (including time behind another batch) so the
// proxy can retry on the other receiver while the sender is still waiting.
// Managed delivery and other backends keep their original confirmation window.
const kafkaReceiverAckTimeout = 3 * time.Second

func (s *service) kafkaReceiver() bool {
	return s.receiver != nil && s.driver.name == "kafka"
}

func (s *service) enqueue(ctx context.Context, body []byte) error {
	if s.commits == nil {
		return s.producer.write(ctx, body)
	}
	timeout := 12 * time.Second
	if s.kafkaReceiver() {
		timeout = kafkaReceiverAckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req := pendingWrite{ctx, body, make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.commits <- req:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-req.result:
		return err
	}
}

// Send the first record immediately. While a disk flush is in progress,
// callers already admitted to ingress can share the next flush. Keep one
// record per notification and never settle a partial group on error.
func (s *service) commitLoop(ctx context.Context) {
	for ctx.Err() == nil {
		var first pendingWrite
		select {
		case <-ctx.Done():
			return
		case first = <-s.commits:
		}
		requests := []pendingWrite{first}
		for range len(s.commits) {
			requests = append(requests, <-s.commits)
		}
		records := make([][]byte, 0, len(requests))
		var latest time.Time
		for _, r := range requests {
			if r.ctx.Err() == nil {
				records = append(records, r.body)
				if s.kafkaReceiver() {
					if due, ok := r.ctx.Deadline(); ok && due.After(latest) {
						latest = due
					}
				}
			}
		}
		if len(records) == 0 {
			continue
		}
		// Do not start a new full timeout for a group that has already
		// queued. A late Kafka acknowledgement can still race a retry.
		batchCtx := ctx
		var cancel context.CancelFunc
		if !latest.IsZero() {
			batchCtx, cancel = context.WithDeadline(ctx, latest)
		}
		err := s.producer.writeMany(batchCtx, records)
		if cancel != nil {
			cancel()
		}
		for _, r := range requests {
			if e := r.ctx.Err(); e != nil {
				r.result <- e
			} else {
				r.result <- err
			}
		}
	}
}
