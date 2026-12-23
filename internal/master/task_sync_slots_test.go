package master

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// A probe of a multipart pair may return no Objects and still need a write.
// Fill the last node slot while its HEAD requests are outstanding.
func TestSyncCopyChecksRespectRoomLostDuringProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt, fixture, broker := schedulingFixture(t, 1)
		if err := rt.server.store.ClaimRole("master"); err != nil {
			t.Fatal(err)
		}
		spec := fixture.Spec
		spec.Sync = &task.SyncOptions{ReconcileMinutes: 15}
		spec.ConflictPolicy = execution.ConflictOverwriteChanged
		p, _, err := rt.repo.Create(spec, "copy-slots")
		if err != nil {
			t.Fatal(err)
		}
		source := transferstore.Object{Key: "movie", Size: 1, ETag: "first-2"}
		target := transferstore.Object{Key: "movie", Size: 1, ETag: "target-3"}
		child, err := rt.repo.Assign(p.ID, p.Generation, 1, []transferstore.Object{source})
		if err != nil {
			t.Fatal(err)
		}
		rec := execution.Record{
			Job: child.Job, Status: execution.Completed, Attempt: 1, UpdatedAt: time.Now(),
			Results:  []execution.ItemResult{{ID: child.Job.Items[0].ID, Status: execution.ItemSucceeded, TargetCommitted: true, Target: target}},
			Counters: execution.Counters{Total: 1, TotalBytes: 1, Succeeded: 1, SucceededBytes: 1},
		}
		if err := rt.repo.Observe(p.ID, p.Generation, 1, rec); err != nil {
			t.Fatal(err)
		}
		if err := rt.repo.ScanProgress(p.ID, p.Generation, 1, 1, 1, true, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.repo.FinishIfReady(p.ID, p.Generation); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.repo.EnqueueChanges(p.ID, []task.Notification{{Bucket: "source", Key: source.Key}}); err != nil {
			t.Fatal(err)
		}
		p, err = rt.repo.Get(p.ID)
		if err != nil || !p.Sync.HasCopyTags {
			t.Fatal(p.Sync, err)
		}
		node := p.Spec.Nodes[0]
		session := nodeSession(node)
		done := make(chan error, 1)
		go func() { done <- rt.probeChanges(t.Context(), p, map[string]bool{node.ID: true}) }()
		command, err := broker.Poll(t.Context(), session)
		if err != nil || command.Operation != "sync_probe" {
			t.Fatal(command.Operation, err)
		}
		if err := broker.Confirm(session, agenttransport.Receipt{RequestID: command.RequestID, DeliveryID: command.DeliveryID}); err != nil {
			t.Fatal(err)
		}
		rt.reportSlots(node.ID, time.Now(), report(32, 16384))
		source.ETag = "second-2"
		tags, _ := execution.CopyTags(source, target)
		reply, err := json.Marshal(changes.Result{Checked: 1, CopyChecks: []changes.CopyCheck{{Source: source, Target: tags.Target}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := broker.Complete(session, agenttransport.Result{
			RequestID: command.RequestID, DeliveryID: command.DeliveryID,
			Response: agenttransport.Response{Status: 200, Payload: reply},
		}); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		p, err = rt.repo.Get(p.ID)
		if err != nil || p.ChildCount != 1 || p.Sync.Pending != 1 || p.Sync.Checked != 0 || !rt.hasNoRoom(p.ID, node.ID) {
			t.Fatal(p.ChildCount, p.Sync, err)
		}
	})
}
