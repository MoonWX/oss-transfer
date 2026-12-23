package task

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
)

func TestSyncMissingSourceRetriesAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "visibility")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	const late, other = "media/late", "media/other"
	syncNotify(t, r, p, late, other)
	plan := syncPlan(t, r, p, 4)
	for _, bad := range []changes.Result{
		{Checked: 2, Missing: 1, MissingKeys: []string{"media/unrequested"}},
		{Checked: 2, Missing: 1, MissingKeys: []string{late}, Objects: objects(late)},
		{Checked: 2, Missing: 2, MissingKeys: []string{late, late}},
		{Checked: 2, Missing: 2, MissingKeys: []string{late}},
	} {
		if _, err := r.CommitChanges(plan, bad, nil, nil); !errors.Is(err, ErrConflict) {
			t.Fatal(bad, err)
		}
	}
	result := changes.Result{Checked: 2, Missing: 1, MissingKeys: []string{late}, Objects: objects(other)}
	children, err := r.CommitChanges(plan, result, map[string]bool{"a": true}, nil)
	if err != nil || len(children) != 1 || children[0].Job.Items[0].Source.Key != other {
		t.Fatal(children, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = func() time.Time { return now }
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 1 || p.Sync.Retrying != 1 || p.SyncDue(now) || p.Sync.Missing != 0 {
		t.Fatal(p.Sync, err)
	}
	now = p.Sync.NextPending
	plan = syncPlan(t, r, p, 4)
	if !slices.Equal(plan.Request.Keys, []string{late}) {
		t.Fatal(plan.Request)
	}
	writePlan(t, r, plan)
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 0 || p.Sync.Retrying != 0 || p.Sync.Missing != 0 || p.Sync.Received != 2 || p.Sync.Scheduled != 2 {
		t.Fatal(p.Sync, err)
	}
}

func TestSyncMissingSourceExpiresButPreservesWriteFailure(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	const key = "media/gone"
	spec := syncTestSpec()
	spec.ObjectKey, spec.Prefix = key, ""
	p, _, err := r.Create(spec, "deleted")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	syncNotify(t, r, p, key)
	c := writePlan(t, r, syncPlan(t, r, p, 1))[0]
	rec := finished(c)
	rec.Status = execution.Failed
	rec.Results = []execution.ItemResult{{ID: c.Job.Items[0].ID, Status: execution.ItemFailed, Error: "disk full"}}
	rec.Counters = execution.Counters{Total: 1, Failed: 1, TotalBytes: 1024, FailedBytes: 1024}
	if err := r.Observe(p.ID, p.Generation, c.Job.Number, rec); err != nil {
		t.Fatal(err)
	}
	for i, delay := range []time.Duration{10 * time.Second, 2 * time.Second, 10 * time.Second, 30 * time.Second} {
		p, err = r.Get(p.ID)
		if err != nil || p.Sync.Missing != 0 || p.Sync.Pending != 1 || p.Sync.Retrying != 1 || p.Sync.Unresolved != 1 || p.Sync.NextPending.Sub(now) != delay {
			t.Fatal(i, p.Sync, err)
		}
		now = p.Sync.NextPending
		plan := syncPlan(t, r, p, 2)
		result := changes.Result{Checked: 1, Missing: 1, MissingKeys: []string{key}}
		if i%2 == 0 {
			result.MissingKeys, result.Unchanged = nil, []string{key} // legacy Agent
		}
		if _, err := r.CommitChanges(plan, result, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Missing != 1 || p.Sync.Pending != 0 || p.Sync.Retrying != 0 || p.SyncDue(now) ||
		p.Sync.Unresolved != 1 || p.Sync.UnresolvedBytes != 1024 || p.Sync.LastProblem != "disk full" {
		t.Fatal(p.Sync, err)
	}
	now = p.Sync.NextReconcile
	plan := syncPlan(t, r, p, 2)
	if !plan.Request.Reconcile {
		t.Fatal(plan.Request)
	}
	if _, err := r.CommitChanges(plan, changes.Result{Checked: 1, Missing: 1, Unchanged: []string{key}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if n, _, err := r.RetrySyncFailures(p.ID, p.Generation, 1); err != nil || n != 1 {
		t.Fatal("missing source erased manual retry", n, err)
	}
}

func TestSyncLegacyMissingBatchIsolatesOnlyAmbiguousKeys(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "legacy")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	const absent, present, changed = "media/absent", "media/current", "media/changed"
	syncNotify(t, r, p, absent, present, changed)
	plan := syncPlan(t, r, p, 4)
	result := changes.Result{Checked: 3, Missing: 1, Objects: objects(changed)}
	children, err := r.CommitChanges(plan, result, map[string]bool{"a": true}, nil)
	if err != nil || len(children) != 1 || children[0].Job.Items[0].Source.Key != changed {
		t.Fatal(children, err)
	}
	for range 2 {
		plan = syncPlan(t, r, p, 4)
		if len(plan.Request.Keys) != 1 {
			t.Fatal(plan.Request)
		}
		res := changes.Result{Checked: 1}
		switch plan.Request.Keys[0] {
		case absent:
			res.Missing = 1
		case present:
		default:
			t.Fatal(plan.Request.Keys)
		}
		if _, err := r.CommitChanges(plan, res, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 1 || p.Sync.Retrying != 1 || p.Sync.Missing != 0 || p.SyncDue(now) {
		t.Fatal(p.Sync, err)
	}
	now = p.Sync.NextPending
	plan = syncPlan(t, r, p, 4)
	if !slices.Equal(plan.Request.Keys, []string{absent}) {
		t.Fatal(plan.Request)
	}
	writePlan(t, r, plan)
}
