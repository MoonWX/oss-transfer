package task

import (
	"slices"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
)

const (
	syncCopyTags     = "master-task-sync-copy-tags"
	copyIndexVersion = 2
	uncertainWrite   = "An interrupted transfer left an unverified destination. Compare this object before retrying."
)

// Older Masters wrote just Source and Target. For comparable ETags we
// store only the number of the immutable child. Ordinary HEADs compare
// their ETags directly and never need to look up that child.
type copyReceipt struct {
	*execution.SyncCopy
	Child  int    `json:"c,omitempty"`
	Writer string `json:"writer,omitempty"`
}

// A probe page can reference the same compressed child many times. Keep
// only a few decoded records for this page in this transaction. Colliding
// child numbers replace one another and never bypass identity checks.
type receiptChildren [8]*Child

func needsSyncReview(c Child) bool {
	for _, r := range c.Record.Results {
		if r.Status == execution.ItemSkipped && (r.Reconciliation == execution.ReasonSourceDeleted || c.Job.ConflictPolicy == execution.ConflictOverwriteChanged) {
			return true
		}
	}
	return false
}

func needsCopyReview(c Child, item execution.Item, r execution.ItemResult) bool {
	if r.Status != execution.ItemSkipped || c.Job.ConflictPolicy != execution.ConflictOverwriteChanged ||
		(c.Record.Attempt <= 1 && c.Job.Assignment == 0 && item.PreviousCopy == nil && c.WriteFailures[item.ID] == 0) {
		return false
	}
	src := item.Source
	if r.ResolvedSource != nil {
		src = *r.ResolvedSource
	}
	return !execution.SameSimpleETag(src, r.Target)
}

// Record the source actually read, including refreshes on retry. The update
// and the release of the outstanding destination key commit together.
func rememberSyncCopies(tx *state.Tx, p *Parent, child Child, packed copyPageUpdates) error {
	if len(child.Record.Results) == 0 {
		return nil
	}
	byID := make(map[string]*execution.Item, len(child.Job.Items))
	for i := range child.Job.Items {
		item := &child.Job.Items[i]
		byID[item.ID] = item
	}
	for _, result := range child.Record.Results {
		if result.Status != execution.ItemSucceeded || !result.TargetCommitted {
			continue
		}
		item := byID[result.ID]
		if item == nil || result.Target.Key != item.DestinationKey {
			return ErrConflict
		}
		source := item.Source
		if result.ResolvedSource != nil {
			source = *result.ResolvedSource
		}
		if source.Key != item.Source.Key || !changes.ValidKey(source.Key) {
			return ErrConflict
		}
		if len(packed) >= copyUpdateLimit {
			if err := packed.flush(tx, p.ID); err != nil {
				return err
			}
		}
		idx := indexKey(p.ID, source.Key)
		// Replacing a simple receipt with an opaque or unknown identity
		// must also invalidate any earlier packed reference.
		if p.Sync.HasSimpleCopies && len(source.Key) <= packedCopyKeyLimit {
			packed[source.Key] = 0
		}
		var receipt copyReceipt
		if pair, ok := execution.CopyTags(source, result.Target); ok {
			receipt.SyncCopy = &pair
			if child.Job.SharedLocalDestination {
				receipt.Writer = child.Node.ID
			}
			p.Sync.HasCopyTags = true
		} else if execution.SameSimpleETag(source, result.Target) {
			if child.Job.ParentID != p.ID || child.Job.Number < 1 || child.Job.Number > p.ChildCount {
				return ErrConflict
			}
			p.Sync.HasSimpleCopies = true
			if len(source.Key) <= packedCopyKeyLimit {
				packed[source.Key] = child.Job.Number
				// Remove a previous opaque pair or single-key reference.
				if err := tx.Delete(syncCopyTags, idx); err != nil {
					return err
				}
				continue
			}
			receipt.Child = child.Job.Number
		} else {
			if p.Sync.HasCopyTags || p.Sync.HasSimpleCopies {
				if err := tx.Delete(syncCopyTags, idx); err != nil {
					return err
				}
			}
			continue
		}
		if err := tx.Put(syncCopyTags, idx, receipt); err != nil {
			return err
		}
	}
	return nil
}

