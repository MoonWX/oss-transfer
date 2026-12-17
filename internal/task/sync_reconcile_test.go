package task

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
)

func TestSyncManualReconcileKeepsScheduleAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	r.now = clock
	p, _, err := r.Create(syncTestSpec(), "recheck")
	if err != nil {
		t.Fatal(err)
	}
	round := int64(0)
	request := func() (bool, error) { return r.RequestRecheck(p.ID, p.Generation, &round) }
	if accepted, err := request(); accepted || !errors.Is(err, ErrState) {
		t.Fatal(accepted, err)
	}
	p = beginListening(t, r, p)
	scheduled := p.Sync.NextReconcile
	now = now.Add(time.Minute)
	syncNotify(t, r, p, "media/live")
	event := syncPlan(t, r, p, 4)
	// Two operators and retries can request the same pass while an Agent is
	// checking a key. The outstanding HEAD result must still commit.
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			ok, err := request()
			if err != nil {
				t.Error(err)
			} else if ok {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal(accepted.Load())
	}
	commit := func(plan ChangePlan, result changes.Result) {
		t.Helper()
		if _, err := r.CommitChanges(plan, result, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	commit(event, changes.Result{Checked: 1})
	next := syncPlan(t, r, p, 4)
	if !next.Request.Reconcile || next.Request.Cursor != "" {
		t.Fatal(next.Request)
	}
	commit(next, changes.Result{NextCursor: "page2"})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = clock
	if ok, err := request(); ok || err != nil {
		t.Fatal(ok, err)
	}
	next = syncPlan(t, r, p, 4)
	if next.Request.Cursor != "page2" {
		t.Fatal(next.Request)
	}
	if err := r.DeferChanges(next, "agent unavailable"); err != nil {
		t.Fatal(err)
	}
	if ok, err := request(); ok || err != nil {
		t.Fatal(ok, err)
	}
	p, err = r.Get(p.ID)
	if err != nil || p.SyncDue(now) || !p.Sync.Reconciling() || p.Sync.Cursor != "page2" || !p.Sync.ScheduledReconcile.Equal(scheduled) {
		t.Fatal(p.Sync, err)
	}
	syncNotify(t, r, p, "media/new")
	event = syncPlan(t, r, p, 4)
	if event.Request.Reconcile || len(event.Request.Keys) != 1 {
		t.Fatal(event.Request)
	}
	commit(event, changes.Result{Checked: 1})
	now = p.Sync.NextReconcile
	next = syncPlan(t, r, p, 4)
	if next.Request.Cursor != "page2" {
		t.Fatal(next.Request)
	}
	commit(next, changes.Result{})
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Reconciling() || p.Sync.Rounds != 1 || !p.Sync.NextReconcile.Equal(scheduled) || p.SyncDue(now) || p.Sync.Pending != 0 {
		t.Fatal(p.Sync, err)
	}
	if ok, err := request(); ok || !errors.Is(err, ErrConflict) {
		t.Fatal("old browser started another pass", ok, err)
	}
	round++
	if ok, err := r.RequestRecheck(p.ID, p.Generation+1, &round); ok || !errors.Is(err, ErrGeneration) {
		t.Fatal(ok, err)
	}
	if ok, err := request(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	next = syncPlan(t, r, p, 4)
	now = scheduled.Add(time.Minute)
	commit(next, changes.Result{})
	p, err = r.Get(p.ID)
	if err != nil || p.SyncDue(now) || !p.Sync.NextReconcile.Equal(now.Add(15*time.Minute)) {
		t.Fatal(p.Sync, err)
	}
	round++
	now = p.Sync.NextReconcile
	if ok, err := request(); ok || err != nil {
		t.Fatal("periodic scan is already due", ok, err)
	}
	if _, err = r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := request(); ok || !errors.Is(err, ErrState) {
		t.Fatal(ok, err)
	}
}
