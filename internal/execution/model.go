// Package execution runs durable, bounded child jobs on an Agent. Object writes
// and ledger commits are separate transactions: recovery can repeat a write.
package execution

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

var (
	ErrNotFound       = errors.New("job not found")
	ErrGeneration     = errors.New("stale or unregistered generation")
	ErrConflict       = errors.New("child ID already belongs to different work")
	ErrStopped        = errors.New("job or parent is stopped")
	ErrNotRecoverable = errors.New("child task is no longer waiting for recovery")
	ErrDeleted        = errors.New("parent is deleted")
	ErrCapacity       = errors.New("pending job capacity reached")
	ErrAttempt        = errors.New("attempt is no longer current")
	ErrRunning        = errors.New("previous attempt has not exited")
	ErrClosed         = errors.New("execution engine is closed")
)

type Status string

const (
	Waiting       Status = "WAITING"
	Running       Status = "RUNNING"
	Recoverable   Status = "RECOVERABLE"
	Stopped       Status = "STOPPED"
	Completed     Status = "COMPLETED"
	Failed        Status = "FAILED"
	PartialFailed Status = "PARTIAL_FAILED"
	Deleted       Status = "DELETED"
	Retired       Status = "RETIRED"
)

type ItemStatus string

const (
	ItemPending   ItemStatus = "PENDING"
	ItemSucceeded ItemStatus = "SUCCESS"
	ItemSkipped   ItemStatus = "SKIPPED"
	ItemFailed    ItemStatus = "FAILED"
)

// Ref identifies a separately provisioned storage connection; it is not a secret.
type Endpoint struct {
	URLManifest string `json:"urlManifest,omitempty"`
	Kind        string `json:"kind"`
	Ref         string `json:"ref,omitempty"`
	Root        string `json:"root,omitempty"`
	Bucket      string `json:"bucket,omitempty"`
}

type Item struct {
	ID             string               `json:"id"`
	Source         transferstore.Object `json:"source"`
	DestinationKey string               `json:"destinationKey"`
	Legacy         *LegacyCandidate     `json:"legacy,omitempty"`
	PreviousCopy   *SyncCopy            `json:"previousCopy,omitempty"`
}

// Items are immutable and limited to 128. DiscoveryComplete can be set later by
// Seal; an empty queue alone never completes an unsealed job.
type Job struct {
	RequestLimits  *RequestLimits `json:"requestLimits,omitempty"`
	ChildID        string         `json:"childId"`
	ParentID       int64          `json:"parentId"`
	Number         int            `json:"number"`
	Generation     uint64         `json:"generation"`
	Assignment     uint64         `json:"assignment,omitempty"`
	OwnerEpoch     uint64         `json:"ownerEpoch,omitempty"`
	Source         Endpoint       `json:"source"`
	Destination    Endpoint       `json:"destination"`
	ConflictPolicy string         `json:"conflictPolicy"`
	// SharedLocalSource is only scheduled after Agent-local shared-root proof.
	// Local device/inode identity differs between mounts on different nodes.
	SharedLocalSource      bool `json:"sharedLocalSource,omitempty"`
	SharedLocalDestination bool `json:"sharedLocalDestination,omitempty"`
	// RangedDownload says whether objects written to a LOCAL destination may
	// be fetched in ranges. Only RangedDownloadAuto allows it; an empty value
	// (a Master or Agent from before the choice existed) and
	// RangedDownloadOff stream every object. The Master stores a task's
	// choice as empty (automatic) or "off" and spells it out on delivery to
	// Agents that support it. It is not part of the job's identity.
	RangedDownload    string `json:"rangedDownload,omitempty"`
	Items             []Item `json:"items"`
	DiscoveryComplete bool   `json:"discoveryComplete"`
}

const (
	// RangedDownloadAuto lets an Agent fetch large objects in ranges.
	RangedDownloadAuto = "auto"
	// RangedDownloadOff makes a task write every object to its LOCAL
	// destination as one sequential stream.
	RangedDownloadOff = "off"
)

