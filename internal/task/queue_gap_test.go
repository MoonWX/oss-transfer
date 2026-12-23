package task

import (
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestQueueGapRepairAcrossRestartBackoffAndPageBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	clock := func() time.Time { return now }
	r.now = clock
	spec := externalSpec(t, db, q.Direct)
	spec.Sync.ReconcileMinutes = 1440
	p, _, err := r.Create(spec, "repair")
	if err != nil {
		t.Fatal(err)
	}
	report := func(ms, seq uint64, want bool) {
		t.Helper()
		got, err := r.RecordQueueGap(p.ID, p.Sync.QueueID, q.QueueGap{Partition: -1, Offset: ms, Sequence: seq})
		if err != nil || got != want {
			t.Fatalf("report %d-%d: %v %v", ms, seq, got, err)
		}
	}
	state := func() *SyncState {
		t.Helper()
		after, err := r.Get(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return after.Sync
	}
	idle := func() {
		t.Helper()
		if syncPlan(t, r, p, 8).Request.ParentID != 0 {
			t.Fatal("unexpected probe")
		}
	}
	page := func(cursor string) ChangePlan {
		t.Helper()
		plan := syncPlan(t, r, p, 8)
		if !plan.Request.Reconcile || plan.Request.Cursor != cursor {
			t.Fatalf("missing page %q: %+v", cursor, plan.Request)
		}
		return plan
	}
	commit := func(plan ChangePlan, next string) {
		t.Helper()
		if _, err := r.CommitChanges(plan, changes.Result{NextCursor: next}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	reopen := func() {
		t.Helper()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, r = openTest(t, path)
		r.now = clock
	}
	// Notification history can expire before the initial listing finishes.
	report(5, 2, true)
	idle()
	p = beginListening(t, r, p)
	scheduled := p.Sync.NextReconcile
	if !p.SyncDue(now) || !scheduled.Equal(now.Add(24*time.Hour)) {
		t.Fatal(p.Sync)
	}
	report(5, 1, false)
	report(6, 0, true)
	if err := r.DeferChanges(page(""), "list unavailable"); err != nil {
		t.Fatal(err)
	}
	reopen()
	idle()
	report(5, 99, false)
	report(6, 0, false)
	report(6, 1, true)
	idle()
	s := state()
	if s.QueueGaps != 3 || !s.ScheduledReconcile.Equal(scheduled) || s.RepairFailures != 1 || s.GapPendingAt.IsZero() {
		t.Fatal(s)
	}
	now = s.NextReconcile
	first := page("")
	// A later trim can refer to a key on a page already listed.
	report(7, 0, true)
	commit(first, "cursor")
	reopen()
	if s := state(); s.Cursor != "cursor" || s.GapPendingAt.IsZero() {
		t.Fatal(s)
	}
	commit(page("cursor"), "")
	idle()
	s = state()
	if s.Rounds != 1 || s.QueueGaps != 4 || !s.NextReconcile.Equal(scheduled) || !s.ReconcileDeadline(now).Equal(now.Add(15*time.Minute)) {
		t.Fatal(s)
	}
	now = now.Add(15*time.Minute - time.Nanosecond)
	idle()
	now = now.Add(time.Nanosecond)
	commit(page(""), "page2")
	if !state().GapPendingAt.IsZero() {
		t.Fatal("first successful page did not consume pending report")
	}
	report(7, 1, true)
	commit(page("page2"), "")
	idle()
	if ok, err := r.RequestRecheck(p.ID, p.Generation, nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	commit(page(""), "")
	reopen()
	report(7, 1, false)
	idle()
	if s := state(); s.Rounds != 3 || s.QueueGaps != 5 || !s.GapPendingAt.IsZero() || !s.NextReconcile.Equal(scheduled) || s.Received != 0 || s.Pending != 0 || s.Reconciling() {
		t.Fatal(s)
	}
	now = scheduled
	commit(page(""), "")
	if s := state(); s.Rounds != 4 || !s.NextReconcile.Equal(scheduled.Add(24*time.Hour)) {
		t.Fatal(s)
	}
}

func TestQueueGapPartitionWatermarksAndRouteFence(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	profile, err := q.Save(db, q.Connection{Profile: q.Profile{Name: "qa", Type: "kafka", Address: "mq.example:9093"}})
	if err != nil {
		t.Fatal(err)
	}
	spec := syncTestSpec()
	spec.Sync.Queue = &q.Binding{ConnectionID: profile.ID, Mode: q.Direct, Channel: "events", Group: "sync", Format: objectevent.Webhook}
	p, _, err := r.Create(spec, "kafka")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	id := p.Sync.QueueID
	gap := q.QueueGap{Partition: 1, Offset: 9}
	if ok, err := r.RecordQueueGap(p.ID, strings.Repeat("f", 32), gap); ok || !errors.Is(err, ErrState) {
		t.Fatal(ok, err)
	}
	for _, bad := range []q.QueueGap{{Partition: -1, Offset: 10}, {Partition: 1}, {Offset: 9, Sequence: 1}, {Offset: math.MaxUint64}} {
		if ok, err := r.RecordQueueGap(p.ID, id, bad); ok || !errors.Is(err, ErrInvalidEvent) {
			t.Fatal(bad, ok, err)
		}
	}
	if plan := syncPlan(t, r, p, 1); plan.Request.ParentID != 0 {
		t.Fatal(plan)
	}
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for i := range 18 {
		wg.Go(func() {
			if ok, err := r.RecordQueueGap(p.ID, id, q.QueueGap{Partition: int32(i % 3), Offset: 9}); err != nil {
				t.Error(err)
			} else if ok {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 3 {
		t.Fatal(accepted.Load())
	}
	if _, err := r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	gap.Offset++
	if ok, err := r.RecordQueueGap(p.ID, id, gap); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := r.Recycle(p.ID, true); err != nil {
		t.Fatal(err)
	}
	gap.Offset++
	if ok, err := r.RecordQueueGap(p.ID, id, gap); ok || !errors.Is(err, ErrState) {
		t.Fatal(ok, err)
	}
	restored, err := r.Recycle(p.ID, false)
	if err != nil || restored.Sync.QueueGaps != 4 || restored.Sync.GapPendingAt.IsZero() {
		t.Fatal(restored.Sync, err)
	}
	if ok, err := r.RecordQueueGap(p.ID, id, gap); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestQueueGapCoalescesWithImminentPeriodicScan(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(externalSpec(t, db, q.Direct), "scheduled")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	scheduled := p.Sync.NextReconcile
	now = scheduled.Add(-time.Second)
	if ok, err := r.RecordQueueGap(p.ID, p.Sync.QueueID, q.QueueGap{Partition: -1, Offset: 2}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := syncPlan(t, r, p, 8).Request; got.ParentID != 0 {
		t.Fatal("duplicate early scan", got)
	}
	now = scheduled
	plan := syncPlan(t, r, p, 8)
	if !plan.Request.Reconcile {
		t.Fatal("missed both scans")
	}
	if _, err := r.CommitChanges(plan, changes.Result{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(p.ID)
	if err != nil || got.Sync.Rounds != 1 || !got.Sync.GapPendingAt.IsZero() || got.SyncDue(now) || !got.Sync.NextReconcile.Equal(scheduled.Add(15*time.Minute)) {
		t.Fatal(got.Sync, err)
	}
}

func TestQueueGapDelayedDispatchNearDeadline(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	next := now.Add(24 * time.Hour)
	s := SyncState{Ready: true, NextReconcile: next, GapPendingAt: now}
	if !s.ReconcileDeadline(now).Equal(now) || !s.ReconcileDeadline(next.Add(-time.Second)).Equal(next) {
		t.Fatal(s)
	}
	// An operator can explicitly advance even an imminent periodic pass.
	s.ScheduledReconcile = next
	s.NextReconcile = next.Add(-time.Second)
	if !s.ReconcileDeadline(s.NextReconcile).Equal(s.NextReconcile) {
		t.Fatal(s)
	}
}
