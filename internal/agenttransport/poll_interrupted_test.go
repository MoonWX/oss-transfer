package agenttransport

import (
	"context"
	"errors"
	"testing"
)

func TestPollInterruptedTracksOnlyCurrentEnrollmentAndLatestPoll(t *testing.T) {
	b := broker(t, BrokerOptions{})
	if !b.PollInterrupted(testSession) {
		t.Fatal("no poll since Master start")
	}
	start := func(n int) func() {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		ch := make(chan error, 1)
		go func() { _, err := b.Poll(ctx, testSession); ch <- err }()
		until(t, "poll held", func() bool { return b.Stats().Waiting == n })
		if b.PollInterrupted(testSession) {
			t.Fatal("live poll unavailable")
		}
		return func() {
			cancel()
			if err := <-ch; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
	}
	early := start(1)
	late := start(2)
	early()
	if b.PollInterrupted(testSession) {
		t.Fatal("old cancellation hid the replacement poll")
	}
	late()
	if !b.PollInterrupted(testSession) {
		t.Fatal("latest connection loss went undetected")
	}
	if _, err := b.poll(t.Context(), testSession, true, false); !errors.Is(err, ErrNoCommand) || b.PollInterrupted(testSession) {
		t.Fatal("successful empty poll was treated as a disconnect", err)
	}
	early = start(1)
	late = start(2)
	late()
	if b.PollInterrupted(testSession) {
		t.Fatal("still has a waiting reader")
	}
	early()
	if !b.PollInterrupted(testSession) {
		t.Fatal("both polls disconnected")
	}
	next := Session{NodeID: testSession.NodeID, EnrollmentID: "new"}
	if err := b.Activate(next); err != nil {
		t.Fatal(err)
	}
	if _, err := b.poll(t.Context(), next, true, false); !errors.Is(err, ErrNoCommand) {
		t.Fatal(err)
	}
	if b.PollInterrupted(next) || !b.PollInterrupted(testSession) {
		t.Fatal("observations crossed enrollments")
	}
}

func TestPollInterruptedHTTPDisconnectAndReturn(t *testing.T) {
	b := broker(t, BrokerOptions{})
	client, _, _ := heldPair(t, b)
	if _, err := client.Poll(t.Context()); !errors.Is(err, ErrNoCommand) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ch := pollAsync(ctx, client)
	until(t, "authenticated poll held", func() bool { return b.Stats().Waiting == 1 })
	cancel()
	if got := <-ch; !errors.Is(got.err, context.Canceled) {
		t.Fatal(got.err)
	}
	until(t, "disconnected HTTP poll", func() bool { return b.PollInterrupted(testSession) })
	reconnect, stop := context.WithCancel(t.Context())
	defer stop()
	next := pollAsync(reconnect, client)
	until(t, "reconnected HTTP poll", func() bool { return b.Stats().Waiting == 1 })
	if b.PollInterrupted(testSession) {
		t.Fatal("reconnect did not clear hint")
	}
	stop()
	<-next
}

func TestPollInterruptedUnconfirmedTimeoutBetweenPolls(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		delivered, confirmed, newerPoll, want bool
	}{
		{"missed", false, false, false, true},
		{"unconfirmed", true, false, false, true},
		{"busy", true, true, false, false},
		{"new-poll", true, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := broker(t, BrokerOptions{})
			idle := func() {
				t.Helper()
				if _, err := b.poll(t.Context(), testSession, true, false); !errors.Is(err, ErrNoCommand) {
					t.Fatal(err)
				}
			}
			idle()
			done := callAsync(b, t.Context(), testSession, Request{Operation: "status", RequestID: "test"})
			until(t, "command queued", func() bool { return b.Stats().Queued == 1 })
			if tc.delivered {
				if _, err := b.poll(t.Context(), testSession, !tc.confirmed, false); err != nil {
					t.Fatal(err)
				}
			}
			if tc.newerPoll {
				idle()
			}
			// Exercise the deadline path without depending on scheduling speed.
			b.mu.Lock()
			b.finish(b.pending["test"], delivery{err: context.DeadlineExceeded})
			b.mu.Unlock()
			if err := receive(t, done).err; !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if b.PollInterrupted(testSession) != tc.want {
				t.Fatalf("interrupted = %v, want %v", !tc.want, tc.want)
			}
			idle()
			if b.PollInterrupted(testSession) {
				t.Fatal("next poll must restore eligibility")
			}
		})
	}
}
