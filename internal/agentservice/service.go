// Package agentservice exposes typed execution services over the outbound Agent
// channel. All data-plane I/O happens here, never in the Master HTTP process.
package agentservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/discovery"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/ratelimit"
	"github.com/MoonWX/oss-transfer/internal/softwareupdate"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type Service struct {
	store        *state.Store
	Updater      softwareupdate.Controller
	Comparisons  *comparison.Manager
	Inventory    *inventory.Repository
	Rates        *TaskRates
	Nodes        *nodecontrol.Controller
	Configs      *storageconfig.Agent
	Factory      *storageconfig.Factory
	Jobs         *execution.Repository
	Engine       *execution.Engine
	Scanner      *discovery.Scanner
	Limits       *ratelimit.Limiter
	Shared       *SharedVerifier
	Leases       *Leases
	Temporary    *LocalTempRegistry
	TempRecovery TempRecoveryReport
	MPURecovery  S3RecoveryReport
	MPU          *S3RecoveryRegistry
	preflight    *preflightProbes
	ctx          context.Context
	cancel       context.CancelFunc
	wake         chan struct{}
	sweep        chan struct{}
	workers      sync.WaitGroup
	nodeConfigMu sync.Mutex
	softwareMu   sync.RWMutex
	// Scheduler turn state, used only by the scheduler goroutine: the order in
	// which parent tasks last started a child on this node.
	startSeq  uint64
	lastStart map[int64]uint64
}
type Options struct {
	Updater        softwareupdate.Controller
	NodeControl    nodecontrol.Options
	Execution      execution.Options
	SpoolDirectory string
	// Comparison configures object comparisons. New sets ResumeFactory and
	// Logf when they are unset.
	Comparison comparison.Options
	// Logf writes service log lines about transfers (see execution.Options)
	// unless Execution.Logf is set. Nil discards them.
	Logf func(format string, args ...any)
}

