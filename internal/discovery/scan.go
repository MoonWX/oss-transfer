package discovery

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type discoveredObject struct {
	Object      transferstore.Object `json:"object"`
	SeenAttempt string               `json:"seenAttempt"`
	keyOmitted  bool
}

type pendingBatch struct {
	objects    []transferstore.Object
	missing    map[string]bool
	checkpoint *Checkpoint
	// streamed marks a checkpoint whose cursor names a streamed directory:
	// only an Agent with ListOptions.Done resumes it without failing on a
	// changed file or replaying the whole directory.
	streamed bool
}

// queuedKeys are the keys a scan has handed to its committer and that are
// not committed yet. Done reports them too, so a name a long listing
// repeats is not looked up and emitted a second time.
type queuedKeys struct {
	mu   sync.Mutex
	keys map[string]int
}

func (q *queuedKeys) add(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.keys == nil {
		q.keys = map[string]int{}
	}
	q.keys[key]++
}

// committed forgets the keys of batches that are now durable.
func (q *queuedKeys) committed(batches []pendingBatch) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, batch := range batches {
		for _, object := range batch.objects {
			if q.keys[object.Key]--; q.keys[object.Key] <= 0 {
				delete(q.keys, object.Key)
			}
		}
	}
}

func (q *queuedKeys) has(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.keys[key] > 0
}

// hasAll reports which of keys are queued now.
func (q *queuedKeys) hasAll(keys []string) []bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	queued := make([]bool, len(keys))
	for i, key := range keys {
		queued[i] = q.keys[key] > 0
	}
	return queued
}

func scanIdentity(attempt State) string {
	if attempt.Checkpoint != nil {
		return attempt.Checkpoint.Pass
	}
	return attempt.Attempt
}

func objectKey(parentID int64, key string) string {
	return parentKey(parentID) + "/" + base64.RawURLEncoding.EncodeToString([]byte(key))
}

func sameObject(left, right transferstore.Object) bool {
	return left.Key == right.Key && left.Size == right.Size && transferstore.EqualETag(left.ETag, right.ETag) &&
		left.VersionID == right.VersionID && left.ModifiedAt.Equal(right.ModifiedAt) &&
		left.ContentType == right.ContentType && left.ContentEncoding == right.ContentEncoding &&
		left.ContentDisposition == right.ContentDisposition && left.CacheControl == right.CacheControl &&
		reflect.DeepEqual(left.Metadata, right.Metadata) && reflect.DeepEqual(left.PendingURL, right.PendingURL)
}

func copyObject(object transferstore.Object) transferstore.Object {
	if object.Metadata != nil {
		metadata := make(map[string]string, len(object.Metadata))
		for key, value := range object.Metadata {
			metadata[key] = value
		}
		object.Metadata = metadata
	}
	return object
}

func changed(key string) error { return fmt.Errorf("%w: %q", ErrSourceChanged, key) }

func (s *Scanner) commitBatch(ctx context.Context, attempt State, pending []transferstore.Object, missing ...map[string]bool) error {
	var absent map[string]bool
	if len(missing) > 0 {
		absent = missing[0]
	}
	return s.commitBatches(ctx, attempt, []pendingBatch{{objects: pending, missing: absent}})
}

