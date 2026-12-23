package master

import (
	"context"
	"log"
	"time"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// A direct task comparison keeps its synchronous admission and Agent result
// URL. Only a finished, fully scanned, nonempty transfer has a stable total.
// Use the same scope token and expected count as a one-task batch.
type directComparisonTracking struct {
	group, previous comparisonGroup
}

func (c *comparisonAPI) trackDirect(ctx context.Context, scope taskComparisonScope, r comparison.Request, snapshot storageconfig.Snapshot) (*directComparisonTracking, error) {
	p := scope.parent
	if p == nil || p.Spec.Sync != nil || !p.ScanComplete || p.DispatchedObjects <= 0 || (p.Status != "COMPLETED" && p.Status != "PARTIAL_FAILED") {
		return nil, nil
	}
	if scope.previous.Active {
		return nil, task.ErrConflict
	}
	plan, err := c.planWithSnapshot(ctx, []task.Parent{*p}, snapshot)
	if err != nil {
		return nil, err
	}
	// A direct group owns just this result ID. It always starts as RUNNING,
	// never PENDING: after an ambiguous reply or crash, query it, never resend.
	part := comparisonPart{ID: r.ID, TaskID: p.ID, Standalone: true, Expected: plan.Targets[0].Expected, Unverified: r.Selection.SharedUnchecked, Status: "RUNNING", Probe: true}
	group := comparisonGroup{ID: r.ID, TaskID: p.ID, Token: plan.Token, Mode: r.Mode, Checkers: r.Checkers, OneWay: r.OneWay, Active: true, Parts: []comparisonPart{part}}
	return &directComparisonTracking{group: group, previous: scope.previous}, nil
}

// Persist the observation and assignment together before dispatch. The
// previous-ID check also protects a concurrent batch preview and submission.
func (d *directComparisonTracking) reserve(tx *state.Tx, a comparisonAssignment) error {
	d.group.CreatedAt = a.CreatedAt
	d.group.Parts[0].Node = a.NodeID
	return insertGroup(tx, d.group, d.previous.ID)
}

func (c *comparisonAPI) refuseAdmission(id string, d *directComparisonTracking) error {
	if d == nil {
		return c.forget(id)
	}
	// Explicit refusals started no work. Restore the previous observation
	// without recreating batch history that may have expired since admission.
	return c.server.store.Update(func(tx *state.Tx) error {
		k := groupKey(d.group.TaskID)
		var current comparisonGroup
		if _, err := tx.Get(comparisonGroups, k, &current); err != nil {
			return err
		}
		if current.ID != id || !current.Active {
			return task.ErrConflict
		}
		if err := tx.Delete(comparisonAssignmentsBucket, id); err != nil {
			return err
		}
		if err := tx.Delete(comparisonGroups, "active/"+k); err != nil {
			return err
		}
		if d.previous.ID == "" {
			return tx.Delete(comparisonGroups, k)
		}
		return tx.Put(comparisonGroups, k, d.previous)
	})
}

// A resume keeps the same ID. An old response must not finish a newer
// attempt, and an already finished result must never be reopened.
func (g comparisonGroup) acceptsDirect(id string, resumes int) bool {
	if g.ID != id || len(g.Parts) != 1 {
		return false
	}
	p := g.Parts[0]
	return p.Standalone && p.ID == id && resumes >= p.Resumes && (g.Active || p.Status == "UNVERIFIED" && resumes > p.Resumes)
}

// A terminal page may arrive before the next background poll. Record it
// immediately so a new run can start as soon as the operator sees completion.
// Ordinary history reads must not open a write transaction.
func (c *comparisonAPI) observeDirect(id string, progress comparison.Progress) {
	sel := progress.Selection
	running := progress.Status == comparison.StateRunning || progress.Status == comparison.StateCanceling
	if sel == nil || sel.TaskID < 1 || sel.Partition != nil || progress.ID != id || running && progress.Resumes == 0 {
		return
	}
	g, err := c.group(sel.TaskID)
	if err != nil || !g.acceptsDirect(id, progress.Resumes) || running && g.Parts[0].Resumes == progress.Resumes {
		return
	}
	g.Parts[0].observe(progress)
	g.Active = running
	if running {
		g.FinishedAt = time.Time{}
		g.Parts[0].Probe = true
	} else {
		g.FinishedAt = c.now().UTC()
	}
	if err := c.server.store.Update(func(tx *state.Tx) error {
		return saveDirectObservation(tx, g, progress.Request)
	}); err != nil {
		log.Printf("observe task comparison %d: %v", g.TaskID, err)
	} else if running {
		c.wakeGroups()
	}
}

// The Agent RPC ran outside the transaction. Do not replace a newer run or
// restore a result that was deleted while the request was in flight.
func saveDirectObservation(tx *state.Tx, g comparisonGroup, r comparison.Request) error {
	var current comparisonGroup
	if _, err := tx.Get(comparisonGroups, groupKey(g.TaskID), &current); err != nil {
		return err
	}
	if !current.acceptsDirect(g.ID, g.Parts[0].Resumes) {
		return nil
	}
	if g.Parts[0].Status == "COMPLETED" || g.Active {
		var a comparisonAssignment
		ok, err := tx.Get(comparisonAssignmentsBucket, g.ID, &a)
		if err != nil {
			return err
		}
		if !ok || inventoryDigest(a.Request) != inventoryDigest(r.Summary()) {
			if g.Active {
				return nil
			}
			g.Parts[0].unavailable("UNKNOWN")
		}
	}
	return saveGroup(tx, g)
}
