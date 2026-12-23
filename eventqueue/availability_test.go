package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestManagedAvailabilityWaitsForProbeAndRecoversWithoutTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := &managedQueue{ctx: ctx, check: make(chan struct{}, 1), availability: make(chan q.Availability, 1)}
		var calls int
		var down atomic.Bool
		go m.watchBroker(func(context.Context) error {
			calls++
			if down.Load() {
				return errors.New("offline")
			}
			return nil
		})
		next := func(want bool) {
			t.Helper()
			var msg q.Message
			if err := m.Next(struct{}{}, &msg); err != nil || msg.Broker == nil || msg.Broker.Online != want || msg.Sequence != 0 || msg.Body != nil || msg.Problem != "" {
				t.Fatal(msg, err)
			}
		}
		next(true)
		for range 15 {
			m.checkSoon()
		}
		time.Sleep(probeInterval)
		synctest.Wait()
		if calls != 2 || len(m.availability) > 0 {
			t.Fatal("warnings caused unsolicited repair", calls)
		}
		down.Store(true)
		m.checkSoon()
		time.Sleep(probeInterval)
		next(false)
		time.Sleep(2 * probeInterval)
		synctest.Wait()
		if len(m.availability) != 0 {
			t.Fatal("duplicate outage")
		}
		down.Store(false)
		time.Sleep(probeInterval)
		next(true)
	})
}
