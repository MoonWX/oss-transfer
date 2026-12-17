package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
)

func TestGroupCommitWaitsForAllWritesAndKeepsBoundaries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan [][]byte, 1)
		confirm := make(chan error)
		s := &service{commits: make(chan pendingWrite, 16), producer: newPublisher(driver{
			publish: func(context.Context) (*sender, error) {
				return &sender{close: func() {}, sendMany: func(ctx context.Context, rows [][]byte) error {
					started <- rows
					return <-confirm
				}}, nil
			},
		})}
		defer s.producer.close()
		go s.commitLoop(ctx)
		var wg sync.WaitGroup
		results := make(chan error, 16)
		run := func(ctx context.Context, value string) {
			wg.Go(func() { results <- s.enqueue(ctx, []byte(value)) })
			synctest.Wait()
		}
		run(ctx, "first")
		if rows := <-started; len(rows) != 1 || string(rows[0]) != "first" {
			t.Fatal("first delayed")
		}
		run(ctx, "second")
		abandoned, stop := context.WithCancel(ctx)
		run(abandoned, "canceled")
		stop()
		if err := <-results; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		run(ctx, "third")
		synctest.Wait()
		if len(results) != 0 || len(started) != 0 {
			t.Fatal("overlapped disk confirmations")
		}
		confirm <- nil
		if err := <-results; err != nil {
			t.Fatal(err)
		}
		rows := <-started
		if len(rows) != 2 || string(rows[0]) != "second" || string(rows[1]) != "third" {
			t.Fatal("dropped, reordered or combined messages")
		}
		confirm <- errUnconfirmed
		wg.Wait()
		for range 2 {
			if err := <-results; !errors.Is(err, errUnconfirmed) {
				t.Fatal("partial success")
			}
		}
		cancel()
	})
}