func New(store *state.Store, options Options) (*Service, error) {
	if err := store.ClaimRole("agent"); err != nil {
		return nil, err
	}
	preflight := &preflightProbes{store: store}
	if err := preflight.fencePending(); err != nil {
		return nil, err
	}
	configs := storageconfig.NewAgent(store)
	uploadMemory, err := transferstore.NewUploadMemoryBudget(transferstore.DefaultUploadMemoryBytes)
	if err != nil {
		return nil, err
	}
	// Ranged uploads borrow part slots only while engine object slots are idle.
	partLender := transferstore.NewPartLender()
	factory := &storageconfig.Factory{Source: configs, SpoolDirectory: options.SpoolDirectory, UploadMemory: uploadMemory, PartLender: partLender}
	limits, err := ratelimit.New(store, ratelimit.Options{})
	if err != nil {
		return nil, err
	}
	if options.NodeControl.Logf == nil {
		options.NodeControl.Logf = options.Logf
	}
	nodes, err := nodecontrol.New(store, limits, options.NodeControl)
	if err != nil {
		limits.Close()
		return nil, err
	}
	configureNodeFactory(factory, nodes)
	rates := NewTaskRates()
	options.Execution.DecorateReader = nodes.Decorator(limits.Decorator)
	options.Execution.CountTransferred = rates.Add
	options.Execution.TaskLimits = taskLimits(limits)
	jobs, err := execution.NewRepository(store, execution.RepositoryOptions{})
	if err != nil {
		nodes.Close()
		limits.Close()
		return nil, err
	}
	temporary, err := NewLocalTempRegistry(store)
	if err != nil {
		nodes.Close()
		limits.Close()
		return nil, err
	}
	recovery, err := temporary.Recover(context.Background())
	if err != nil {
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	mpu, err := NewS3RecoveryRegistry(store, factory, temporary)
	if err != nil {
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	mpuRecovery, err := mpu.Recover(context.Background())
	if err != nil {
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	shared := NewSharedVerifier()
	leases, err := NewLeases(store)
	if err != nil {
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	if options.Execution.Logf == nil {
		options.Execution.Logf = options.Logf
	}
	options.Execution.ParentContext = leases.ParentContext
	options.Execution.JobContext = leases.JobContext
	if concurrency, saved := nodes.SavedConcurrency(); saved {
		options.Execution.MaxConcurrentJobs = concurrency.MaxConcurrentChildren
		options.Execution.WorkersPerJob = concurrency.ObjectsPerChild
	}
	engine, err := execution.NewEngine(jobs, mpu.Factory(temporary.Factory(shared.Factory(factory))), options.Execution)
	if err != nil {
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	partLender.SetIdle(engine.IdleObjectSlots)
	// The node setting decides the scan concurrency: its saved value, else
	// the default, which is what node_config reports.
	scanner, err := discovery.New(store, factory, discovery.Options{ParentContext: leases.ParentContext, SpecContext: leases.SpecContext, MaxConcurrentScans: nodes.Config().MaxConcurrentScans})
	if err != nil {
		_ = engine.Close(context.Background())
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{store: store, Inventory: inventory.New(store), Rates: rates, Nodes: nodes, Configs: configs, Factory: factory, Jobs: jobs, Engine: engine, Scanner: scanner, Limits: limits, Shared: shared, Temporary: temporary, TempRecovery: recovery, MPURecovery: mpuRecovery, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), sweep: make(chan struct{}, 1)}
	s.Leases = leases
	leases.quiesce = func(ctx context.Context, parentID int64, cause error) error {
		return errors.Join(engine.QuiesceParent(ctx, parentID, cause), scanner.QuiesceParent(ctx, parentID))
	}
	leases.rejoinCleanup = jobs.RetireOwnership
	leases.rejoinScanner = func(ctx context.Context, req LeaseRejoinRequest) error {
		return scanner.AdoptCompletedOwner(ctx, req.ParentID, req.Generation, *req.ScannerEpoch, req.ScannerThrough, req.OwnerEpoch)
	}
	s.Updater = options.Updater
	s.preflight = preflight
	comparisons, err := comparison.New(store, factory, func(ctx context.Context, input io.ReadCloser, size int64) (io.ReadCloser, error) {
		return nodes.Decorator(limits.Decorator)(ctx, execution.Job{}, execution.Item{Source: transferstore.Object{Size: size}}, input)
	}, comparisonOptions(options.Comparison, configs, factory))
	if err != nil {
		cancel()
		_ = scanner.Close()
		_ = engine.Close(context.Background())
		temporary.Close()
		nodes.Close()
		limits.Close()
		return nil, err
	}
	s.Comparisons = comparisons
	s.MPU = mpu
	s.workers.Add(3)
	go s.schedule()
	go func() {
		defer s.workers.Done()
		mpu.Run(ctx)
	}()
	go s.sweepNamespaces()
	go preflight.run(ctx)
	return s, nil
}
func (s *Service) Close(ctx context.Context) error {
	s.Leases.Close()
	s.cancel()
	if s.Comparisons != nil {
		s.Comparisons.Close()
	}
	s.workers.Wait()
	scanErr := s.Scanner.Close()
	err := s.Engine.Close(ctx)
	nodeErr := s.Nodes.Close()
	s.Limits.Close()
	s.Temporary.Close()
	if s.Factory.HTTPClient != nil {
		s.Factory.HTTPClient.CloseIdleConnections()
	}
	return errors.Join(scanErr, err, nodeErr)
}
func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// sweepNamespaces removes idle local staging directories after attempts end.
func (s *Service) sweepNamespaces() {
	defer s.workers.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.sweep:
			_, _ = s.Temporary.SweepNamespaces(s.ctx)
		}
	}
}

func (s *Service) schedule() {
	defer s.workers.Done()
	timer := time.NewTicker(200 * time.Millisecond)
	defer timer.Stop()
	capacityChanged := s.Engine.CapacityChanged()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		case <-capacityChanged:
			// An attempt ended: retry aborting uploads it could not abort
			// and remove the staging directories it no longer uses.
			s.MPU.Kick()
			select {
			case s.sweep <- struct{}{}:
			default:
			}
		case <-timer.C:
		}
		// Subscribe before admission; an attempt may finish while this batch is
		// still being started. Replacing this channel after admission loses it.
		capacityChanged = s.Engine.CapacityChanged()
		s.softwareMu.RLock()
		if s.softwareUpdating() {
			s.softwareMu.RUnlock()
			continue
		}
		active, capacity := s.Engine.Concurrency()
		if active >= capacity {
			s.softwareMu.RUnlock()
			continue
		}
		if !s.startFairly() {
			s.softwareMu.RUnlock()
			return
		}
		s.softwareMu.RUnlock()
	}
}

// maxScheduledParents bounds the parent tasks one scheduling pass looks at.
const maxScheduledParents = 4096

// startFairly fills the free run slots one child at a time, each from the
// parent task that runs the fewest children on this node; on a tie, from the
// task that started a child least recently, so tasks take turns even with one
// slot. Tasks share the node instead of the oldest taking every slot. A
// parent's own children keep their order. Only the scheduler goroutine calls
// it. It returns false once the service is closing.
func (s *Service) startFairly() bool {
	if s.lastStart == nil {
		s.lastStart = map[int64]uint64{}
	}
	blocked := map[int64]bool{}
	_, capacity := s.Engine.Concurrency()
	for round := 0; round < capacity; round++ {
		if s.ctx.Err() != nil {
			return false
		}
		if active, capacity := s.Engine.Concurrency(); active >= capacity {
			return true
		}
		heads, err := s.readyHeads()
		if err != nil {
			return true
		}
		running := s.Engine.RunningByParent()
		s.forgetIdleParents(heads, running)
		started := false
		for _, record := range fairOrder(heads, running, s.lastStart, blocked) {
			if s.startChild(record) || s.startNextOf(record) {
				s.startSeq++
				s.lastStart[record.Job.ParentID] = s.startSeq
				started = true
				break // Re-rank: this parent now runs one more child.
			}
			blocked[record.Job.ParentID] = true
		}
		if !started {
			return true
		}
	}
	return true
}

// readyHeads reads the first ready child of each parent task.
func (s *Service) readyHeads() ([]execution.Record, error) {
	parents, _, err := s.Jobs.ReadyParents(s.ctx, 0, maxScheduledParents)
	if err != nil {
		return nil, err
	}
	heads := make([]execution.Record, 0, len(parents))
	for _, parent := range parents {
		first, err := s.Jobs.ReadyChildren(s.ctx, parent.ParentID, "", 1)
		if err != nil {
			return nil, err
		}
		heads = append(heads, first...)
	}
	return heads, nil
}

// forgetIdleParents drops the turn record of parents with nothing ready and
// nothing running on this node.
func (s *Service) forgetIdleParents(heads []execution.Record, running map[int64]int) {
	if len(s.lastStart) <= len(heads)+len(running) {
		return
	}
	ready := make(map[int64]bool, len(heads))
	for _, record := range heads {
		ready[record.Job.ParentID] = true
	}
	for parent := range s.lastStart {
		if !ready[parent] && running[parent] == 0 {
			delete(s.lastStart, parent)
		}
	}
}

// fairOrder ranks each parent's first ready child: fewest running children
// first, then the parent whose last start is oldest (never started first),
// then the older parent. Parents that could not start are left out.
func fairOrder(heads []execution.Record, running map[int64]int, lastStart map[int64]uint64, blocked map[int64]bool) []execution.Record {
	ranked := make([]execution.Record, 0, len(heads))
	for _, record := range heads {
		if !blocked[record.Job.ParentID] {
			ranked = append(ranked, record)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i].Job.ParentID, ranked[j].Job.ParentID
		if running[a] != running[b] {
			return running[a] < running[b]
		}
		if lastStart[a] != lastStart[b] {
			return lastStart[a] < lastStart[b]
		}
		return a < b
	})
	return ranked
}