func (s *Scanner) commitBatches(ctx context.Context, attempt State, pending []pendingBatch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	objectPrefix := parentKey(attempt.Spec.ParentID) + "/"
	return s.store.Update(func(tx *state.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := get(tx, attempt.Spec.ParentID)
		if err != nil {
			return err
		}
		if current.Generation != attempt.Generation || current.Epoch != attempt.Epoch || current.Attempt != attempt.Attempt {
			return ErrGeneration
		}
		if current.Status != Scanning {
			return ErrStopped
		}
		modified := false
		for _, part := range pending {
			batch := Batch{Checkpoint: current.TransferCheckpoint, ParentID: attempt.Spec.ParentID, Generation: current.Generation, Epoch: current.Epoch, Objects: make([]transferstore.Object, 0, len(part.objects))}
			for _, object := range part.objects {
				key := objectPrefix + base64.RawURLEncoding.EncodeToString([]byte(object.Key))
				prior, found, err := getDiscoveredObjectAtKey(tx, key, object.Key)
				if err != nil {
					return err
				}
				if found && !sameScanObject(attempt, prior, object) {
					// The key was assigned with the identity first discovered, and
					// a replayed or rescanned page does not assign it again.
					// Execution reads the source against that identity: a later
					// change fails the object as SOURCE_CHANGED, and retrying it
					// copies the current version. An inventory key that was
					// missing keeps its assignment too; execution pins its first
					// available identity before reading any data. Failing the
					// scan here instead would fail every resume at this page.
					object = prior.Object
				}
				if prior.SeenAttempt == scanIdentity(attempt) {
					continue
				}
				if !found {
					if current.TotalObjects == math.MaxInt64 || object.Size < 0 || object.Size > math.MaxInt64-current.TotalBytes {
						return ErrInvalid
					}
					candidate, err := s.legacyCandidate(tx, attempt.Spec, object, part.missing[object.Key])
					if err != nil {
						return err
					}
					if candidate != nil {
						if batch.Legacy == nil {
							batch.Legacy = map[string]execution.LegacyCandidate{}
						}
						batch.Legacy[object.Key] = *candidate
					}
					current.TotalObjects++
					current.TotalBytes += object.Size
					batch.Objects = append(batch.Objects, object)
					batch.Bytes += object.Size
				}
				seededResume := attempt.Takeover != nil && attempt.Takeover.Checkpoint != nil && prior.SeenAttempt == seedAttempt(attempt.Epoch)
				if !seededResume {
					current.SeenObjects++
				}
				modified = true
				if err := tx.Put(objects, key, discoveredObject{Object: object, SeenAttempt: scanIdentity(attempt)}); err != nil {
					return err
				}
			}
			if len(batch.Objects) > 0 {
				if current.LastBatch == math.MaxInt64 {
					return ErrInvalid
				}
				current.LastBatch++
				batch.Number = current.LastBatch
				if err := tx.Put(batches, batchKey(batch.ParentID, batch.Number), batch); err != nil {
					return err
				}
			}
			if part.checkpoint != nil {
				if part.checkpoint.Version != 1 || part.checkpoint.Pass != scanIdentity(attempt) {
					return ErrCorrupt
				}
				checkpoint := *part.checkpoint
				current.Checkpoint = &checkpoint
				if attempt.Spec.LegacyManifestID == "" {
					sequence := uint64(1)
					if current.TransferCheckpoint != nil {
						sequence = current.TransferCheckpoint.Sequence + 1
					}
					if sequence == 0 {
						return ErrCorrupt
					}
					recovery := &RecoveryCheckpoint{Version: 1, Epoch: current.Epoch, Sequence: sequence, ThroughBatch: current.LastBatch,
						Objects: current.TotalObjects, Bytes: current.TotalBytes, Cursor: checkpoint.Cursor,
						SourceDone: checkpoint.SourceDone, SourceRoot: attempt.Spec.Source.Root}
					if part.streamed {
						recovery.RequiresScanProtocol = 1
					}
					current.TransferCheckpoint = recovery
					// Attach the boundary to the last output batch atomically with the
					// source page. A concurrent reader cannot observe it ahead of data.
					// Later batches also carry this boundary in case this batch was
					// assigned before the checkpoint-only commit reached the store.
					if current.LastBatch > current.ReleasedThrough {
						var tail Batch
						found, err := tx.Get(batches, batchKey(attempt.Spec.ParentID, current.LastBatch), &tail)
						if err != nil {
							return err
						}
						if found {
							tail.Checkpoint = recovery
							if err := tx.Put(batches, batchKey(tail.ParentID, tail.Number), tail); err != nil {
								return err
							}
						}
					}
				}
				modified = true
			}
		}
		if !modified {
			return nil
		}
		current.UpdatedAt = time.Now().UTC()
		return tx.Put(states, parentKey(current.Spec.ParentID), current)
	})
}

