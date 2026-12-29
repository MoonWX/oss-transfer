package master

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Treat the default HTTP and HTTPS listeners of the same host as one
// service. Distinct custom ports can be independent S3-compatible stores.
func storageOrigin(u *url.URL) string {
	port := strings.TrimLeft(u.Port(), "0")
	if u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
		port = ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	}
	return host + "\x00" + port
}

func sameSyncOrigin(a, b *url.URL) bool { return storageOrigin(a) == storageOrigin(b) }

// Skip a quiet listener before allocating a step. Otherwise many quiet
// tasks can take every coordinator slot ahead of a newly notified one.
func (t *taskRuntime) idleSync(p task.Parent) bool {
	return p.Status == "RUNNING" && p.Listening() && p.FinishedChildren == p.ChildCount && !p.SyncDue(t.now()) && !p.FailoverPending() && !p.MembershipPending() && p.RuntimeError == ""
}

// A wake arriving while a step runs can be consumed by the loop before that
// step releases its slot. Reissue one coalesced wake after removing the run.
func (t *taskRuntime) signalEvents(id int64) {
	t.mu.Lock()
	if run := t.active[id]; run != nil {
		run.eventsArrived = true
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	t.wakeLoop()
}
func (t *taskRuntime) wakeLoop() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}
func (t *taskRuntime) finishRun(id int64, run *taskRun) {
	t.mu.Lock()
	delete(t.active, id)
	close(run.done)
	again := run.eventsArrived
	t.mu.Unlock()
	if again {
		t.wakeLoop()
	}
}

// The per-parent step owns planning. The repository only offers keys that
// do not overlap an outstanding destination. Agent copies run in parallel.
func (t *taskRuntime) probeChanges(ctx context.Context, p task.Parent, available map[string]bool) error {
	if p.FailoverPending() {
		return nil
	}
	if p.NeedsSyncCopyIndex() {
		if p.FinishedChildren != p.ChildCount {
			return nil
		}
		if err := t.repo.AdvanceSyncCopyIndex(p); err != nil {
			return err
		}
		t.signalEvents(p.ID)
		return nil
	}
	var reader task.Node
	nodes := p.PlacementNodes()
	if p.Spec.DistributionMode != "BALANCED" && len(nodes) > 0 && !available[nodes[0].ID] {
		// Until takeover, an affinity task cannot assign writes elsewhere.
		// Keep events queued rather than probing the same keys on every tick.
		return nil
	}
	for _, node := range nodes {
		if available[node.ID] {
			reader = node
			break
		}
	}
	if reader.ID == "" {
		return errors.New("no node available to check changes")
	}
	// Do not issue the same HEAD/LIST requests on every tick while the
	// copy queue is full. Recheck capacity after the probe before reserving.
	if slots := t.planDispatch(p, available, false); slots.capacity == 0 {
		for _, node := range slots.waiting {
			t.noteNoRoom(p.ID, node)
		}
		return nil
	}
	limit := changes.MaxBatch
	if policy, ok := p.NodePolicyFor(reader.ID); ok && policy.HeadQPS > 0 {
		// Allow for a source and a target HEAD per event, within the step budget.
		if policy.HeadQPS < changes.MaxBatch {
			limit = min(limit, max(1, int(policy.HeadQPS*4)))
		}
	}
	plan, err := t.repo.PlanChanges(p.ID, p.Generation, limit)
	if err != nil || plan.Request.ParentID == 0 {
		return err
	}
	plan.Request.OwnerEpoch = p.NodeEpoch(reader.ID)
	if plan.Request.Destination.Kind == "LOCAL" {
		plan.Request.Destination.Root = reader.LocalRoot
	}
	var result changes.Result
	if err := t.server.agentCall(ctx, nodeSession(reader), "sync_probe", false, plan.Request, &result); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return err
		}
		return errors.Join(err, t.repo.DeferChanges(plan, runtimeProblemMessage(err)))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var slots dispatchPlan
	// A same-size check can turn into an assignment when the Master
	// compares it to the last successful write in its own ledger.
	if len(result.Objects) != 0 || len(result.CopyChecks) != 0 {
		slots = t.planDispatch(p, available, true)
		defer t.dropUnsent(slots)
		if slots.capacity == 0 {
			for _, node := range slots.waiting {
				t.noteNoRoom(p.ID, node)
			}
			return nil
		}
	}
	children, err := t.repo.CommitChanges(plan, result, available, slots.room)
	if errors.Is(err, task.ErrEventCapacity) || errors.Is(err, task.ErrConflict) {
		return errors.Join(err, t.repo.DeferChanges(plan, runtimeProblemMessage(err)))
	}
	if err != nil {
		return err
	}
	// Schedule another bounded turn for a full event page. Do not spin
	// while every pending key is blocked, a check failed or slots ran out.
	if !plan.Request.Reconcile && len(plan.Request.Keys) == plan.Request.Limit && len(result.Failed) == 0 {
		t.signalEvents(p.ID)
	}
	if len(children) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.deliverPromised(ctx, p, children, promisesOf(slots, children)); err != nil {
		return err
	}
	if current, err := t.repo.Get(p.ID); err == nil && t.releasedNowBusy(current) {
		t.reallocateWoken(ctx, current, available)
	}
	return nil
}