// startChild starts or recovers one ready child, reporting whether it now
// runs.
func (s *Service) startChild(record execution.Record) bool {
	if s.Leases.AdmissionJob(record.Job) != nil || !s.Shared.Allows(record.Job) {
		return false
	}
	before, _ := s.Engine.Concurrency()
	var err error
	if record.Status == execution.Recoverable {
		err = s.Engine.TryRecover(s.ctx, record.Job.ChildID, record.Job.Generation)
	} else {
		err = s.Engine.TryStart(s.ctx, record.Job.ChildID, record.Job.Generation)
	}
	if err != nil {
		return false
	}
	after, _ := s.Engine.Concurrency()
	return after > before
}

// startNextOf tries the parent's later ready children when its first one
// cannot start, so one stuck child never holds back its parent.
func (s *Service) startNextOf(record execution.Record) bool {
	jobs, err := s.Jobs.Pending(s.ctx, record.Job.ChildID, 16)
	if err != nil {
		return false
	}
	for _, job := range jobs {
		if job.Job.ParentID != record.Job.ParentID {
			return false
		}
		if s.startChild(job) {
			return true
		}
	}
	return false
}

// These operations commit their own immutable IDs, configuration revisions or
// parent fences. They can reconcile a lost reply without a second command ledger.
func (s *Service) ReplaySafe(operation string) bool {
	if operation == "software_update" || operation == "backup_prune" {
		return true
	}
	switch operation {
	case "lease_prepare", "lease_grant", "lease_retire", "lease_rejoin", "child_release_queued", "scan_takeover_seed", "scan_takeover_finalize":
		return true
	case "comparison_start", "comparison_cancel", "comparison_delete", "comparison_resume":
		return true
	case "inventory_begin", "inventory_batch", "inventory_seal", "storage_apply", "child_accept", "child_recover", "child_retry_failed", "parent_stop", "parent_resume", "parent_delete", "parent_cleanup", "scan_start", "scan_ack", "scan_release", "scan_stop", "scan_resume", "bandwidth_parent", "bandwidth_node", "local_prepare", "shared_probe_ensure", "shared_probe_verify", "shared_probe_cleanup", "preflight_probe", "shared_fingerprint_verify", "shared_proof_skip":
		return true
	}
	return false
}

