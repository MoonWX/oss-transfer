package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestManagedProducerRefusedWhileBrokerIsReachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var allowed bool
		s := testService(func(context.Context, []byte) error {
			if allowed {
				return nil
			}
			return errUnconfirmed
		})
		defer s.producer.close()
		route := q.Route{ID: strings.Repeat("a", 32), Bucket: "photos", Binding: q.Binding{Mode: q.Callback}}
		m := &managedQueue{ctx: ctx, route: route, service: s, check: make(chan struct{}, 1), availability: make(chan q.Availability, 2)}
		go m.watchBroker(func(context.Context) error { return nil })
		observe := func(want ...bool) {
			t.Helper()
			synctest.Wait()
			if len(m.availability) != len(want) {
				t.Fatalf("got %d transitions, want %v", len(m.availability), want)
			}
			for _, online := range want {
				if got := <-m.availability; got.Online != online {
					t.Fatalf("got %v want %v", got, online)
				}
			}
		}
		write := func() {
			t.Helper()
			var ok bool
			in := q.Envelope{RouteID: route.ID, Bucket: route.Bucket, CallbackID: strings.Repeat("b", 32), Keys: []string{"one"}}
			if err := m.Publish(in, &ok); err != nil || ok != allowed {
				t.Fatal(ok, err)
			}
			time.Sleep(probeInterval)
		}
		observe(true)
		write()
		observe() // a lone failed attempt is retried locally
		write()
		observe(false)
		write()
		observe() // a successful metadata probe cannot confirm a write
		allowed = true
		write()
		observe(true)
		time.Sleep(2 * probeInterval)
		observe()
	})
}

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