// committedThisPass answers ListOptions.Done: a key is done when its row
// already carries this pass, a row commitBatches skips without counting it.
// In a takeover from the Master's checkpoint, the rows seeded from Master's
// manifest are counted as seen already and are done as well. Rows of an
// earlier pass, or seeded by a takeover without a checkpoint, are not: they
// are looked up again, counted as seen and stamped with this pass. Keys
// queued for commit are done too: commitBatches would skip them as well.
func (s *Scanner) committedThisPass(attempt State, queued *queuedKeys) func([]string) ([]bool, error) {
	pass, seeded := scanIdentity(attempt), ""
	if attempt.Takeover != nil && attempt.Takeover.Checkpoint != nil {
		seeded = seedAttempt(attempt.Epoch)
	}
	return func(keys []string) ([]bool, error) {
		// The queue is read first: a key that leaves it from now on has been
		// committed by then, so the read of the index, which starts later,
		// finds its row. Read the other way round, a key whose batch commits
		// in between would be in neither.
		answers := queued.hasAll(keys)
		err := s.store.View(func(tx *state.Tx) error {
			for i, key := range keys {
				if answers[i] {
					continue
				}
				prior, found, err := getDiscoveredObject(tx, attempt.Spec.ParentID, key)
				if err != nil {
					return err
				}
				answers[i] = found && (prior.SeenAttempt == pass || seeded != "" && prior.SeenAttempt == seeded)
			}
			return nil
		})
		return answers, err
	}
}