func decode(data json.RawMessage, into any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}
func response(value any, err error) (agenttransport.Response, error) {
	if err == nil {
		switch scan := value.(type) {
		case discovery.State:
			scan.ReleaseProtocol = 1
			value = scan
		case ScanReply:
			scan.ReleaseProtocol = 1
			value = scan
		}
		data, e := json.Marshal(value)
		return agenttransport.Response{Status: 200, Payload: data}, e
	}
	status, code := 500, "operation_failed"
	switch {
	case errors.Is(err, discovery.ErrBatchReleased):
		status, code = 409, "scan_batch_released"
	case errors.Is(err, inventory.ErrNotFound), errors.Is(err, execution.ErrNotFound), errors.Is(err, discovery.ErrNotFound), errors.Is(err, storageconfig.ErrNotFound), errors.Is(err, os.ErrNotExist), errors.Is(err, transferstore.ErrNotFound), errors.Is(err, ratelimit.ErrMissing):
		status = 404
	case errors.Is(err, discovery.ErrEpoch), errors.Is(err, discovery.ErrSeeding), errors.Is(err, discovery.ErrRunning), errors.Is(err, execution.ErrAssignment), errors.Is(err, execution.ErrRunning), errors.Is(err, ErrLeaseRequired), errors.Is(err, ErrLeaseExpired), errors.Is(err, ErrLeaseRetired), errors.Is(err, ErrLeaseConflict), errors.Is(err, inventory.ErrConflict), errors.Is(err, inventory.ErrUnsealed), errors.Is(err, execution.ErrGeneration), errors.Is(err, execution.ErrConflict), errors.Is(err, execution.ErrStopped), errors.Is(err, execution.ErrDeleted), errors.Is(err, execution.ErrNotRecoverable), errors.Is(err, storageconfig.ErrStaleRevision), errors.Is(err, storageconfig.ErrRevisionConflict), errors.Is(err, discovery.ErrGeneration), errors.Is(err, discovery.ErrConflict), errors.Is(err, discovery.ErrStopped), errors.Is(err, discovery.ErrDeleted), errors.Is(err, ratelimit.ErrStale), errors.Is(err, ratelimit.ErrConflict), errors.Is(err, ErrSharedVerificationRequired), errors.Is(err, ErrSharedVerificationStale):
		status = 409
	case errors.Is(err, inventory.ErrCapacity), errors.Is(err, execution.ErrCapacity), errors.Is(err, discovery.ErrCapacity):
		status = 429
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		status = 408
	case errors.Is(err, ErrInvalidLease), errors.Is(err, inventory.ErrInvalid), errors.Is(err, storageconfig.ErrInvalid), errors.Is(err, transferstore.ErrInvalidKey), errors.Is(err, discovery.ErrInvalid):
		status = 400
	}
	data, _ := json.Marshal(map[string]any{"code": code, "message": err.Error()})
	return agenttransport.Response{Status: status, Payload: data}, nil
}
func badRequest(err error) (agenttransport.Response, error) {
	data, _ := json.Marshal(map[string]string{"code": "invalid_request", "message": err.Error()})
	return agenttransport.Response{Status: 400, Payload: data}, nil
}

type ChildAcceptRequest struct {
	execution.Job
	InventorySource bool              `json:"inventorySource,omitempty"`
	Seed            *execution.Record `json:"seed,omitempty"`
	// SourceRefresh says the Master accepts refreshed source pins. A Master
	// sends it only to Agents that advertise SourceRefreshProtocol.
	SourceRefresh bool `json:"sourceRefresh,omitempty"`
}

type ParentRequest struct {
	InventorySource bool   `json:"inventorySource,omitempty"`
	ParentID        int64  `json:"parentId"`
	Generation      uint64 `json:"generation"`
	RetryFailed     bool   `json:"retryFailed,omitempty"`
}
type ChildrenRequest struct {
	ParentID int64  `json:"parentId"`
	After    string `json:"after"`
	Limit    int    `json:"limit"`
}

