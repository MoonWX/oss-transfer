package task

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSyncCopyPagesMixedReceipts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, _ := openTest(t, path)
	defer func() { db.Close() }()
	p := Parent{ID: 7, Spec: Spec{ConflictPolicy: execution.ConflictOverwriteChanged}, ChildCount: 5,
		Sync: &SyncState{HasCopyTags: true, HasSimpleCopies: true}}
	short := strings.Repeat("中", 42) + "/a" // exactly 128 bytes
	names := []string{"media/旧版", short, short + "x", strings.Repeat("a", 1024)}
	child := func(number int, mode string) Child {
		c := Child{Job: execution.Job{ParentID: p.ID, Number: number}, Record: &execution.Record{Status: execution.Completed}}
		for i, k := range names {
			src := transferstore.Object{Key: k, Size: 4, ETag: fmt.Sprintf("%032x", number*10+i)}
			dst := src
			dst.Key = k
			if mode == "opaque" || mode == "legacy" && i == 0 {
				dst.ETag += "-2"
			} else if mode == "unknown" {
				dst.ETag = ""
			}
			id := fmt.Sprint(i)
			c.Job.Items = append(c.Job.Items, execution.Item{ID: id, Source: src, DestinationKey: k})
			c.Record.Results = append(c.Record.Results, execution.ItemResult{ID: id, Status: execution.ItemSucceeded, TargetCommitted: true, Target: dst})
		}
		return c
	}
	save := func(c Child, abort bool) error {
		return db.Update(func(tx *state.Tx) error {
			packed := copyPageUpdates{}
			if err := tx.Put("master-task-children", childKey(p.ID, c.Job.Number), c); err != nil {
				return err
			}
			if c.Job.Number == 1 {
				// V1 stored a tag pair directly, V2 can have a single-key
				// reference even for a name now eligible for packing.
				for i, k := range names {
					var value any = copyReceipt{Child: 1}
					if i == 0 {
						value, _ = execution.CopyTags(c.Job.Items[i].Source, c.Record.Results[i].Target)
					}
					if err := tx.Put(syncCopyTags, indexKey(p.ID, k), value); err != nil {
						return err
					}
				}
			} else if err := rememberSyncCopies(tx, &p, c, packed); err != nil {
				return err
			}
			if err := packed.flush(tx, p.ID); err != nil {
				return err
			}
			if abort {
				return errUnchanged
			}
			return nil
		})
	}
	check := func(c Child, packed bool) {
		t.Helper()
		if err := db.View(func(tx *state.Tx) error {
			plan := ChangePlan{Request: changes.Request{CheckCopies: true, Limit: len(names)}}
			result := changes.Result{}
			want := map[string]execution.SyncCopy{}
			for i, k := range names {
				page, err := readCopyPage(tx, copyPagePrefix(p.ID), k)
				if err != nil {
					return err
				}
				n := 0
				if packed && len(k) <= packedCopyKeyLimit {
					n = c.Job.Number
				}
				if page.children[k] != n {
					return fmt.Errorf("unexpected page reference for item %d", i)
				}
				src := c.Job.Items[i].Source
				pair, ok := execution.PublishedCopy(src, c.Record.Results[i].Target)
				var direct copyReceipt
				found, err := tx.Get(syncCopyTags, indexKey(p.ID, k), &direct)
				if err != nil || found != (ok && n == 0) {
					return fmt.Errorf("unexpected single-key receipt for item %d: %v", i, err)
				}
				if ok {
					want[k] = pair
					src.ETag = "new-3"
					result.CopyChecks = append(result.CopyChecks, changes.CopyCheck{Source: src, Target: pair.Target})
				}
			}
			if err := plan.resolveCopyChecks(tx, p, &result); err != nil {
				return err
			}
			for k, pair := range want {
				if plan.copies[k] != pair {
					return errors.New("a receipt authorized the wrong version")
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	legacy := child(1, "legacy")
	if err := save(legacy, false); err != nil {
		t.Fatal(err)
	}
	if err := save(child(2, "simple"), true); !errors.Is(err, errUnchanged) {
		t.Fatal(err)
	}
	check(legacy, false)
	for i, mode := range []string{"simple", "opaque", "simple", "unknown"} {
		c := child(i+2, mode)
		if err := save(c, false); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, _ = openTest(t, path)
		}
		check(c, mode == "simple")
	}
	for _, n := range []int{0, -1, p.ChildCount + 1} {
		bad := child(2, "simple")
		bad.Job.Number = n
		if err := save(bad, false); !errors.Is(err, ErrConflict) {
			t.Fatal("invalid child number", n, err)
		}
	}
}

func TestSyncCopyPagesRandomEditsAndPurge(t *testing.T) {
	db, repo := openTest(t, filepath.Join(t.TempDir(), "master.db"))
	defer db.Close()
	spec := syncTestSpec()
	spec.ConflictPolicy = execution.ConflictOverwriteChanged
	p, _, err := repo.Create(spec, "pages")
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := repo.Create(spec, "neighbor")
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"m", "m/", "m//", "m/中 文", "m/A", "m/a", "m/\u0001\t\n+%\\", "m/🗂️", "m/\u2028"}
	expected := map[string]int{}
	if err := db.Update(func(tx *state.Tx) error {
		// Descending single inserts must not degenerate to one row per key.
		for i := 256; i > 0; i-- {
			k := fmt.Sprintf("m/%04d", i)
			keys = append(keys, k)
			expected[k] = i
			if err := (copyPageUpdates{k: i}).flush(tx, p.ID); err != nil {
				return err
			}
		}
		rows := 0
		if err := tx.ScanKeys(syncCopyTags, copyPagePrefix(p.ID), "", 256, func(string, int64) error {
			rows++
			return nil
		}); err != nil {
			return err
		}
		if rows > 2*256/copyPageSize {
			return fmt.Errorf("descending inserts created %d rows", rows)
		}
		return copyPageUpdates{"m": 7}.flush(tx, other.ID)
	}); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 32 {
		updates := copyPageUpdates{}
		for _, j := range rng.Perm(len(keys))[:40] {
			n := i + 300
			if rng.IntN(3) == 0 {
				n = 0
			}
			updates[keys[j]], expected[keys[j]] = n, n
		}
		if err := db.Update(func(tx *state.Tx) error { return updates.flush(tx, p.ID) }); err != nil {
			t.Fatal(err)
		}
		if i%8 == 7 {
			if err := db.View(func(tx *state.Tx) error {
				for _, k := range keys {
					page, err := readCopyPage(tx, copyPagePrefix(p.ID), k)
					if err != nil {
						return err
					}
					if page.children[k] != expected[k] {
						return fmt.Errorf("wrong reference for %q", k)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := repo.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Recycle(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Purge(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		otherPage, err := readCopyPage(tx, copyPagePrefix(other.ID), "m")
		if err != nil || otherPage.children["m"] != 7 {
			return errors.New("purge removed a neighboring task's receipt")
		}
		return tx.ScanKeys(syncCopyTags, copyPagePrefix(p.ID), "", 1, func(string, int64) error {
			return errors.New("purge retained a copy page")
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSyncCopyPagesBoundedObservationRollbackAndOrdering(t *testing.T) {
	db, repo := openTest(t, filepath.Join(t.TempDir(), "master.db"))
	defer db.Close()
	spec := syncTestSpec()
	spec.ConflictPolicy = execution.ConflictOverwriteChanged
	p, _, err := repo.Create(spec, "bounded")
	if err != nil {
		t.Fatal(err)
	}
	var batch []Observation
	add := func(keys []string, targets ...string) {
		t.Helper()
		number := len(batch) + 1
		objects := make([]transferstore.Object, len(keys))
		for i, k := range keys {
			objects[i] = transferstore.Object{Key: k, Size: 1, ETag: fmt.Sprintf("%032x", number)}
		}
		c, err := repo.Assign(p.ID, p.Generation, number, objects)
		if err != nil {
			t.Fatal(err)
		}
		record := finished(c)
		n := int64(len(keys))
		record.Counters = execution.Counters{Total: n, TotalBytes: n, Succeeded: n, SucceededBytes: n}
		for i, item := range c.Job.Items {
			target := item.Source
			target.Key = item.DestinationKey
			if i < len(targets) {
				switch targets[i] {
				case "opaque":
					target.ETag += "-2"
				case "unknown":
					target.ETag = ""
				}
			}
			record.Results = append(record.Results, execution.ItemResult{ID: item.ID, Status: execution.ItemSucceeded, TargetCommitted: true, Target: target})
		}
		batch = append(batch, Observation{Number: number, Record: record})
	}
	keys := make([]string, copyUpdateLimit)
	for i := range keys {
		keys[i] = fmt.Sprintf("media/%04d", i)
	}
	for i := 0; i < len(keys); i += 128 {
		add(keys[i:min(i+128, len(keys))])
	}
	full := len(batch)
	add([]string{keys[0], keys[1], keys[2], keys[3], "media/zz"}, "opaque", "simple", "unknown", "opaque")
	add(keys[:4], "simple", "opaque", "simple", "unknown")
	// A corrupt last page fails the final flush after the first full
	// buffer has been written. Neither its rows nor the observations commit.
	prefix := copyPagePrefix(p.ID)
	bad := prefix + "media/z"
	if err := db.Update(func(tx *state.Tx) error { return tx.Put(syncCopyTags, bad, map[string]int{"media/z": 0}) }); err != nil {
		t.Fatal(err)
	}
	if err := repo.ObserveBatch(p.ID, p.Generation, batch); !errors.Is(err, ErrConflict) {
		t.Fatal("expected a failed final flush", err)
	}
	if parent, err := repo.Get(p.ID); err != nil || parent.FinishedChildren != 0 || parent.Sync.HasSimpleCopies {
		t.Fatal("partial observation persisted", parent, err)
	}
	if err := db.Update(func(tx *state.Tx) error {
		if err := tx.Delete(syncCopyTags, bad); err != nil {
			return err
		}
		return tx.ScanKeys(syncCopyTags, key(p.ID)+"/", "", 1, func(string, int64) error {
			return errors.New("partial receipt survived rollback")
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.ObserveBatch(p.ID, p.Generation, batch); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		for k, want := range map[string]int{
			keys[0]: full + 2, keys[1]: 0, keys[2]: full + 2, keys[3]: 0,
			keys[4]: 1, keys[len(keys)-1]: full, "media/zz": full + 1,
		} {
			page, err := readCopyPage(tx, prefix, k)
			if err != nil {
				return err
			}
			var direct copyReceipt
			found, err := tx.Get(syncCopyTags, indexKey(p.ID, k), &direct)
			if err != nil || page.children[k] != want || found != (k == keys[1]) || found && direct.SyncCopy == nil {
				return fmt.Errorf("wrong final receipt for %q: %d, %v", k, page.children[k], err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
