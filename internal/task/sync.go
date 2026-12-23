package task

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

const (
	syncIndex               = "master-task-sync-keys"
	syncQueue               = "master-task-sync-queue"
	MaxPendingChanges       = 100_000
	DefaultReconcileMinutes = 24 * 60
	minReconcileMinutes     = 15
)

var ErrEventCapacity = errors.New("change queue is full")
var ErrEventBucket = errors.New("notification bucket does not match the task source")
var ErrInvalidEvent = errors.New("invalid change notification")

// An absent SyncOptions keeps the one-shot lifecycle of existing tasks.
type SyncOptions struct {
	Queue            *queueconfig.Binding `json:"queue,omitempty"`
	ReconcileMinutes int                  `json:"reconcileMinutes"`
}
type SyncState struct {
	QueueID         string        `json:"queueId,omitempty"`
	ExtraHeadChecks int64         `json:"extraHeadChecks,omitempty"`
	ExtraHeadWins   int64         `json:"extraHeadWins,omitempty"`
	Callback        *CallbackInfo `json:"jdcloudCallback,omitempty"`
	Unresolved      int           `json:"unresolved"`
	UnresolvedBytes int64         `json:"unresolvedBytes"`
	Ready           bool          `json:"ready"`
	Pending         int           `json:"pending"`
	Received        int64         `json:"received"`
	Checked         int64         `json:"checked"`
	Missing         int64         `json:"missing"`
	Scheduled       int64         `json:"scheduled"`
	Rounds          int64         `json:"rounds"`
	LastReceived    time.Time     `json:"lastReceived,omitzero"`
	LastChecked     time.Time     `json:"lastChecked,omitzero"`
	LastReconcile   time.Time     `json:"lastReconcile,omitzero"`
	NextReconcile   time.Time     `json:"nextReconcile,omitzero"`
	NextPending     time.Time     `json:"nextPending,omitzero"`
	LastProblem     string        `json:"lastProblem,omitempty"`
	Retrying        int           `json:"retrying,omitempty"`
	// These fields belong to the durable coordinator, not the external API.
	// When a manual or gap repair advances NextReconcile, keep the configured
	// deadline across pagination, retry backoff and Master restarts.
	ScheduledReconcile time.Time `json:"scheduledReconcile,omitzero"`
	QueueGaps          uint64    `json:"queueGaps,omitempty"`
	IngressGaps        uint64    `json:"ingressGaps,omitempty"`
	GapPendingAt       time.Time `json:"gapPendingAt,omitzero"`
	CopyIndexReady     bool      `json:"copyIndexReady,omitempty"`
	CopyThrough        int       `json:"copyThrough,omitempty"`
	HasCopyTags        bool      `json:"hasCopyTags,omitempty"`
	HasSimpleCopies    bool      `json:"hasSimpleCopies,omitempty"`
	CopyIndexVersion   int       `json:"copyIndexVersion,omitempty"`
	RetryAfter         string    `json:"retryAfter,omitempty"`
	Cursor             string    `json:"cursor,omitempty"`
	Revision           uint64    `json:"revision"`
	Bursts             int       `json:"bursts,omitempty"`
	RepairFailures     int       `json:"repairFailures,omitempty"`
	EventFailures      int       `json:"eventFailures,omitempty"`
	RetryEventsAt      time.Time `json:"retryEventsAt,omitzero"`
}

