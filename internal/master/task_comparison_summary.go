package master

import (
	"context"
	"slices"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Task details link to the Agent's result, never to a guessed pair of
// buckets. Objects is the assigned source count, excluding target-only keys.
type taskComparisonSummary struct {
	RootTaskID   int64     `json:"rootTaskId"`
	ComparisonID string    `json:"comparisonId,omitempty"`
	BatchID      string    `json:"batchId,omitempty"`
	State        string    `json:"state"`
	Mode         string    `json:"mode"`
	OneWay       bool      `json:"oneWay,omitempty"`
	Objects      int64     `json:"objects"`
	Targets      int       `json:"targets"`
	Differences  int64     `json:"differences"`
	CreatedAt    time.Time `json:"createdAt"`
	FinishedAt   time.Time `json:"finishedAt,omitzero"`
}

// Resolve only the open detail. No Agent RPC, object listing, history scan
// or per-row lookup on the tasks page. The recovery tree includes the root
// even when the operator opened one of its alternate destinations.
func (c *comparisonAPI) taskSummary(ctx context.Context, p task.Parent) *taskComparisonSummary {
	if p.Spec.Sync != nil || p.Legacy != nil || !task.Ended(p.Status) || !p.ScanComplete || ctx.Err() != nil {
		return nil
	}
	tree, err := c.server.tasks.repo.ComparisonTree(p.ID)
	if err != nil || len(tree) == 0 || !slices.ContainsFunc(tree, func(current task.Parent) bool {
		return current.ID == p.ID && current.Generation == p.Generation && current.Status == p.Status
	}) {
		return nil
	}
	root := tree[0]
	if root.DispatchedObjects < 1 || !root.ScanComplete || len(tree) == 1 && root.Status != "COMPLETED" && root.Status != "PARTIAL_FAILED" {
		return nil
	}
	g, err := c.group(root.ID)
	if err != nil || g.ID == "" || g.TaskID != root.ID || len(g.Parts) != len(tree) {
		return nil
	}
	// Use the same token as submission. A new attempt, changed scope, missing
	// manifest, different allocation or storage revision invalidates the link.
	plan, err := c.planComparison(ctx, tree)
	if err != nil || plan.Token != g.Token {
		return nil
	}
	now := c.now()
	if !g.Active {
		members, err := c.resultOwners()
		if err != nil {
			return nil
		}
		if err = c.server.store.View(func(tx *state.Tx) error {
			return projectGroup(tx, &g, members, now)
		}); err != nil {
			return nil
		}
	}
	return comparisonConclusion(g, plan, now)
}

// The dispatcher validates the individual comparison counters in observe.
// Here also require an exact cover of the *current* allocation. An empty
// destination is legitimate when every object was sent to another target.
func comparisonConclusion(g comparisonGroup, plan comparisonPlan, now time.Time) *taskComparisonSummary {
	if len(plan.Targets) == 0 || len(g.Parts) != len(plan.Targets) || g.CreatedAt.IsZero() ||
		g.TaskID != plan.Targets[0].TaskID || !validComparisonSettings(g.Mode, g.Checkers) {
		return nil
	}
	standalone := len(g.Parts) == 1
	out := &taskComparisonSummary{
		RootTaskID: g.TaskID, CreatedAt: g.CreatedAt, Mode: g.Mode,
		OneWay: !standalone || g.OneWay && plan.base.PublicScope() == "prefix",
	}
	var seen objectfilter.Coverage
	for i, target := range plan.Targets {
		part := g.Parts[i]
		if part.TaskID != target.TaskID || part.Standalone != standalone || target.Expected < 0 {
			return nil
		}
		if !g.Active && (!g.coversTarget(i) || part.SourceKeys.Count != target.Expected) {
			return nil
		}
		if target.Expected == 0 {
			if part.Status != "EMPTY" || part.ID != "" || part.Compared != 0 || part.Matched != 0 {
				return nil
			}
			continue
		}
		out.Targets++
		out.Objects += target.Expected
		if g.Active {
			continue
		}
		if part.Status != "COMPLETED" || part.ID == "" || part.Probe || part.Reason != "" || part.Unverified || target.Unchecked ||
			!part.ExpiresAt.IsZero() && !now.Before(part.ExpiresAt) ||
			part.Compared < target.Expected || part.Matched < 0 || part.Matched > target.Expected ||
			part.Extra < 0 || part.Compared-target.Expected != part.Extra ||
			out.OneWay && part.Extra != 0 || standalone && part.Expected != target.Expected {
			return nil
		}
		seen.Merge(part.SourceKeys)
		out.Differences += part.Compared - part.Matched
	}
	if !g.Active && (g.NextChild != 0 || seen != g.SourceKeys || !plan.backfill && seen != plan.sourceKeys) {
		// Counts alone can match after a deletion and an unrelated creation.
		// Missing coverage (including older Agents) cannot certify this task.
		return nil
	}
	if out.Objects <= 0 {
		return nil
	}
	if standalone {
		if g.Parts[0].Status == "PENDING" {
			out.BatchID = g.BatchID
		} else {
			out.ComparisonID = g.Parts[0].ID
		}
	}
	switch {
	case g.Active:
		out.State = "RUNNING"
		out.Differences = 0
	case out.Differences > 0:
		out.State = "DIFFERENT"
	default:
		out.State = "MATCHED"
	}
	out.FinishedAt = g.FinishedAt
	return out
}
