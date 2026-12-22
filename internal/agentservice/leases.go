package agentservice

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/discovery"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

const leaseBucket = "agent-parent-leases"
const MaxLeaseTTL = 60 * time.Second

var (
	ErrInvalidLease  = errors.New("invalid parent execution lease")
	ErrLeaseRequired = errors.New("parent execution lease is not active")
	ErrLeaseExpired  = errors.New("parent execution lease expired; a new lease ID is required")
	ErrLeaseRetired  = errors.New("this node is permanently retired from the parent task")
	ErrLeaseConflict = errors.New("stale or conflicting execution lease")
)

type LeasePrepareRequest struct {
	OwnerEpoch uint64 `json:"ownerEpoch,omitempty"`
	ParentID   int64  `json:"parentId"`
	Generation uint64 `json:"generation"`
	LeaseID    string `json:"leaseId"`
	Sequence   uint64 `json:"sequence"`
	TTLMillis  int64  `json:"ttlMs"`
}
type LeasePrepared struct {
	Challenge string `json:"challenge"`
	BootID    string `json:"bootId"`
	TTLMillis int64  `json:"ttlMs"`
}
type LeaseGrantRequest struct {
	OwnerEpoch uint64 `json:"ownerEpoch,omitempty"`
	ParentID   int64  `json:"parentId"`
	Generation uint64 `json:"generation"`
	LeaseID    string `json:"leaseId"`
	Sequence   uint64 `json:"sequence"`
	Challenge  string `json:"challenge"`
	BootID     string `json:"bootId"`
}
type LeaseRetireRequest struct {
	OwnerEpoch uint64 `json:"ownerEpoch,omitempty"`
	ParentID   int64  `json:"parentId"`
}
type leaseRecord struct {
	OwnerEpoch uint64 `json:"ownerEpoch,omitempty"`
	Rejoining  bool   `json:"rejoining,omitempty"`
	ParentID   int64  `json:"parentId"`
	Generation uint64 `json:"generation"`
	LeaseID    string `json:"leaseId"`
	Sequence   uint64 `json:"sequence"`
	Required   bool   `json:"required"`
	Retired    bool   `json:"retired,omitempty"`
}
type leaseCandidate struct {
	request  LeasePrepareRequest
	result   LeasePrepared
	deadline time.Time
	granted  bool
}
type leaseTimer interface{ Stop() bool }
type parentLease struct {
	opMu   sync.Mutex
	record leaseRecord
	ctx    context.Context
	// cancel ends the lease's I/O with a cause: transferstore's
	// ErrInterrupted when the same Agent may continue, ErrMoved when the
	// work moves to another.
	cancel          context.CancelCauseFunc
	active, expired bool
	deadline        time.Time
	pending         *leaseCandidate
	timer           leaseTimer
}

// Leases gates all parent I/O, including legacy work before its first lease.
// Expiry never waits for a database lock. Only required/retired ownership is
// durable: after restart no persisted lease authorizes execution.
type Leases struct {
	store         *state.Store
	bootID        string
	mu            sync.Mutex
	parents       map[int64]*parentLease
	closed        bool
	now           func() time.Time
	afterFunc     func(time.Duration, func()) leaseTimer
	quiesce       func(context.Context, int64, error) error
	rejoinCleanup func(context.Context, int64, uint64) error
	rejoinScanner func(context.Context, LeaseRejoinRequest) error
}

