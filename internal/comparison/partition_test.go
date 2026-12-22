package comparison

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func testPartition(t *testing.T) (*inventory.Repository, func(int64, ...string) Manifest) {
	t.Helper()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return inventory.New(db), func(task int64, keys ...string) Manifest {
		t.Helper()
		id := fmt.Sprintf("%064x", task)
		d := inventory.Descriptor{ID: id, ParentID: task, Name: "part.incr", ContentSHA256: inventory.KeyDigest(keys), SpecSHA256: id, Binding: id}
		if err := db.Update(func(tx *state.Tx) error { return inventory.SealKeysTx(t.Context(), tx, d, keys) }); err != nil {
			t.Fatal(err)
		}
		return Manifest{ID: id, TaskID: task, Count: int64(len(keys))}
	}
}

func partitionRequest(p Partition) Request {
	r := request()
	r.Scope, r.Mode = TaskPrefix, SizeOnly
	r.Selection = &TaskSelection{TaskID: 2, Scope: changes.Scope{Prefix: "src/", Filters: []objectfilter.Rule{{Action: "EXCLUDE", Type: "REGEX", Pattern: "草稿"}}}, Partition: &p}
	r.ProtectScope()
	return r
}

func TestPartitionRoutesNestedAndMissingKeys(t *testing.T) {
	repo, manifest := testPartition(t)
	first := manifest(17, "src/北京📷", "src/alpha", "src/已删除", "src/again")
	second := manifest(18, "src/other")
	moved := manifest(21, "src/again")
	a, b := newEngineStore(), newEngineStore()
	for _, k := range []string{"北京📷", "alpha", "again", "other", "stay", "草稿"} {
		a.put("src/"+k, "abc")
		b.put("backup/"+k, "abc")
	}
	b.put("backup/北京📷", "xyz")
	run := func(part Partition, after, mode string) []Row {
		t.Helper()
		r := partitionRequest(part)
		r.Mode = mode
		var rows []Row
		if err := Run(t.Context(), r, a, b, nil, RunOptions{Inventory: repo, Workers: 4, StartAfter: after}, func(row Row) error { rows = append(rows, row); return nil }); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	root := Partition{TargetTaskID: 2, Expected: 1, Exclude: []Manifest{first, second}}
	if rows := run(root, "", SizeOnly); len(rows) != 1 || rows[0].Key != "stay" || rows[0].Status != StatusMatch {
		t.Fatal(rows)
	}
	lists := len(a.listLog) + len(b.listLog)
	child := Partition{TargetTaskID: 17, Expected: 3, Include: &first, Exclude: []Manifest{moved}}
	rows := run(child, "", SizeOnly)
	if len(rows) != 3 || rows[0].Key != "alpha" || rows[1].Key != "北京📷" || rows[1].Status != StatusMatch || rows[1].DestinationKey != "backup/北京📷" || rows[2].Status != StatusBothMissing || a.opens.Load()+b.opens.Load() != 0 {
		t.Fatal(rows)
	}
	resumed := run(child, "alpha", "content")
	if len(resumed) != 2 || resumed[0].Key != "北京📷" || resumed[0].Status != StatusDifferent || resumed[1].Status != StatusBothMissing {
		t.Fatal(resumed)
	}
	for _, m := range []Manifest{second, moved} {
		rows = run(Partition{TargetTaskID: m.TaskID, Expected: 1, Include: &m}, "", SizeOnly)
		if len(rows) != 1 || rows[0].Status != StatusMatch || !slices.Contains([]string{"again", "other"}, rows[0].Key) {
			t.Fatal(rows)
		}
	}
	if len(a.listLog)+len(b.listLog) != lists {
		t.Fatal("listed an inventory target")
	}
}

func TestPartitionNeverWidensOnLostOrInvalidInventory(t *testing.T) {
	repo, manifest := testPartition(t)
	a, b := newEngineStore(), newEngineStore()
	m := manifest(17, "src/name")
	other := manifest(18, "src/other")
	reject := func(r Request, inv *inventory.Repository) {
		t.Helper()
		err := Run(context.Background(), r, a, b, nil, RunOptions{Inventory: inv}, func(Row) error { t.Fatal("unexpected row"); return nil })
		if !errors.Is(err, errPartition) {
			t.Fatalf("%+v: %v", r, err)
		}
	}
	part := Partition{Include: &m, TargetTaskID: 17, Expected: 1}
	r := partitionRequest(part)
	if r.RequiredProtocol() != PartitionProtocol || r.Scope != "v5-task-prefix" || r.PublicScope() != "prefix" {
		t.Fatal(r)
	}
	reject(r, nil)
	bad := r
	bad.Selection = r.Selection.clone()
	bad.Selection.Partition.Include.TaskID = 18
	if r.sameDefinition(bad) || m.TaskID != 17 {
		t.Fatal("partition was not cloned")
	}
	reject(bad, repo)
	bad.Selection.Partition = nil
	reject(bad, repo)
	bad = r
	bad.Scope = "v4-task-prefix"
	reject(bad, repo)
	for _, invalid := range []Partition{
		{TargetTaskID: 2, Exclude: []Manifest{m, m}},
		{TargetTaskID: 17, Include: &m, Exclude: []Manifest{other}},
		{TargetTaskID: 17, Include: &Manifest{ID: other.ID, TaskID: 17, Count: 1}, Expected: 1},
		{TargetTaskID: 17, Include: &Manifest{ID: fmt.Sprintf("%064x", 200), TaskID: 17, Count: 1}, Expected: 1},
		{TargetTaskID: 2, Exclude: []Manifest{manifest(19, "src/草稿")}},
	} {
		reject(partitionRequest(invalid), repo)
	}
	if len(a.listLog)+len(b.listLog) > 0 || a.stats.Load()+b.stats.Load() != 0 {
		t.Fatal("storage was accessed")
	}
}

func TestPartitionExactKeyAndEmptyIntermediateTarget(t *testing.T) {
	repo, manifest := testPartition(t)
	m, n := manifest(17, "src/a"), manifest(20, "src/a")
	a, b := newEngineStore(), newEngineStore()
	a.put("src/a", "data")
	b.put("renamed", "data")
	for _, part := range []Partition{
		{TargetTaskID: 2, Exclude: []Manifest{m}},
		{TargetTaskID: 17, Include: &m, Exclude: []Manifest{n}},
		{TargetTaskID: 20, Include: &n, Expected: 1},
	} {
		r := partitionRequest(part)
		r.SourcePrefix, r.DestinationPrefix, r.Scope = "src/a", "renamed", TaskObject
		r.Selection.Scope = changes.Scope{ObjectKey: "src/a"}
		r.ProtectScope()
		count := int64(0)
		if err := Run(t.Context(), r, a, b, nil, RunOptions{Inventory: repo}, func(row Row) error {
			if row.Status != StatusMatch {
				t.Fatal(row)
			}
			count++
			return nil
		}); err != nil || count != part.Expected {
			t.Fatal(err, count)
		}
	}
	if a.stats.Load() != 1 || b.stats.Load() != 1 {
		t.Fatal("object was inspected at multiple destinations")
	}
}

// A real recovery list can span both inventory batches and comparison
// pages. Resume must use the relative key, even if allocation order differs
// from bytewise iteration order.
func TestPartitionAcrossPages(t *testing.T) {
	repo, manifest := testPartition(t)
	a, b := newEngineStore(), newEngineStore()
	const count = 2*comparisonListPageSize + 1
	keys := make([]string, count)
	key := func(i int) string { return fmt.Sprintf("相册/照片 📷+%05d.jpg", i) }
	for i := range count {
		name := key(i)
		keys[count-1-i] = "src/" + name
		a.put("src/"+name, "a")
		b.put("backup/"+name, "a")
	}
	m := manifest(17, keys...)
	r := partitionRequest(Partition{TargetTaskID: 17, Include: &m, Expected: count})
	for _, offset := range []int{0, comparisonListPageSize, count} {
		options := RunOptions{Inventory: repo, Workers: 5}
		if offset > 0 {
			options.StartAfter = key(offset - 1)
		}
		n := offset
		err := Run(t.Context(), r, a, b, nil, options, func(row Row) error {
			if row.Key != key(n) || row.Status != StatusMatch {
				return fmt.Errorf("after %d: row %d received %q %s", offset, n, row.Key, row.Status)
			}
			n++
			return nil
		})
		if err != nil || n != count {
			t.Fatal(offset, n, err)
		}
	}
	if len(a.listLog)+len(b.listLog) > 0 || a.stats.Load() != count+count-comparisonListPageSize || a.stats.Load() != b.stats.Load() {
		t.Fatal("unexpected reads", a.stats.Load(), b.stats.Load())
	}
}