// StorageCheckRequest asks for a connection check: ListBuckets, then one
// bucket-level request on Bucket, or on the first listed bucket when empty.
type StorageCheckRequest struct {
	Config storageconfig.Config `json:"config"`
	Bucket string               `json:"bucket,omitempty"`
}

// StoragePermissionsRequest asks for a permission check of one bucket: the
// read requests a migration makes and, with Write, the write requests.
type StoragePermissionsRequest struct {
	Config storageconfig.Config `json:"config"`
	Bucket string               `json:"bucket"`
	Write  bool                 `json:"write,omitempty"`
	// Prefix is where the write check writes its probes. Agents before it
	// refuse the unknown field, so a Master sends it only when it is set.
	Prefix string `json:"prefix,omitempty"`
}
type StatRequest struct {
	Endpoint execution.Endpoint `json:"endpoint"`
	Key      string             `json:"key"`
}
type PathRequest struct {
	Path string `json:"path"`
}
type ScanRequest struct {
	ParentID   int64  `json:"parentId"`
	Generation uint64 `json:"generation"`
	Number     int64  `json:"number,omitempty"`
	Epoch      uint64 `json:"epoch,omitempty"`
}

// ScanReply answers scan_start and scan_status: the scan's State, the scan
// protocol this Agent speaks (discovery.ScanProtocol) and what the running
// attempt is doing now. Activity is never part of State: it is not persisted
// and counts from zero in each run. Masters that predate these fields ignore
// them, as they decode replies leniently.
type ScanReply struct {
	discovery.State
	ScanProtocol int                                 `json:"scanProtocol"`
	Activity     *transferstore.ScanActivitySnapshot `json:"activity,omitempty"`
}

// scanReply attaches the activity of the attempt the State describes, and
// only while that State is scanning: a finished attempt's goroutine can still
// be winding down after its final State was saved.
func (s *Service) scanReply(current discovery.State) ScanReply {
	reply := ScanReply{State: current, ScanProtocol: discovery.ScanProtocol}
	if current.Status == discovery.Scanning {
		reply.Activity = s.Scanner.Activity(current.Spec.ParentID, current.Attempt)
	}
	return reply
}