func validateSync(spec Spec) error {
	if spec.Sync == nil {
		return nil
	}
	if spec.Sync.Queue != nil {
		if err := spec.Sync.Queue.Validate(); err != nil {
			return err
		}
	}
	if spec.Direction != "OSS_TO_OSS" && spec.Direction != "OSS_TO_LOCAL" || spec.InventoryID != "" || spec.StartKey != "" || spec.EndKey != "" || spec.Marker != "" {
		return errors.New("continuous sync requires an object storage source without inventory or key ranges")
	}
	if spec.ConflictPolicy != execution.ConflictOverwriteChanged && spec.ConflictPolicy != execution.ConflictOverwriteSize {
		return errors.New("continuous sync requires OVERWRITE_CHANGED or OVERWRITE_SIZE")
	}
	if spec.Sync.ReconcileMinutes < minReconcileMinutes || spec.Sync.ReconcileMinutes > 30*24*60 {
		return errors.New("reconciliation interval must be between 15 and 43200 minutes")
	}
	return nil
}
func (s Spec) ChangeScope() changes.Scope {
	return changes.Scope{Prefix: s.Prefix, ObjectKey: s.ObjectKey, Filters: s.Filters, ModifiedFrom: s.ModifiedFrom, ModifiedUntil: s.ModifiedUntil}
}
func (s Spec) KeyMapping() changes.Mapping {
	return changes.Mapping{Mode: s.MappingMode, SourcePrefix: s.ReplaceSourcePrefix, TargetPrefix: s.TargetPrefix, TargetKey: s.TargetKey}
}

// Notifications contain only source names. The Agent re-reads every key
// before making an assignment. Event order and external timestamps cannot
// cause the Master to fetch an obsolete version.
type Notification = objectevent.Event
type EventReceipt struct {
	Accepted  int `json:"accepted"`
	Coalesced int `json:"coalesced"`
	Ignored   int `json:"ignored"`
	Pending   int `json:"pending"`
}
type queuedChange struct {
	Key           string `json:"key"`
	Revision      int64  `json:"revision"`
	Due           int64  `json:"due"`
	SettleBy      int64  `json:"settleBy,omitempty"`
	Attempts      int    `json:"attempts,omitempty"`
	WriteFailures int    `json:"writeFailures,omitempty"`
	Misses        uint8  `json:"misses,omitempty"`
	ProbeAlone    bool   `json:"probeAlone,omitempty"`
}

// Short keys in the same directory often arrive in batches. Keep their
// common prefix together on disk to avoid rewriting unrelated B+tree pages.
// Encode to keep separators and control characters out of storage keys.
// A separate tag keeps the bounded fallback distinct for long names.
func changeSuffix(k string) string {
	if len(k) <= 48 {
		return "k" + base64.RawURLEncoding.EncodeToString([]byte(k))
	}
	return "h" + digest(k)
}

func queueKey(id int64, e queuedChange) string {
	return key(id) + "/" + key(e.Due) + "/" + changeSuffix(e.Key)
}
func indexKey(id int64, k string) string { return key(id) + "/" + changeSuffix(k) }

func acceptEvent(event Notification, bucket string, scope changes.Scope, m *objectfilter.Matcher) (bool, error) {
	if event.Bucket != bucket {
		return false, ErrEventBucket
	}
	if event.Test || event.SkipProbe {
		return false, nil
	}
	if !changes.ValidKey(event.Key) {
		return false, ErrInvalidEvent
	}
	return !event.Removed && scope.Includes(m, event.Key), nil
}

func (b *CallbackInfo) record(receipt EventReceipt, now time.Time) {
	b.LastReceived = now
	b.Accepted += int64(receipt.Accepted)
	b.Ignored += int64(receipt.Ignored)
}

func (r *Repository) EnqueueChanges(id int64, events []Notification) (EventReceipt, error) {
	receipt, _, err := r.enqueueChanges(id, nil, events, "", "")
	return receipt, err
}