func NewLeases(store *state.Store) (*Leases, error) {
	bootID, err := leaseNonce()
	if err != nil {
		return nil, err
	}
	m := &Leases{store: store, bootID: bootID, parents: map[int64]*parentLease{}, now: time.Now,
		afterFunc: func(d time.Duration, f func()) leaseTimer { return time.AfterFunc(d, f) }}
	after := ""
	for {
		count := 0
		err = store.View(func(tx *state.Tx) error {
			return tx.Scan(leaseBucket, "", after, 128, func(key string, raw json.RawMessage) error {
				var row leaseRecord
				if _, err := tx.Get(leaseBucket, key, &row); err != nil {
					return err
				}
				if row.ParentID < 1 || !row.Required {
					return errors.New("invalid durable parent lease")
				}
				m.parents[row.ParentID] = &parentLease{record: row, expired: row.LeaseID != ""}
				count++
				after = key
				return nil
			})
		})
		if err != nil {
			return nil, err
		}
		if count < 128 {
			return m, nil
		}
	}
}
func leaseNonce() (string, error) {
	var value [24]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value[:]), nil
}
func leaseKey(parent int64) string { return fmt.Sprintf("%020d", parent) }
func (m *Leases) entryLocked(parent int64) *parentLease {
	p := m.parents[parent]
	if p == nil {
		ctx, cancel := context.WithCancelCause(context.Background())
		p = &parentLease{record: leaseRecord{ParentID: parent}, ctx: ctx, cancel: cancel}
		m.parents[parent] = p
	}
	return p
}
func (m *Leases) closeLocked(p *parentLease, cause error) {
	p.active = false
	if p.cancel != nil {
		p.cancel(cause)
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}
func (m *Leases) expireLocked(p *parentLease) {
	if p.active && !m.now().Before(p.deadline) {
		p.expired = true
		// The Master may grant this Agent the lease again.
		m.closeLocked(p, transferstore.ErrInterrupted)
	}
}
func (m *Leases) ParentContext(parentID int64, generation uint64) (context.Context, error) {
	return m.ownerContext(parentID, generation, nil)
}
func (m *Leases) ownerContext(parentID int64, generation uint64, epoch *uint64) (context.Context, error) {
	if m == nil {
		return context.Background(), nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if parentID < 1 || generation == 0 {
		return nil, ErrInvalidLease
	}
	if m.closed {
		return nil, ErrLeaseRequired
	}
	p := m.entryLocked(parentID)
	m.expireLocked(p)
	if p.record.Retired || p.record.Rejoining {
		return nil, ErrLeaseRetired
	}
	if epoch != nil && *epoch != p.record.OwnerEpoch {
		return nil, ErrLeaseConflict
	}
	if !p.record.Required {
		return p.ctx, nil
	}
	if p.expired {
		return nil, ErrLeaseExpired
	}
	if !p.active || p.record.Generation != generation {
		return nil, ErrLeaseRequired
	}
	return p.ctx, nil
}
func (m *Leases) Admission(parentID int64, generation uint64) error {
	_, err := m.ParentContext(parentID, generation)
	return err
}
func (m *Leases) persist(row leaseRecord) error {
	return m.store.Update(func(tx *state.Tx) error {
		if err := state.RequireSchema(tx, "agent", func() int {
			if row.OwnerEpoch > 0 {
				return state.SchemaTaskRejoin
			}
			return state.SchemaTaskLeases
		}()); err != nil {
			return err
		}
		return tx.Put(leaseBucket, leaseKey(row.ParentID), row)
	})
}
func (m *Leases) Prepare(ctx context.Context, request LeasePrepareRequest) (LeasePrepared, error) {
	if request.ParentID < 1 || request.Generation == 0 || request.LeaseID == "" || len(request.LeaseID) > 128 || request.Sequence == 0 || request.TTLMillis < 1 || request.TTLMillis > MaxLeaseTTL.Milliseconds() {
		return LeasePrepared{}, ErrInvalidLease
	}
	m.mu.Lock()
	p := m.entryLocked(request.ParentID)
	m.mu.Unlock()
	p.opMu.Lock()
	defer p.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return LeasePrepared{}, err
	}
	m.mu.Lock()
	m.expireLocked(p)
	if m.closed || p.record.Retired || p.record.Rejoining {
		m.mu.Unlock()
		return LeasePrepared{}, ErrLeaseRetired
	}
	if request.OwnerEpoch != p.record.OwnerEpoch {
		m.mu.Unlock()
		return LeasePrepared{}, ErrLeaseConflict
	}
	if request.Generation < p.record.Generation {
		m.mu.Unlock()
		return LeasePrepared{}, ErrLeaseConflict
	}
	same := p.record.LeaseID == request.LeaseID && p.record.Generation == request.Generation
	if p.record.LeaseID == request.LeaseID && p.expired {
		m.mu.Unlock()
		return LeasePrepared{}, ErrLeaseExpired
	}
	if p.pending != nil && p.pending.request == request {
		result, alive := p.pending.result, m.now().Before(p.pending.deadline)
		m.mu.Unlock()
		if !alive {
			return LeasePrepared{}, ErrLeaseExpired
		}
		return result, nil
	}
	if same && (request.Sequence <= p.record.Sequence || p.pending != nil && request.Sequence <= p.pending.request.Sequence) {
		m.mu.Unlock()
		return LeasePrepared{}, ErrLeaseConflict
	}
	rearm := !same || !p.active
	if rearm {
		m.closeLocked(p, transferstore.ErrInterrupted)
		p.record = leaseRecord{ParentID: request.ParentID, Generation: request.Generation, LeaseID: request.LeaseID, Required: true, OwnerEpoch: request.OwnerEpoch}
		p.expired, p.pending = false, nil
	}
	row := p.record
	m.mu.Unlock()
	if rearm {
		// This marker also raises the DB schema before acknowledging lease support,
		// preventing an older Agent binary from reopening and running the old queue.
		if err := m.persist(row); err != nil {
			return LeasePrepared{}, err
		}
		if m.quiesce != nil {
			if err := m.quiesce(ctx, request.ParentID, transferstore.ErrInterrupted); err != nil {
				return LeasePrepared{}, err
			}
		}
	}
	challenge, err := leaseNonce()
	if err != nil {
		return LeasePrepared{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.record.Retired || p.record.Rejoining || m.closed {
		return LeasePrepared{}, ErrLeaseRetired
	}
	m.expireLocked(p)
	if p.expired {
		return LeasePrepared{}, ErrLeaseExpired
	}
	if err := ctx.Err(); err != nil {
		return LeasePrepared{}, err
	}
	result := LeasePrepared{Challenge: challenge, BootID: m.bootID, TTLMillis: request.TTLMillis}
	p.pending = &leaseCandidate{request: request, result: result, deadline: m.now().Add(time.Duration(request.TTLMillis) * time.Millisecond)}
	return result, nil
}
func (m *Leases) Grant(ctx context.Context, request LeaseGrantRequest) error {
	if request.ParentID < 1 || request.Generation == 0 || request.LeaseID == "" || request.Sequence == 0 || request.Challenge == "" || request.BootID == "" {
		return ErrInvalidLease
	}
	m.mu.Lock()
	p := m.parents[request.ParentID]
	m.mu.Unlock()
	if p == nil {
		return ErrLeaseRequired
	}
	p.opMu.Lock()
	defer p.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	m.expireLocked(p)
	if m.closed || p.record.Retired || p.record.Rejoining {
		m.mu.Unlock()
		return ErrLeaseRetired
	}
	if p.expired {
		m.mu.Unlock()
		return ErrLeaseExpired
	}
	candidate := p.pending
	if candidate == nil || request.OwnerEpoch != p.record.OwnerEpoch || request.OwnerEpoch != candidate.request.OwnerEpoch || request.BootID != m.bootID || request.Challenge != candidate.result.Challenge || request.LeaseID != candidate.request.LeaseID || request.Generation != candidate.request.Generation || request.Sequence != candidate.request.Sequence {
		m.mu.Unlock()
		return ErrLeaseConflict
	}
	if !m.now().Before(candidate.deadline) {
		m.mu.Unlock()
		return ErrLeaseExpired
	}
	if candidate.granted {
		m.mu.Unlock()
		return nil
	}
	row := p.record
	row.Sequence = request.Sequence
	m.mu.Unlock()
	if err := m.persist(row); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(p)
	if p.record.Retired || p.record.Rejoining || m.closed {
		return ErrLeaseRetired
	}
	if p.expired || !m.now().Before(candidate.deadline) {
		return ErrLeaseExpired
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.ctx == nil || p.ctx.Err() != nil {
		p.ctx, p.cancel = context.WithCancelCause(context.Background())
	}
	p.record, p.deadline, p.active = row, candidate.deadline, true
	candidate.granted = true
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = m.afterFunc(p.deadline.Sub(m.now()), func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if p.record.LeaseID == request.LeaseID && p.record.Sequence == request.Sequence {
			m.expireLocked(p)
		}
	})
	return nil
}
func (m *Leases) Retire(ctx context.Context, parentID int64, epochs ...uint64) error {
	var epoch uint64
	if len(epochs) > 0 {
		epoch = epochs[0]
	}
	if parentID < 1 {
		return ErrInvalidLease
	}
	// Revoke in memory before contending with grants or the DB writer.
	m.mu.Lock()
	p := m.entryLocked(parentID)
	if p.record.OwnerEpoch != epoch {
		m.mu.Unlock()
		return ErrLeaseConflict
	}
	p.record.Required, p.record.Retired = true, true
	m.closeLocked(p, transferstore.ErrMoved)
	m.mu.Unlock()
	p.opMu.Lock()
	defer p.opMu.Unlock()
	m.mu.Lock()
	if p.record.OwnerEpoch != epoch {
		m.mu.Unlock()
		return ErrLeaseConflict
	}
	row := p.record
	m.mu.Unlock()
	if err := m.persist(row); err != nil {
		return err
	}
	if m.quiesce != nil {
		return m.quiesce(ctx, parentID, transferstore.ErrMoved)
	}
	return nil
}
func (m *Leases) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, p := range m.parents {
		m.closeLocked(p, transferstore.ErrInterrupted)
	}
}

// RangedDownloadProtocol is advertised by Agents that accept a job's
// rangedDownload field. The Master omits the field for older Agents, which
// stream every object anyway; a job without it always streams.
const RangedDownloadProtocol = 1

// ConflictPolicyProtocol is advertised by Agents that accept the
// OVERWRITE_CHANGED conflict policy. The Master assigns such tasks only to
// Agents that advertise it; an older Agent rejects the job.
const ConflictPolicyProtocol = 1

// ConflictSizeProtocol also supports OVERWRITE_SIZE. Protocol 1 Agents
// remain eligible for OVERWRITE_CHANGED.
const ConflictSizeProtocol = 2

// SourceRefreshProtocol is advertised by Agents that can read a changed
// source again on a retry and report its current version as a refreshed
// ResolvedSource. Such an Agent refreshes only for a Master that says it
// accepts the result (sourceRefresh in child_accept and child_retry_failed),
// which a Master sends only to Agents that advertise this protocol.
const SourceRefreshProtocol = 1

// StorageAddressingProtocol is advertised by Agents that read an unset
// pathStyleEnable as automatic addressing (storageconfig.EffectivePathStyle).
// Older Agents read it as virtual-hosted, so the Master sends them the
// resolved value instead.
const StorageAddressingProtocol = 1

// ScanConcurrencyProtocol is advertised by Agents whose scan concurrency is a
// node setting: node_config_set accepts maxConcurrentScans and node_config
// returns it. Older Agents run nodecontrol.DefaultScanConcurrency scans and
// reject the field, so the Master sends it only to Agents that advertise this.
const ScanConcurrencyProtocol = 1

// FinalizationConcurrencyProtocol guards the new node_config_set field.
const FinalizationConcurrencyProtocol = 1

// Older Agents reject an unknown field in node_config_set.
const AdaptiveConcurrencyProtocol = 1

// ObjectConcurrencyProtocol is advertised by Agents that accept child
// concurrency × objects per child up to 16384. Older Agents refuse a product
// above 1024, so the Master checks this before sending one.
const ObjectConcurrencyProtocol = 1

func (s *Service) LeaseCapabilities() map[string]any {
	if s.Leases == nil {
		return nil
	}
	capabilities := map[string]any{"leaseProtocol": 2, "leaseBootId": s.Leases.bootID, "queuedHandoffProtocol": 1, "rangedDownloadProtocol": RangedDownloadProtocol, "retryFailedProtocol": RetryFailedProtocol, "conflictPolicyProtocol": ConflictSizeProtocol, "objectFilterProtocol": 1, "urlSourceProtocol": 1, "syncProtocol": SyncCopyProtocol, "sourceRefreshProtocol": SourceRefreshProtocol, "storageAddressingProtocol": StorageAddressingProtocol, "sharedProofProtocol": SharedProofProtocol,
		"scanProtocol": discovery.ScanProtocol}
	capabilities["scanConcurrencyProtocol"] = ScanConcurrencyProtocol
	capabilities["finalizationConcurrencyProtocol"] = FinalizationConcurrencyProtocol
	capabilities["adaptiveConcurrencyProtocol"] = AdaptiveConcurrencyProtocol
	capabilities["objectConcurrencyProtocol"] = ObjectConcurrencyProtocol
	if s.maxObjects > 0 {
		// Above 1024, objects at once within the node's open-file limit.
		capabilities["maxConcurrentObjects"] = s.maxObjects
	}
	if s.Comparisons != nil {
		capabilities["comparisonProtocol"] = comparison.PartitionProtocol
	}
	return capabilities
}
