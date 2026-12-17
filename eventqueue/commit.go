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

func (s *service) enqueue(ctx context.Context, body []byte) error {
	if s.commits == nil {
		return s.producer.write(ctx, body)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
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
		for _, r := range requests {
			if r.ctx.Err() == nil {
				records = append(records, r.body)
			}
		}
		if len(records) == 0 {
			continue
		}
		err := s.producer.writeMany(ctx, records)
		for _, r := range requests {
			if e := r.ctx.Err(); e != nil {
				r.result <- e
			} else {
				r.result <- err
			}
		}
	}
}