func (r *Repository) enqueueChanges(id int64, target *CallbackTarget, events []Notification, routeID, callbackID string) (EventReceipt, int64, error) {
	if len(events) < 1 || len(events) > objectevent.MaxRecords {
		return EventReceipt{}, 0, ErrInvalidEvent
	}
	var receipt EventReceipt
	var outbound *Publication
	err := r.store.Update(func(tx *state.Tx) error {
		var p Parent
		var err error
		now := r.now().UTC()
		if target != nil {
			var d *draftRecord
			p, d, err = target.resolve(tx, now)
			if err != nil {
				return err
			}
			if d != nil {
				receipt, err = d.buffer(tx, events, now)
				return err
			}
			id = p.ID
		} else {
			p, err = get(tx, id)
			if err != nil {
				return err
			}
		}
		if !callbackAllowed(p) {
			return ErrState
		}
		if target != nil && p.external() {
			outbound, err = p.publication()
			if err != nil {
				return err
			}
		}
		if routeID != "" {
			if err := requireDelivery(p, routeID, callbackID); err != nil {
				return err
			}
		}
		scope := p.Spec.ChangeScope()
		m, err := objectfilter.Compile(scope.Filters)
		if err != nil {
			return err
		}
		for _, event := range events {
			accepted, err := acceptEvent(event, p.Spec.Source.Bucket, scope, m)
			if err != nil {
				return err
			}
			if !accepted {
				receipt.Ignored++
				continue
			}
			// Never disclose keys outside the task scope to the broker.
			if outbound != nil {
				outbound.Keys = append(outbound.Keys, event.Key)
				continue
			}
			var e queuedChange
			index := indexKey(id, event.Key)
			found, err := tx.Get(syncIndex, index, &e)
			if err != nil {
				return err
			}
			var previous *queuedChange
			if found {
				if e.Key != event.Key {
					return ErrConflict
				}
				receipt.Coalesced++
				old := e
				previous = &old
				if e.Attempts > 0 {
					p.Sync.Retrying--
					e.Due = now.UnixMilli()
					e.Attempts = 0
					e.WriteFailures = 0
					e.Misses = 0
					e.ProbeAlone = false
				}
				if e.SettleBy > 0 {
					e.settle(now)
				}
			} else {
				if p.Sync.Pending >= MaxPendingChanges {
					return ErrEventCapacity
				}
				e = queuedChange{Key: event.Key, Due: now.UnixMilli()}
				p.Sync.Pending++
			}
			p.Sync.Received++
			e.Revision = p.Sync.Received
			if err := storeChange(tx, id, e, previous); err != nil {
				return err
			}
			receipt.Accepted++
		}
		if outbound != nil && len(outbound.Keys) != 0 {
			return r.stagePublication(tx, outbound)
		}
		receipt.Pending = p.Sync.Pending
		recordCallback := target != nil || callbackID != "" && p.Sync.Callback != nil && p.Sync.Callback.ID == callbackID
		if recordCallback {
			p.Sync.Callback.record(receipt, now)
		}
		if receipt.Accepted == 0 {
			if recordCallback {
				return r.save(tx, p)
			}
			return nil
		}
		p.Sync.clearResolvedProblem()
		p.Sync.LastReceived = now
		p.Sync.NextPending = time.Time{}
		return r.save(tx, p)
	})
	if err != nil {
		return EventReceipt{}, 0, err
	}
	if outbound != nil && outbound.Ticket != 0 {
		return EventReceipt{}, 0, outbound
	}
	return receipt, id, nil
}

// Listening reports that the initial manifest was fully dispatched and
// drained. Later assignments have no scanner batch to acknowledge or replay.
func (p Parent) Listening() bool { return p.Sync != nil && p.Sync.Ready }

// SyncDue has no side effects. A quiet task needs no Agent calls, database
// commits or source listing until an event arrives or reconciliation is due.
func (p Parent) SyncDue(now time.Time) bool {
	s := p.Sync
	return s != nil && s.Ready && (s.eventsDue(now) || !now.Before(s.ReconcileDeadline(now)))
}
func (p Parent) canProbe() bool {
	return p.Sync != nil && p.Spec.Sync != nil && p.Sync.Ready && !p.Deleted && !p.Purged && p.Status == "RUNNING" && !p.FailoverPending() && p.ChildCount-p.FinishedChildren < maxSyncChildren
}

