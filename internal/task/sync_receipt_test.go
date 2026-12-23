package task

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSyncReceiptSourceSwitchAndSharedWriter(t *testing.T) {
	for _, tc := range []struct {
		name            string
		shared, upgrade bool
	}{
		{"etag transition", false, false}, {"shared mount", true, false}, {"earlier schema", false, true}, {"old shared mount", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, r := openTest(t, filepath.Join(t.TempDir(), "master"))
			defer db.Close()
			now := time.Unix(1700000000, 0).UTC()
			r.now = func() time.Time { return now }
			spec := syncTestSpec()
			if tc.shared {
				dirs := downloadSpec("")
				dirs.Prefix, dirs.Sync, dirs.SharedLocalDestination = spec.Prefix, spec.Sync, true
				spec = dirs
			}
			spec.ConflictPolicy = execution.ConflictOverwriteChanged
			p, _, err := r.Create(spec, "changed")
			if err != nil {
				t.Fatal(err)
			}
			p = beginListening(t, r, p)
			const key = "media/transition"
			src := transferstore.Object{Key: key, Size: 1024, ETag: strings.Repeat("a", 32), ModifiedAt: now}
			syncNotify(t, r, p, key)
			children, err := r.CommitChanges(syncPlan(t, r, p, 1), changes.Result{Checked: 1, Objects: []transferstore.Object{src}}, map[string]bool{"a": true}, nil)
			if err != nil || len(children) != 1 {
				t.Fatal(children, err)
			}
			child := children[0]
			item := child.Job.Items[0]
			dest := src
			dest.Key = item.DestinationKey
			if tc.shared {
				dest.ETag = "local:writer-a"
			}
			record := finished(child)
			record.Results = []execution.ItemResult{{ID: item.ID, Status: execution.ItemSucceeded, Target: dest, TargetCommitted: true}}
			if err = r.Observe(p.ID, p.Generation, child.Job.Number, record); err != nil {
				t.Fatal(err)
			}
			if tc.upgrade {
				err = db.Update(func(tx *state.Tx) error {
					old, err := get(tx, p.ID)
					if err != nil {
						return err
					}
					old.Sync.CopyIndexVersion = 0
					old.Sync.CopyThrough = old.ChildCount
					old.Sync.HasSimpleCopies = false
					if err := tx.Delete(syncCopyTags, indexKey(p.ID, key)); err != nil {
						return err
					}
					return r.save(tx, old)
				})
				if err != nil {
					t.Fatal(err)
				}
				old, err := r.Get(p.ID)
				if err != nil || !old.NeedsSyncCopyIndex() {
					t.Fatal(old.Sync, err)
				}
				if err = r.AdvanceSyncCopyIndex(old); err != nil {
					t.Fatal(err)
				}
			}
			original, ok := execution.PublishedCopy(src, dest)
			if !ok {
				t.Fatal("missing original metadata")
			}
			// The source changes in the same second. A different mount has a
			// different local ETag even when it is looking at exactly the same file.
			src.ETag = "multi-v2-3"
			seen := dest
			if tc.shared {
				seen.ETag = "local:reader-b"
			}
			pair, ok := execution.CopyTags(src, seen)
			if !ok {
				t.Fatal("missing ambiguous check")
			}
			changed := changes.CopyCheck{Source: src, Target: pair.Target}
			syncNotify(t, r, p, key)
			if tc.shared {
				const extra = "media/new"
				syncNotify(t, r, p, extra)
				first := changes.Result{Checked: 2, Objects: objects(extra), CopyChecks: []changes.CopyCheck{changed}}
				children, err = r.CommitChanges(syncPlan(t, r, p, 2), first, map[string]bool{"a": true, "b": true}, map[string]int{"a": 0, "b": 1})
				if err != nil || len(children) != 1 || children[0].Node.ID != "b" || len(children[0].Job.Items) != 1 || children[0].Job.Items[0].Source.Key != extra {
					t.Fatal("blocked writer held unrelated key", children, err)
				}
				saved, err := r.Get(p.ID)
				if err != nil || saved.Sync.Pending != 1 || saved.Sync.Retrying != 1 {
					t.Fatal("unavailable writer dropped key", saved.Sync, err)
				}
				now = now.Add(3 * time.Second)
			}
			check := changes.Result{Checked: 1, CopyChecks: []changes.CopyCheck{changed}}
			children, err = r.CommitChanges(syncPlan(t, r, p, 2), check, map[string]bool{"a": true, "b": true}, map[string]int{"a": 1, "b": 3})
			if err != nil || len(children) != 1 || children[0].Node.ID != "a" {
				t.Fatal(children, err)
			}
			proof := children[0].Job.Items[0].PreviousCopy
			if proof == nil || *proof != original {
				t.Fatal("source transition lost publication evidence", proof)
			}
		})
	}
}

func TestSyncTransferReadMissingDoesNotResolve(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	r.now = func() time.Time { return now }
	p, _, err := r.Create(syncTestSpec(), "missing-read")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	const key = "media/late"
	syncNotify(t, r, p, key)
	for retry := 0; retry <= 3; retry++ {
		c := writePlan(t, r, syncPlan(t, r, p, 1))[0]
		rr := finished(c)
		rr.Counters = execution.Counters{Total: 1, TotalBytes: 1024, Skipped: 1, SkippedBytes: 1024}
		rr.Results = []execution.ItemResult{{ID: c.Job.Items[0].ID, Status: execution.ItemSkipped, Reconciliation: execution.ReasonSourceDeleted}}
		if err := r.Observe(p.ID, p.Generation, c.Job.Number, rr); err != nil {
			t.Fatal(err)
		}
		saved, err := r.Get(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if retry < 3 {
			if saved.Sync.Pending != 1 || saved.Sync.Retrying != 1 || saved.Sync.Unresolved != 0 {
				t.Fatal("read 404 lost", saved.Sync)
			}
			now = saved.Sync.NextPending
		} else if saved.Sync.Pending != 0 || saved.Sync.Unresolved != 1 {
			t.Fatal("exhaustion hidden", saved.Sync)
		}
	}
}

func TestSyncWriterReservationsPackRemainingSlots(t *testing.T) {
	plan := ChangePlan{writers: map[string]string{"a": "1", "b": "2", "c": "1"}}
	var input []transferstore.Object
	for _, k := range []string{"x", "a", "y", "b", "c", "z"} {
		input = append(input, transferstore.Object{Key: k})
	}
	for _, capacity := range []int{2, 3, 4, 16} {
		groups := plan.groupChanges(input, capacity, 3)
		if len(groups) > capacity || len(groups) < 2 {
			t.Fatal(groups)
		}
		seen := map[string]bool{}
		for _, g := range groups {
			writer := plan.writers[g[0].Key]
			for _, obj := range g {
				if owner := plan.writers[obj.Key]; seen[obj.Key] || owner != "" && owner != writer {
					t.Fatal("misplaced or duplicate item", g)
				}
				seen[obj.Key] = true
			}
		}
		if len(seen) != len(input) {
			t.Fatal(groups)
		}
	}
}
