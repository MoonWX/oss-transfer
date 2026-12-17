package task

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func syncPlan(t *testing.T, r *Repository, p Parent, limit int) ChangePlan {
	t.Helper()
	plan, err := r.PlanChanges(p.ID, p.Generation, limit)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
func syncNotify(t *testing.T, r *Repository, p Parent, keys ...string) {
	t.Helper()
	events := make([]Notification, len(keys))
	for i, k := range keys {
		events[i] = notify(k)
	}
	if _, err := r.EnqueueChanges(p.ID, events); err != nil {
		t.Fatal(err)
	}
}
func writePlan(t *testing.T, r *Repository, plan ChangePlan) []Child {
	t.Helper()
	result := changes.Result{Checked: len(plan.Request.Keys)}
	for _, k := range plan.Request.Keys {
		result.Objects = append(result.Objects, objects(k)...)
	}
	cs, err := r.CommitChanges(plan, result, map[string]bool{"a": true, "b": true}, nil)
	if err != nil || len(cs) == 0 {
		t.Fatal(plan.Request.Keys, cs, err)
	}
	return cs
}

func TestSyncParallelSkipsBusyTargetsAcrossRestartAndResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	spec := syncTestSpec()
	spec.MappingMode = "REPLACE_PREFIX"
	spec.ReplaceSourcePrefix = "media/"
	spec.TargetPrefix = "prefix/"
	p, _, err := r.Create(spec, "parallel")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	const a = "media/a"
	syncNotify(t, r, p, a)
	first := writePlan(t, r, syncPlan(t, r, p, 1))[0]
	if first.Job.Items[0].DestinationKey != "prefix/a" {
		t.Fatal(first.Job)
	}
	syncNotify(t, r, p, a, a, a)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	if plan := syncPlan(t, r, p, 1); plan.Request.ParentID != 0 {
		t.Fatal("same key admitted before first delivery finished")
	}
	syncNotify(t, r, p, "media/b")
	plan := syncPlan(t, r, p, 1)
	if !slices.Equal(plan.Request.Keys, []string{"media/b"}) {
		t.Fatal(plan.Request)
	}
	other := writePlan(t, r, plan)[0]
	if _, err = r.Assign(p.ID, p.Generation, 3, objects(a)); !errors.Is(err, ErrState) {
		t.Fatal("scanner bypassed event reservations", err)
	}
	if _, err = r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = r.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if p, err = r.Resume(p.ID); err != nil {
		t.Fatal(err)
	}
	prepareResume(t, r, p)
	if err = r.Resumed(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if plan = syncPlan(t, r, p, 1); plan.Request.ParentID != 0 {
		t.Fatal("resume released the key")
	}
	first.Job.Generation = p.Generation
	other.Job.Generation = p.Generation
	if err = r.Observe(p.ID, p.Generation, first.Job.Number, finished(first)); err != nil {
		t.Fatal(err)
	}
	plan = syncPlan(t, r, p, 1)
	if !slices.Equal(plan.Request.Keys, []string{a}) {
		t.Fatal("unrelated transfer stalled a new version", plan)
	}
	next := writePlan(t, r, plan)[0]
	old := finished(first)
	old.Status = execution.Running
	old.Attempt++
	if err := r.Observe(p.ID, p.Generation, first.Job.Number, old); err != nil {
		t.Fatal(err)
	}
	active, err := r.Outstanding(p.ID, 0, 20)
	if err != nil || len(active) != 2 || active[0].Job.Number != other.Job.Number || active[1].Job.Number != next.Job.Number {
		t.Fatal(active, err)
	}
	if _, err = r.CommitChanges(plan, changes.Result{Checked: 1}, nil, nil); !errors.Is(err, ErrState) {
		t.Fatal("replay", err)
	}
}

func TestSyncParallelReconciliationDefersOverlappingKeys(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprint(changed), func(t *testing.T) {
			db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
			defer db.Close()
			p, _, err := r.Create(syncTestSpec(), "repair")
			if err != nil {
				t.Fatal(err)
			}
			p = beginListening(t, r, p)
			syncNotify(t, r, p, "media/slow")
			first := writePlan(t, r, syncPlan(t, r, p, 8))[0]
			if err = r.Recheck(p.ID, p.Generation); err != nil {
				t.Fatal(err)
			}
			plan := syncPlan(t, r, p, 8)
			if !plan.Request.Reconcile || !plan.Request.ReportUnchanged {
				t.Fatal(plan)
			}
			// The check may have seen the old target just before it was overwritten.
			if !changed {
				if err = r.Observe(p.ID, p.Generation, 1, finished(first)); err != nil {
					t.Fatal(err)
				}
			}
			result := changes.Result{Checked: 2, Objects: objects("media/other")}
			if changed {
				result.Objects = append(result.Objects, objects("media/slow")...)
			} else {
				result.Unchanged = []string{"media/slow"}
			}
			children, err := r.CommitChanges(plan, result, map[string]bool{"a": true}, nil)
			if err != nil || len(children) != 1 || len(children[0].Job.Items) != 1 || children[0].Job.Items[0].Source.Key != "media/other" {
				t.Fatal(children, err)
			}
			if changed {
				if next := syncPlan(t, r, p, 8); next.Request.ParentID != 0 {
					t.Fatal("overlap")
				}
				if err = r.Observe(p.ID, p.Generation, 1, finished(first)); err != nil {
					t.Fatal(err)
				}
			}
			if next := syncPlan(t, r, p, 8); !slices.Equal(next.Request.Keys, []string{"media/slow"}) {
				t.Fatal("missed follow-up", next)
			}
			p, _ = r.Get(p.ID)
			if p.Sync.Rounds != 1 || p.Sync.Pending != 1 || p.Sync.Scheduled != 2 || p.Sync.Retrying != 0 {
				t.Fatal(p.Sync)
			}
		})
	}
}