func (s *Service) Execute(ctx context.Context, c agenttransport.Command) (agenttransport.Response, error) {
	if c.Operation == "children_get" {
		return s.childRecords(ctx, c)
	}
	if c.Operation == "scan_batches" {
		return s.scanBatches(ctx, c)
	}
	if result, handled, err := s.softwareCommand(ctx, c); handled {
		return result, err
	}
	if softwareupdate.StartsWork(c.Operation) {
		s.softwareMu.RLock()
		defer s.softwareMu.RUnlock()
		if s.softwareUpdating() {
			return agenttransport.Response{Status: 409, Payload: json.RawMessage(`{"code":"updating","message":"Agent update is in progress"}`)}, nil
		}
	}
	if response, handled, err := s.comparisonCommand(ctx, c); handled {
		return response, err
	}
	if response, handled, err := s.nodeCommand(ctx, c); handled {
		return response, err
	}
	if s.ReplaySafe(c.Operation) && !c.Mutating {
		return badRequest(errors.New("operation requires a mutating command"))
	}
	if result, handled, err := s.scanTakeoverCommand(ctx, c); handled {
		return result, err
	}
	switch c.Operation {
	case "child_release_queued":
		var request execution.QueueReleaseRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		released, err := s.Engine.ReleaseQueued(ctx, request)
		return response(map[string]bool{"released": released}, err)
	case "lease_rejoin":
		var request LeaseRejoinRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		err := s.Leases.Rejoin(ctx, request)
		return response(map[string]any{"ownerEpoch": request.OwnerEpoch}, err)
	case "lease_prepare":
		var request LeasePrepareRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		value, err := s.Leases.Prepare(ctx, request)
		return response(value, err)
	case "lease_grant":
		var request LeaseGrantRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		err := s.Leases.Grant(ctx, request)
		if err == nil {
			s.signal()
		}
		return response(map[string]any{"parentId": request.ParentID, "sequence": request.Sequence}, err)
	case "lease_retire":
		var request LeaseRetireRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		err := s.Leases.Retire(ctx, request.ParentID, request.OwnerEpoch)
		return response(map[string]any{"parentId": request.ParentID, "retired": err == nil}, err)
	case "child_recover":
		var request ChildRecoverRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		value, err := s.recoverChild(ctx, request)
		return response(value, err)
	case "child_retry_failed":
		var request ChildRetryFailedRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		value, err := s.retryFailedChildren(ctx, request)
		if errors.Is(err, errInvalidRetry) {
			return badRequest(err)
		}
		return response(value, err)
	case "preflight_probe":
		var request PreflightProbeRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		err := s.preflight.execute(ctx, request)
		return sharedWriteResponse(map[string]any{"verified": err == nil}, err)
	case "shared_fingerprint_sample":
		var request SharedFingerprintSampleRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if err := request.validate(); err != nil {
			return badRequest(err)
		}
		fingerprints, err := transferstore.SampleSharedFingerprints(ctx, request.Root, request.Limit, request.Portable)
		return response(SharedFingerprintSampleResponse{Fingerprints: fingerprints}, err)
	case "shared_fingerprint_verify":
		var request SharedFingerprintVerifyRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if err := request.validate(); err != nil {
			return badRequest(err)
		}
		var err error
		if request.ParentID == 0 {
			err = transferstore.VerifySharedFingerprints(ctx, request.Root, request.Fingerprints)
		} else if err = s.Shared.VerifyFingerprints(ctx, request.ParentID, request.Generation, request.Root, request.Fingerprints); err == nil {
			s.signal()
		}
		return sharedFingerprintResponse(map[string]any{"verified": err == nil}, err)
	case "shared_proof_skip":
		var request SharedProofSkipRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if request.ParentID < 1 || request.Generation == 0 || !filepath.IsAbs(request.Root) {
			return badRequest(errors.New("shared proof skip requires parent, generation and absolute root"))
		}
		granted, err := s.Shared.Skip(request.ParentID, request.Generation, request.Root)
		if err == nil {
			s.signal()
		}
		return response(SharedProofSkipResponse{Verified: err == nil, Granted: granted}, err)
	case "task_metrics":
		var request struct {
			ParentID   int64  `json:"parentId"`
			Generation uint64 `json:"generation"`
		}
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if request.ParentID < 1 || request.Generation == 0 {
			return badRequest(errors.New("parent and generation are required"))
		}
		snapshot := s.Rates.Snapshot(request.ParentID, request.Generation)
		snapshot.ProgressSupported = true
		snapshot.Progress = s.Engine.Progress(request.ParentID, request.Generation)
		if s.Nodes != nil {
			requests := s.Nodes.TaskRequests(request.ParentID, request.Generation)
			snapshot.Requests = &requests
		}
		return response(snapshot, nil)
	case "task_progress":
		var request struct {
			ParentID   int64  `json:"parentId"`
			Generation uint64 `json:"generation"`
			ChildID    string `json:"childId"`
		}
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if request.ParentID < 1 || request.Generation == 0 || request.ChildID == "" || len(request.ChildID) > 256 {
			return badRequest(errors.New("parent, generation and child are required"))
		}
		child, items, found := s.Engine.ProgressObjects(request.ParentID, request.Generation, request.ChildID)
		var summary *execution.ChildProgress
		if found {
			summary = &child
		}
		if items == nil {
			items = []execution.ObjectProgress{}
		}
		return response(map[string]any{"supported": true, "child": summary, "items": items}, nil)
	case "shared_probe_ensure", "shared_probe_verify", "shared_probe_cleanup":
		var request struct {
			ParentID   int64                     `json:"parentId"`
			Generation uint64                    `json:"generation"`
			Root       string                    `json:"root"`
			Probe      transferstore.SharedProbe `json:"probe"`
		}
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if request.ParentID < 1 || request.Generation == 0 || !filepath.IsAbs(request.Root) {
			return badRequest(errors.New("shared probe requires parent, generation and absolute root"))
		}
		var err error
		switch c.Operation {
		case "shared_probe_ensure":
			err = transferstore.EnsureSharedProbe(ctx, request.Root, request.Probe)
			if err != nil {
				return sharedWriteResponse(nil, err)
			}
		case "shared_probe_verify":
			err = s.Shared.Verify(ctx, request.ParentID, request.Generation, request.Root, request.Probe)
			if err == nil {
				s.signal()
			}
		case "shared_probe_cleanup":
			err = transferstore.CleanupSharedProbe(ctx, request.Root, request.Probe)
		}
		return response(map[string]any{"verified": err == nil}, err)
	case "report_page":
		var request ReportRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		page, err := s.Report(ctx, request)
		return response(page, err)
	case "bandwidth_parent_status":
		var request struct {
			ParentID int64 `json:"parentId"`
		}
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		policy, err := s.Limits.Parent(request.ParentID)
		return response(policy, err)
	case "bandwidth_parent":
		var policy ratelimit.ParentLimit
		if err := decode(c.Payload, &policy); err != nil {
			return badRequest(err)
		}
		err := s.Limits.ApplyParent(ctx, policy)
		return response(policy, err)
	case "bandwidth_node":
		var policy ratelimit.NodeLimit
		if err := decode(c.Payload, &policy); err != nil {
			return badRequest(err)
		}
		err := s.Limits.ApplyNode(ctx, policy)
		return response(policy, err)
	case "inventory_begin", "inventory_batch", "inventory_seal":
		return s.inventoryCommand(ctx, c)
	case "scan_start":
		var spec discovery.Spec
		if err := decode(c.Payload, &spec); err != nil {
			return badRequest(err)
		}
		value, err := s.Scanner.Start(ctx, spec)
		if err != nil {
			return response(nil, err)
		}
		return response(s.scanReply(value), nil)
	case "scan_status", "scan_batch", "scan_ack", "scan_release", "scan_stop", "scan_resume":
		var request ScanRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if c.Operation == "scan_batch" {
			batch, found, err := s.Scanner.Batch(ctx, request.ParentID, request.Generation, request.Number, request.Epoch)
			return response(map[string]any{"batch": batch, "found": found}, err)
		}
		var value discovery.State
		var err error
		switch c.Operation {
		case "scan_status":
			value, err = s.Scanner.StatusEpoch(ctx, request.ParentID, request.Generation, request.Epoch)
		case "scan_ack":
			value, err = s.Scanner.Ack(ctx, request.ParentID, request.Generation, request.Number, request.Epoch)
		case "scan_release":
			value, err = s.Scanner.Release(ctx, request.ParentID, request.Generation, request.Number, request.Epoch)
		case "scan_stop":
			value, err = s.Scanner.Stop(ctx, request.ParentID, request.Generation, request.Epoch)
		case "scan_resume":
			value, err = s.Scanner.Resume(ctx, request.ParentID, request.Generation, request.Epoch)
		}
		if c.Operation == "scan_status" && err == nil {
			return response(s.scanReply(value), nil)
		}
		return response(value, err)
	case "storage_apply":
		var snapshot storageconfig.Snapshot
		if err := decode(c.Payload, &snapshot); err != nil {
			return badRequest(err)
		}
		_, err := s.Configs.ApplySnapshot(snapshot)
		return response(map[string]any{"revision": snapshot.Revision}, err)
	case "storage_revision":
		snapshot, err := s.Configs.Snapshot()
		return response(map[string]any{"revision": snapshot.Revision}, err)
	case "storage_buckets":
		var config storageconfig.Config
		if err := decode(c.Payload, &config); err != nil {
			return badRequest(err)
		}
		settings, err := config.S3Config("validation")
		if err != nil {
			return response(nil, err)
		}
		settings.HTTPClient = s.Factory.HTTPClientForEndpoint(ctx, execution.Endpoint{Ref: config.Alias}, config)
		buckets, err := transferstore.ListBuckets(ctx, settings)
		return response(map[string]any{"buckets": buckets}, err)
	case "storage_check":
		var request StorageCheckRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		bucket := "validation"
		if request.Bucket != "" {
			bucket = request.Bucket
		}
		settings, err := request.Config.S3Config(bucket)
		if err != nil {
			return response(nil, err)
		}
		settings.HTTPClient = s.Factory.HTTPClientForEndpoint(ctx, execution.Endpoint{Ref: request.Config.Alias, Bucket: request.Bucket}, request.Config)
		result, err := transferstore.CheckConnection(ctx, settings, request.Bucket)
		return response(result, err)
	case "storage_permissions":
		var request StoragePermissionsRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if request.Bucket == "" {
			return badRequest(errors.New("bucket is required"))
		}
		if !transferstore.ValidPermissionPrefix(request.Prefix) {
			return badRequest(errors.New("invalid write prefix"))
		}
		settings, err := request.Config.S3Config(request.Bucket)
		if err != nil {
			return response(nil, err)
		}
		settings.HTTPClient = s.Factory.HTTPClientForEndpoint(ctx, execution.Endpoint{Ref: request.Config.Alias, Bucket: request.Bucket}, request.Config)
		result, err := transferstore.CheckBucketPermissions(ctx, settings, request.Write, request.Prefix)
		return response(result, err)
	case "object_stat":
		var request StatRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		// A person waits for the answer (the object comparison tool).
		store, err := s.Factory.OpenInteractive(ctx, request.Endpoint)
		if err != nil {
			return response(nil, err)
		}
		defer store.Close()
		object, err := store.Stat(ctx, request.Key)
		return response(object, err)
	case "local_path", "local_prepare":
		var request PathRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if !filepath.IsAbs(request.Path) {
			return badRequest(errors.New("path must be absolute on this Agent"))
		}
		if c.Operation == "local_prepare" {
			if err := os.MkdirAll(request.Path, 0750); err != nil {
				return response(nil, err)
			}
		}
		var info os.FileInfo
		var err error
		if c.Operation == "local_path" {
			info, err = statPreflightPath(ctx, request.Path)
		} else {
			info, err = os.Stat(request.Path)
		}
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && c.Operation == "local_path" {
				return response(map[string]any{"path": request.Path, "pathType": "MISSING", "exists": false}, nil)
			}
			return response(nil, err)
		}
		kind := "FILE"
		if info.IsDir() {
			kind = "DIRECTORY"
		} else if !info.Mode().IsRegular() {
			return badRequest(errors.New("path must be a regular file or directory"))
		}
		return response(map[string]any{"path": request.Path, "pathType": kind, "size": info.Size(), "exists": true}, nil)
	case "local_write_probe":
		var request PathRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if !filepath.IsAbs(request.Path) {
			return badRequest(errors.New("path must be absolute on this Agent"))
		}
		probe, err := probeLocalWrite(ctx, request.Path)
		return response(probe, err)
	case "child_accept":
		var request ChildAcceptRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		job := request.Job
		if err := s.Leases.AdmissionJob(job); err != nil {
			return response(nil, err)
		}
		if !s.Shared.Allows(job) {
			return response(nil, ErrSharedVerificationRequired)
		}
		record, err := s.Engine.AcceptDelivery(ctx, job, request.Seed, execution.Delivery{InventorySource: request.InventorySource, SourceRefresh: request.SourceRefresh})
		if err == nil {
			s.signal()
		}
		return response(map[string]any{"childId": record.Job.ChildID, "generation": record.Job.Generation, "status": record.Status}, err)
	case "child_get":
		var request struct {
			ChildID string `json:"childId"`
		}
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		record, err := s.Engine.Get(ctx, request.ChildID)
		return response(record, err)
	case "children":
		var request ChildrenRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		if request.Limit == 0 {
			request.Limit = 32
		}
		records, err := s.Jobs.List(ctx, request.ParentID, request.After, request.Limit)
		return response(records, err)
	case "parent_cleanup":
		var request ParentRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		progress, err := s.cleanupParent(ctx, request)
		return response(progress, err)
	case "parent_stop", "parent_resume", "parent_delete":
		var request ParentRequest
		if err := decode(c.Payload, &request); err != nil {
			return badRequest(err)
		}
		var err error
		switch c.Operation {
		case "parent_stop":
			err = s.Engine.StopParent(ctx, request.ParentID, request.Generation)
		case "parent_resume":
			if err := s.Leases.Admission(request.ParentID, request.Generation); err != nil {
				return response(nil, err)
			}
			err = s.Engine.ResumeParent(ctx, request.ParentID, request.Generation, request.RetryFailed, request.InventorySource)
		case "parent_delete":
			err = s.Engine.DeleteParent(ctx, request.ParentID, request.Generation)
			if err == nil {
				err = s.Scanner.DeleteParent(ctx, request.ParentID, request.Generation)
			}
		}
		if err == nil {
			if c.Operation != "parent_resume" {
				s.Shared.Forget(request.ParentID, 0)
			}
			s.signal()
		}
		return response(map[string]any{"parentId": request.ParentID, "generation": request.Generation}, err)
	default:
		return agenttransport.Response{Status: 404, Payload: json.RawMessage(`{"code":"unknown_operation"}`)}, nil
	}
}

// taskLimits gives the engine what a task's source reads may take on this
// node: the lower of its share and the node bandwidth limit, and its object
// GET rate (object GETs, including every range, are admitted against the
// task LIST rate), and whether the task itself is throttled.
func taskLimits(limits *ratelimit.Limiter) func(execution.Job) (transferstore.RangeBudget, bool) {
	return func(job execution.Job) (transferstore.RangeBudget, bool) {
		limit, throttled := limits.Throttle(job.ParentID, job.Generation)
		budget := transferstore.RangeBudget{BytesPerSecond: limit.BandwidthBytesPerSecond, RequestsPerSecond: limit.ListQPS}
		if node := limits.Node().BandwidthBytesPerSecond; node > 0 && (budget.BytesPerSecond == 0 || node < budget.BytesPerSecond) {
			budget.BytesPerSecond = node
		}
		return budget, throttled
	}
}
