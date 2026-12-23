package master

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestComparisonPartitionCoveragePagesAndRestarts(t *testing.T) {
	f := newAgentHTTPFixture(t)
	ctx := t.Context()
	repo := inventory.New(f.db)
	names := make([]string, 32*inventory.MaxBatchKeys+2)
	for i := range names {
		names[i] = fmt.Sprintf("分配/%05d", i)
	}
	attach := func(id, parent int64, keys []string) string {
		t.Helper()
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(keys, "\n")+"\n")))
		d := inventory.Descriptor{ID: hash, Name: "keys.incr", ContentSHA256: hash, Binding: hash, SpecSHA256: hash}
		if _, err := repo.Begin(ctx, d); err != nil {
			t.Fatal(err)
		}
		count := 0
		for i := 0; i < len(keys); i += inventory.MaxBatchKeys {
			count++
			if _, err := repo.Put(ctx, inventory.Batch{ID: hash, Number: count, Keys: keys[i:min(i+inventory.MaxBatchKeys, len(keys))]}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := repo.Seal(ctx, inventory.Seal{ID: hash, BatchCount: count, UniqueCount: int64(len(keys))}); err != nil {
			t.Fatal(err)
		}
		if err := f.db.Update(func(tx *state.Tx) error { return inventory.BindTaskTx(tx, hash, id, hash) }); err != nil {
			t.Fatal(err)
		}
		putBatchTask(t, f, task.Parent{ID: id, Spec: task.Spec{RecoveryOf: parent, InventoryID: hash}})
		return hash
	}
	putBatchTask(t, f, task.Parent{ID: 1})
	manifest := attach(2, 1, names)
	attach(3, 2, names[:2])
	initial := comparisonGroup{
		ID: "nested", TaskID: 1, Active: true, SourceKeys: comparisonKeySample(names...), NextTarget: 1,
		Parts: []comparisonPart{{TaskID: 1, Status: "EMPTY"}, {TaskID: 2, Status: "PENDING"}, {TaskID: 3, Status: "PENDING"}},
	}
	if err := f.db.Update(func(tx *state.Tx) error { return saveGroup(tx, initial) }); err != nil {
		t.Fatal(err)
	}
	c := f.master.comparisons
	batchStep(t, c, 1)
	mid := batchGroup(t, c, 1)
	if mid.NextTarget != 1 || mid.AfterKey == "" || mid.TargetKeys[1].Count != 32*inventory.MaxBatchKeys {
		t.Fatal("expected a bounded turn", mid)
	}
	code, reply := comparisonGet(t, f, "GET", "/api/master/tasks/1/comparison-group", "", nil)
	if code != 200 || reply["data"].(map[string]any)["coverageCursor"] != nil {
		t.Fatal("a manifest cursor reached the client", reply)
	}
	restarted := newComparisonAPI(f.master)
	batchStep(t, restarted, 1)
	done := batchGroup(t, restarted, 1)
	if done.NextTarget != 0 || done.AfterKey != "" || len(done.TargetKeys) != 3 || done.TargetKeys[0] != comparisonKeySample() ||
		done.TargetKeys[1] != comparisonKeySample(names[2:]...) || done.TargetKeys[2] != comparisonKeySample(names[:2]...) {
		t.Fatal("incorrect nested allocation", done)
	}
	// A missing inventory-index row must never certify a different set
	// just because the sealed header still claims the original count.
	_, index, err := repo.Keys(ctx, manifest, "", 1)
	if err != nil || index == "" {
		t.Fatal(err, index)
	}
	initial.ID = "damaged"
	if err := f.db.Update(func(tx *state.Tx) error {
		if err := tx.Delete("inventory-keys", index); err != nil {
			return err
		}
		return saveGroup(tx, initial)
	}); err != nil {
		t.Fatal(err)
	}
	batchStep(t, restarted, 1)
	batchStep(t, restarted, 1)
	if damaged := batchGroup(t, restarted, 1); damaged.NextTarget != 0 || len(damaged.TargetKeys) != 0 || damaged.coversTarget(1) {
		t.Fatal("incomplete inventory treated as verified", damaged)
	}
}

// Simulate a pre-coverage database. An Agent can finish a direct comparison
// before the Master has read the old child assignments.
func TestComparisonCoverageBackfillSurvivesRestart(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	a, node := batchAgent(t, f, "legacy-coverage")
	p := batchTask(t, 1, node)
	p.ChildCount, p.FinishedChildren, p.DispatchedObjects = 35, 35, 35
	putBatchTask(t, f, p)
	var keys objectfilter.Coverage
	err := f.db.Update(func(tx *state.Tx) error {
		for i := 1; i <= p.ChildCount; i++ {
			name := fmt.Sprintf("%s%d-中文.png", p.Spec.Prefix, i)
			keys.Add(name)
			child := task.Child{Job: execution.Job{ParentID: p.ID, Number: i, Items: []execution.Item{{Source: transferstore.Object{Key: name}}}}}
			if err := tx.Put("master-task-children", fmt.Sprintf("%020d/%010d", p.ID, i), child); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c := f.master.comparisons
	id := startTrackedComparison(t, f, p.ID, 202)
	r, ok := a.progress(id)
	if !ok {
		t.Fatal("missing comparison")
	}
	r.Status, r.Compared, r.Matched, r.SourceKeys = comparison.StateCompleted, 35, 35, keys
	a.put(r, nil)
	c.observeDirect(id, r, nodeSession(node))
	g := batchGroup(t, c, p.ID)
	if !g.Active || g.NextChild != 1 {
		t.Fatalf("completion escaped coverage check: %+v", g)
	}
	if next, err := c.stepGroup(t.Context(), p.ID); err != nil || !next {
		t.Fatal(next, err)
	}
	g = batchGroup(t, c, p.ID)
	if g.NextChild != 33 || g.SourceKeys.Count != 32 || !g.Active {
		t.Fatal(g)
	}
	c = newComparisonAPI(f.master)
	if next, err := c.stepGroup(t.Context(), p.ID); err != nil || !next {
		t.Fatal(next, err)
	}
	if done := batchStep(t, c, p.ID); done.Status != "COMPLETED" {
		t.Fatal(done)
	}
	if got := c.taskSummary(t.Context(), p); got == nil || got.State != "MATCHED" || got.Objects != 35 {
		t.Fatal(got)
	}
	if len(a.calledWith("comparison_start")) != 1 {
		t.Fatal("observer started work twice")
	}
	// Change one name while retaining the source count and a complete result.
	other := startTrackedComparison(t, f, p.ID, 202)
	r, _ = a.progress(other)
	changed := keys
	changed.Sum[0]++
	r.Status, r.Compared, r.Matched, r.SourceKeys = comparison.StateCompleted, 35, 35, changed
	a.put(r, nil)
	for range 3 {
		if _, err := c.stepGroup(t.Context(), p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if g := batchGroup(t, c, p.ID); g.Active || g.Parts[0].Status != "COMPLETED" {
		t.Fatal(g)
	}
	if got := c.taskSummary(t.Context(), p); got != nil {
		t.Fatal("same count is not the same task", got)
	}
}