type ChangePlan struct {
	Request   changes.Request
	revision  uint64
	queueGaps uint64
	epoch     uint64
	events    []queuedChange
	writing   map[string]bool
	copies    map[string]execution.SyncCopy
	writers   map[string]string
	uncertain map[string]bool
}

func (r *Repository) PlanChanges(id int64, generation uint64, limit int) (plan ChangePlan, err error) {
	if limit < 1 || limit > changes.MaxBatch {
		return plan, ErrInvalidEvent
	}
	err = r.store.View(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if p.Generation != generation {
			return ErrGeneration
		}
		now := r.now().UTC()
		if !p.canProbe() || p.NeedsSyncCopyIndex() || !p.SyncDue(now) {
			return nil
		}
		due := !now.Before(p.Sync.ReconcileDeadline(now))
		plan.queueGaps = p.Sync.QueueGaps + p.Sync.IngressGaps
		plan.revision = p.Sync.Revision
		plan.epoch = p.ScannerEpoch()
		plan.writing, err = writingTargets(tx, p)
		if err != nil {
			return err
		}
		checkCopies := p.Spec.ConflictPolicy == execution.ConflictOverwriteChanged && (p.Sync.HasCopyTags || p.Sync.HasSimpleCopies || p.Sync.Unresolved > 0)
		request := changes.Request{CheckCopies: checkCopies, ReportUnchanged: p.Sync.Unresolved > 0 || checkCopies, ParentID: id, Generation: generation, Source: p.Spec.Source, Destination: p.Spec.Destination, Scope: p.Spec.ChangeScope(), Mapping: p.Spec.KeyMapping(), ConflictPolicy: p.Spec.ConflictPolicy, Limit: limit}
		// Interleave one reconciliation page after eight event batches so a
		// sustained stream cannot indefinitely starve gap repair.
		if p.Sync.eventsDue(now) && (!due || p.Sync.Bursts < 8) {
			limit = retryLimit(limit, p.Sync.EventFailures)
			request.Limit = limit
			// The supported mappings are one-to-one within a task. Looking
			// past one entry per outstanding target avoids head-of-line
			// blocking even when the whole first page is being updated.
			stop := errors.New("end of eligible changes")
			err = tx.Scan(syncQueue, key(id)+"/", "", limit+len(plan.writing), func(_ string, raw json.RawMessage) error {
				if len(plan.events) == limit {
					return stop
				}
				var e queuedChange
				if err := json.Unmarshal(raw, &e); err != nil {
					return err
				}
				if e.Due > now.UnixMilli() {
					return stop
				}
				target, err := request.Mapping.Target(e.Key)
				if err != nil {
					return err
				}
				if plan.writing[target] {
					return nil
				}
				if e.ProbeAlone && len(plan.events) > 0 {
					return stop
				}
				plan.events = append(plan.events, e)
				request.Keys = append(request.Keys, e.Key)
				if e.ProbeAlone {
					request.Limit = 1
					return stop
				}
				return nil
			})
			if err != nil && err != stop {
				return err
			}
		}
		if len(request.Keys) == 0 {
			if !due {
				return nil
			}
			request.Limit = retryLimit(limit, p.Sync.RepairFailures)
			request.Reconcile = true
			request.ReportUnchanged = request.ReportUnchanged || len(plan.writing) > 0
			request.Cursor = p.Sync.Cursor
		}
		plan.Request = request
		return nil
	})
	return
}

