package task

import (
	"slices"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// One small receipt per ambiguous successful copy, including the initial
// scan. The ordinary MD5 and size-only paths need no new per-key entries.
const syncCopyTags = "master-task-sync-copy-tags"

// Record the source actually read, including refreshes on retry. The update
// and the release of the outstanding destination key commit together.
func rememberSyncCopies(tx *state.Tx, p *Parent, child Child) error {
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
		if source.Key != item.Source.Key {
			return ErrConflict
		}
		if pair, ok := execution.CopyTags(source, result.Target); ok {
			if err := tx.Put(syncCopyTags, indexKey(p.ID, source.Key), pair); err != nil {
				return err
			}
			p.Sync.HasCopyTags = true
		} else if p.Sync.HasCopyTags {
			if err := tx.Delete(syncCopyTags, indexKey(p.ID, source.Key)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Classify before normal result validation. This keeps the ordinary checks
// on scope, revisions, duplicate keys, overlaps and byte accounting in force.
// Never elevate an entire batch to unconditional overwrite.
func (plan *ChangePlan) resolveCopyChecks(tx *state.Tx, p Parent, result *changes.Result) error {
	if len(result.CopyChecks) == 0 {
		return nil
	}
	if !plan.Request.CheckCopies || !p.Sync.HasCopyTags || p.Spec.ConflictPolicy != execution.ConflictOverwriteChanged || len(result.CopyChecks) > plan.Request.Limit {
		return ErrConflict
	}
	result.Objects = slices.Clone(result.Objects)
	result.Unchanged = slices.Clone(result.Unchanged)
	for _, check := range result.CopyChecks {
		obj := check.Source
		if !changes.ValidKey(obj.Key) || obj.Size < 0 || obj.ETag == "" || obj.PendingURL != nil || !execution.ValidCopyTag(check.Target) || !plan.Request.Scope.InTime(obj) {
			return ErrConflict
		}
		var previous execution.SyncCopy
		found, err := tx.Get(syncCopyTags, indexKey(p.ID, obj.Key), &previous)
		if err != nil {
			return err
		}
		if found && previous.ChangedSinceCopy(obj, check.Target) {
			if plan.copies == nil {
				plan.copies = make(map[string]execution.SyncCopy)
			}
			plan.copies[obj.Key] = previous
			result.Objects = append(result.Objects, obj)
		} else {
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
	return p.Listening() && p.Spec.ConflictPolicy == execution.ConflictOverwriteChanged && !p.Sync.CopyIndexReady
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
		if !p.canProbe() || !p.NeedsSyncCopyIndex() || p.Sync.CopyThrough != after || p.ChildCount != snapshot.ChildCount || p.ChildCount != p.FinishedChildren {
			return ErrState
		}
		for _, child := range children {
			if child.Job.Number != p.Sync.CopyThrough+1 || child.Job.ParentID != p.ID || child.Record == nil || !childEnded(child.Record.Status) {
				return ErrConflict
			}
			if err := rememberSyncCopies(tx, &p, child); err != nil {
				return err
			}
			p.Sync.CopyThrough++
		}
		if p.Sync.CopyThrough == p.ChildCount {
			p.Sync.CopyIndexReady = true
			p.Sync.CopyThrough = 0
		}
		return r.save(tx, p)
	})
}
