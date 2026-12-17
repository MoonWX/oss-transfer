package task

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
)

func TestSyncBurstQuietWindowBoundAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0)
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "burst")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	const hot = "media/rapid"
	const other = "media/other"
	syncNotify(t, r, p, hot, other)
	old := syncPlan(t, r, p, 8)
	syncNotify(t, r, p, hot)
	result := changes.Result{Checked: 2, Objects: append(objects(hot), objects(other)...)}
	children, err := r.CommitChanges(old, result, map[string]bool{"a": true}, nil)
	if err != nil || len(children) != 1 || len(children[0].Job.Items) != 1 || children[0].Job.Items[0].Source.Key != other || len(result.Objects) != 2 {
		t.Fatal("stale probe, unrelated dispatch or caller-owned page", children, result, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = func() time.Time { return now }
	deadline := now.Add(maxChangeDelay)
	for now.Before(deadline) {
		syncNotify(t, r, p, hot)
		if next := syncPlan(t, r, p, 8); next.Request.ParentID != 0 {
			t.Fatal("released too early", next)
		}
		now = now.Add(50 * time.Millisecond)
	}
	syncNotify(t, r, p, hot)
	next := syncPlan(t, r, p, 8)
	if !slices.Equal(next.Request.Keys, []string{hot}) {
		t.Fatal("unbounded postponement", next)
	}
	writePlan(t, r, next)
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Scheduled != 2 || p.Sync.Pending != 0 || p.Sync.Checked != 3 || p.Sync.Retrying != 0 {
		t.Fatal(p.Sync, err)
	}
	if err = r.Observe(p.ID, p.Generation, 1, finished(children[0])); err != nil {
		t.Fatal(err)
	}
	syncNotify(t, r, p, other)
	now = now.Add(time.Hour)
	if next := syncPlan(t, r, p, 8); !slices.Equal(next.Request.Keys, []string{other}) {
		t.Fatal("left an old due entry", next)
	}
}

func TestSyncBurstInvalidatedWriteAndSupersededUnchanged(t *testing.T) {
	for _, notified := range []bool{false, true} {
		t.Run(fmt.Sprint(notified), func(t *testing.T) {
			db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
			defer db.Close()
			now := time.Unix(1700000000, 0)
			r.now = func() time.Time { return now }
			p, _, err := r.Create(syncTestSpec(), "invalidated")
			if err != nil {
				t.Fatal(err)
			}
			p = beginListening(t, r, p)
			const k = "media/hot"
			syncNotify(t, r, p, k)
			c := writePlan(t, r, syncPlan(t, r, p, 1))[0]
			if notified {
				syncNotify(t, r, p, k)
			}
			rec := finished(c)
			rec.Status = execution.Failed
			rec.Results = []execution.ItemResult{{ID: c.Job.Items[0].ID, Status: execution.ItemFailed, Error: "source changed", Reconciliation: execution.ReasonSourceChanged}}
			rec.Counters = execution.Counters{Total: 1, Failed: 1, TotalBytes: 1024, FailedBytes: 1024}
			if err := r.Observe(p.ID, p.Generation, c.Job.Number, rec); err != nil {
				t.Fatal(err)
			}
			if plan := syncPlan(t, r, p, 1); plan.Request.ParentID != 0 {
				t.Fatal("immediate retry loop")
			}
			now = now.Add(changeQuietPeriod)
			next := syncPlan(t, r, p, 1)
			if !next.Request.ReportUnchanged || !slices.Equal(next.Request.Keys, []string{k}) {
				t.Fatal(next)
			}
			syncNotify(t, r, p, k)
			resolve := changes.Result{Checked: 1, Unchanged: []string{k}}
			if _, err := r.CommitChanges(next, resolve, nil, nil); err != nil {
				t.Fatal(err)
			}
			p, err = r.Get(p.ID)
			if err != nil || p.Sync.Unresolved != 1 || p.Sync.Retrying != 0 || p.Sync.Pending != 1 {
				t.Fatal("stale check cleared failure", p.Sync, err)
			}
			now = now.Add(changeQuietPeriod)
			if _, err := r.CommitChanges(syncPlan(t, r, p, 1), resolve, nil, nil); err != nil {
				t.Fatal(err)
			}
			p, err = r.Get(p.ID)
			if err != nil || p.Sync.Unresolved != 0 || p.Sync.Pending != 0 || p.Sync.LastProblem != "" {
				t.Fatal(p.Sync, err)
			}
		})
	}
}

func TestSyncExtraHeadCountsCommitOnce(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	p, _, err := r.Create(syncTestSpec(), "extra-heads")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	syncNotify(t, r, p, "media/a", "media/b")
	single := syncPlan(t, r, p, 1)
	if _, err = r.CommitChanges(single, changes.Result{Checked: 1, ExtraHead: true}, nil, nil); err != ErrConflict {
		t.Fatal("extra check on one key", err)
	}
	page := syncPlan(t, r, p, 2)
	if _, err = r.CommitChanges(page, changes.Result{Checked: 2, ExtraHeadWon: true}, nil, nil); err != ErrConflict {
		t.Fatal("unearned extra response", err)
	}
	out := changes.Result{Checked: 2, ExtraHead: true, ExtraHeadWon: true}
	if _, err = r.CommitChanges(page, out, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = r.CommitChanges(page, out, nil, nil); err != ErrState {
		t.Fatal("counted replay", err)
	}
	syncNotify(t, r, p, "media/a", "media/b")
	if _, err = r.CommitChanges(syncPlan(t, r, p, 2), changes.Result{Checked: 2, ExtraHead: true}, nil, nil); err != nil {
		t.Fatal(err)
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.ExtraHeadChecks != 2 || p.Sync.ExtraHeadWins != 1 || p.Sync.Checked != 4 || p.Sync.Pending != 0 {
		t.Fatal(p.Sync, err)
	}
}
