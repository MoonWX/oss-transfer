package task

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// Bound the number of outstanding sync children independently of the number
// of historical changes. One ordinary observation page covers this window.
const maxSyncChildren = 64

// Reconstruct reservations from the existing durable outstanding index. This
// also covers work created by older Masters, interrupted delivery, resumption,
// rebalancing and takeover, without another on-disk lock table to repair.
func writingTargets(tx *state.Tx, p Parent) (map[string]bool, error) {
	n := p.ChildCount - p.FinishedChildren
	if n < 0 || n >= maxSyncChildren {
		return nil, ErrState
	}
	if n == 0 {
		return nil, nil
	}
	busy := make(map[string]bool, n*execution.DefaultObjectConcurrency)
	count := 0
	err := tx.Scan("master-task-outstanding", key(p.ID)+"/", "", n+1, func(k string, _ json.RawMessage) error {
		// Only decode the immutable target keys, not the execution ledger.
		var assignment struct {
			Job struct {
				Items []struct {
					Target string `json:"destinationKey"`
				} `json:"items"`
			} `json:"job"`
		}
		found, err := tx.Get("master-task-children", k, &assignment)
		if err != nil {
			return err
		}
		if !found || len(assignment.Job.Items) == 0 || len(assignment.Job.Items) > changes.MaxBatch {
			return ErrConflict
		}
		for _, item := range assignment.Job.Items {
			busy[item.Target] = true
		}
		count++
		return nil
	})
	if err != nil {
		return nil, err
	}
	if count != n {
		return nil, ErrConflict
	}
	return busy, nil
}

// The plan revision fences competing commits. A running child can finish
// between planning and commit, but its destination must still be rechecked
// after that write, even when a simultaneous LIST reported it unchanged.
func (plan ChangePlan) deferOverlaps(tx *state.Tx, p *Parent, result *changes.Result, now time.Time) error {
	if !plan.Request.Reconcile || len(plan.writing) == 0 {
		return nil
	}
	deferKey := func(k string) (bool, error) {
		target, err := plan.Request.Mapping.Target(k)
		if err != nil {
			return false, err
		}
		if !plan.writing[target] {
			return false, nil
		}
		return true, queueAfterWrite(tx, p, k, now)
	}
	var ready []transferstore.Object
	for _, obj := range result.Objects {
		blocked, err := deferKey(obj.Key)
		if err != nil {
			return err
		}
		if !blocked {
			ready = append(ready, obj)
		}
	}
	result.Objects = ready
	var resolved []string
	for _, k := range result.Unchanged {
		blocked, err := deferKey(k)
		if err != nil {
			return err
		}
		if !blocked {
			resolved = append(resolved, k)
		}
	}
	result.Unchanged = resolved
	// Failed HEADs use the ordinary retry queue, which is also filtered
	// against the outstanding targets when the next plan is built.
	return nil
}

func queueAfterWrite(tx *state.Tx, p *Parent, k string, now time.Time) error {
	idx := indexKey(p.ID, k)
	var current queuedChange
	found, err := tx.Get(syncIndex, idx, &current)
	if err != nil {
		return err
	}
	if found {
		if current.Key != k {
			return ErrConflict
		}
		return nil
	}
	if p.Sync.Pending >= MaxPendingChanges {
		return ErrEventCapacity
	}
	e := queuedChange{Key: k, Due: now.UnixMilli()}
	if err := tx.Put(syncIndex, idx, e); err != nil {
		return err
	}
	if err := tx.Put(syncQueue, queueKey(p.ID, e), e); err != nil {
		return err
	}
	p.Sync.Pending++
	return nil
}

// Spread a full page over several runnable children. A large object gets a
// child of its own when room permits, so it does not hold unrelated keys
// until the end of its transfer. If room is tight keep all items in the
// transaction and pack them into fewer children.
func changeGroups(objects []transferstore.Object, capacity, nodes int) [][]transferstore.Object {
	const large = 32 << 20
	var big, small []transferstore.Object
	for _, o := range objects {
		if o.Size >= large {
			big = append(big, o)
		} else {
			small = append(small, o)
		}
	}
	if capacity <= 0 || len(objects) == 0 {
		return nil
	}
	const perGroup = 2 * execution.DefaultObjectConcurrency
	wanted := max(nodes, len(big)+(len(small)+perGroup-1)/perGroup)
	count := min(16, len(objects), capacity, wanted)
	groups := make([][]transferstore.Object, count)
	for i, o := range big {
		groups[i%count] = append(groups[i%count], o)
	}
	offset := len(big)
	if offset >= count {
		offset = 0
	}
	for i, o := range small {
		j := offset + i%(count-offset)
		groups[j] = append(groups[j], o)
	}
	return groups
}