// Recover a compact receipt only when an equal-size source's ETag has
// become opaque. Revalidate the reference before permitting any write.
func (receipt copyReceipt) proof(tx *state.Tx, p Parent, key string, children *receiptChildren) (execution.SyncCopy, error) {
	if receipt.Child == 0 && receipt.SyncCopy != nil && execution.ValidCopyTag(receipt.Source) && execution.ValidCopyTag(receipt.Target) {
		return *receipt.SyncCopy, nil
	}
	if receipt.Child < 1 || receipt.Child > p.ChildCount || receipt.SyncCopy != nil {
		return execution.SyncCopy{}, ErrConflict
	}
	slot := receipt.Child % len(children)
	c := children[slot]
	if c == nil || c.Job.Number != receipt.Child || c.Job.ParentID != p.ID {
		c = new(Child)
		ok, err := tx.Get("master-task-children", childKey(p.ID, receipt.Child), c)
		if err != nil {
			return execution.SyncCopy{}, err
		}
		if !ok || c.Job.ParentID != p.ID || c.Job.Number != receipt.Child || c.Record == nil || !childEnded(c.Record.Status) {
			return execution.SyncCopy{}, ErrConflict
		}
		children[slot] = c
	}
	for _, item := range c.Job.Items {
		if item.Source.Key != key {
			continue
		}
		for _, r := range c.Record.Results {
			if r.ID != item.ID || r.Status != execution.ItemSucceeded || !r.TargetCommitted || r.Target.Key != item.DestinationKey {
				continue
			}
			source := item.Source
			if r.ResolvedSource != nil {
				source = *r.ResolvedSource
			}
			if source.Key == key && execution.SameSimpleETag(source, r.Target) {
				if pair, ok := execution.PublishedCopy(source, r.Target); ok {
					return pair, nil
				}
			}
		}
		break
	}
	return execution.SyncCopy{}, ErrConflict
}

// Classify before normal result validation. This keeps the ordinary checks
// on scope, revisions, duplicate keys, overlaps and byte accounting in force.
// Never elevate an entire batch to unconditional overwrite.
func (plan *ChangePlan) resolveCopyChecks(tx *state.Tx, p Parent, result *changes.Result) error {
	if len(result.CopyChecks) == 0 {
		return nil
	}
	if !plan.Request.CheckCopies || p.Spec.ConflictPolicy != execution.ConflictOverwriteChanged || len(result.CopyChecks) > plan.Request.Limit {
		return ErrConflict
	}
	result.Objects = slices.Clone(result.Objects)
	result.Unchanged = slices.Clone(result.Unchanged)
	var children receiptChildren
	var page copyPage
	for _, check := range result.CopyChecks {
		obj := check.Source
		if !changes.ValidKey(obj.Key) || obj.Size < 0 || obj.ETag == "" || obj.PendingURL != nil || !execution.ValidCopyTag(check.Target) || !plan.Request.Scope.InTime(obj) {
			return ErrConflict
		}
		var receipt copyReceipt
		found, err := tx.Get(syncCopyTags, indexKey(p.ID, obj.Key), &receipt)
		if err != nil {
			return err
		}
		if !found && p.Sync.HasSimpleCopies && len(obj.Key) <= packedCopyKeyLimit {
			if obj.Key < page.lower || obj.Key > page.last {
				page, err = readCopyPage(tx, copyPagePrefix(p.ID), obj.Key)
				if err != nil {
					return err
				}
			}
			receipt.Child, found = page.children[obj.Key]
		}
		var previous execution.SyncCopy
		if found {
			previous, err = receipt.proof(tx, p, obj.Key, &children)
			if err != nil {
				return err
			}
		}
		// On a shared mount only the publishing node can reproduce its
		// device/inode fingerprint. Ask that node to check its own receipt.
		// The worker revalidates the target before opening the source.
		shared := p.Spec.SharedLocalDestination && receipt.Writer != ""
		if found && previous.ChangedSinceCopy(obj, previous.Target) && (previous.Target == check.Target || shared) {
			if shared {
				if plan.writers == nil {
					plan.writers = make(map[string]string)
				}
				plan.writers[obj.Key] = receipt.Writer
			}
			if plan.copies == nil {
				plan.copies = make(map[string]execution.SyncCopy)
			}
			plan.copies[obj.Key] = previous
			result.Objects = append(result.Objects, obj)
		} else {
			if p.Sync.Unresolved > 0 && (!found || previous.Target != check.Target) {
				if plan.uncertain == nil {
					plan.uncertain = make(map[string]bool)
				}
				plan.uncertain[obj.Key] = true
			}
			result.Unchanged = append(result.Unchanged, obj.Key)
		}
	}
	result.CopyChecks = nil
	return nil
}