func (plan ChangePlan) checkResult(p Parent, result changes.Result) error {
	req := plan.Request
	if result.ExtraHeadWon && !result.ExtraHead || result.ExtraHead && (req.Reconcile || len(req.Keys) < 2 || req.Destination.Kind != "S3") {
		return ErrConflict
	}
	if req.Validate() != nil || result.Checked < 0 || result.Checked > req.Limit || result.Missing < 0 || result.Missing > result.Checked ||
		result.Missing+len(result.Objects)+len(result.Failed) > result.Checked || len(result.MissingKeys)+len(result.Unchanged)+len(result.Objects)+len(result.Failed) > result.Checked ||
		len(result.MissingKeys) > 0 && len(result.MissingKeys) != result.Missing || result.Missing > 0 && req.Reconcile && (req.Scope.ObjectKey == "" || result.Checked != 1) ||
		!req.ReportUnchanged && len(result.Unchanged) > 0 ||
		len(result.NextCursor) > 32768 || result.NextCursor != "" && result.NextCursor == req.Cursor ||
		!req.Reconcile && (result.NextCursor != "" || result.Checked != len(plan.events)) || req.Reconcile && req.Cursor != p.Sync.Cursor {
		return ErrConflict
	}
	scope := p.Spec.ChangeScope()
	m, err := objectfilter.Compile(scope.Filters)
	if err != nil {
		return err
	}
	requested := map[string]bool{}
	for _, e := range plan.events {
		requested[e.Key] = true
	}
	seen := map[string]bool{}
	valid := func(k string) bool {
		if seen[k] || !scope.Includes(m, k) || !req.Reconcile && !requested[k] {
			return false
		}
		seen[k] = true
		return true
	}
	for _, k := range result.Unchanged {
		if !valid(k) {
			return ErrConflict
		}
	}
	for _, k := range result.MissingKeys {
		if !valid(k) {
			return ErrConflict
		}
	}
	for _, k := range result.Failed {
		if !valid(k) {
			return ErrConflict
		}
	}
	bytes := p.DispatchedBytes
	for _, obj := range result.Objects {
		target, err := p.Spec.KeyMapping().Target(obj.Key)
		if err != nil || !req.Reconcile && plan.writing[target] {
			return ErrConflict
		}
		if !valid(obj.Key) || obj.Size < 0 || obj.Size > math.MaxInt64-bytes || !scope.InTime(obj) {
			return ErrConflict
		}
		bytes += obj.Size
	}
	return nil
}