// Only a shared-file receipt is node-specific. Keep a pending key if
// that writer is temporarily offline or out of slots. Unrelated keys
// continue on the remaining nodes. If a writer has left the task a
// replacement can still try the original proof, never an unconditional PUT.
func (plan ChangePlan) deferWriters(p Parent, result *changes.Result, available map[string]bool, room map[string]int) {
	if len(plan.writers) == 0 {
		return
	}
	members := map[string]bool{}
	for _, n := range p.PlacementNodes() {
		members[n.ID] = true
		if p.Spec.DistributionMode != "BALANCED" {
			break
		}
	}
	selected := map[string]bool{}
	capacity := maxSyncChildren - (p.ChildCount - p.FinishedChildren)
	ready := result.Objects[:0]
	result.Failed = slices.Clone(result.Failed)
	for _, obj := range result.Objects {
		owner := plan.writers[obj.Key]
		if owner != "" && !members[owner] {
			delete(plan.writers, obj.Key)
			owner = ""
		}
		if owner != "" && !selected[owner] {
			if !available[owner] || room != nil && room[owner] < 1 || len(selected) >= capacity {
				result.Failed = append(result.Failed, obj.Key)
				if result.Problem == "" {
					result.Problem = "Waiting for the writing node to verify the shared file."
				}
				continue
			}
			selected[owner] = true
		}
		ready = append(ready, obj)
	}
	result.Objects = ready
}

func (plan ChangePlan) groupChanges(objects []transferstore.Object, capacity, nodes int) [][]transferstore.Object {
	if len(plan.writers) == 0 {
		return changeGroups(objects, capacity, nodes)
	}
	var groups [][]transferstore.Object
	var regular []transferstore.Object
	owners := map[string]int{}
	for _, o := range objects {
		owner := plan.writers[o.Key]
		if owner == "" {
			regular = append(regular, o)
			continue
		}
		index, ok := owners[owner]
		if !ok {
			index = len(groups)
			owners[owner] = index
			groups = append(groups, nil)
		}
		groups[index] = append(groups[index], o)
	}
	if len(groups) > capacity {
		return nil
	}
	if len(groups) == capacity && capacity > 0 {
		for i, obj := range regular {
			groups[i%capacity] = append(groups[i%capacity], obj)
		}
		return groups
	}
	return append(groups, changeGroups(regular, capacity-len(groups), nodes)...)
}

func (plan ChangePlan) assignChanges(tx *state.Tx, p *Parent, objects []transferstore.Object, available map[string]bool, room map[string]int) ([]Child, error) {
	if err := ensureScheduling(tx, p); err != nil {
		return nil, err
	}
	if err := ensureChildOrder(tx, p); err != nil {
		return nil, err
	}
	var other map[string]PendingLoad
	var err error
	if p.Spec.DistributionMode == "BALANCED" && len(p.Spec.Nodes) > 1 {
		other, err = otherPending(tx, *p)
		if err != nil {
			return nil, err
		}
	}
	nodes := p.PlacementNodes()
	if p.Spec.DistributionMode != "BALANCED" && len(nodes) > 1 {
		nodes = nodes[:1]
	}
	left := maps.Clone(room)
	placeable := map[string]bool{}
	capacity := 0
	for _, node := range nodes {
		if !available[node.ID] {
			continue
		}
		free := maxSyncChildren
		if left != nil {
			free = left[node.ID]
		}
		if free > 0 {
			placeable[node.ID] = true
			capacity += min(free, maxSyncChildren)
		}
	}
	capacity = min(capacity, maxSyncChildren-(p.ChildCount-p.FinishedChildren))
	if capacity <= 0 {
		return nil, ErrState
	}
	groups := plan.groupChanges(objects, capacity, len(placeable))
	if len(groups) == 0 || p.DispatchedThrough > math.MaxInt-len(groups) {
		return nil, ErrConflict
	}
	failures := map[string]int{}
	for _, e := range plan.events {
		if e.WriteFailures > 0 {
			failures[e.Key] = e.WriteFailures
		}
	}
	children := make([]Child, 0, len(groups))
	for _, group := range groups {
		eligible := placeable
		if writer := plan.writers[group[0].Key]; writer != "" {
			if !placeable[writer] {
				return nil, ErrState
			}
			eligible = map[string]bool{writer: true}
		}
		child, err := assignChild(tx, p, p.DispatchedThrough+1, group, nil, other, eligible)
		if err != nil {
			return nil, err
		}
		if left != nil {
			left[child.Node.ID]--
			if left[child.Node.ID] == 0 {
				delete(placeable, child.Node.ID)
			}
		}
		changed := false
		for i, item := range child.Job.Items {
			if previous, ok := plan.copies[item.Source.Key]; ok {
				child.Job.Items[i].PreviousCopy = &previous
				changed = true
			}
			if attempts := failures[item.Source.Key]; attempts > 0 {
				if child.WriteFailures == nil {
					child.WriteFailures = map[string]int{}
				}
				child.WriteFailures[item.ID] = attempts
			}
		}
		if changed || len(child.WriteFailures) > 0 {
			if err := tx.Put("master-task-children", childKey(p.ID, child.Job.Number), child); err != nil {
				return nil, err
			}
		}
		children = append(children, child)
	}
	return children, nil
}