// Object outcome reasons carried in ItemResult.Reconciliation. They travel in
// an existing field, so older Masters accept them unchanged.
const (
	// ReasonSourceDeleted marks an object skipped because its source no
	// longer existed when it was transferred.
	ReasonSourceDeleted = "SOURCE_DELETED"
	// ReasonSourceChanged marks an object whose source changed after it was
	// discovered. On a failed result it says why; on a pending result it asks
	// the next attempt to read the source's current version.
	ReasonSourceChanged = "SOURCE_CHANGED"
	// ReasonSourceRefreshed marks a result whose ResolvedSource is the
	// current version read on a retry, not the version discovered.
	ReasonSourceRefreshed = "SOURCE_REFRESHED"
	// ReasonSourceMissing marks a failed object of a recovered V4.0.x task
	// that the source did not have when the attempt checked it.
	ReasonSourceMissing = "SOURCE_MISSING"
)

// refreshReason reports a reason that allows a ResolvedSource on an object
// whose discovered identity is known, and allows the pin to change.
func refreshReason(reason string) bool {
	return reason == ReasonSourceChanged || reason == ReasonSourceRefreshed || reason == ReasonSourceDeleted
}

// PendingResult returns an object to pending for another attempt. It keeps
// the durable source pin and, with it, the reason that allows the pin; a
// source that changed after discovery is read again at its current version.
func PendingResult(result ItemResult) ItemResult {
	pending := ItemResult{ID: result.ID, Status: ItemPending, ResolvedSource: result.ResolvedSource}
	switch {
	case result.Reconciliation == ReasonSourceChanged:
		pending.Reconciliation = ReasonSourceChanged
	case refreshReason(result.Reconciliation) && result.ResolvedSource != nil:
		pending.Reconciliation = ReasonSourceRefreshed
	}
	return pending
}

type ItemResult struct {
	// Folded into the child record in the same transaction as the success.
	timing *WriteTimings
	// ResolvedSource is pinned durably before reading an inventory key that was
	// absent during discovery. Retries retain this first observed identity,
	// except that a retry of an object whose source changed after discovery
	// pins the source's current version (see ReasonSourceChanged).
	ResolvedSource *transferstore.Object `json:"resolvedSource,omitempty"`
	ID             string                `json:"id"`
	Status         ItemStatus            `json:"status"`
	Target         transferstore.Object  `json:"target"`
	Error          string                `json:"error,omitempty"`
	// A write may have published the target before its durability check failed.
	TargetCommitted bool   `json:"targetCommitted,omitempty"`
	Reconciliation  string `json:"reconciliation,omitempty"`
}

type Counters struct {
	Total          int64 `json:"total"`
	TotalBytes     int64 `json:"totalBytes"`
	Succeeded      int64 `json:"succeeded"`
	SucceededBytes int64 `json:"succeededBytes"`
	Skipped        int64 `json:"skipped"`
	SkippedBytes   int64 `json:"skippedBytes"`
	Failed         int64 `json:"failed"`
	FailedBytes    int64 `json:"failedBytes"`
}

type Record struct {
	Timings            WriteTimings `json:"writeTimings,omitzero"`
	ReleasedAssignment *uint64      `json:"releasedAssignment,omitempty"`
	ActiveTime         *ActiveTime  `json:"activeTime,omitempty"`
	InventorySource    bool         `json:"inventorySource,omitempty"`
	Job                Job          `json:"job"`
	Status             Status       `json:"status"`
	Attempt            uint64       `json:"attempt"`
	Results            []ItemResult `json:"results"`
	Counters           Counters     `json:"counters"`
	Error              string       `json:"error,omitempty"`
	UpdatedAt          time.Time    `json:"updatedAt"`
	CreatedAt          time.Time    `json:"createdAt"`
	StartedAt          *time.Time   `json:"startedAt,omitempty"`
	FinishedAt         *time.Time   `json:"finishedAt,omitempty"`
	Fingerprint        string       `json:"fingerprint"`
}