func TestSyncParallelFullBusyPageAndNodeRoom(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	spec := syncTestSpec()
	spec.Nodes = testSpec().Nodes
	p, _, err := r.Create(spec, "limits")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	now := time.Unix(1700000000, 0)
	r.now = func() time.Time { return now }
	names := make([]string, changes.MaxBatch)
	for i := range names {
		names[i] = fmt.Sprintf("media/%03d", i)
	}
	syncNotify(t, r, p, names...)
	plan := syncPlan(t, r, p, len(names))
	result := changes.Result{Checked: len(names)}
	for _, k := range plan.Request.Keys {
		result.Objects = append(result.Objects, objects(k)...)
	}
	result.Objects[0].Size = 256 << 20
	left := map[string]int{"a": 1, "b": 2}
	original := maps.Clone(left)
	cs, err := r.CommitChanges(plan, result, map[string]bool{"a": true, "b": true}, left)
	if err != nil || len(cs) != 3 || !maps.Equal(left, original) {
		t.Fatal(cs, err)
	}
	if len(cs[0].Job.Items) != 1 || cs[0].Job.Items[0].Source.Size != 256<<20 {
		t.Fatal("large object not isolated")
	}
	seen := map[string]bool{}
	for _, c := range cs {
		left[c.Node.ID]--
		for _, item := range c.Job.Items {
			if seen[item.DestinationKey] {
				t.Fatal("duplicate target")
			}
			seen[item.DestinationKey] = true
		}
	}
	if len(seen) != len(names) || left["a"] != 0 || left["b"] != 0 {
		t.Fatal(len(seen), left)
	}
	syncNotify(t, r, p, names...)
	now = now.Add(time.Second)
	syncNotify(t, r, p, "media/next")
	next := syncPlan(t, r, p, 1)
	if !slices.Equal(next.Request.Keys, []string{"media/next"}) {
		t.Fatal("busy page starved the next key", next)
	}
}

func TestSyncParallelAssignmentRaceFencedByRevision(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	p, _, err := r.Create(syncTestSpec(), "race")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	syncNotify(t, r, p, "media/one")
	plan := syncPlan(t, r, p, 2)
	result := changes.Result{Checked: 1, Objects: objects("media/one")}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Go(func() {
			_, e := r.CommitChanges(plan, result, map[string]bool{"a": true}, nil)
			errs <- e
		})
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrState) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatal("multiple commits", success)
	}
}
func TestSyncGroupPacking(t *testing.T) {
	for n := 1; n <= changes.MaxBatch; n++ {
		for _, big := range []int{0, 1, n / 2, n} {
			var objects []transferstore.Object
			for i := range n {
				o := transferstore.Object{Key: fmt.Sprint(i), Size: 64}
				if i < big {
					o.Size = 64 << 20
				}
				objects = append(objects, o)
			}
			for _, slots := range []int{1, 2, 5, 16, 64} {
				groups := changeGroups(objects, slots, 2)
				seen := map[string]bool{}
				if len(groups) > slots || len(groups) > 16 {
					t.Fatal(n, big, slots)
				}
				for _, group := range groups {
					if len(group) == 0 {
						t.Fatal("empty job", n, big, slots)
					}
					for _, o := range group {
						if seen[o.Key] {
							t.Fatal("duplicate item")
						}
						seen[o.Key] = true
					}
				}
				if len(seen) != n {
					t.Fatal(n, big, slots)
				}
			}
		}
	}
}
