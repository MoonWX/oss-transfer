package task

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// A continuous task creates a new immutable child on each attempt. Keep a
// single open exception per source key across these children. The exception
// stays in the regular timeline after recovery, while this index contains
// only unresolved keys and costs no writes on the successful path.
const syncFailures = "master-task-sync-failures"

type failedChange struct {
	Key       string `json:"key"`
	Exception string `json:"exception"`
}

func openFailure(tx *state.Tx, id int64, k string) (failedChange, Exception, bool, error) {
	var ref failedChange
	var entry Exception
	found, err := tx.Get(syncFailures, indexKey(id, k), &ref)
	if err != nil || !found {
		return ref, entry, false, err
	}
	found, err = tx.Get("master-task-exceptions", ref.Exception, &entry)
	if err == nil && (!found || ref.Key != k || entry.ParentID != id || entry.Key != k || entry.Resolved()) {
		err = ErrConflict
	}
	return ref, entry, true, err
}

func recordSyncRetry(tx *state.Tx, p *Parent, ref failedChange, entry Exception, result execution.ItemResult, when time.Time, child *Child) error {
	entry.RetryCount++
	entry.RetryGeneration, entry.RetryUpdatedAt = p.Generation, when
	entry.RetryAttempt, entry.RetryAssignment, entry.RetryNode = 0, 0, ""
	entry.RetryError, entry.RetryReason = "", exceptionReason(result)
	if child != nil {
		entry.RetryAssignment, entry.RetryAttempt = child.Job.Assignment, child.Record.Attempt
		entry.RetryNode = child.Node.Address
	}
	if result.Status == execution.ItemFailed {
		entry.RetryStatus, entry.RetryError = ExceptionRetryFailed, result.Error
		entry.Identity = exceptionFailureIdentity(*child.Record, result)
	} else {
		entry.RetryStatus = ExceptionSkipped
		if result.Status == execution.ItemSucceeded {
			entry.RetryStatus = ExceptionRecovered
		}
		if err := tx.Delete(syncFailures, indexKey(p.ID, ref.Key)); err != nil {
			return err
		}
		p.Sync.Unresolved--
		p.Sync.UnresolvedBytes -= entry.Size
		if p.Sync.Unresolved < 0 || p.Sync.UnresolvedBytes < 0 {
			return ErrConflict
		}
	}
	return tx.Put("master-task-exceptions", ref.Exception, entry)
}

func (r *Repository) observeSyncWrites(tx *state.Tx, p *Parent, child Child, packed copyPageUpdates) error {
	record := child.Record
	if p.Spec.ConflictPolicy == execution.ConflictOverwriteChanged {
		if err := rememberSyncCopies(tx, p, child, packed); err != nil {
			return err
		}
	}
	if p.Sync.Unresolved == 0 && record.Status == execution.Completed && !needsSyncReview(child) {
		return nil
	}
	results := make(map[string]execution.ItemResult, len(record.Results))
	for _, result := range record.Results {
		results[result.ID] = result
	}
	for _, item := range child.Job.Items {
		result := results[item.ID]
		if result.Status != execution.ItemSucceeded && result.Status != execution.ItemSkipped && result.Status != execution.ItemFailed {
			if record.Status == execution.Completed {
				result = execution.ItemResult{ID: item.ID, Status: execution.ItemSucceeded}
			} else {
				// A child-level failure may have left some objects unattempted.
				result = execution.ItemResult{ID: item.ID, Status: execution.ItemFailed, Error: record.Error}
			}
		}
		k := item.Source.Key
		if result.Status == execution.ItemSkipped && result.Reconciliation == execution.ReasonSourceDeleted {
			// A successful HEAD followed by a GET 404 may be a propagation
			// delay, not a deletion. Preserve earlier write exceptions.
			if child.WriteFailures[item.ID] < 3 {
				err := queueCheckRetry(tx, p, k, r.now().UTC(), child.WriteFailures[item.ID]+1, false)
				if err == nil {
					continue
				}
				if !errors.Is(err, ErrEventCapacity) {
					return err
				}
			}
			// HEAD repeatedly claimed this object existed. Leave an explicit
			// exception when the queue is full or reads keep contradicting it.
			result.Status, result.Error = execution.ItemFailed, "Source disappeared between the metadata check and transfer. Check the source and retry."
		} else if needsCopyReview(child, item, result) {
			// The Agent's historical skip stays intact. A skip after an
			// interrupted write is not evidence of a successful publication.
			result.Status, result.Error = execution.ItemFailed, uncertainWrite
		}
		if p.Sync.Unresolved == 0 && result.Status != execution.ItemFailed {
			continue
		}
		ref, entry, found, err := openFailure(tx, p.ID, k)
		if err != nil {
			return err
		}
		if found {
			if err := recordSyncRetry(tx, p, ref, entry, result, record.UpdatedAt, &child); err != nil {
				return err
			}
		} else if result.Status == execution.ItemFailed {
			ref = failedChange{Key: k, Exception: childKey(p.ID, child.Job.Number) + "/" + digest(item.ID)}
			entry = newFailureException(*p, child, *record, item, result)
			if err := tx.Put("master-task-exceptions", ref.Exception, entry); err != nil {
				return err
			}
			if err := tx.Put(syncFailures, indexKey(p.ID, k), ref); err != nil {
				return err
			}
			p.Sync.Unresolved++
			p.Sync.UnresolvedBytes += entry.Size
		}
		if result.Status == execution.ItemFailed && result.Error != "" {
			p.Sync.LastProblem = shortProblem(result.Error)
		}
	}
	p.Sync.clearResolvedProblem()
	if record.Status != execution.Completed {
		return r.queueFailedWrites(tx, p, child)
	}
	return nil
}