// A Master upgraded with pre-existing sync history learns only from
// completed writes in its own ledger. Older tasks stay untouched until
// work becomes due. No bucket listing or file reads are needed.
func (p Parent) NeedsSyncCopyIndex() bool {
	return p.Listening() && p.Spec.ConflictPolicy == execution.ConflictOverwriteChanged && (!p.Sync.CopyIndexReady || p.Sync.CopyIndexVersion < copyIndexVersion)
}

const copyHistoryPage = 8

// AdvanceSyncCopyIndex replays one bounded page. Children are immutable
// once drained. Read them outside the writer lock and fence the cursor on
// reentry, keeping concurrent notification admission independent.
func (r *Repository) AdvanceSyncCopyIndex(snapshot Parent) error {
	if !snapshot.NeedsSyncCopyIndex() || snapshot.FinishedChildren != snapshot.ChildCount {
		return ErrState
	}
	after := snapshot.Sync.CopyThrough
	if snapshot.Sync.CopyIndexVersion < copyIndexVersion {
		// A previous release may itself have stopped partway through a
		// rebuild. Its cursor cannot attest to the newly indexed fields.
		after = 0
	}
	if after < 0 || after > snapshot.ChildCount {
		return ErrConflict
	}
	children, err := r.Children(snapshot.ID, after, copyHistoryPage)
	if err != nil {
		return err
	}
	if len(children) != min(snapshot.ChildCount-after, copyHistoryPage) {
		return ErrConflict
	}
	return r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, snapshot.ID)
		if err != nil {
			return err
		}
		if p.Generation != snapshot.Generation {
			return ErrGeneration
		}
		if !p.canProbe() || !p.NeedsSyncCopyIndex() || p.Sync.CopyThrough != snapshot.Sync.CopyThrough || p.Sync.CopyIndexVersion != snapshot.Sync.CopyIndexVersion || p.ChildCount != snapshot.ChildCount || p.ChildCount != p.FinishedChildren {
			return ErrState
		}
		p.Sync.CopyIndexVersion = copyIndexVersion
		p.Sync.CopyThrough = after
		p.Sync.CopyIndexReady = false
		packed := copyPageUpdates{}
		for _, child := range children {
			if child.Job.Number != p.Sync.CopyThrough+1 || child.Job.ParentID != p.ID || child.Record == nil || !childEnded(child.Record.Status) {
				return ErrConflict
			}
			if err := rememberSyncCopies(tx, &p, child, packed); err != nil {
				return err
			}
			p.Sync.CopyThrough++
		}
		if err := packed.flush(tx, p.ID); err != nil {
			return err
		}
		if p.Sync.CopyThrough == p.ChildCount {
			p.Sync.CopyIndexReady = true
			p.Sync.CopyThrough = 0
		}
		return r.save(tx, p)
	})
}
