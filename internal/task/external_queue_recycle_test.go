package task

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func recycleQueueTask(t *testing.T, r *Repository, p Parent) {
	t.Helper()
	if _, err := r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Recycle(p.ID, true); err != nil {
		t.Fatal(err)
	}
}

func TestQueueRecycleProtectsAcknowledgedCallbackThroughRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	spec := externalSpec(t, db, q.Callback)
	first, target := newTestDraft(t, r, objectevent.Webhook, strings.Repeat("a", 43))
	p, _, err := r.CreateConfigured(spec, "first", CreateOptions{CallbackDraftID: first.Callback.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an envelope already accepted by the broker but not consumed.
	events := []Notification{notify("media/before-rotation")}
	_, _, err = r.EnqueueSourceCallback(target, events)
	var published *Publication
	if !errors.As(err, &published) {
		t.Fatal(err)
	}
	if _, err := r.ReplaceProviderCallback(p.ID, first.Callback.ID, target.Provider, "", strings.Repeat("b", 43)); err != nil {
		t.Fatal(err)
	}
	recycleQueueTask(t, r, p)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	if live, err := q.Routes(db); err != nil || len(live) != 0 {
		t.Fatal("recycled consumer still running", live, err)
	}
	if err := q.Delete(db, spec.Sync.Queue.ConnectionID); !errors.Is(err, q.ErrInUse) {
		t.Fatal("deleted connection needed to restore task", err)
	}
	// A different login to the same broker cannot consume this backlog.
	alias, err := q.Save(db, q.Connection{Profile: q.Profile{Name: "rotated", Type: "redis", Address: "rediss://TEST.example:6380"}, Password: "replacement"})
	if err != nil {
		t.Fatal(err)
	}
	spec.Sync.Queue.ConnectionID = alias.ID
	next, _ := newTestDraft(t, r, objectevent.Webhook, strings.Repeat("c", 43))
	options := CreateOptions{CallbackDraftID: next.Callback.ID}
	blocked := func() {
		t.Helper()
		if _, made, err := r.CreateConfigured(spec, "second", options); !errors.Is(err, q.ErrInUse) || made {
			t.Fatal("reused a reserved cursor", made, err)
		}
		if d, err := r.CallbackDraft(next.Callback.ID); err != nil || d.TaskID != 0 {
			t.Fatal("failed claim consumed draft", d.TaskID, err)
		}
	}
	blocked()
	restored, err := r.Recycle(p.ID, false)
	if err != nil || restored.Sync.Callback != nil || restored.Sync.QueueID != published.RouteID {
		t.Fatal("restored wrong route or credential", err)
	}
	for i := range 2 {
		receipt, err := r.EnqueueDelivery(p.ID, published.RouteID, published.CallbackID, events)
		if err != nil || receipt.Pending != 1 || receipt.Coalesced != i {
			t.Fatal(receipt, err)
		}
	}
	if _, err := r.Recycle(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := r.RequestPurge(p.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	blocked()
	if p, err := r.Purge(p.ID); err != nil || !p.Purged {
		t.Fatal(err)
	}
	if _, made, err := r.CreateConfigured(spec, "second", options); err != nil || !made {
		t.Fatal("permanent cleanup kept the reservation", made, err)
	}
}

func TestQueueRecycleUpgradeRebuildsOnlyRecoverableReservations(t *testing.T) {
	for _, deletedConnection := range []bool{false, true} {
		db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
		spec := externalSpec(t, db, q.Direct)
		p, _, err := r.Create(spec, "original")
		if err != nil {
			t.Fatal(err)
		}
		recycleQueueTask(t, r, p)
		// Previous releases kept the parent and recycle index but had no
		// route reservation. They could even remove its connection.
		if err := db.Update(func(tx *state.Tx) error {
			if err := q.Remove(tx, p.ID); err != nil {
				return err
			}
			return tx.Put("schema", "task-listing", 1)
		}); err != nil {
			t.Fatal(err)
		}
		if deletedConnection {
			if err := q.Delete(db, spec.Sync.Queue.ConnectionID); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			if err := r.EnsureListingIndex(); err != nil {
				t.Fatal(err)
			}
		}
		if live, err := q.Routes(db); err != nil || len(live) != 0 {
			t.Fatal(live, err)
		}
		if !deletedConnection {
			if _, _, err := r.Create(spec, "other"); !errors.Is(err, q.ErrInUse) {
				t.Fatal("upgrade lost the reservation", err)
			}
			if _, err := r.Recycle(p.ID, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQueueRecycleUpgradeDropsReservationsPurgedByOlderMaster(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	spec := externalSpec(t, db, q.Direct)
	p, _, err := r.Create(spec, "original")
	if err != nil {
		t.Fatal(err)
	}
	recycleQueueTask(t, r, p)
	// A rollback rebuilds the old listing index. Its cleanup code has no
	// knowledge of the reservation index and leaves that entry behind.
	if err := db.Update(func(tx *state.Tx) error {
		recycled, err := get(tx, p.ID)
		if err != nil {
			return err
		}
		recycled.Purged = true
		if err := r.save(tx, recycled); err != nil {
			return err
		}
		return tx.Put("schema", "task-listing", 1)
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.EnsureListingIndex(); err != nil {
		t.Fatal(err)
	}
	if _, made, err := r.Create(spec, "replacement"); err != nil || !made {
		t.Fatal("orphaned reservation after rollback", err)
	}
}

func TestReceiverRecycleReservesFixedGroupBeforeIssuingDraft(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	g, spec, src := bindReceiverForTest(t, db, true)
	d, err := r.PrepareReceiverCallback(src, g.Provider, "", strings.Repeat("a", 43), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := r.CreateConfigured(spec, "first", CreateOptions{CallbackDraftID: d.Callback.ID})
	if err != nil {
		t.Fatal(err)
	}
	recycleQueueTask(t, r, p)
	if _, err := r.PrepareReceiverCallback(src, g.Provider, "", strings.Repeat("b", 43), g.ID); !errors.Is(err, q.ErrInUse) {
		t.Fatal("new draft could publish to a restorable consumer", err)
	}
	if err := r.DeleteReceiver(g.ID); !errors.Is(err, q.ErrInUse) {
		t.Fatal("receiver still required by a recycled task", err)
	}
	if grants, err := r.ReceiverGrants(g.ID); err != nil || len(grants) != 0 {
		t.Fatal("deleted callback retained a grant", err)
	}
	if _, err := r.Purge(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteReceiver(g.ID); err != nil {
		t.Fatal(err)
	}
}
