package task

import (
	"encoding/json"
	"errors"

	"github.com/MoonWX/oss-transfer/internal/state"
)

// A receipt can hold parts for multiple original tasks. Index the most recent
// complete allocation for each task, never the sum of overlapping attempts.
const recoveryLinks = "master-recovery-links"

type recoveryLink struct {
	Generation uint64  `json:"generation"`
	IDs        []int64 `json:"ids"`
}

type RecoverySummary struct {
	Status  string  `json:"status"`
	TaskIDs []int64 `json:"taskIds"`
	Total   int64   `json:"total"`
	Written int64   `json:"written"`
	Skipped int64   `json:"skipped"`
}

// Source tasks and their reports keep their original counters. A new attempt
// at the original destination invalidates the earlier allocation by generation.
func indexRecovery(tx *state.Tx, ids []int64, backfill bool) error {
	groups := map[int64]recoveryLink{}
	for _, id := range ids {
		dest, err := get(tx, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		source := dest.Spec.RecoveryOf
		if source < 1 || source >= id {
			continue
		}
		group := groups[source]
		if len(group.IDs) == 0 {
			p, err := get(tx, source)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if p.Purged || !Ended(p.Status) {
				continue
			}
			// v4.1.53 receipts identify the jobs, but not their source generation.
			// Do not attach a prior attempt to an original task that has since run.
			if backfill && (p.FinishedAt == nil || dest.CreatedAt.Before(*p.FinishedAt) || (p.Generation > 1 && dest.CreatedAt.Equal(*p.FinishedAt))) {
				continue
			}
			group.Generation = p.Generation
		}
		group.IDs = append(group.IDs, id)
		groups[source] = group
	}
	for source, group := range groups {
		if backfill {
			var last recoveryLink
			if _, err := tx.Get(recoveryLinks, key(source), &last); err != nil {
				return err
			}
			if len(last.IDs) > 0 && last.IDs[0] >= group.IDs[0] {
				continue
			}
		}
		if err := tx.Put(recoveryLinks, key(source), group); err != nil {
			return err
		}
	}
	return nil
}

// EnsureRecoveryIndex upgrades earlier installations from the persisted
// submission receipts. No bucket, Agent, object list or child scan is needed.
func (r *Repository) EnsureRecoveryIndex() error {
	return r.store.Update(func(tx *state.Tx) error {
		var version int
		if _, err := tx.Get("schema", "recovery-links", &version); err != nil {
			return err
		}
		if version >= 1 {
			return nil
		}
		after := ""
		for {
			count := 0
			if err := tx.Scan(recoveryReceipts, "", after, 128, func(k string, raw json.RawMessage) error {
				var ids []int64
				if err := json.Unmarshal(raw, &ids); err != nil {
					return err
				}
				after = k
				count++
				return indexRecovery(tx, ids, true)
			}); err != nil {
				return err
			}
			if count < 128 {
				return tx.Put("schema", "recovery-links", 1)
			}
		}
	})
}

// RecoverySummaries resolves only the requested rows and their linked tasks
// in a consistent read transaction, including jobs on other history pages.
func (r *Repository) RecoverySummaries(parents []Parent) (map[int64]RecoverySummary, error) {
	summaries := make(map[int64]RecoverySummary)
	err := r.store.View(func(tx *state.Tx) error {
		for _, p := range parents {
			if p.Deleted || p.Purged || !Ended(p.Status) || p.Status == "COMPLETED" || p.Spec.Sync != nil || !p.ScanComplete {
				continue
			}
			s, err := recoverySummary(tx, p, 0)
			if err != nil {
				return err
			}
			if s.Status != "" {
				summaries[p.ID] = s
			}
		}
		return nil
	})
	return summaries, err
}

func recoverySummary(tx *state.Tx, p Parent, depth int) (RecoverySummary, error) {
	var s RecoverySummary
	var link recoveryLink
	ok, err := tx.Get(recoveryLinks, key(p.ID), &link)
	if err != nil || !ok || link.Generation != p.Generation || len(link.IDs) == 0 {
		return s, err
	}
	s.Total = p.DispatchedObjects - p.Counters.Succeeded - p.Counters.Skipped
	if s.Total <= 0 {
		return RecoverySummary{}, nil
	}
	s.TaskIDs = make([]int64, 0, len(link.IDs))
	running, incomplete, review := false, false, false
	// The oldest recovery tasks may themselves have been retried elsewhere.
	// Every edge must point to a newer task, and a missing record never
	// constitutes proof of a successful write.
	last := p.ID
	for _, id := range link.IDs {
		if id <= last {
			review = true
			continue
		}
		last = id
		dest, e := get(tx, id)
		if e != nil && !errors.Is(e, ErrNotFound) {
			return RecoverySummary{}, e
		}
		if e != nil || dest.Deleted || dest.Purged || dest.Spec.RecoveryOf != p.ID || dest.Spec.InventoryID == "" || dest.Spec.Source != p.Spec.Source || dest.Spec.KeyMapping() != p.Spec.KeyMapping() {
			review = true
			continue
		}
		s.TaskIDs = append(s.TaskIDs, id)
		s.Written += dest.Counters.Succeeded
		s.Skipped += dest.Counters.Skipped
		if !Ended(dest.Status) {
			running = true
			continue
		}
		if !dest.ScanComplete || dest.Error != "" || dest.DispatchedObjects != dest.ScannedObjects {
			incomplete = true
			continue
		}
		if dest.Status == "COMPLETED" {
			if dest.Counters.Failed != 0 || dest.Counters.Succeeded+dest.Counters.Skipped != dest.DispatchedObjects {
				review = true
			}
			continue
		}
		if depth >= 32 {
			review = true
			continue
		}
		next, e := recoverySummary(tx, dest, depth+1)
		if e != nil {
			return RecoverySummary{}, e
		}
		s.Written += next.Written
		s.Skipped += next.Skipped
		switch next.Status {
		case "RECOVERING":
			running = true
		case "RECOVERY_REVIEW":
			review = true
		case "RECOVERED":
		default:
			incomplete = true
		}
	}
	switch {
	case running:
		s.Status = "RECOVERING"
	case incomplete:
		s.Status = "RECOVERY_INCOMPLETE"
	case review || s.Skipped != 0 || s.Written != s.Total:
		s.Status = "RECOVERY_REVIEW"
	default:
		s.Status = "RECOVERED"
	}
	return s, nil
}