func (s *Scanner) scan(ctx context.Context, attempt State, run *running) {
	activity := run.activity
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx = nodecontrol.WithRequestContext(ctx, nodecontrol.RequestContext{TaskID: attempt.Spec.ParentID, Generation: attempt.Generation})
	if attempt.Checkpoint != nil && attempt.Checkpoint.SourceDone &&
		(attempt.Spec.LegacyManifestID == "" || attempt.Checkpoint.LegacyDone) {
		s.finish(attempt, ctx.Err())
		return
	}
	matcher, err := objectfilter.Compile(attempt.Spec.Filters)
	if err != nil {
		s.finish(attempt, err)
		return
	}
	store, err := s.factory.OpenEndpoint(ctx, attempt.Spec.Source)
	if err != nil {
		s.finish(attempt, err)
		return
	}
	var manifest LegacyManifest
	if attempt.Spec.LegacyManifestID != "" {
		manifest, err = s.legacyHeader(attempt.Spec)
		if err != nil {
			_ = store.Close()
			s.finish(attempt, err)
			return
		}
	}
	pageSource, resumable := store.(transferstore.CheckpointScanner)
	if resumable || attempt.Spec.InventoryID != "" || manifest.Exact || attempt.Spec.SingleKey != "" {
		if err = s.beginCheckpoint(ctx, &attempt); err != nil {
			_ = store.Close()
			s.finish(attempt, err)
			return
		}
	} else if attempt.Checkpoint != nil {
		_ = store.Close()
		s.finish(attempt, fmt.Errorf("%w: source cannot resume its saved scan checkpoint", transferstore.ErrUnsupported))
		return
	}
	missing := map[string]bool{}
	pending := make([]transferstore.Object, 0, s.options.MaxBatchObjects)
	var bytes int64
	queued := &queuedKeys{}
	commitQueued := func(batches []pendingBatch) error {
		if err := s.commitBatches(ctx, attempt, batches); err != nil {
			return err
		}
		queued.committed(batches)
		return nil
	}
	committer := newScanCommitter(ctx, cancel, commitQueued)
	// The committer pushes back on the source while the disk is behind; the
	// activity shows that wait as saving scan results.
	commit := func(batch pendingBatch) error {
		defer activity.Wait(transferstore.ScanWaitCommit)()
		return committer.add(batch)
	}
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		if err := commit(pendingBatch{objects: pending, missing: missing}); err != nil {
			return err
		}
		pending, bytes = make([]transferstore.Object, 0, s.options.MaxBatchObjects), 0
		missing = map[string]bool{}
		return nil
	}
	emitAll := func(object transferstore.Object, retained, absent bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if object.Key == "" || object.Size < 0 {
			return ErrInvalid
		}
		if !matcher.Match(object.Key, attempt.Spec.Prefix) {
			return nil
		}
		// Local directory traversal need not be globally ordered by object key.
		// Skip out-of-range keys without terminating the source scan.
		if !retained && ((attempt.Spec.StartKey != "" && object.Key <= attempt.Spec.StartKey) ||
			(attempt.Spec.EndKey != "" && object.Key > attempt.Spec.EndKey)) {
			return nil
		}
		if attempt.Spec.LegacyManifestID != "" && !manifest.Exact {
			excluded, err := s.timeFiltered(attempt.Spec.ParentID, object.Key)
			if err != nil {
				return err
			}
			if excluded {
				return nil
			}
		}
		// V4 dateAfter is inclusive; dateBefore is exclusive. Retaining an old
		// discovered key does not exempt it from these scope filters. Missing
		// retained keys still need an explicit failure; their mtime is unknown.
		outside := (!attempt.Spec.ModifiedFrom.IsZero() && object.ModifiedAt.Before(attempt.Spec.ModifiedFrom)) ||
			(!attempt.Spec.ModifiedUntil.IsZero() && !object.ModifiedAt.Before(attempt.Spec.ModifiedUntil))
		if outside && !manifest.Exact && !absent && object.PendingURL == nil {
			assigned := false
			err := s.store.View(func(tx *state.Tx) error {
				_, found, err := getDiscoveredObject(tx, attempt.Spec.ParentID, object.Key)
				assigned = found
				return err
			})
			if err != nil || !assigned {
				return err
			}
			// The object was discovered inside the range and assigned. A change
			// that moved it out of the range does not withdraw the assignment:
			// the commit keeps its first identity and counts it as seen.
		}
		// One oversized object is emitted alone. Object metadata is not split
		// into multipart pieces, and the scanner never reads the object body.
		if len(pending) > 0 && (len(pending) >= s.options.MaxBatchObjects || object.Size > s.options.MaxBatchBytes-bytes) {
			if err := flush(); err != nil {
				return err
			}
		}
		missing[object.Key] = absent
		pending = append(pending, copyObject(object))
		queued.add(object.Key)
		bytes += object.Size
		if len(pending) >= s.options.MaxBatchObjects || bytes >= s.options.MaxBatchBytes {
			return flush()
		}
		return nil
	}
	emit := func(object transferstore.Object) error { return emitAll(object, false, false) }
	pageCheckpoint := func(cursor string, done, streamed bool) error {
		if err := flush(); err != nil {
			return err
		}
		progress := *attempt.Checkpoint
		progress.Cursor, progress.SourceDone = cursor, done
		if err := commit(pendingBatch{checkpoint: &progress, streamed: streamed}); err != nil || done {
			return err
		}
		return s.rotate(ctx, run)
	}
	checkpoint := func(cursor string, done bool) error { return pageCheckpoint(cursor, done, false) }
	if attempt.Checkpoint != nil && attempt.Checkpoint.SourceDone {
		// A crash after the last page does not reopen the source enumeration.
	} else if attempt.Spec.InventoryID != "" {
		err = s.scanInventory(ctx, attempt, store, func(object transferstore.Object, absent bool) error { return emitAll(object, true, absent) }, checkpoint)
	} else if manifest.Exact {
		// Only the original immutable inventory belongs to an inventory task.
		err = checkpoint("", true)
	} else if attempt.Spec.SingleKey != "" && !matcher.Match(attempt.Spec.SingleKey, attempt.Spec.Prefix) {
		err = checkpoint("", true)
	} else if attempt.Spec.SingleKey != "" {
		var object transferstore.Object
		object, err = store.Stat(ctx, attempt.Spec.SingleKey)
		if err == nil {
			err = emit(object)
		} else if errors.Is(err, transferstore.ErrNotFound) && attempt.Spec.LegacyManifestID != "" {
			// The retained inventory emits an explicit failed object below.
			err = nil
		}
		if err == nil {
			err = checkpoint("", true)
		}
	} else if resumable {
		// Keys this pass committed before a restart are not looked up again: a
		// replayed page neither repeats that work nor fails on such a file
		// having changed since.
		options := transferstore.ListOptions{Prefix: attempt.Spec.Prefix, StartAfter: attempt.Spec.StartKey, Cursor: attempt.Checkpoint.Cursor,
			Done: s.committedThisPass(attempt, queued), Activity: activity}
		if attempt.Spec.Source.Kind == "URL" {
			options.URLCheck = &transferstore.URLCheck{From: attempt.Spec.ModifiedFrom, Until: attempt.Spec.ModifiedUntil}
		}
		if matcher != nil {
			options.IncludeKey = func(key string) bool { return matcher.Match(key, attempt.Spec.Prefix) }
		}

		err = pageSource.ScanPages(ctx, options, func(page transferstore.Page) error {
			for _, object := range page.Objects {
				if err := emit(object); err != nil {
					return err
				}
			}
			// A cursor naming a streamed directory goes to another Agent only
			// if that Agent resumes it with Done (see RequiresScanProtocol).
			return pageCheckpoint(page.NextCursor, page.NextCursor == "", page.Streamed)
		})
	} else {
		err = store.Scan(ctx, transferstore.ListOptions{Prefix: attempt.Spec.Prefix, StartAfter: attempt.Spec.StartKey}, emit)
	}
	if err == nil {
		err = flush()
	}
	if err == nil && attempt.Spec.LegacyManifestID != "" {
		// Legacy reconciliation reads the durable SeenAttempt index to avoid
		// re-HEADing objects already emitted by LIST. Publish that phase first.
		err = committer.close()
		if err == nil {
			committer = newScanCommitter(ctx, cancel, commitQueued)
			err = s.appendLegacy(ctx, attempt, store, func(object transferstore.Object, absent bool) error { return emitAll(object, true, absent) }, func(after string, done bool) error {
				if attempt.Checkpoint == nil {
					return nil
				}
				if err := flush(); err != nil {
					return err
				}
				progress := *attempt.Checkpoint
				progress.Cursor, progress.SourceDone = "", true
				progress.LegacyAfter, progress.LegacyDone = after, done
				if err := commit(pendingBatch{checkpoint: &progress}); err != nil || done {
					return err
				}
				return s.rotate(ctx, run)
			})
		}
	}
	if err == nil {
		err = flush()
	}
	if commitErr := committer.close(); commitErr != nil {
		err = commitErr
	}
	if closeErr := store.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = ctx.Err()
	}
	s.finish(attempt, err)
}

