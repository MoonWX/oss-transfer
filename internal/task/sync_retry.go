package task

import (
	"errors"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// A finished sync assignment is historical, even on failure. Reopening it
// on resume or node takeover could overwrite a more recent version.
func (p Parent) keepsHistory(child Child) bool {
	return child.Record != nil && (child.Record.Status == execution.Completed ||
		p.Sync != nil && childEnded(child.Record.Status))
}

func (s *SyncState) eventsDue(now time.Time) bool {
	return s.Pending > 0 && !now.Before(s.NextPending) && !now.Before(s.RetryEventsAt)
}

// If a probe hit a time or resource limit, retry a smaller page. Each stream
// backs off independently so a LIST outage never holds back notifications.
func retryLimit(limit, failures int) int {
	return max(1, limit>>min(failures, 8))
}

func shortProblem(message string) string {
	return strings.ToValidUTF8(message[:min(4096, len(message))], "")
}

func (s *SyncState) clearResolvedProblem() {
	if s.Unresolved == 0 && s.Retrying == 0 && s.RepairFailures == 0 && s.EventFailures == 0 {
		s.LastProblem = ""
	}
}

// DeferChanges records a whole-probe failure. Nothing is acknowledged here.
// A generation or revision fence prevents an old response from delaying a
// later plan. A repeatedly failing continuation restarts from a known cursor.
func (r *Repository) DeferChanges(plan ChangePlan, problem string) error {
	req := plan.Request
	return r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, req.ParentID)
		if err != nil {
			return err
		}
		if p.Generation != req.Generation || p.ScannerEpoch() != plan.epoch {
			return ErrGeneration
		}
		if !p.canProbe() || p.Sync.Revision != plan.revision {
			return ErrState
		}
		s := p.Sync
		s.Revision++
		s.LastProblem = shortProblem(problem)
		now := r.now().UTC()
		if req.Reconcile {
			s.beginGapScan(now)
			s.Bursts = 0
			s.RepairFailures = min(8, s.RepairFailures+1)
			s.NextReconcile = now.Add(time.Second << s.RepairFailures)
			if s.RepairFailures >= 3 {
				s.Cursor = ""
			}
		} else {
			s.EventFailures = min(8, s.EventFailures+1)
			s.RetryEventsAt = now.Add(time.Second << s.EventFailures)
		}
		return r.save(tx, p)
	})
}

// A failed HEAD during gap repair or a failed write becomes a fresh key
// lookup. Never reissue a historic assignment containing an old version ID.
// A pending external notification takes precedence over this retry.
func queueCheckRetry(tx *state.Tx, p *Parent, k string, now time.Time, writeFailures int, sourceChanged bool) error {
	var existing queuedChange
	index := indexKey(p.ID, k)
	found, err := tx.Get(syncIndex, index, &existing)
	if err != nil {
		return err
	}
	if found {
		if existing.Key != k {
			return ErrConflict
		}
		if sourceChanged && existing.Attempts == 0 {
			old := existing
			existing.settle(now)
			return storeChange(tx, p.ID, existing, &old)
		}
		return nil
	}
	s := p.Sync
	if s.Pending >= MaxPendingChanges {
		return ErrEventCapacity
	}
	delay := 2 * time.Second
	if writeFailures > 0 {
		delay = []time.Duration{0, 10 * time.Second, time.Minute, 5 * time.Minute}[writeFailures]
	}
	e := queuedChange{Key: k, Due: now.Add(delay).UnixMilli(), Attempts: 1, WriteFailures: writeFailures}
	// When discovery raced a rewrite, promptly refetch the source
	// even if the next notification is delayed. Repeated failures
	// without fresh events still use the ordinary retry backoff.
	if sourceChanged && writeFailures == 1 {
		e.settle(now)
	}
	if err := storeChange(tx, p.ID, e, nil); err != nil {
		return err
	}
	if s.Pending == 0 || time.UnixMilli(e.Due).Before(s.NextPending) {
		s.NextPending = time.UnixMilli(e.Due).UTC()
	}
	s.Pending++
	s.Retrying++
	return nil
}

func (r *Repository) queueFailedWrites(tx *state.Tx, p *Parent, child Child) error {
	now := r.now().UTC()
	for i, item := range child.Job.Items {
		if i < len(child.Record.Results) {
			status := child.Record.Results[i].Status
			if status == execution.ItemSucceeded || status == execution.ItemSkipped {
				continue
			}
		}
		if child.WriteFailures[item.ID] >= 3 {
			continue // periodic reconciliation can try this key again
		}
		changed := i < len(child.Record.Results) && child.Record.Results[i].Reconciliation == execution.ReasonSourceChanged
		err := queueCheckRetry(tx, p, item.Source.Key, now, child.WriteFailures[item.ID]+1, changed)
		if errors.Is(err, ErrEventCapacity) {
			// The ledger still records the failure. Do not block its commit on
			// a full queue, which can drain only after the child has ended.
			p.Sync.LastProblem = err.Error()
			break
		}
		if err != nil {
			return err
		}
		if i < len(child.Record.Results) && child.Record.Results[i].Error != "" {
			p.Sync.LastProblem = shortProblem(child.Record.Results[i].Error)
		}
	}
	return nil
}

// Reconciling includes a requested first page and a pass waiting to retry.
func (s *SyncState) Reconciling() bool {
	return s.Cursor != "" || !s.ScheduledReconcile.IsZero() || s.RepairFailures > 0
}

// Recheck is the in-process equivalent of requesting an immediate scan.
func (r *Repository) Recheck(id int64, generation uint64) error {
	_, err := r.RequestRecheck(id, generation, nil)
	return err
}

// RequestRecheck advances the existing scheduler, never creating a second
// scanner. A repeated click cannot rewind an active cursor or skip backoff.
// The round guard also protects a fast scan whose response was lost.
func (r *Repository) RequestRecheck(id int64, generation uint64, rounds *int64) (bool, error) {
	accepted := false
	err := r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if p.Generation != generation {
			return ErrGeneration
		}
		if !p.Listening() || p.Spec.Sync == nil || p.Deleted || p.Purged || p.Status != "RUNNING" {
			return ErrState
		}
		s := p.Sync
		if rounds != nil && *rounds != s.Rounds {
			return ErrConflict
		}
		now := r.now().UTC()
		if s.Reconciling() || !now.Before(s.NextReconcile) {
			return nil
		}
		// The outstanding event plan, if any, is still valid. Committing
		// its HEAD results does not change the reconciliation deadline.
		s.ScheduledReconcile, s.NextReconcile = s.NextReconcile, now
		accepted = true
		return r.save(tx, p)
	})
	return accepted && err == nil, err
}
