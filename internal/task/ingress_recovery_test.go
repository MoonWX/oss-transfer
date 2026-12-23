package task

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestIngressRepairAfterBrokerCrashAndDuringScan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	clock := func() time.Time { return now }
	r.now = clock
	spec := externalSpec(t, db, q.Direct)
	spec.Sync.ReconcileMinutes = 1440
	p, _, err := r.Create(spec, "ingress")
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	original := p.Sync.NextReconcile
	if _, err := r.CallbackSession(p.ID, p.Sync.QueueID, true); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if _, err := r.ObserveIngress(p.ID, p.Sync.QueueID, ReplicaIngress, false); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if _, err := r.ObserveIngress(p.ID, strings.Repeat("0", 32), BrokerIngress, true); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	transition := func(online, want bool) {
		t.Helper()
		got, err := r.ObserveIngress(p.ID, p.Sync.QueueID, BrokerIngress, online)
		if err != nil || got != want {
			t.Fatalf("online %t got %t want %t: %v", online, got, want, err)
		}
	}
	transition(true, false)
	transition(false, false)
	transition(false, false)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = clock
	if plan := syncPlan(t, r, p, 8); plan.Request.ParentID != 0 {
		t.Fatal("scanning before recovery")
	}
	transition(true, true)
	transition(true, false)
	plan := syncPlan(t, r, p, 8)
	if !plan.Request.Reconcile {
		t.Fatal("no recovery scan")
	}
	transition(false, false)
	transition(true, true)
	if _, err := r.CommitChanges(plan, changes.Result{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after, err := r.Get(p.ID)
	if err != nil || after.Sync.QueueGaps != 0 || after.Sync.IngressGaps != 2 || after.Sync.GapPendingAt.IsZero() || after.SyncDue(now) {
		t.Fatal(after.Sync, err)
	}
	now = now.Add(minReconcileMinutes * time.Minute)
	plan = syncPlan(t, r, p, 8)
	if !plan.Request.Reconcile {
		t.Fatal("lost a gap during the scan")
	}
	if _, err := r.CommitChanges(plan, changes.Result{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after, err = r.Get(p.ID)
	if err != nil || !after.Sync.GapPendingAt.IsZero() || after.Sync.NextReconcile != original || after.Sync.Rounds != 2 {
		t.Fatal(after.Sync, err)
	}
}

func TestReceiverIngressCoalescesWithBrokerAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	g, spec, src := bindReceiverForTest(t, db, true)
	spec.Sync.ReconcileMinutes = 1440
	d, err := r.PrepareReceiverCallback(src, g.Provider, "", strings.Repeat("a", 43), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := r.CreateConfigured(spec, "receiver", CreateOptions{CallbackDraftID: d.Callback.ID})
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	change := func(source IngressSource, online, expected bool) {
		t.Helper()
		if ok, err := r.ObserveIngress(p.ID, p.Sync.QueueID, source, online); err != nil || ok != expected {
			t.Fatalf("ingress %s online=%t: %t %v", source, online, ok, err)
		}
	}
	change(ReplicaIngress, false, false)
	change(BrokerIngress, false, false)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	change(ReplicaIngress, true, true)
	change(ReplicaIngress, true, false)
	change(BrokerIngress, true, true)
	plan := syncPlan(t, r, p, 8)
	if !plan.Request.Reconcile {
		t.Fatal("missing automatic reconciliation")
	}
	if _, err := r.CommitChanges(plan, changes.Result{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after, err := r.Get(p.ID)
	if err != nil || after.Sync.IngressGaps != 2 || !after.Sync.GapPendingAt.IsZero() || after.Sync.Rounds != 1 {
		t.Fatal(after.Sync, err)
	}
}

func TestCallbackSessionDistinguishesCleanRestartAndLostIngress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	clock := func() time.Time { return now }
	r.now = clock
	spec := externalSpec(t, db, q.Callback)
	d, _ := newTestDraft(t, r, objectevent.Webhook, strings.Repeat("y", 43))
	p, _, err := r.CreateConfigured(spec, "callback", CreateOptions{CallbackDraftID: d.Callback.ID})
	if err != nil {
		t.Fatal(err)
	}
	p = beginListening(t, r, p)
	session := func(starting, want bool) {
		t.Helper()
		got, err := r.CallbackSession(p.ID, p.Sync.QueueID, starting)
		if err != nil || got != want {
			t.Fatalf("starting %t, repair %t: %v", starting, got, err)
		}
	}
	session(true, false)
	session(false, false)
	now = now.Add(2 * time.Second)
	session(true, false)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = clock
	session(true, true)
	session(false, false)
	now = now.Add(time.Hour)
	session(true, true)
	got, err := r.Get(p.ID)
	if err != nil || got.Sync.IngressGaps != 2 || !got.SyncDue(now) {
		t.Fatal(got.Sync, err)
	}
}