type ParentFence struct {
	StopJobsFenced  bool   `json:"stopJobsFenced,omitempty"`
	CleanupDone     bool   `json:"cleanupDone,omitempty"`
	CleanupDeleted  int64  `json:"cleanupDeleted,omitempty"`
	CleanupAfter    string `json:"cleanupAfter,omitempty"`
	CleanupError    string `json:"cleanupError,omitempty"`
	RetryFailed     bool   `json:"retryFailed,omitempty"`
	InventorySource bool   `json:"inventorySource,omitempty"`
	// SourceRefresh says that the Master which last delivered or retried
	// this parent's children accepts a refreshed source pin (see
	// ReasonSourceChanged). Only a Master that knows this Agent advertises
	// SourceRefreshProtocol says so; without it a retry of a changed source
	// reads the discovered version and fails again, as older Agents do.
	// It is local to this Agent and never sent to the Master.
	SourceRefresh bool   `json:"sourceRefresh,omitempty"`
	ParentID      int64  `json:"parentId"`
	Generation    uint64 `json:"generation"`
	Stopped       bool   `json:"stopped"`
	Deleted       bool   `json:"deleted"`
}

// Each Open owns two independent handles, closed after all attempt workers exit.
// Implementations must honor context cancellation during Open and I/O.
type StoreFactory interface {
	Open(context.Context, Job) (source, destination transferstore.Store, err error)
}
type StoreFactoryFunc func(context.Context, Job) (transferstore.Store, transferstore.Store, error)

func (f StoreFactoryFunc) Open(ctx context.Context, j Job) (transferstore.Store, transferstore.Store, error) {
	return f(ctx, j)
}

type ReaderDecorator func(context.Context, Job, Item, io.ReadCloser) (io.ReadCloser, error)

type Options struct {
	JobContext        func(Job) (context.Context, error)
	ParentContext     func(int64, uint64) (context.Context, error)
	MaxConcurrentJobs int
	WorkersPerJob     int
	// When enabled, a shared admission limit may be smaller than the
	// product above. Neither configured limit is changed by the controller.
	AdaptiveConcurrency bool
	// Zero selects automatic finalization concurrency. A zero open object
	// budget means the host has no separate file-descriptor constraint.
	FinalizationConcurrency int
	OpenObjectBudget        int
	QueueSize               int
	CommitBatchSize         int
	CommitInterval          time.Duration
	DecorateReader          ReaderDecorator
	// TaskLimits reports what a task's source reads may take on this node
	// now, the lower of its share and the node bandwidth limit and its object
	// GETs per second, and whether a task-level bandwidth or request limit
	// applies. Ranged fetches wait on these limits while holding shared
	// upload memory. A target that bounds its window to about one second of
	// them (transferstore.BudgetedRangeWriter, i.e. a LOCAL destination)
	// ranges only when that second covers at least two chunks, and checks
	// again before each further range; any other target streams a throttled
	// task's objects, and the share still bounds their speed.
	TaskLimits func(Job) (transferstore.RangeBudget, bool)
	// CountTransferred, when set, receives the bytes each child task sends to
	// its destination, resent bytes included, as they are sent. A target that
	// does not report its own progress (transferstore.ProgressReporter)
	// reports the bytes read from the source instead.
	CountTransferred func(Job, int64)
	// Logf writes one line to the service log: each child task attempt's
	// start and end with its counts, and its first failed objects (at most
	// LoggedObjectFailures per attempt, then a count). Nil discards them.
	Logf func(format string, args ...any)
	// Now is the clock of the holds on children and tasks that keep failing
	// without progress; nil means time.Now.
	Now func() time.Time
	// BeforeExit, when set, runs after an attempt has recorded its outcome
	// and before it leaves the engine and frees its run slot. Tests use it
	// to hold an attempt in between.
	BeforeExit func(Job)
}

// LoggedObjectFailures bounds the object failures one child task attempt
// writes to the service log, so millions of failures cannot fill the disk;
// the exception records keep every one.
const LoggedObjectFailures = 20

func terminal(s Status) bool {
	return s == Completed || s == Failed || s == PartialFailed || s == Deleted || s == Retired
}
