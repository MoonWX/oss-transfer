package task

import (
	"math"
	"strconv"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

const queueGapBucket = "master-task-queue-gaps"

// RecordQueueGap accepts only evidence from the live route's consumer.
// Store one high-water mark per partition, not a row per lost notification.
// A retry after a lost settlement cannot request another full scan.
func (r *Repository) RecordQueueGap(id int64, routeID string, gap q.QueueGap) (bool, error) {
	if id <= 0 || !q.ValidID(routeID) {
		return false, ErrState
	}
	err := r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if !callbackAllowed(p) || !p.external() || p.Sync.QueueID != routeID {
			return ErrState
		}
		conn, err := q.Find(tx, p.Spec.Sync.Queue.ConnectionID)
		if err != nil {
			return err
		}
		switch conn.Type {
		case "kafka":
			if gap.Partition < 0 || gap.Offset == 0 || gap.Offset > math.MaxInt64 || gap.Sequence != 0 {
				return ErrInvalidEvent
			}
		case "redis":
			if gap.Partition != -1 || gap.Offset == 0 && gap.Sequence == 0 {
				return ErrInvalidEvent
			}
		default:
			return ErrInvalidEvent
		}
		name := key(id) + "/" + strconv.FormatInt(int64(gap.Partition), 10)
		var seen q.QueueGap
		found, err := tx.Get(queueGapBucket, name, &seen)
		if err != nil {
			return err
		}
		if found {
			if seen.Partition != gap.Partition {
				return ErrConflict
			}
			if seen.Offset > gap.Offset || seen.Offset == gap.Offset && seen.Sequence >= gap.Sequence {
				return errUnchanged
			}
		}
		if err := tx.Put(queueGapBucket, name, gap); err != nil {
			return err
		}
		p.Sync.QueueGaps++
		p.Sync.requestGapScan(r.now().UTC())
		return r.save(tx, p)
	})
	return err == nil, unchangedOK(err)
}

// Confirmed history loss can advance a pending recovery scan. Further
// availability reports must never postpone an earlier request.
func (s *SyncState) requestGapScan(at time.Time) {
	if s.GapPendingAt.IsZero() || at.Before(s.GapPendingAt) {
		s.GapPendingAt = at
	}
}

// ReconcileDeadline coalesces confirmed gaps into the existing scheduler.
// Wait for the current pass and respect retry backoff. Repeated trimming
// cannot create more scans than the shortest supported periodic interval.
// Manual reconciliation may still advance this deadline.
func (s *SyncState) ReconcileDeadline(now time.Time) time.Time {
	if s.GapPendingAt.IsZero() || !s.Ready || s.Reconciling() {
		return s.NextReconcile
	}
	at := s.GapPendingAt
	if next := s.LastReconcile.Add(minReconcileMinutes * time.Minute); at.Before(next) {
		at = next
	}
	// An imminent periodic pass already covers this history. Running two
	// full listings a few seconds apart would amplify LIST and HEAD load.
	// Use the actual dispatch time too: an Agent may have been offline
	// since this gap was first recorded.
	const interval = minReconcileMinutes * time.Minute
	if s.NextReconcile.Sub(at) < interval || s.NextReconcile.Sub(now) < interval {
		return s.NextReconcile
	}
	return at
}

// Keep the original deadline if the gap started this scan early. Once the
// first page commits, the cursor and retry state own the remaining work.
func (s *SyncState) beginGapScan(now time.Time) {
	if !s.GapPendingAt.IsZero() && !s.Reconciling() && now.Before(s.NextReconcile) {
		s.ScheduledReconcile, s.NextReconcile = s.NextReconcile, now
	}
}
