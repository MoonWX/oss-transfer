// Package discovery publishes durable, bounded batches of source object metadata.
// It is a restartable scan of a live source, not a point-in-time source snapshot.
package discovery

import (
	"context"
	"errors"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

var (
	ErrNotFound      = errors.New("discovery not found")
	ErrInvalid       = errors.New("invalid discovery request")
	ErrConflict      = errors.New("parent already has a different discovery specification")
	ErrGeneration    = errors.New("discovery generation is not current")
	ErrStopped       = errors.New("discovery is stopped")
	ErrRunning       = errors.New("stop discovery before resuming it")
	ErrCapacity      = errors.New("concurrent discovery capacity reached")
	ErrClosed        = errors.New("discovery scanner is closed")
	ErrDeleted       = errors.New("discovery was permanently deleted")
	ErrSourceChanged = errors.New("previously discovered source object changed")
	ErrCorrupt       = errors.New("discovery records are inconsistent")
	ErrBatchReleased = errors.New("discovery batch was acknowledged and released")
	ErrEpoch         = errors.New("discovery epoch is not current")
	ErrSeeding       = errors.New("discovery takeover manifest is incomplete")
)

type Status string

const (
	Scanning    Status = "SCANNING"
	Stopped     Status = "STOPPED"
	Recoverable Status = "RECOVERABLE"
	Completed   Status = "COMPLETED"
	Failed      Status = "FAILED"
	Seeding     Status = "SEEDING"
)

type Spec struct {
	Filters          []objectfilter.Rule `json:"filters,omitempty"`
	OwnerEpoch       uint64              `json:"ownerEpoch,omitempty"`
	Epoch            uint64              `json:"epoch,omitempty"`
	InventoryID      string              `json:"inventoryId,omitempty"`
	LegacyManifestID string              `json:"legacyManifestId,omitempty"`
	ParentID         int64               `json:"parentId"`
	Generation       uint64              `json:"generation"`
	Source           execution.Endpoint  `json:"source"`
	Prefix           string              `json:"prefix,omitempty"`
	SingleKey        string              `json:"singleKey,omitempty"`
	StartKey         string              `json:"startKey,omitempty"` // Exclusive, UTF-8 byte order.
	EndKey           string              `json:"endKey,omitempty"`   // Inclusive, UTF-8 byte order.
	ModifiedFrom     time.Time           `json:"modifiedFrom,omitempty"`
	ModifiedUntil    time.Time           `json:"modifiedUntil,omitempty"`
}

type State struct {
	Checkpoint         *Checkpoint         `json:"checkpoint,omitempty"`
	TransferCheckpoint *RecoveryCheckpoint `json:"transferCheckpoint,omitempty"`
	CleanupPhase       int                 `json:"cleanupPhase,omitempty"`
	CleanupAfter       string              `json:"cleanupAfter,omitempty"`
	CleanupDeleted     int64               `json:"cleanupDeleted,omitempty"`
	CleanupError       string              `json:"cleanupError,omitempty"`
	Epoch              uint64              `json:"epoch,omitempty"`
	Takeover           *TakeoverState      `json:"takeover,omitempty"`
	Spec               Spec                `json:"spec"`
	Generation         uint64              `json:"generation"`
	Status             Status              `json:"status"`
	AckedThrough       int64               `json:"ackedThrough"`
	ReleasableThrough  int64               `json:"releasableThrough,omitempty"`
	ReleaseProtocol    int                 `json:"releaseProtocol,omitempty"`
	ReleasedThrough    int64               `json:"releasedThrough,omitempty"`
	LastBatch          int64               `json:"lastBatch"`
	ScanComplete       bool                `json:"scanComplete"`
	TotalObjects       int64               `json:"totalObjects"`
	TotalBytes         int64               `json:"totalBytes"`
	MissingObjects     int64               `json:"missingObjects,omitempty"`
	Error              string              `json:"error,omitempty"`
	Warning            string              `json:"warning,omitempty"`
	UpdatedAt          time.Time           `json:"updatedAt"`
	// Attempt fences callbacks from old runs; the checkpoint's stable Pass
	// identifies the traversal across process restarts and task generations.
	Attempt     string `json:"attempt,omitempty"`
	SeenObjects int64  `json:"seenObjects"`
	// A completed scan never consults its deduplication index again. Cleanup is
	// resumable and independent of releasing acknowledged outgoing batches.
	ObjectsReleased bool `json:"objectsReleased,omitempty"`
	Deleted         bool `json:"deleted,omitempty"`
	Purged          bool `json:"purged,omitempty"`
}

// Checkpoint advances only after its source page and output batches commit.
// SourceDone distinguishes a committed terminal page from an initial cursor.
// LegacyAfter is separate because imported manifests have a reconciliation
// phase after source enumeration. RecoveryCheckpoint separately identifies the
// completed page boundary safe for another scanner to resume.
type Checkpoint struct {
	Version     int    `json:"version"`
	Pass        string `json:"pass"`
	Cursor      string `json:"cursor,omitempty"`
	SourceDone  bool   `json:"sourceDone,omitempty"`
	LegacyAfter string `json:"legacyAfter,omitempty"`
	LegacyDone  bool   `json:"legacyDone,omitempty"`
}

// RecoveryCheckpoint identifies a whole committed source page. Master may use
// it only after every batch through ThroughBatch is durably assigned.
type RecoveryCheckpoint struct {
	Epoch        uint64 `json:"epoch,omitempty"`
	Sequence     uint64 `json:"sequence"`
	Version      int    `json:"version"`
	ThroughBatch int64  `json:"throughBatch"`
	Objects      int64  `json:"objects"`
	Bytes        int64  `json:"bytes"`
	Cursor       string `json:"cursor,omitempty"`
	SourceDone   bool   `json:"sourceDone,omitempty"`
	SourceRoot   string `json:"sourceRoot,omitempty"`
	// RequiresScanProtocol is the ScanProtocol an Agent must speak to resume
	// from this checkpoint. It is omitted when zero, so that the strict
	// decoders of older Agents never see it; Master hands such a checkpoint
	// only to an Agent that reports the protocol.
	RequiresScanProtocol int `json:"requiresScanProtocol,omitempty"`
}

// ScanProtocol is what this Agent's scans understand, reported in its scan
// replies and capabilities:
//   - 1: a local scan skips keys this pass has already committed, so a
//     resumed or taken-over scan does not look them up or compare them again,
//     and the scan reports its live activity. It keeps the mark of a streamed
//     directory in its cursors, and a checkpoint whose cursor names one
//     requires protocol 1.
//   - 2: a local scan streams long directories.
const ScanProtocol = 2

type Batch struct {
	Checkpoint *RecoveryCheckpoint                  `json:"checkpoint,omitempty"`
	Epoch      uint64                               `json:"epoch,omitempty"`
	Legacy     map[string]execution.LegacyCandidate `json:"legacy,omitempty"`
	ParentID   int64                                `json:"parentId"`
	Generation uint64                               `json:"generation"`
	Number     int64                                `json:"number"`
	Objects    []transferstore.Object               `json:"objects"`
	Bytes      int64                                `json:"bytes"`
}

type EndpointFactory interface {
	OpenEndpoint(context.Context, execution.Endpoint) (transferstore.Store, error)
}

type Options struct {
	SpecContext func(Spec) (context.Context, error)
	// ParentContext is a durable parent lease's lifetime, never an HTTP request.
	ParentContext      func(int64, uint64) (context.Context, error)
	MaxConcurrentScans int
	// ShareScanSlots makes paged scans take turns when an Agent has
	// more work than scan slots. Direct callers can keep hard admission.
	ShareScanSlots  bool
	MaxBatchObjects int
	MaxBatchBytes   int64
}
