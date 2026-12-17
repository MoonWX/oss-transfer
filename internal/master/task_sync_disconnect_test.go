package master

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestSyncBalancedHealthyPeerProgressDuringDisconnectedRenewal(t *testing.T) {
	f := newAgentHTTPFixture(t)
	store, _ := testMigrationStorage(t, f)
	a := takeoverTestAgent(t, f, "offline")
	b := takeoverTestAgent(t, f, "healthy")
	waitOnline(t, f, a.node, b.node)
	rt := f.master.tasks
	now := time.Now()
	rt.leases.now = func() time.Time { return now }
	row := ossTaskRequest()
	row.DestBucket = "target"
	row.EligibleWorkerNodes = []string{a.node.Address, b.node.Address}
	row.DistributionMode = "BALANCED"
	row.Prefix = "objects/"
	row.Sync = &task.SyncOptions{ReconcileMinutes: 60}
	id := createRemoteTestTask(t, f, row)
	p := driveTransfer(t, f, id, task.Parent.Listening)
	if p.Failover == nil || !p.Failover.Enabled {
		t.Fatal("expected two leased owners")
	}
	broker := f.master.agents.broker
	await := func(ready func() bool) {
		t.Helper()
		for !ready() {
			if err := t.Context().Err(); err != nil {
				t.Fatal(err)
			}
			runtime.Gosched()
		}
	}
	await(func() bool { return broker.Stats().Waiting == 2 })
	a.cancel()
	await(func() bool { return rt.syncDisconnected(p, a.node) })
	snapshot, err := storageconfig.NewMaster(f.master.store).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	available, issues := rt.prepareMemberProblems(t.Context(), p, snapshot)
	if !available[b.node.ID] || available[a.node.ID] || !errors.Is(issues[a.node.ID].err, errAgentOffline) {
		t.Fatal(available, issues)
	}
	lease, err := rt.leases.entry(p, a.node)
	if err != nil {
		t.Fatal(err)
	}
	// Hold the same lock as a blocked lease renewal. No wall clock or
	// network timeout should be needed for an independent key to finish.
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if !lease.record.Armed || !lease.safeAfter.After(now) {
		t.Fatal("missing owner fence")
	}
	const key = "objects/000"
	store.mu.Lock()
	store.source[key] = []byte("healthy peer")
	store.mu.Unlock()
	receipt, err := rt.repo.EnqueueChanges(id, []task.Notification{{Bucket: "source", Key: key}})
	if err != nil || receipt.Accepted != 1 {
		t.Fatal(receipt, err)
	}
	await(func() bool {
		if err := rt.step(t.Context(), id); err != nil && !strings.Contains(err.Error(), "Waiting for the execution lease") {
			t.Fatal(err)
		}
		p, err := rt.repo.Get(id)
		if err != nil || p.NodeRetired(a.node.ID) || p.Status != "RUNNING" {
			t.Fatal(p.Status, p.Error, err)
		}
		return p.Sync.Pending == 0 && p.ChildCount > 0 && p.FinishedChildren == p.ChildCount
	})
	children, err := rt.repo.Children(id, 0, 2)
	if err != nil || len(children) != 1 || children[0].Node.ID != b.node.ID {
		t.Fatalf("wrong assignment: %v, %v", children, err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if got := string(store.target[key]); got != "healthy peer" || store.writes[key] != 1 {
		t.Fatalf("target %q, writes %d", got, store.writes[key])
	}
}
