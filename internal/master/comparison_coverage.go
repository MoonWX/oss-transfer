package master

import (
	"context"
	"slices"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func (g *comparisonGroup) initCoverage(plan comparisonPlan) {
	if len(plan.Targets) > 1 {
		g.NextTarget = 1
	}
	if plan.backfill {
		g.NextChild = 1
	} else {
		g.SourceKeys = plan.sourceKeys
	}
}

// Process each sealed recovery index once, in parent-before-child order.
// Subtract the incoming names from the parent's share as they move to the
// child. This catches equal-size swaps between two destinations, which an
// aggregate checksum over all of them cannot distinguish.
func (c *comparisonAPI) partitionComparisonKeys(ctx context.Context, g comparisonGroup) (bool, error) {
	start, after := g.NextTarget, g.AfterKey
	if start == 1 && after == "" {
		g.TargetKeys = make([]objectfilter.Coverage, len(g.Parts))
		g.TargetKeys[0] = g.SourceKeys
	}
	if err := c.readComparisonPartitions(ctx, &g); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		// An incomplete index cannot certify any allocation. Keep the
		// ordinary per-Agent reports available for inspection.
		g.TargetKeys, g.NextTarget, g.AfterKey = nil, 0, ""
	}
	advance := false
	err := c.server.store.Update(func(tx *state.Tx) error {
		var current comparisonGroup
		ok, err := tx.Get(comparisonGroups, groupKey(g.TaskID), &current)
		if err != nil || !ok || !current.Active || current.ID != g.ID || current.NextTarget != start || current.AfterKey != after {
			return err
		}
		current.TargetKeys, current.NextTarget, current.AfterKey = g.TargetKeys, g.NextTarget, g.AfterKey
		advance = true
		return saveGroup(tx, current)
	})
	return advance && err == nil, err
}

func (c *comparisonAPI) readComparisonPartitions(ctx context.Context, g *comparisonGroup) error {
	if g.NextTarget < 1 || g.NextTarget >= len(g.Parts) || len(g.TargetKeys) != len(g.Parts) {
		return inventory.ErrConflict
	}
	repo := inventory.New(c.server.store)
	// Each page holds at most 128 names in a short read transaction. Yield
	// between turns even when one recovery contains hundreds of thousands.
	for pages := 32; pages > 0 && g.NextTarget < len(g.Parts); {
		i := g.NextTarget
		dst, err := c.server.tasks.repo.Get(g.Parts[i].TaskID)
		if err != nil {
			return err
		}
		parent := slices.IndexFunc(g.Parts[:i], func(p comparisonPart) bool { return p.TaskID == dst.Spec.RecoveryOf })
		h, err := repo.Get(ctx, dst.Spec.InventoryID)
		if err != nil || parent < 0 || !inventory.Ready(h) || h.ID != dst.Spec.InventoryID || h.TaskID != dst.ID ||
			h.UniqueCount < 1 || h.UniqueCount > comparison.MaxPartitionKeys || h.UniqueCount != h.RawCount {
			return inventory.ErrUnsealed
		}
		target := &g.TargetKeys[i]
		for pages > 0 {
			keys, next, err := repo.Keys(ctx, h.ID, g.AfterKey, inventory.MaxBatchKeys)
			if err != nil {
				return err
			}
			pages--
			for _, key := range keys {
				target.Add(key)
			}
			if target.Count > h.UniqueCount {
				return inventory.ErrConflict
			}
			if len(keys) == inventory.MaxBatchKeys {
				g.AfterKey = next
				continue
			}
			prior := &g.TargetKeys[parent]
			if target.Count != h.UniqueCount || prior.Count < target.Count {
				return inventory.ErrConflict
			}
			prior.Count -= target.Count
			for j := range prior.Sum {
				prior.Sum[j] -= target.Sum[j]
			}
			g.NextTarget, g.AfterKey = i+1, ""
			break
		}
	}
	if g.NextTarget == len(g.Parts) {
		g.NextTarget = 0
	}
	return nil
}

func (g *comparisonGroup) coversTarget(i int) bool {
	if g.NextChild != 0 || g.NextTarget != 0 {
		return false
	}
	if len(g.Parts) == 1 {
		return g.SourceKeys == g.Parts[i].SourceKeys
	}
	return len(g.TargetKeys) == len(g.Parts) && g.TargetKeys[i] == g.Parts[i].SourceKeys
}

// A completed scan can check the right count but different object names.
// Project this distinction on the group and batch views too. Leave the
// Agent's result available for inspection, including pre-coverage runs.
func (g *comparisonGroup) projectCoverage() {
	for i := range g.Parts {
		p := &g.Parts[i]
		if p.Status != "COMPLETED" {
			continue
		}
		if p.SourceKeys.Count < 1 || p.SourceKeys.Count != p.Compared-p.Extra || !g.coversTarget(i) {
			p.Status, p.Reason = "UNVERIFIED", "INCOMPLETE"
		}
	}
}

// A task created before source-name checksums can still be verified. Use
// its immutable assignments, never another LIST of a possibly changed
// bucket. Page in the existing dispatcher, outside the write transaction,
// so opening a task, admission and other comparisons do not wait on history.
func (c *comparisonAPI) backfillComparisonKeys(ctx context.Context, g comparisonGroup) (bool, error) {
	const page = 32
	entries, err := c.server.tasks.repo.Children(g.TaskID, g.NextChild-1, page)
	if err != nil {
		return false, err
	}
	next := g.NextChild
	keys := g.SourceKeys
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if e.Job.Number != next || e.Job.ParentID != g.TaskID || len(e.Job.Items) == 0 {
			// Keep independent comparison results available without a task badge.
			keys = objectfilter.Coverage{}
			next = 0
			break
		}
		for _, item := range e.Job.Items {
			keys.Add(item.Source.Key)
		}
		next++
	}
	if len(entries) < page {
		next = 0
	}
	advance := false
	err = c.server.store.Update(func(tx *state.Tx) error {
		var current comparisonGroup
		ok, err := tx.Get(comparisonGroups, groupKey(g.TaskID), &current)
		if err != nil || !ok || !current.Active || current.ID != g.ID || current.NextChild != g.NextChild {
			return err
		}
		current.NextChild, current.SourceKeys = next, keys
		advance = true
		return saveGroup(tx, current)
	})
	return advance && err == nil, err
}
