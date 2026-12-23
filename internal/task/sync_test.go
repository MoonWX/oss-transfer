package task

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func syncTestSpec() Spec {
	spec := testSpec()
	spec.Nodes = spec.Nodes[:1]
	spec.Prefix = "media/"
	spec.Filters = []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "**/*.tmp"}}
	spec.Sync = &SyncOptions{ReconcileMinutes: 15}
	spec.ConflictPolicy = execution.ConflictOverwriteSize
	return spec
}
func notify(k string) Notification { return Notification{Bucket: "bucket", Key: k} }

func TestSyncQueueKeysIsolatePathsAndOrderByDueTime(t *testing.T) {
	names := []string{
		"media/a", "media/a/", "media//a", "media/文 件\n+%/x", "media/文 件\n+%/X",
		"media/" + strings.Repeat("x", 42), "media/" + strings.Repeat("x", 43),
		"media/" + strings.Repeat("x", 1017) + "a", "media/" + strings.Repeat("x", 1017) + "b",
	}
	seen := make(map[string]bool)
	var firstLate string
	for _, k := range names {
		idx := indexKey(7, k)
		suffix := strings.TrimPrefix(idx, key(7)+"/")
		if !changes.ValidKey(k) || seen[idx] || len(suffix) > 65 || strings.ContainsAny(suffix, "/\n\r") || idx == indexKey(70, k) {
			t.Fatalf("invalid or colliding event index %q", idx)
		}
		seen[idx] = true
		late := queueKey(7, queuedChange{Key: k, Due: 100})
		if firstLate == "" || firstLate > late {
			firstLate = late
		}
	}
	for _, k := range names {
		if queueKey(7, queuedChange{Key: k, Due: 99}) >= firstLate {
			t.Fatal("key ordering overrode the due time")
		}
	}
}

