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

func TestManagedConsumerRecoveryWhileIdle(t *testing.T) {
	c := &consumerHealth{changes: make(chan q.Availability, 1)}
	m := &managedQueue{ctx: t.Context(), consumer: c, problems: make(chan string, 1)}
	want := func(online bool) {
		t.Helper()
		if len(c.changes) != 1 || len(m.problems) != 0 {
			t.Fatalf("expected one consumer state, got %d changes, %d warnings", len(c.changes), len(m.problems))
		}
		var msg q.Message
		if err := m.Next(struct{}{}, &msg); err != nil || msg.Consumer == nil || msg.Consumer.Online != online ||
			msg.Sequence != 0 || msg.Problem != "" || msg.Broker != nil || msg.Gap != nil || len(msg.Body) != 0 {
			t.Fatal(msg, err)
		}
	}
	c.report(true)
	want(true) // a new companion must confirm its first successful read
	c.report(true)
	if len(c.changes) != 0 {
		t.Fatal("idle poll generated an unsolicited update")
	}
	m.problem("reader disconnected")
	want(false)
	m.problem("still disconnected")
	c.report(true)
	want(true)
	// The last transition must win when the Master has not read the previous one.
	m.problem("short disconnect")
	c.report(true)
	want(true)
	m.problem("lost")
	c.report(true)
	m.problem("lost again")
	want(false)
	c.unsettled = true
	m.problem("quarantine refused")
	c.report(true)
	if len(c.changes) > 0 {
		t.Fatal("idle read erased unresolved work")
	}
	c.settled()
	want(true)
	c.settled()
	if len(c.changes) > 0 {
		t.Fatal("duplicate settlement produced a status update")
	}
}

func TestManagedConsumerLegacyProblem(t *testing.T) {
	m := &managedQueue{ctx: t.Context(), problems: make(chan string, 1)}
	m.problem("consumer unavailable")
	var msg q.Message
	if err := m.Next(struct{}{}, &msg); err != nil || msg.Problem == "" || msg.Consumer != nil || msg.Broker != nil {
		t.Fatal("unnegotiated consumer status", msg, err)
	}
}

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
