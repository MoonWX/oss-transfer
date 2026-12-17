package task

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSyncCopyTagsSurviveRestartAndProtectExternalWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	spec := syncTestSpec()
	spec.ConflictPolicy = execution.ConflictOverwriteChanged
	p, _, err := r.Create(spec, "copy-tags")
	if err != nil {
		t.Fatal(err)
	}
	key := "media/large"
	source := transferstore.Object{Key: key, Size: 1024, ETag: "initial", ModifiedAt: now}
	old, err := r.Assign(p.ID, 1, 1, []transferstore.Object{source})
	if err != nil {
		t.Fatal(err)
	}
	observe := func(c Child, tag string) transferstore.Object {
		t.Helper()
		item := c.Job.Items[0]
		target := transferstore.Object{Key: item.DestinationKey, Size: item.Source.Size, ETag: tag, ModifiedAt: now}
		rec := finished(c)
		rec.UpdatedAt = now
		rec.Results = []execution.ItemResult{{ID: item.ID, Status: execution.ItemSucceeded, Target: target, TargetCommitted: true}}
		if err := r.Observe(p.ID, 1, c.Job.Number, rec); err != nil {
			t.Fatal(err)
		}
		return target
	}
	// An update arrives before the first multipart write is published.
	syncNotify(t, r, p, key)
	dst := observe(old, "original-17")
	if err := r.ScanProgress(p.ID, 1, 1, 1024, 1, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.FinishIfReady(p.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = func() time.Time { return now }
	available := map[string]bool{"a": true}
	probe := func(plan ChangePlan, version string, to transferstore.Object) []Child {
		t.Helper()
		if !plan.Request.CheckCopies || !plan.Request.ReportUnchanged {
			t.Fatal("receipt lost", plan.Request)
		}
		src := source
		src.ETag = version
		proof, ok := execution.CopyTags(src, to)
		if !ok {
			t.Fatal("no proof")
		}
		result := changes.Result{Checked: 1, CopyChecks: []changes.CopyCheck{{Source: src, Target: proof.Target}}}
		children, err := r.CommitChanges(plan, result, available, nil)
		if err != nil {
			t.Fatal(err)
		}
		return children
	}
	plan := syncPlan(t, r, p, 8)
	// A forged or mixed check cannot remove the valid pending notification.
	pair, _ := execution.CopyTags(source, dst)
	for _, bad := range []changes.Result{
		{Checked: 1, CopyChecks: []changes.CopyCheck{{Source: source, Target: "wrong"}}},
		{Checked: 1, Unchanged: []string{key}, CopyChecks: []changes.CopyCheck{{Source: source, Target: pair.Target}}},
	} {
		if _, err := r.CommitChanges(plan, bad, available, nil); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	next := probe(plan, "second", dst)
	if len(next) != 1 || next[0].Job.ConflictPolicy != execution.ConflictOverwriteChanged || next[0].Job.Items[0].PreviousCopy == nil {
		t.Fatal(next)
	}
	persisted, err := r.Children(p.ID, 1, 2)
	if err != nil || len(persisted) != 1 || persisted[0].Job.Items[0].PreviousCopy == nil {
		t.Fatal("lost precondition", err)
	}
	dst = observe(next[0], "second-17")
	syncNotify(t, r, p, key)
	if rows := probe(syncPlan(t, r, p, 8), "second", dst); len(rows) != 0 {
		t.Fatal("duplicate event copied the same version")
	}
	other := dst
	other.ETag = "external-17"
	syncNotify(t, r, p, key)
	if rows := probe(syncPlan(t, r, p, 8), "third", other); len(rows) != 0 {
		t.Fatal("external update overwritten")
	}
	// A lost event is repaired using the same receipt.
	now = now.Add(16 * time.Minute)
	plan = syncPlan(t, r, p, 8)
	if !plan.Request.Reconcile {
		t.Fatal("missing repair")
	}
	recovered := probe(plan, "third", dst)
	if len(recovered) != 1 || recovered[0].Job.Items[0].PreviousCopy == nil {
		t.Fatal("missed same-size change in repair", recovered)
	}
}

// An upgrade may encounter both early and late successful writes to the
// same key. Resume the history pass from disk without losing a live event.
func TestSyncCopyIndexUpgradePageRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	clock := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return clock }
	spec := syncTestSpec()
	spec.ConflictPolicy = execution.ConflictOverwriteChanged
	p, _, err := r.Create(spec, "history")
	if err != nil {
		t.Fatal(err)
	}
	const name = "media/movie"
	const count = copyHistoryPage + 1
	src := transferstore.Object{Key: name, Size: 1024}
	var written transferstore.Object
	for i := 1; i <= count; i++ {
		src.ETag = fmt.Sprintf("src-%d", i)
		child, err := r.Assign(p.ID, 1, i, []transferstore.Object{src})
		if err != nil {
			t.Fatal(err)
		}
		record := finished(child)
		written = transferstore.Object{Key: child.Job.Items[0].DestinationKey, ETag: fmt.Sprintf("dst-%d", i), Size: 1024}
		record.Results = []execution.ItemResult{{ID: child.Job.Items[0].ID, Target: written, TargetCommitted: true, Status: execution.ItemSucceeded}}
		if err := r.Observe(p.ID, 1, i, record); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.ScanProgress(p.ID, 1, count, count*1024, count, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.FinishIfReady(p.ID, 1); err != nil {
		t.Fatal(err)
	}
	// Model a task saved before the new fields and index existed.
	if err := db.Update(func(tx *state.Tx) error {
		old, err := get(tx, p.ID)
		if err != nil {
			return err
		}
		old.Sync.CopyIndexReady = false
		old.Sync.HasCopyTags = false
		if err := tx.Delete(syncCopyTags, indexKey(p.ID, name)); err != nil {
			return err
		}
		return r.save(tx, old)
	}); err != nil {
		t.Fatal(err)
	}
	read := func() Parent {
		t.Helper()
		current, err := r.Get(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	snapshot := read()
	syncNotify(t, r, p, name)
	if !snapshot.NeedsSyncCopyIndex() || syncPlan(t, r, p, 8).Request.ParentID != 0 {
		t.Fatal("probed before the receipts were complete")
	}
	if err := r.AdvanceSyncCopyIndex(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := r.AdvanceSyncCopyIndex(snapshot); !errors.Is(err, ErrState) {
		t.Fatal("repeated stale page", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = func() time.Time { return clock }
	snapshot = read()
	if snapshot.Sync.CopyThrough != copyHistoryPage || snapshot.Sync.Pending != 1 || !snapshot.NeedsSyncCopyIndex() {
		t.Fatal(snapshot.Sync)
	}
	if err := r.AdvanceSyncCopyIndex(snapshot); err != nil {
		t.Fatal(err)
	}
	latest := read()
	if latest.NeedsSyncCopyIndex() || !latest.Sync.HasCopyTags || latest.Sync.CopyThrough != 0 || latest.Sync.Pending != 1 {
		t.Fatal(latest.Sync)
	}
	src.ETag = "new"
	proof, _ := execution.CopyTags(src, written)
	check := changes.CopyCheck{Source: src, Target: proof.Target}
	children, err := r.CommitChanges(syncPlan(t, r, latest, 8), changes.Result{Checked: 1, CopyChecks: []changes.CopyCheck{check}}, map[string]bool{"a": true}, nil)
	if err != nil || len(children) != 1 || children[0].Job.Items[0].PreviousCopy == nil {
		t.Fatal("missing prior write", err)
	}
}