func (s *Scanner) beginCheckpoint(ctx context.Context, attempt *State) error {
	if attempt.Checkpoint != nil {
		return nil
	}
	checkpoint := &Checkpoint{Version: 1, Pass: attempt.Attempt}
	err := s.store.Update(func(tx *state.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := get(tx, attempt.Spec.ParentID)
		if err != nil {
			return err
		}
		if current.Generation != attempt.Generation || current.Epoch != attempt.Epoch || current.Attempt != attempt.Attempt {
			return ErrGeneration
		}
		if current.Status != Scanning {
			return ErrStopped
		}
		current.Checkpoint = checkpoint
		return tx.Put(states, parentKey(attempt.Spec.ParentID), current)
	})
	if err == nil {
		attempt.Checkpoint = checkpoint
	}
	return err
}

func (s *Scanner) finish(attempt State, scanErr error) {
	err := s.store.Update(func(tx *state.Tx) error {
		current, err := get(tx, attempt.Spec.ParentID)
		if err != nil {
			return err
		}
		if current.Generation != attempt.Generation || current.Epoch != attempt.Epoch || current.Attempt != attempt.Attempt || current.Status != Scanning {
			return nil
		}
		current.UpdatedAt = time.Now().UTC()
		if scanErr != nil {
			current.Status = Failed
			if errors.Is(scanErr, context.Canceled) || errors.Is(scanErr, context.DeadlineExceeded) {
				current.Status = Recoverable
			}
			current.Error = scanErr.Error()
		} else {
			current.Status, current.ScanComplete = Completed, true
			current.MissingObjects = current.TotalObjects - current.SeenObjects
			if current.MissingObjects > 0 {
				current.Warning = fmt.Sprintf("%d previously discovered source objects were absent during rescan; retained batches are unchanged", current.MissingObjects)
			}
		}
		if err := tx.Put(states, parentKey(current.Spec.ParentID), current); err != nil {
			return err
		}
		if cleanupNeeded(current) {
			return tx.Put(cleanupBucket, parentKey(current.Spec.ParentID), current.Spec.ParentID)
		}
		return nil
	})
	if err != nil {
		// Returning stale SCANNING or claiming completion after a failed commit
		// would conceal a broken durable checkpoint. Recovery reopens the database.
		s.faults.Store(attempt.Spec.ParentID, fmt.Errorf("persist discovery state: %w", err))
	} else {
		s.signalCleanup()
	}
}