// CommitChanges publishes the new assignment, removes only the exact event
// revisions that were read, and advances the repair cursor in one transaction.
// A crash before commit retries the same probe. A crash after commit leaves
// the ordinary outstanding-child index responsible for redelivery.
func (r *Repository) CommitChanges(plan ChangePlan, result changes.Result, available map[string]bool, room map[string]int) (children []Child, err error) {
	req := plan.Request
	err = r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, req.ParentID)
		if err != nil {
			return err
		}
		if p.Generation != req.Generation || p.ScannerEpoch() != plan.epoch {
			return ErrGeneration
		}
		if !p.canProbe() || p.NeedsSyncCopyIndex() || p.Sync.Revision != plan.revision || req.Mapping != p.Spec.KeyMapping() {
			return ErrState
		}
		if err := plan.resolveCopyChecks(tx, p, &result); err != nil {
			return err
		}
		if err := plan.checkResult(p, result); err != nil {
			return err
		}
		missing, ambiguous := plan.missingSources(&result)
		now := r.now().UTC()
		if err := plan.deferOverlaps(tx, &p, &result, now); err != nil {
			return err
		}
		plan.deferWriters(p, &result, available, room)
		s := p.Sync
		newer := map[string]bool{}
		failed := map[string]bool{}
		for _, k := range result.Failed {
			failed[k] = true
		}
		for _, e := range plan.events {
			var current queuedChange
			idx := indexKey(p.ID, e.Key)
			found, err := tx.Get(syncIndex, idx, &current)
			if err != nil {
				return err
			}
			if !found || current.Key != e.Key {
				return ErrConflict
			}
			if current.Revision != e.Revision {
				newer[e.Key] = true
				old := current
				// An update overtook the HEAD. Put the key behind other
				// ready work and probe the current source after the burst.
				if current.SettleBy <= now.UnixMilli() {
					current.SettleBy = 0
				}
				current.settle(now)
				if err := storeChange(tx, p.ID, current, &old); err != nil {
					return err
				}
				continue
			}
			if e.Attempts > 0 {
				s.Retrying--
			}
			if e.retryProbe(now, failed[e.Key], missing[e.Key], ambiguous) {
				s.Retrying++
				if err := storeChange(tx, p.ID, e, &current); err != nil {
					return err
				}
			} else {
				if missing[e.Key] {
					result.Missing++
				}
				if err := tx.Delete(syncQueue, queueKey(p.ID, e)); err != nil {
					return err
				}
				if err := tx.Delete(syncIndex, idx); err != nil {
					return err
				}
				s.Pending--
			}
		}
		dropSuperseded(&result, newer)
		if len(result.Objects) > 0 {
			children, err = plan.assignChanges(tx, &p, result.Objects, available, room)
			if err != nil {
				return err
			}
		}
		if err := resolveUnchanged(tx, &p, result.Unchanged, plan.uncertain, now); err != nil {
			return err
		}
		if req.Reconcile {
			for _, k := range result.Failed {
				if err := queueCheckRetry(tx, &p, k, now, 0, false); err != nil {
					return err
				}
			}
		}
		if s.Pending < 0 || s.Retrying < 0 || s.Retrying > s.Pending {
			return ErrConflict
		}
		s.NextPending = time.Time{}
		if s.Pending > 0 {
			err := tx.Scan(syncQueue, key(p.ID)+"/", "", 1, func(_ string, raw json.RawMessage) error {
				var e queuedChange
				if err := json.Unmarshal(raw, &e); err != nil {
					return err
				}
				s.NextPending = time.UnixMilli(e.Due).UTC()
				return nil
			})
			if err != nil {
				return err
			}
			if s.NextPending.IsZero() {
				return ErrConflict
			}
		}
		s.Revision++
		s.Checked += int64(result.Checked)
		if result.ExtraHead {
			s.ExtraHeadChecks++
		}
		if result.ExtraHeadWon {
			s.ExtraHeadWins++
		}
		s.Missing += int64(result.Missing)
		s.Scheduled += int64(len(result.Objects))
		s.LastChecked = now
		if result.Problem != "" {
			s.LastProblem = shortProblem(result.Problem)
		}
		if req.Reconcile {
			if req.Cursor == "" {
				s.beginGapScan(now)
				// A gap reported after this first page was dispatched may
				// affect an earlier key. Keep it for the next complete pass.
				if plan.queueGaps == s.QueueGaps+s.IngressGaps {
					s.GapPendingAt = time.Time{}
				}
			}
			s.RepairFailures = 0
			s.Cursor = result.NextCursor
			s.Bursts = 0
			if s.Cursor == "" {
				s.Rounds++
				s.LastReconcile = now
				s.NextReconcile = s.ScheduledReconcile
				s.ScheduledReconcile = time.Time{}
				if !s.NextReconcile.After(now) {
					// A periodic deadline that passed during this scan is covered
					// by it. Never launch a second full scan back to back.
					s.NextReconcile = now.Add(time.Duration(p.Spec.Sync.ReconcileMinutes) * time.Minute)
				}
			}
		} else {
			s.EventFailures = 0
			s.RetryEventsAt = time.Time{}
			s.Bursts = min(8, s.Bursts+1)
		}
		s.clearResolvedProblem()
		return r.save(tx, p)
	})
	if err != nil {
		return nil, err
	}
	return children, nil
}

// A failed initial listing keeps the original FAILED/PARTIAL_FAILED state.
// Once it succeeds, the same parent stays active and owns all later batches.
func (r *Repository) startSync(tx *state.Tx, p Parent) error {
	if p.Sync.Ready {
		return errUnchanged
	}
	p.Sync.Ready = true
	p.Sync.NextReconcile = r.now().UTC().Add(time.Duration(p.Spec.Sync.ReconcileMinutes) * time.Minute)
	return r.save(tx, p)
}
