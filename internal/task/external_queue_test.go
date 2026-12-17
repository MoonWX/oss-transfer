package task

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func externalSpec(t *testing.T, db *state.Store, mode string) Spec {
	t.Helper()
	profile, err := q.Save(db, q.Connection{Profile: q.Profile{Name: "cluster", Type: "redis", Address: "rediss://test.example:6380"}})
	if err != nil {
		t.Fatal(err)
	}
	spec := syncTestSpec()
	spec.Sync.Queue = &q.Binding{ConnectionID: profile.ID, Mode: mode, Channel: "events", Group: "sync"}
	if mode == q.Direct {
		spec.Sync.Queue.Format = objectevent.Webhook
	}
	return spec
}
func TestQueueCallbackKeepsStagedAndBrokerEventsSeparate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, repo := openTest(t, path)
	defer func() { db.Close() }()
	spec := externalSpec(t, db, q.Callback)
	if err := repo.CheckQueue(spec, ""); !errors.Is(err, ErrCallbackDraft) {
		t.Fatal(err)
	}
	_, target := newTestDraft(t, repo, objectevent.Webhook, strings.Repeat("a", 43))
	incoming := []Notification{notify("media/in"), notify("media/out.tmp"), notify("other")}
	if _, _, e := repo.EnqueueSourceCallback(target, incoming); e != nil {
		t.Fatal(e)
	}
	opts := CreateOptions{CallbackDraftID: target.DraftID}
	p, created, e := repo.CreateConfigured(spec, "one", opts)
	if e != nil || !created || p.Sync.Pending != 1 || !q.ValidID(p.Sync.QueueID) {
		t.Fatal(e, p.Sync)
	}
	if again, created, e := repo.CreateConfigured(spec, "one", opts); e != nil || created || again.ID != p.ID || again.Sync.QueueID != p.Sync.QueueID {
		t.Fatal("duplicate route", e)
	}
	if _, _, e = repo.EnqueueSourceCallback(target, incoming[1:]); e != nil {
		t.Fatal(e)
	}
	_, _, e = repo.EnqueueSourceCallback(target, append(incoming, notify("media/new")))
	var out *Publication
	if !errors.As(e, &out) || out.TaskID != p.ID || out.RouteID != p.Sync.QueueID || out.CallbackID != target.DraftID || !slices.Equal(out.Keys, []string{"media/in", "media/new"}) {
		t.Fatal("incorrect publication", e, out)
	}
	before, e := repo.Get(p.ID)
	if e != nil || before.Sync.Pending != 1 || before.Sync.Received != 1 {
		t.Fatal("callback was acknowledged before broker commit", e)
	}
	if _, e = repo.ReplaceProviderCallback(p.ID, target.DraftID, target.Provider, "", strings.Repeat("b", 43)); e != nil {
		t.Fatal(e)
	}
	if e = repo.VerifyCallback(target); e == nil {
		t.Fatal("rotated credential still valid")
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, repo = openTest(t, path)
	routes, e := q.Routes(db)
	if e != nil || len(routes) != 1 || routes[0].ID != out.RouteID || routes[0].Binding.Consumer == "" {
		t.Fatal(routes, e)
	}
	received, e := repo.EnqueueDelivery(p.ID, out.RouteID, out.CallbackID, []Notification{notify(out.Keys[0]), notify(out.Keys[1])})
	if e != nil || received.Pending != 2 || received.Coalesced != 1 {
		t.Fatal(received, e)
	}
	after, e := repo.Get(p.ID)
	if e != nil || after.Sync.Callback.Accepted != 0 || after.Sync.Received != 3 {
		t.Fatal("old broker event validated a new credential", e)
	}
	for _, bad := range []struct{ route, callback string }{{strings.Repeat("0", 32), out.CallbackID}, {out.RouteID, ""}} {
		if _, err := repo.EnqueueDelivery(p.ID, bad.route, bad.callback, incoming); err == nil {
			t.Fatal("accepted bad delivery")
		}
	}
}

func TestQueueDirectKeepsPriorDraftAndRecoversSubscription(t *testing.T) {
	db, repo := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	spec := externalSpec(t, db, q.Direct)
	_, target := newTestDraft(t, repo, objectevent.Webhook, strings.Repeat("a", 43))
	events := []Notification{notify("media/one")}
	if _, _, err := repo.EnqueueSourceCallback(target, events); err != nil {
		t.Fatal(err)
	}
	p, _, e := repo.CreateConfigured(spec, "first", CreateOptions{CallbackDraftID: target.DraftID})
	if e != nil || p.Sync.Callback != nil || p.Sync.Pending != 1 || repo.VerifyCallback(target) == nil {
		t.Fatal("direct transition", e)
	}
	if _, err := repo.ReplaceProviderCallback(p.ID, "", target.Provider, "", strings.Repeat("b", 43)); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if _, e = repo.EnqueueDelivery(p.ID, p.Sync.QueueID, target.DraftID, events); e == nil {
		t.Fatal("wrong delivery kind")
	}
	oldID := p.Sync.QueueID
	if _, e = repo.Stop(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = repo.Stopped(p.ID, p.Generation); e != nil {
		t.Fatal(e)
	}
	if _, e = repo.EnqueueDelivery(p.ID, oldID, "", []Notification{notify("media/two")}); e != nil {
		t.Fatal("paused task lost event", e)
	}
	if _, e = repo.Recycle(p.ID, true); e != nil {
		t.Fatal(e)
	}
	if _, e = repo.EnqueueDelivery(p.ID, oldID, "", events); e == nil {
		t.Fatal("deleted task accepted event")
	}
	if routes, e := q.Routes(db); e != nil || len(routes) != 0 {
		t.Fatal(routes, e)
	}
	restored, e := repo.Recycle(p.ID, false)
	if e != nil || restored.Sync.Pending != 2 || restored.Sync.QueueID != oldID {
		t.Fatal(restored.Sync, e)
	}
	if routes, e := q.Routes(db); e != nil || len(routes) != 1 || routes[0].ID != oldID {
		t.Fatal(routes, e)
	}
	_, next := newTestDraft(t, repo, objectevent.Webhook, strings.Repeat("c", 43))
	if _, _, e = repo.EnqueueSourceCallback(next, events); e != nil {
		t.Fatal(e)
	}
	dup, created, e := repo.CreateConfigured(spec, "dup", CreateOptions{CallbackDraftID: next.DraftID})
	if !errors.Is(e, q.ErrInUse) || dup.ID != 0 || created {
		t.Fatal("leaked partial creation", dup.ID, e)
	}
	if draft, e := repo.CallbackDraft(next.DraftID); e != nil || draft.Pending != 1 || draft.TaskID != 0 {
		t.Fatal("consumed a draft on conflict", draft, e)
	}
}