func beginListening(t *testing.T, r *Repository, p Parent) Parent {
	t.Helper()
	if err := r.ScanProgress(p.ID, p.Generation, 0, 0, 0, true, ""); err != nil {
		t.Fatal(err)
	}
	if done, err := r.FinishIfReady(p.ID, p.Generation); err != nil || done {
		t.Fatal(done, err)
	}
	current, err := r.Get(p.ID)
	if err != nil || !current.Listening() || current.Status != "RUNNING" {
		t.Fatal(current, err)
	}
	return current
}
func TestSyncQueueAtomicDrainAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	now := time.Unix(1700000000, 0).UTC()
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "events")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.EnqueueChanges(p.ID, []Notification{notify("media/rollback"), {Bucket: "other", Key: "media/x"}}); !errors.Is(err, ErrEventBucket) {
		t.Fatal(err)
	}
	receipt, err := r.EnqueueChanges(p.ID, []Notification{notify("media/a"), notify("media/a"), notify("outside"), notify("media/b.tmp"), {Bucket: "bucket", Key: "media/delete", Removed: true}})
	if err != nil || receipt != (EventReceipt{Accepted: 2, Coalesced: 1, Ignored: 3, Pending: 1}) {
		t.Fatal(receipt, err)
	}
	if v, err := r.PlanChanges(p.ID, 1, 8); err != nil || v.Request.ParentID != 0 {
		t.Fatal(v, err)
	}
	p = beginListening(t, r, p)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = func() time.Time { return now }
	plan, err := r.PlanChanges(p.ID, 1, 8)
	if err != nil || len(plan.Request.Keys) != 1 || plan.Request.Keys[0] != "media/a" || plan.Request.Reconcile {
		t.Fatal(plan, err)
	}
	available := map[string]bool{"a": true}
	bad := changes.Result{Checked: 1, Objects: objects("media/spoof")}
	if _, err := r.CommitChanges(plan, bad, available, nil); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	result := changes.Result{Checked: 1, Objects: objects("media/a")}
	if _, err := r.CommitChanges(plan, result, nil, nil); err == nil {
		t.Fatal("assignment without nodes")
	}
	// Another notification arrived while the HEAD was in flight.
	if _, err := r.EnqueueChanges(p.ID, []Notification{notify("media/a")}); err != nil {
		t.Fatal(err)
	}
	if children, err := r.CommitChanges(plan, result, available, nil); err != nil || len(children) != 0 {
		t.Fatal("overtaken HEAD published an old assignment", children, err)
	}
	if next, err := r.PlanChanges(p.ID, 1, 8); err != nil || next.Request.ParentID != 0 {
		t.Fatal("did not coalesce", next, err)
	}
	now = now.Add(changeQuietPeriod)
	plan, err = r.PlanChanges(p.ID, 1, 8)
	if err != nil || len(plan.Request.Keys) != 1 || plan.Request.Keys[0] != "media/a" {
		t.Fatal(plan, err)
	}
	result.Objects[0].VersionID = "fresh"
	children, err := r.CommitChanges(plan, result, available, nil)
	if err != nil || len(children) != 1 || children[0].Job.Items[0].Source.VersionID != "fresh" || children[0].Job.Items[0].DestinationKey != "prefix/media/a" {
		t.Fatal(children, err)
	}
	// A change after assignment must wait through a Master restart.
	if _, err := r.EnqueueChanges(p.ID, []Notification{notify("media/a")}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CommitChanges(plan, result, available, nil); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = func() time.Time { return now }
	if pending, err := r.Outstanding(p.ID, 0, 2); err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	if next, err := r.PlanChanges(p.ID, 1, 8); err != nil || next.Request.ParentID != 0 {
		t.Fatal("overlapping versions", next, err)
	}
	if err := r.Observe(p.ID, 1, 1, finished(children[0])); err != nil {
		t.Fatal(err)
	}
	next, err := r.PlanChanges(p.ID, 1, 8)
	if err != nil || len(next.Request.Keys) != 1 {
		t.Fatal(next, err)
	}
	if _, err := r.CommitChanges(next, changes.Result{Checked: 1, Missing: 1}, available, nil); err != nil {
		t.Fatal(err)
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 1 || p.Sync.Retrying != 1 || p.Sync.Missing != 0 || p.Sync.Received != 4 || p.Sync.Checked != 3 || p.Sync.Scheduled != 1 || p.SyncDue(now) {
		t.Fatal(p.Sync, err)
	}
}
func TestSyncPauseAndBoundedReconciliation(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "timer")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	if p.SyncDue(now.Add(14 * time.Minute)) {
		t.Fatal("early list")
	}
	now = now.Add(time.Hour)
	old, err := r.PlanChanges(p.ID, 1, 1)
	if err != nil || !old.Request.Reconcile {
		t.Fatal(old, err)
	}
	if _, err = r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = r.Stopped(p.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = r.EnqueueChanges(p.ID, []Notification{notify("media/pause")}); err != nil {
		t.Fatal(err)
	}
	if stopped, err := r.PlanChanges(p.ID, 1, 1); err != nil || stopped.Request.ParentID != 0 {
		t.Fatal(stopped, err)
	}
	p, err = r.Resume(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	prepareResume(t, r, p)
	if err := r.Resumed(p.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CommitChanges(old, changes.Result{Checked: 1}, nil, nil); !errors.Is(err, ErrGeneration) {
		t.Fatal(err)
	}
	probe := func(repair bool, cursor string, result changes.Result) {
		t.Helper()
		plan, err := r.PlanChanges(p.ID, 2, 1)
		if err != nil || plan.Request.ParentID != p.ID || plan.Request.Reconcile != repair || plan.Request.Cursor != cursor {
			t.Fatalf("unexpected plan %+v: %v", plan, err)
		}
		if _, err = r.CommitChanges(plan, result, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	probe(false, "", changes.Result{Checked: 1, Failed: []string{"media/pause"}, Problem: "retry me"})
	probe(true, "", changes.Result{NextCursor: "next"})
	now = now.Add(time.Minute)
	probe(false, "", changes.Result{Checked: 1})
	probe(true, "next", changes.Result{Checked: 1})
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Rounds != 1 || p.Sync.Pending != 0 || p.Sync.LastProblem != "" || p.SyncDue(now) || !p.Sync.NextReconcile.Equal(now.Add(15*time.Minute)) {
		t.Fatal(p.Sync, err)
	}
}
func TestSyncConcurrentNotificationsAndCleanup(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	p, _, err := r.Create(syncTestSpec(), "queue")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, err := r.EnqueueChanges(p.ID, []Notification{notify("media/a"), notify("media/b")}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 2 || p.Sync.Received != 24 {
		t.Fatal(p.Sync, err)
	}
	if _, err = r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = r.Stopped(p.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Recycle(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.EnqueueChanges(p.ID, []Notification{notify("media/a")}); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if _, err := r.Purge(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		for _, bucket := range []string{syncQueue, syncIndex} {
			if err := tx.ScanKeys(bucket, key(p.ID)+"/", "", 1, func(string, int64) error { return errors.New("left queued key") }); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestSyncRequiresExplicitChangePolicyAndValidInterval(t *testing.T) {
	for _, mutate := range []func(*Spec){
		func(s *Spec) { s.ConflictPolicy = execution.ConflictSkip },
		func(s *Spec) { s.ConflictPolicy = execution.ConflictOverwrite },
		func(s *Spec) { s.Sync.ReconcileMinutes = 1 },
		func(s *Spec) { s.StartKey = "a" },
		func(s *Spec) {
			s.Direction = "LOCAL_TO_OSS"
			s.Source = execution.Endpoint{Kind: "LOCAL", Root: "/data"}
		},
	} {
		spec := syncTestSpec()
		mutate(&spec)
		if err := Validate(spec); err == nil {
			t.Fatal("invalid sync settings accepted", spec)
		}
	}
}