// A fresh check can find the target current or the source outside the
// selected time interval. A missing source cannot confirm a failed write.
func resolveUnchanged(tx *state.Tx, p *Parent, keys []string, uncertain map[string]bool, now time.Time) error {
	for _, k := range keys {
		if uncertain[k] {
			continue
		}
		if p.Sync.Unresolved == 0 {
			break
		}
		ref, entry, found, err := openFailure(tx, p.ID, k)
		if err != nil {
			return err
		}
		if found {
			if err := recordSyncRetry(tx, p, ref, entry, execution.ItemResult{Status: execution.ItemSkipped}, now, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// RetrySyncFailures expedites a bounded page of current failures, never a
// source listing or a replay of an old assignment. Concurrent deliveries
// already waiting for an immediate check take precedence.
func (r *Repository) RetrySyncFailures(id int64, generation uint64, limit int) (int, bool, error) {
	if limit < 1 || limit > 1000 {
		return 0, false, ErrState
	}
	var queued int
	var more bool
	err := r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if p.Generation != generation {
			return ErrGeneration
		}
		if !p.Listening() || p.Status != "RUNNING" || p.Deleted || p.Purged || p.Cleanup != nil || p.FailoverPending() || p.ResumeAfter != nil {
			return ErrState
		}
		s := p.Sync
		if s.Unresolved == 0 {
			return nil
		}
		var refs []failedChange
		scan := func(after string) error {
			return tx.Scan(syncFailures, key(id)+"/", after, limit+1, func(k string, raw json.RawMessage) error {
				var ref failedChange
				if err := json.Unmarshal(raw, &ref); err != nil {
					return err
				}
				if indexKey(id, ref.Key) != k {
					return ErrConflict
				}
				refs = append(refs, ref)
				return nil
			})
		}
		if err := scan(s.RetryAfter); err != nil {
			return err
		}
		if len(refs) == 0 && s.RetryAfter != "" {
			if err := scan(""); err != nil {
				return err
			}
		}
		now := r.now().UTC()
		s.RetryAfter = ""
		for i, ref := range refs {
			if i == limit {
				more = true
				s.RetryAfter = indexKey(id, refs[i-1].Key)
				break
			}
			idx := indexKey(id, ref.Key)
			var e queuedChange
			found, err := tx.Get(syncIndex, idx, &e)
			if err != nil {
				return err
			}
			if found {
				if e.Key != ref.Key {
					return ErrConflict
				}
				if e.Due <= now.UnixMilli() {
					continue
				}
				if err := tx.Delete(syncQueue, queueKey(id, e)); err != nil {
					return err
				}
				if e.Attempts > 0 {
					s.Retrying--
				}
			} else {
				if s.Pending >= MaxPendingChanges {
					return ErrEventCapacity
				}
				s.Pending++
			}
			e = queuedChange{Key: ref.Key, Due: now.UnixMilli(), Attempts: 1}
			if err := tx.Put(syncIndex, idx, e); err != nil {
				return err
			}
			if err := tx.Put(syncQueue, queueKey(id, e), e); err != nil {
				return err
			}
			s.Retrying++
			queued++
		}
		if queued > 0 {
			s.NextPending = time.Time{}
			s.RetryEventsAt = time.Time{}
			s.Revision++
		}
		return r.save(tx, p)
	})
	if err != nil {
		return 0, false, err
	}
	return queued, more, nil
}
