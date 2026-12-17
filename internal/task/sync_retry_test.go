package task

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
)

func TestSyncRepairBackoffNeverBlocksNewEvents(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "master.db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "outage")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	now = p.Sync.NextReconcile
	getPlan := func() ChangePlan {
		t.Helper()
		plan, err := r.PlanChanges(p.ID, p.Generation, 64)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	commit := func(plan ChangePlan, result changes.Result) {
		t.Helper()
		if _, err := r.CommitChanges(plan, result, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	commit(getPlan(), changes.Result{NextCursor: "expired"})
	for n := range 3 {
		plan := getPlan()
		if !plan.Request.Reconcile || plan.Request.Cursor != "expired" || plan.Request.Limit != 64>>n {
			t.Fatal(plan)
		}
		if err := r.DeferChanges(plan, "list unavailable"); err != nil {
			t.Fatal(err)
		}
		if err := r.DeferChanges(plan, "stale"); !errors.Is(err, ErrState) {
			t.Fatal(err)
		}
		if plan := getPlan(); plan.Request.ParentID != 0 {
			t.Fatal("hot retry", plan)
		}
		if _, err := r.EnqueueChanges(p.ID, []Notification{notify("media/new")}); err != nil {
			t.Fatal(err)
		}
		plan = getPlan()
		if plan.Request.Reconcile || len(plan.Request.Keys) != 1 || plan.Request.Limit != 64 {
			t.Fatal(plan)
		}
		commit(plan, changes.Result{Checked: 1})
		p, err = r.Get(p.ID)
		if err != nil || p.Sync.LastProblem != "list unavailable" || p.Sync.Pending != 0 {
			t.Fatal(p.Sync, err)
		}
		now = p.Sync.NextReconcile
	}
	plan := getPlan()
	if !plan.Request.Reconcile || plan.Request.Cursor != "" {
		t.Fatal(plan)
	}
	commit(plan, changes.Result{Checked: 2, Failed: []string{"media/failed"}, Problem: "HEAD denied"})
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.LastProblem != "HEAD denied" || p.Sync.Pending != 1 || p.Sync.Retrying != 1 || p.Sync.Rounds != 1 || p.SyncDue(now) {
		t.Fatal(p.Sync, err)
	}
	now = p.Sync.NextPending
	plan = getPlan()
	if len(plan.Request.Keys) != 1 || plan.Request.Keys[0] != "media/failed" {
		t.Fatal(plan)
	}
	if err := r.DeferChanges(plan, "agent busy"); err != nil {
		t.Fatal(err)
	}
	if plan := getPlan(); plan.Request.ParentID != 0 {
		t.Fatal("hot event retry", plan)
	}
	now = now.Add(time.Minute)
	plan = getPlan()
	if plan.Request.Limit != 32 || len(plan.Request.Keys) != 1 {
		t.Fatal(plan)
	}
	commit(plan, changes.Result{Checked: 1})
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 0 || p.Sync.LastProblem != "" || p.Sync.Retrying != 0 || p.Sync.EventFailures != 0 {
		t.Fatal(p.Sync, err)
	}
}

func TestSyncFailedWritesUseFreshKeysBoundRetriesAndSurviveResume(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "master.db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "writes")
	if err != nil {
		t.Fatal(err)
	}
	available := map[string]bool{"a": true}
	first, err := r.Assign(p.ID, p.Generation, 1, objects("media/write"))
	if err != nil {
		t.Fatal(err)
	}
	fail := func(c Child) {
		t.Helper()
		record := finished(c)
		record.Status = execution.Failed
		record.Results = []execution.ItemResult{{ID: c.Job.Items[0].ID, Status: execution.ItemFailed, Error: "write failed"}}
		record.Counters = execution.Counters{Total: 1, Failed: 1, TotalBytes: 1024, FailedBytes: 1024}
		if err := r.Observe(p.ID, p.Generation, c.Job.Number, record); err != nil {
			t.Fatal(err)
		}
	}
	fail(first)
	if err := r.ScanProgress(p.ID, p.Generation, 1, 1024, 1, true, ""); err != nil {
		t.Fatal(err)
	}
	if done, err := r.FinishIfReady(p.ID, p.Generation); err != nil || done {
		t.Fatal(done, err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		p, err = r.Get(p.ID)
		if err != nil || p.Sync.Pending != 1 || p.Sync.Retrying != 1 || p.Sync.LastProblem != "write failed" || p.SyncDue(now) {
			t.Fatal(p.Sync, err)
		}
		now = p.Sync.NextPending
		plan, err := r.PlanChanges(p.ID, p.Generation, 2)
		if err != nil || len(plan.Request.Keys) != 1 || plan.Request.Keys[0] != "media/write" {
			t.Fatal(plan, err)
		}
		probe := changes.Result{Checked: 1, Objects: objects("media/write")}
		probe.Objects[0].VersionID = "new-version"
		children, err := r.CommitChanges(plan, probe, available, nil)
		if err != nil || len(children) != 1 || children[0].WriteFailures[children[0].Job.Items[0].ID] != attempt {
			t.Fatal(children, err)
		}
		fail(children[0])
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 0 || p.FailedChildren != 4 || p.Sync.Retrying != 0 {
		t.Fatal(p, err)
	}
	if _, err = r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = r.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	p, err = r.Resume(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	prepareResume(t, r, p)
	if err := r.Resumed(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Outstanding(p.ID, 0, 8); err != nil || len(got) > 0 {
		t.Fatal("replayed old versions", got, err)
	}
	if _, err := r.BeginRetry(p.ID, p.Generation, []Child{first}); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if err := r.Recheck(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if plan, err := r.PlanChanges(p.ID, p.Generation, 64); err != nil || !plan.Request.Reconcile {
		t.Fatal(plan, err)
	}
}

func TestSyncManualRetryOnlyOpenFailuresSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "page")
	if err != nil {
		t.Fatal(err)
	}
	all := append(objects("media/a"), objects("media/b")...)
	all = append(all, objects("media/good")...)
	c, err := r.Assign(p.ID, p.Generation, 1, all)
	if err != nil {
		t.Fatal(err)
	}
	rec := finished(c)
	rec.Status = execution.PartialFailed
	rec.Counters = execution.Counters{Total: 3, TotalBytes: 3072, Failed: 2, FailedBytes: 2048, Succeeded: 1, SucceededBytes: 1024}
	for i, it := range c.Job.Items {
		result := execution.ItemResult{ID: it.ID, Status: execution.ItemFailed, Error: "write refused"}
		if i == 2 {
			result.Status = execution.ItemSucceeded
			result.Error = ""
		}
		rec.Results = append(rec.Results, result)
	}
	if err := r.Observe(p.ID, p.Generation, 1, rec); err != nil {
		t.Fatal(err)
	}
	if err := r.ScanProgress(p.ID, p.Generation, 3, 3072, 1, true, ""); err != nil {
		t.Fatal(err)
	}
	if done, err := r.FinishIfReady(p.ID, p.Generation); err != nil || done {
		t.Fatal(done, err)
	}
	if _, _, err := r.RetrySyncFailures(p.ID, p.Generation+1, 1); !errors.Is(err, ErrGeneration) {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		n, more, err := r.RetrySyncFailures(p.ID, p.Generation, 1)
		if err != nil || n != 1 || more != (i == 0) {
			t.Fatal(n, more, err)
		}
		if i == 0 {
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, r = openTest(t, path)
			r.now = func() time.Time { return now }
		}
	}
	plan, err := r.PlanChanges(p.ID, p.Generation, 64)
	if err != nil || plan.Request.Reconcile || !plan.Request.ReportUnchanged || len(plan.Request.Keys) != 2 || plan.Request.Keys[0] == "media/good" || plan.Request.Keys[1] == "media/good" {
		t.Fatal(plan, err)
	}
	if _, err := r.CommitChanges(plan, changes.Result{Checked: 2, Unchanged: []string{"media/good"}}, nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	// Only a successful check of these exact keys can close the exceptions.
	if _, err := r.CommitChanges(plan, changes.Result{Checked: 2, Unchanged: plan.Request.Keys}, nil, nil); err != nil {
		t.Fatal(err)
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Unresolved != 0 || p.Sync.UnresolvedBytes != 0 || p.Sync.Retrying != 0 || p.Sync.Pending != 0 || p.Sync.LastProblem != "" || p.Sync.Received != 0 {
		t.Fatal(p.Sync, err)
	}
	if n, more, err := r.RetrySyncFailures(p.ID, p.Generation, 100); n != 0 || more || err != nil {
		t.Fatal(n, more, err)
	}
	var resolved int
	if err := r.VisitExceptions(t.Context(), ExceptionFilter{ParentID: p.ID}, func(e Exception) error {
		if e.RetryStatus != ExceptionSkipped || e.RetryCount != 1 {
			t.Fatal(e)
		}
		resolved++
		return nil
	}); err != nil || resolved != 2 {
		t.Fatal(err, resolved)
	}
}
