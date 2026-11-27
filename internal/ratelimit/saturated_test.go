package ratelimit

import (
	"context"
	"testing"
	"time"
)

// A parent whose read waits on its own share is saturated; one whose read
// waits only on the node's bandwidth is not, nor is one without limits.
func TestSaturatedParentsWaitOnTheirOwnShare(t *testing.T) {
	f := newFixture(t)
	l := f.limiter
	if err := l.ApplyNode(bg, NodeLimit{Revision: 1, BandwidthBytesPerSecond: 1}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []ParentLimit{{ParentID: 1, Generation: 1, Revision: 1}, {ParentID: 2, Generation: 1, Revision: 1, BandwidthBytesPerSecond: 1}, {ParentID: 3, Generation: 1, Revision: 1}} {
		if err := l.ApplyParent(bg, p); err != nil {
			t.Fatal(err)
		}
	}
	// Spend both budgets far ahead, so each read waits until cancelled:
	// parent 1's on the node's budget, parent 2's longer on its own.
	l.mu.Lock()
	now := time.Now()
	for _, b := range []*bucket{&l.nodeBudget, &l.parents[2].budget} {
		b.started, b.last = true, now
	}
	l.nodeBudget.tokens, l.parents[2].budget.tokens = -1e9, -2e9
	l.mu.Unlock()
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	ended := make(chan error, 2)
	for _, parent := range []int64{1, 2} {
		go func() {
			_, err := l.reserve(ctx, parent, 1, 64<<10, nil)
			ended <- err
		}()
	}
	waiting := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.parents[1].waits == 1 && l.parents[2].waits == 1
	}
	for !waiting() {
		select {
		case err := <-ended:
			t.Fatal("a read did not wait", err)
		case <-time.After(time.Millisecond):
		}
	}
	if got := l.SaturatedParents(time.Now()); len(got) != 1 || !got[2] {
		t.Fatal(got)
	}
	cancel()
	for range 2 {
		<-ended
	}
	if got := l.SaturatedParents(time.Now()); len(got) != 0 {
		t.Fatal("saturated after the reads ended:", got)
	}
}

// A parent whose next request may go only later is saturated until then.
func TestSaturatedParentsWaitOnTheirOwnRequestRate(t *testing.T) {
	f := newFixture(t)
	l := f.limiter
	for _, p := range []ParentLimit{{ParentID: 1, Generation: 1, Revision: 1, PutQPS: 1.0 / 3600}, {ParentID: 2, Generation: 1, Revision: 1, ListQPS: 1.0 / 3600}} {
		if err := l.ApplyParent(bg, p); err != nil {
			t.Fatal(err)
		}
	}
	if delay, _, err := l.TryRequest(1, 1, "put", time.Time{}); err != nil || delay <= 0 {
		t.Fatal(delay, err)
	}
	now := time.Now()
	if got := l.SaturatedParents(now); len(got) != 1 || !got[1] {
		t.Fatal(got)
	}
	if got := l.SaturatedParents(now.Add(2 * time.Hour)); len(got) != 0 {
		t.Fatal(got)
	}
	if err := l.ApplyParent(bg, ParentLimit{ParentID: 1, Generation: 1, Revision: 2, PutQPS: 1.0 / 3600, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	if got := l.SaturatedParents(now); len(got) != 0 {
		t.Fatal("a stopped parent is saturated:", got)
	}
}
