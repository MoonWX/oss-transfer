package task

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func bindReceiverForTest(t *testing.T, db *state.Store, fixed bool) (q.ReceiverGroup, Spec, CallbackSource) {
	t.Helper()
	spec := externalSpec(t, db, q.Receiver)
	if !fixed {
		spec.Sync.Queue.Group = ""
	}
	src := CallbackSource{Alias: spec.Source.Ref, Bucket: spec.Source.Bucket, Prefix: spec.Prefix}
	g, _, e := q.RegisterReceiver(db, q.ReceiverGroup{Name: "photos", PublicURL: "https://events.test", Alias: src.Alias, Bucket: src.Bucket, Prefix: "media/", Provider: objectevent.Webhook, Queue: *spec.Sync.Queue, Replicas: []string{"a", "b"}})
	if e != nil {
		t.Fatal(e)
	}
	spec.Sync.Queue = &g.Queue
	return g, spec, src
}

func TestReceiverScopedDraftHandoffAndRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	g, spec, src := bindReceiverForTest(t, db, false)
	token := strings.Repeat("s", 43)
	bad := src
	bad.Prefix = "private/"
	if _, e := r.PrepareReceiverCallback(bad, g.Provider, "", token, g.ID); !errors.Is(e, ErrInvalidEvent) {
		t.Fatal("scope", e)
	}
	if _, e := r.PrepareReceiverCallback(src, objectevent.JDCloud, "rule", token, g.ID); !errors.Is(e, ErrInvalidEvent) {
		t.Fatal("provider", e)
	}
	d, e := r.PrepareReceiverCallback(src, g.Provider, "", token, g.ID)
	if e != nil || d.Callback.ReceiverID != g.ID || d.Callback.ReceiverRoute != d.Callback.ID {
		t.Fatal("draft", e)
	}
	route := d.Callback.ID
	if e = r.VerifyCallback(CallbackTarget{DraftID: route, Provider: g.Provider, Token: token}); !errors.Is(e, ErrCallback) {
		t.Fatal("accepted on Master", e)
	}
	if e = r.DeleteReceiver(g.ID); !errors.Is(e, q.ErrInUse) {
		t.Fatal("deleted a draft's receiver", e)
	}
	grants := func(n int) []q.Grant {
		t.Helper()
		gs, err := r.ReceiverGrants(g.ID)
		if err != nil || len(gs) != n {
			t.Fatalf("want %d grants, got %d: %v", n, len(gs), err)
		}
		return gs
	}
	a := grants(1)[0]
	if a.Active || a.Hash != callbackDigest(token) || a.Route != route || a.Expires != d.ExpiresAt.UnixMilli() || a.Prefix != src.Prefix {
		t.Fatal("wrong grant")
	}
	if e = r.ConfirmReceiver(strings.Repeat("a", 32), route); !errors.Is(e, ErrCallback) {
		t.Fatal("wrong group", e)
	}
	if e = r.ConfirmReceiver(g.ID, route); e != nil || !grants(1)[0].Confirmed {
		t.Fatal("missing validation", e)
	}
	d2, e := r.RotateCallbackDraft(route, strings.Repeat("t", 43))
	if e != nil || d2.Callback.ID == route || grants(1)[0].Route != route || grants(1)[0].Confirmed {
		t.Fatal("rotation", e)
	}
	opts := CreateOptions{CallbackDraftID: d2.Callback.ID}
	for i, b := range []*q.Binding{nil, {Mode: q.Callback, ConnectionID: g.Queue.ConnectionID, Channel: "different"}, {Mode: q.Receiver, ConnectionID: g.Queue.ConnectionID, ReceiverID: g.ID, Channel: "different"}} {
		other := spec
		opt := *spec.Sync
		opt.Queue = b
		other.Sync = &opt
		if _, _, err := r.CreateConfigured(other, "other", opts); err == nil {
			t.Fatalf("draft was redirected %d", i)
		}
	}
	p, made, e := r.CreateConfigured(spec, "original", opts)
	if e != nil || !made || p.Sync.QueueID != route {
		t.Fatal("claim", e)
	}
	current := grants(1)[0]
	if current.Expires != 0 || !current.Active || current.Group != "oss-transfer-"+route || current.Route != route || current.ID != d2.Callback.ID {
		t.Fatal("unstable route")
	}
	if e = r.ConfirmReceiver(g.ID, d2.Callback.ID); e != nil || !grants(1)[0].Confirmed {
		t.Fatal("unconfirmed live grant", e)
	}
	if _, e = r.ReplaceProviderCallback(p.ID, d2.Callback.ID, objectevent.JDCloud, "rule", strings.Repeat("l", 43)); !errors.Is(e, ErrState) {
		t.Fatal("provider changed", e)
	}
	currentToken := strings.Repeat("u", 43)
	updated, e := r.ReplaceProviderCallback(p.ID, d2.Callback.ID, g.Provider, "", currentToken)
	if e != nil || updated.ReceiverRoute != route || updated.ID == current.ID || grants(1)[0].Group != current.Group {
		t.Fatal("task rotation", e)
	}
	if e = r.VerifyCallback(CallbackTarget{TaskID: p.ID, Provider: g.Provider, Token: currentToken}); !errors.Is(e, ErrCallback) {
		t.Fatal("Master accepted receiver event", e)
	}
	before := []Notification{notify("media/photo"), notify("media/a.tmp"), notify("private/b")}
	if _, e = r.EnqueueDelivery(p.ID, route, d.Callback.ID, before); e != nil {
		t.Fatal("pre-rotation backlog", e)
	}
	after, e := r.Get(p.ID)
	if e != nil || after.Sync.Pending != 1 || after.Sync.Received != 1 || after.Sync.Callback.Accepted != 0 {
		t.Fatal("scope/attribution", e)
	}
	db.Close()
	db, r = openTest(t, path)
	if a := grants(1)[0]; a.ID != updated.ID || a.Hash != callbackDigest(currentToken) || a.Group != current.Group {
		t.Fatal("restart")
	}
	if _, e = r.ReplaceProviderCallback(p.ID, updated.ID, g.Provider, "", ""); e != nil {
		t.Fatal(e)
	}
	checkSuspended := func() {
		t.Helper()
		if a := grants(1)[0]; !a.MonitorOnly || a.ID != "" || a.Hash != "" || a.Group != current.Group || a.Route != route {
			t.Fatal("disabled callback must only monitor")
		}
	}
	checkSuspended()
	if _, e = r.EnqueueDelivery(p.ID, route, updated.ID, []Notification{notify("media/late")}); e != nil {
		t.Fatal("lost queued event after disable", e)
	}
	restored, e := r.ReplaceProviderCallback(p.ID, "", g.Provider, "", strings.Repeat("x", 43))
	if e != nil || restored.ReceiverRoute != route || grants(1)[0].Group != current.Group {
		t.Fatal("reactivation", e)
	}
	if _, e = r.Stop(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = r.Stopped(p.ID, p.Generation); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Recycle(p.ID, true); e != nil {
		t.Fatal(e)
	}
	grants(0)
	if _, e = r.Recycle(p.ID, false); e != nil {
		t.Fatal(e)
	}
	// Recycling revokes the credential. Restore preserves only the consumer.
	checkSuspended()
	if e = r.ConfirmReceiver(g.ID, restored.ID); !errors.Is(e, ErrCallback) {
		t.Fatal("old grant restored", e)
	}
	reissued, e := r.ReplaceProviderCallback(p.ID, "", g.Provider, "", strings.Repeat("j", 43))
	if e != nil || grants(1)[0].ID != reissued.ID || reissued.ReceiverRoute != route {
		t.Fatal("restore", e)
	}
}

func TestReceiverExclusiveDraftAndExpiry(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "master.db"))
	defer db.Close()
	g, _, src := bindReceiverForTest(t, db, true)
	now := time.Now().UTC()
	r.now = func() time.Time { return now }
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := range cap(results) {
		wg.Go(func() {
			_, e := r.PrepareReceiverCallback(src, g.Provider, "", strings.Repeat(string(rune('A'+i)), 43), g.ID)
			results <- e
		})
	}
	wg.Wait()
	close(results)
	won := 0
	for e := range results {
		if e == nil {
			won++
		} else if !errors.Is(e, q.ErrInUse) {
			t.Fatal(e)
		}
	}
	if won != 1 {
		t.Fatal("concurrent reservations", won)
	}
	now = now.Add(25 * time.Hour)
	if a, e := r.ReceiverGrants(g.ID); e != nil || len(a) != 0 {
		t.Fatal("stale grants", e)
	}
	d, e := r.PrepareReceiverCallback(src, g.Provider, "", strings.Repeat("z", 43), g.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = r.DiscardCallbackDraft(d.Callback.ID); e != nil {
		t.Fatal(e)
	}
	if e = r.DeleteReceiver(g.ID); e != nil {
		t.Fatal(e)
	}
}
