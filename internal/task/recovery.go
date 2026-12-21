package task

import (
	"context"
	"fmt"
	"slices"

	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// RecoveryPart is a one-shot inventory for a single new destination.
type RecoveryPart struct {
	Spec Spec
	Keys []string
}

const recoveryReceipts = "master-recovery-receipts"

func (r *Repository) RecoveryReceipt(id string) (ids []int64, err error) {
	err = r.store.View(func(tx *state.Tx) error {
		_, e := tx.Get(recoveryReceipts, id, &ids)
		return e
	})
	return
}

// CreateRecovery commits all nonempty partitions or none. Replaying a
// confirmed plan returns the same task IDs even after the Master restarts.
func (r *Repository) CreateRecovery(ctx context.Context, receipt string, sources []Parent, parts []RecoveryPart, check func(*state.Tx) error) ([]int64, error) {
	if !inventory.ValidID(receipt) || len(sources) == 0 || len(parts) == 0 {
		return nil, ErrConflict
	}
	var ids []int64
	err := r.store.Update(func(tx *state.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := check(tx); err != nil {
			return err
		}
		if ok, err := tx.Get(recoveryReceipts, receipt, &ids); err != nil || ok {
			return err
		}
		for _, s := range sources {
			now, err := get(tx, s.ID)
			if err != nil {
				return err
			}
			if now.Deleted || now.Purged || !Ended(now.Status) || now.Sync != nil || now.Legacy != nil || !now.ScanComplete || now.Status != s.Status || now.Generation != s.Generation || now.Fingerprint != s.Fingerprint || now.ChildCount != s.ChildCount || now.Counters != s.Counters || now.DispatchedObjects != s.DispatchedObjects || now.DispatchedBytes != s.DispatchedBytes {
				return ErrConflict
			}
		}
		for i, part := range parts {
			spec := part.Spec
			if !slices.ContainsFunc(sources, func(p Parent) bool {
				return p.ID == spec.RecoveryOf && p.Spec.Source == spec.Source && p.Spec.KeyMapping() == spec.KeyMapping()
			}) {
				return ErrConflict
			}
			d := inventory.Descriptor{
				ID: spec.InventoryID, Name: fmt.Sprintf("task-%d-part-%d.incr", spec.RecoveryOf, i+1),
				ContentSHA256: inventory.KeyDigest(part.Keys), Binding: receipt, SpecSHA256: digest(spec),
			}
			if err := inventory.SealKeysTx(ctx, tx, d, part.Keys); err != nil {
				return err
			}
			p, created, err := r.createConfigured(spec, "inventory:"+d.ID, CreateOptions{}, func(create func(*state.Tx) error) error { return create(tx) })
			if err != nil {
				return err
			}
			if !created {
				return ErrConflict
			}
			ids = append(ids, p.ID)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := indexRecovery(tx, ids, false); err != nil {
			return err
		}
		return tx.Put(recoveryReceipts, receipt, ids)
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}
