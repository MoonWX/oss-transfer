package task

import "github.com/MoonWX/oss-transfer/internal/state"

// ComparisonTree takes one consistent snapshot of the current allocation.
// The root is first and a parent always precedes its children. A later retry
// at a task's original destination supersedes its previous recovery receipt.
// Never drop a missing child: doing so would widen its parent's selection.
func (r *Repository) ComparisonTree(id int64) ([]Parent, error) {
	var tree []Parent
	err := r.store.View(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if p.Purged || p.Deleted {
			return ErrNotFound
		}
		// A completed recovery task opens its original family, but only
		// while this exact destination is still in the current allocation.
		for p.Spec.RecoveryOf > 0 {
			if p.Spec.RecoveryOf >= p.ID {
				return ErrConflict
			}
			p, err = get(tx, p.Spec.RecoveryOf)
			if err != nil || p.Deleted || p.Purged {
				return ErrConflict
			}
		}
		tree = []Parent{p}
		seen := map[int64]bool{p.ID: true}
		for i := 0; i < len(tree); i++ {
			parent := tree[i]
			var link recoveryLink
			ok, err := tx.Get(recoveryLinks, key(parent.ID), &link)
			if err != nil {
				return err
			}
			if !ok || link.Generation != parent.Generation {
				continue
			}
			if !Ended(parent.Status) || !parent.ScanComplete || parent.Spec.Source.Kind != "S3" || parent.Spec.Sync != nil || parent.Legacy != nil || len(link.IDs) == 0 || len(link.IDs) > 128 || len(tree)+len(link.IDs) > 1024 {
				return ErrConflict
			}
			for _, childID := range link.IDs {
				if childID <= parent.ID || seen[childID] {
					return ErrConflict
				}
				child, err := get(tx, childID)
				if err != nil || child.Deleted || child.Purged || !Ended(child.Status) || child.Legacy != nil || child.Spec.Sync != nil || child.Spec.RecoveryOf != parent.ID || child.Spec.InventoryID == "" || child.Spec.Source != parent.Spec.Source || child.Spec.KeyMapping() != parent.Spec.KeyMapping() {
					return ErrConflict
				}
				seen[childID] = true
				tree = append(tree, child)
			}
		}
		if !seen[id] {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tree, nil
}
