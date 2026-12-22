package task

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Model a database created before recovery links existed. The submission
// receipts and the original parent rows are the only evidence available.
func TestRecoverySummaryFromReceipts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	db, repo := openTest(t, path)
	defer db.Close()
	end := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	parent := Parent{ID: 1, Generation: 1, Spec: testSpec(), ScanComplete: true,
		Status: "PARTIAL_FAILED", FinishedAt: &end, ScannedObjects: 10, DispatchedObjects: 10,
		Counters: execution.Counters{Succeeded: 6, Failed: 4}}
	part := func(id, source, count int64) Parent {
		p := Parent{ID: id, Generation: 1, Spec: testSpec(), Status: "COMPLETED",
			CreatedAt: end.Add(time.Duration(id) * time.Minute), ScanComplete: true,
			ScannedObjects: count, DispatchedObjects: count, Counters: execution.Counters{Succeeded: count}}
		finished := p.CreatedAt.Add(time.Second)
		p.FinishedAt, p.Spec.InventoryID, p.Spec.RecoveryOf = &finished, digest(id), source
		return p
	}
	a, b := part(2, 1, 2), part(3, 1, 2)
	save := func(rows ...Parent) {
		t.Helper()
		if err := db.Update(func(tx *state.Tx) error {
			for _, p := range rows {
				if err := tx.Put("master-tasks", key(p.ID), p); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(status string, written, skipped int64, ids ...int64) {
		t.Helper()
		sums, err := repo.RecoverySummaries([]Parent{parent})
		s := sums[parent.ID]
		if err != nil || s.Status != status || s.Written != written || s.Skipped != skipped ||
			!slices.Equal(s.TaskIDs, ids) || (status != "" && s.Total != 4) {
			t.Fatalf("want %s (%d written, %d skipped) via %v, got %+v, err %v", status, written, skipped, ids, s, err)
		}
	}
	checkTree := func(ids ...int64) {
		t.Helper()
		tree, err := repo.ComparisonTree(parent.ID)
		if len(ids) == 0 {
			if err != ErrConflict || tree != nil {
				t.Fatalf("unsafe comparison tree: %v %v", tree, err)
			}
			return
		}
		if err != nil || len(tree) != len(ids) {
			t.Fatalf("comparison tree: %v, expected %v, err: %v", tree, ids, err)
		}
		for i, id := range ids {
			if tree[i].ID != id {
				t.Fatal(tree, ids)
			}
		}
	}
	save(parent, a, b)
	if err := db.Update(func(tx *state.Tx) error {
		return tx.Put(recoveryReceipts, digest(1), []int64{2, 3})
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := repo.EnsureRecoveryIndex(); err != nil {
			t.Fatal(err)
		}
		check("RECOVERED", 4, 0, 2, 3)
	}
	b.Counters = execution.Counters{Succeeded: 1, Skipped: 1}
	save(b)
	check("RECOVERY_REVIEW", 3, 1, 2, 3)
	b.Status, b.Counters = "RUNNING", execution.Counters{Succeeded: 1}
	save(b)
	check("RECOVERING", 3, 0, 2, 3)
	checkTree()
	b.Status, b.Counters.Failed = "PARTIAL_FAILED", 1
	save(b)
	check("RECOVERY_INCOMPLETE", 3, 0, 2, 3)
	// Redirect the single remaining failure one more time.
	save(part(4, 3, 1))
	if err := db.Update(func(tx *state.Tx) error {
		return indexRecovery(tx, []int64{4}, false)
	}); err != nil {
		t.Fatal(err)
	}
	check("RECOVERED", 4, 0, 2, 3)
	checkTree(1, 2, 3, 4)
	if tree, err := repo.ComparisonTree(4); err != nil || len(tree) != 4 || tree[0].ID != 1 {
		t.Fatal("nested shortcut", tree, err)
	}
	b.Deleted = true
	save(b)
	check("RECOVERY_REVIEW", 2, 0, 2)
	checkTree()
	b.Deleted = false
	b.Spec.Source.Bucket = "unrelated"
	save(b)
	check("RECOVERY_REVIEW", 2, 0, 2)
	checkTree()
	// A new plan cannot count successes twice or hide an item excluded
	// from the manifest for manual review.
	save(part(5, 1, 3))
	if err := db.Update(func(tx *state.Tx) error {
		return indexRecovery(tx, []int64{5}, false)
	}); err != nil {
		t.Fatal(err)
	}
	check("RECOVERY_REVIEW", 3, 0, 5)
	checkTree(1, 5)
	if tree, err := repo.ComparisonTree(4); err != ErrConflict || tree != nil {
		t.Fatal("old allocation should be unavailable", tree, err)
	}
	parent.Generation++
	save(parent)
	check("", 0, 0)
	checkTree(1)
}

func TestRecoveryReceiptOrderAndGeneration(t *testing.T) {
	db, repo := openTest(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer db.Close()
	end := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	original := Parent{ID: 1, Generation: 1, Spec: testSpec(), ScanComplete: true, Status: "FAILED",
		FinishedAt: &end, ScannedObjects: 1, DispatchedObjects: 1, Counters: execution.Counters{Failed: 1}}
	// The second original ran again after the earlier allocation.
	retried := original
	later := end.Add(time.Hour)
	retried.ID, retried.Generation, retried.FinishedAt = 2, 2, &later
	if err := db.Update(func(tx *state.Tx) error {
		put := func(p Parent) error { return tx.Put("master-tasks", key(p.ID), p) }
		if err := put(original); err != nil {
			return err
		}
		if err := put(retried); err != nil {
			return err
		}
		for id, source := range map[int64]int64{3: 1, 4: 2, 5: 1} {
			p := Parent{ID: id, Generation: 1, Spec: testSpec(), ScanComplete: true, Status: "COMPLETED", CreatedAt: end.Add(time.Second),
				ScannedObjects: 1, DispatchedObjects: 1, Counters: execution.Counters{Succeeded: 1}}
			p.Spec.RecoveryOf, p.Spec.InventoryID = source, digest(id)
			if err := put(p); err != nil {
				return err
			}
		}
		// Digests sort independently of task IDs. Exercise both scan pages.
		if err := tx.Put(recoveryReceipts, key(1), []int64{5}); err != nil {
			return err
		}
		for i := int64(2); i <= 130; i++ {
			if err := tx.Put(recoveryReceipts, key(i), []int64{3, 4}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.EnsureRecoveryIndex(); err != nil {
		t.Fatal(err)
	}
	sums, err := repo.RecoverySummaries([]Parent{original, retried})
	if err != nil || len(sums) != 1 || !slices.Equal(sums[1].TaskIDs, []int64{5}) {
		t.Fatal(sums, err)
	}
}
