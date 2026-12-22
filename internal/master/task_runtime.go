package master

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/discovery"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/queuebridge"
	"github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/ratelimit"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

type taskRun struct {
	eventsArrived bool
	cancel        context.CancelFunc
	done          chan struct{}
}
type taskRuntime struct {
	repo         *task.Repository
	server       *Server
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	active       map[int64]*taskRun
	workers      sync.WaitGroup
	started      bool
	closed       bool
	sharedProofs map[int64]string
	rates        map[int64]taskRateCache
	history      map[int64]*transferSeries
	historyClear map[int64]bool
	// The latest scan_start reply per task, and tasks whose scan checkpoint
	// waits for a member that speaks its scan protocol (see scan_activity.go).
	scans        map[int64]scanSample
	upgradeWaits map[int64]uint64
	// scanQuery replaces the scan protocol query in tests.
	scanQuery    func(context.Context, task.Node) (int, error)
	observeAfter map[int64]int
	stopProgress map[int64]*stopObservation
	stopWaits    map[int64]stopWait
	wake         chan struct{}
	leases       *taskLeases
	cleanup      *taskCleanupRuntime
	// rangedSupport decides whether a node's Agent understands a job's
	// rangedDownload field and a delivery's sourceRefresh.
	rangedSupport rangedDownloadSupport
	// rangedQuery replaces the capability query in tests.
	rangedQuery func(context.Context, task.Node) (deliveryProtocols, error)
	// Latest bandwidth/QPS policy delivery per task and node (see policyDelivered).
	deliveries map[int64]map[string]policyDelivery
	// Acknowledged share revisions and idle counts (see task_shares.go).
	shares shareRuntime
	// Why each joining node has not joined yet (see task_join_problems.go).
	joins joinProblems
	// Nodes without room for more of a task's unfinished child tasks, found
	// in its current step (see task_no_room.go).
	noRoom map[int64]map[string]bool
	// What each node last reported of its run slots and unfinished child
	// tasks, and the deliveries promised to it since (see task_slots.go).
	slots map[string]*nodeSlots
	now   func() time.Time
}

func newTaskRuntime(s *Server) *taskRuntime {
	ctx, cancel := context.WithCancel(context.Background())
	t := &taskRuntime{repo: task.New(s.store), server: s, ctx: ctx, cancel: cancel, active: map[int64]*taskRun{}, sharedProofs: map[int64]string{}, rates: map[int64]taskRateCache{}, observeAfter: map[int64]int{}, stopProgress: map[int64]*stopObservation{}, wake: make(chan struct{}, 1), now: time.Now}
	t.leases = newTaskLeases(t)
	t.cleanup = newTaskCleanupRuntime(t)
	if err := t.restoreHistory(); err != nil {
		log.Printf("restore transfer charts: %v", err)
	}
	return t
}

// Start launches control-plane reconciliation. HTTP construction alone does not
// create background work, making lifecycle ownership explicit in both binaries
// and integration tests.
func (s *Server) Start() {
	s.startSoftwareUpdates()
	t := s.tasks
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.started || t.closed {
		return
	}
	t.started = true
	t.workers.Go(t.historyLoop)
	if s.comparisons != nil {
		t.workers.Go(func() { s.comparisons.groupLoop(t.ctx) })
	}
	if s.queues != nil {
		t.workers.Go(func() { s.queues.run(t.ctx) })
	}
	t.workers.Add(1)
	go t.loop()
	t.workers.Add(1)
	go func() { defer t.workers.Done(); t.leases.loop(t.ctx) }()
	t.workers.Add(1)
	go t.cleanup.loop()
}
func (t *taskRuntime) close() {
	t.mu.Lock()
	t.closed = true
	t.cancel()
	t.mu.Unlock()
	t.workers.Wait()
	if err := t.flushHistory(); err != nil {
		log.Printf("save transfer charts on shutdown: %v", err)
	}
}
func (t *taskRuntime) loop() {
	defer t.workers.Done()
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	var after int64
	cycle := map[int64]bool{} // active task IDs seen in this pass over the list
	turn := stepTurn{
		idle: t.idleSync,
		list: func(after int64) ([]task.Parent, error) { return t.repo.List(after, stepPage, true) },
		running: func(id int64) bool {
			t.mu.Lock()
			defer t.mu.Unlock()
			return t.active[id] != nil
		},
		seen: func(id int64) { cycle[id] = true },
		passed: func() {
			// A task that ended or was deleted outside a step leaves the
			// active list; drop what the runtime remembered about it.
			t.pruneDeliveries(cycle)
			t.joins.prune(cycle)
			cycle = map[int64]bool{}
		},
	}
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-timer.C:
		case <-t.wake:
		}
		t.mu.Lock()
		free := maxTaskSteps - len(t.active)
		t.mu.Unlock()
		parents, next, err := planStepTurns(turn, after, free)
		if err != nil {
			continue
		}
		after = next
		for _, p := range parents {
			t.mu.Lock()
			if t.closed {
				t.mu.Unlock()
				return
			}
			if t.active[p.ID] != nil || len(t.active) >= maxTaskSteps {
				t.mu.Unlock()
				continue
			}
			ctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
			run := &taskRun{cancel: cancel, done: make(chan struct{})}
			t.active[p.ID] = run
			t.workers.Add(1)
			t.mu.Unlock()
			go func() {
				defer t.workers.Done()
				defer cancel()
				defer t.finishRun(p.ID, run)
				_ = t.recordStep(ctx, p.ID, p.Generation)
			}()
		}
	}
}
func (t *taskRuntime) exclusive(ctx context.Context, id int64, fn func() error) error {
	for {
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return errors.New("Master is stopping")
		}
		old := t.active[id]
		if old == nil {
			run := &taskRun{cancel: func() {}, done: make(chan struct{})}
			t.active[id] = run
			t.workers.Add(1)
			t.mu.Unlock()
			defer t.workers.Done()
			defer t.finishRun(id, run)
			return fn()
		}
		old.cancel()
		t.mu.Unlock()
		select {
		case <-old.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func nodeSession(node task.Node) agenttransport.Session {
	return agenttransport.Session{NodeID: node.ID, EnrollmentID: node.EnrollmentID}
}
func agentStatus(err error, status int) bool {
	var e *AgentError
	return errors.As(err, &e) && e.Status == status
}

// createTransfer creates a task, or returns the one created before under the
// same request key; created reports which. It holds topologyMu, so no selected
// Agent can be removed or enrolled anew in between, and refuses an Agent that
// is no longer online under the enrollment its preflight used.
func (s *Server) createTransfer(ctx context.Context, spec task.Spec, requestKey string, options task.CreateOptions) (p task.Parent, created bool, err error) {
	s.topologyMu.Lock()
	defer s.topologyMu.Unlock()
	online, err := s.onlineAgents()
	if err != nil {
		return task.Parent{}, false, err
	}
	members := map[string]cluster.Member{}
	for _, member := range online {
		members[member.ID] = member
	}
	for i, node := range spec.Nodes {
		member, ok := members[node.ID]
		if !ok || member.EnrollmentID != node.EnrollmentID {
			name := s.nodeDisplaySnapshot().lookup(node.ID, node.Address).DisplayLabel
			return task.Parent{}, false, fmt.Errorf(localizeContext(ctx, "Agent %s is not online in this enrollment"), name)
		}
		spec.Nodes[i].Address = member.Address
	}
	if spec, err = s.checkTaskDefinition(ctx, spec); err != nil {
		return task.Parent{}, false, err
	}
	p, created, err = s.tasks.repo.CreateConfigured(spec, requestKey, options)
	if err == nil && p.Spec.Sync != nil && p.Spec.Sync.Queue != nil {
		s.queues.signal()
	}
	return
}

// checkTaskDefinition completes a resolved definition as creation stores it
// and runs creation's checks that write nothing: each Agent's share of the
// bandwidth limits, the storage connections and their buckets, and the
// repository's validation. The preflight runs it too, so that a passed
// preflight means what creating the task requires.
func (s *Server) checkTaskDefinition(ctx context.Context, spec task.Spec) (task.Spec, error) {
	if spec.Sync != nil && spec.Sync.Queue != nil && !queuebridge.Available(s.queues.path) {
		return spec, queueconfig.ErrUnavailable
	}
	if spec.Direction == "LOCAL_TO_OSS" && len(spec.Nodes) > 1 {
		spec.DistributionMode = "BALANCED"
		spec.SharedLocalSource = true
	}
	if task.BandwidthTooSmall(spec, len(spec.Nodes)) {
		return spec, errors.New("bandwidth budget is too small for the selected Agents")
	}
	snapshot, err := storageconfig.NewMaster(s.store).Snapshot()
	if err != nil {
		return spec, err
	}
	var sourceOrigin *url.URL
	for _, endpoint := range []execution.Endpoint{spec.Source, spec.Destination} {
		if endpoint.Kind == "S3" {
			found := false
			for _, config := range snapshot.Connections {
				if config.Alias == endpoint.Ref {
					if _, err := config.S3Config(endpoint.Bucket); err != nil {
						return spec, err
					}
					if spec.Sync != nil && spec.Direction == "OSS_TO_OSS" && spec.Source.Bucket == spec.Destination.Bucket {
						// Connection aliases can refer to the same host. Do not
						// feed writes back into the source event stream.
						origin, err := url.Parse(config.Endpoint)
						if err != nil {
							return spec, err
						}
						if sourceOrigin != nil && sameSyncOrigin(sourceOrigin, origin) {
							return spec, errors.New(localizeContext(ctx, "Continuous sync cannot use the same bucket at both ends"))
						}
						sourceOrigin = origin
					}
					found = true
					break
				}
			}
			if !found {
				return spec, fmt.Errorf(localizeContext(ctx, "storage connection %s does not exist"), endpoint.Ref)
			}
		}
	}
	return spec, task.Validate(spec)
}
func (s *Server) controlTask(ctx context.Context, id int64, action string) (task.Parent, error) {
	var p task.Parent
	var err error
	switch action {
	case "stop":
		p, _, err = s.requestTaskStop(ctx, id)
		return p, err
	case "resume", "retry":
		p, _, err = s.requestTaskResume(ctx, id, nil)
	case "clear", "restore":
		p, err = s.tasks.repo.Recycle(id, action == "clear")
		if err == nil && p.Spec.Sync != nil && p.Spec.Sync.Queue != nil {
			s.queues.signal()
		}
		return p, err
	case "permanent-delete":
		p, _, err = s.requestTaskPurge(ctx, id)
		return p, err
	default:
		return p, errors.New("unsupported task operation")
	}
	if err != nil {
		return p, err
	}
	current, readErr := s.tasks.repo.Get(id)
	if readErr != nil {
		return p, readErr
	}
	return current, err
}

// Agent fences and final-ledger reconciliation belong to the existing runtime.
// Cancellation interrupts an older running step, never a repeated stop request.
func (s *Server) requestTaskStop(ctx context.Context, id int64) (task.Parent, bool, error) {
	if err := ctx.Err(); err != nil {
		return task.Parent{}, false, err
	}
	p, admitted, err := s.tasks.repo.RequestStop(id)
	if err != nil || !admitted {
		return p, admitted, err
	}
	t := s.tasks
	t.mu.Lock()
	if run := t.active[id]; run != nil {
		run.cancel()
	}
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
	return p, true, nil
}

// requestTaskResume serializes membership validation with task admission; the
// repository compares the expected generation inside the durable transaction.
func (s *Server) requestTaskResume(ctx context.Context, id int64, expected *uint64) (task.Parent, bool, error) {
	s.topologyMu.Lock()
	defer s.topologyMu.Unlock()
	if err := ctx.Err(); err != nil {
		return task.Parent{}, false, err
	}
	p, err := s.tasks.repo.Get(id)
	if err != nil {
		return p, false, err
	}
	legacyRecovery := task.Historical(p) && p.Legacy.NeedsReconciliation
	if p.Deleted || p.Purged || (expected != nil && p.Generation != *expected) ||
		p.Status == "RESUMING" || p.Status == "RUNNING" || p.Status == "LIST_DONE" || (p.Status == "COMPLETED" && !legacyRecovery) {
		return s.tasks.repo.RequestResume(id, expected)
	}
	if err = s.checkTaskEnrollments(p); err != nil {
		return p, false, err
	}
	if legacyRecovery {
		resolved, err := s.resolveLegacySource(ctx, p)
		if err != nil {
			return p, false, err
		}
		return s.tasks.repo.RequestLegacyRecovery(id, resolved, expected)
	}
	return s.tasks.repo.RequestResume(id, expected)
}

func (s *Server) changeTaskBandwidth(ctx context.Context, id int64, mbps float64) (task.Parent, error) {
	return s.changeTaskLimits(ctx, id, &mbps, nil, false, nil)
}
func (s *Server) changeTaskLimits(ctx context.Context, id int64, mbps *float64, limits *execution.RequestLimits, replaceRequests bool, patch *task.RequestLimitsPatch) (p task.Parent, err error) {
	// Serialize persistence and delivery with task lifecycle operations. A late
	// delivery must not restore limits from before a concurrent edit or stop.
	err = s.tasks.exclusive(ctx, id, func() error {
		var updateErr error
		p, updateErr = s.tasks.repo.UpdateLimits(id, mbps, limits, replaceRequests, patch)
		if updateErr != nil {
			return updateErr
		}
		// The limits are saved. The connected nodes receive them now, each
		// within five seconds; a node that is not connected, or does not
		// answer in time, receives them from the step that prepares it. The
		// caller reports each node, so a missed delivery is not an error:
		// waiting thirty seconds for each offline node held this task's
		// runtime slot and failed a change that had been saved.
		available, err := s.connectedTaskNodes(p)
		if err != nil {
			return nil
		}
		s.tasks.deliverShares(ctx, p, available)
		return nil
	})
	return
}

// connectedTaskNodes reports which of p's active nodes are connected in the
// enrollment the task uses.
func (s *Server) connectedTaskNodes(p task.Parent) (map[string]bool, error) {
	members, err := s.onlineAgents()
	if err != nil {
		return nil, err
	}
	enrollments := make(map[string]string, len(members))
	for _, member := range members {
		enrollments[member.ID] = member.EnrollmentID
	}
	available := map[string]bool{}
	for _, node := range p.ActiveNodes() {
		if enrollment, ok := enrollments[node.ID]; ok && enrollment == node.EnrollmentID {
			available[node.ID] = true
		}
	}
	return available, nil
}

// parentPolicy is the policy every sender delivers to the index-th active
// node: the node's dynamic share, or the equal split of an older task.
func parentPolicy(p task.Parent, index int) ratelimit.ParentLimit {
	return p.NodePolicy(index)
}
func (t *taskRuntime) policies(ctx context.Context, p task.Parent) error {
	// Offline members keep their reserved share until their old attempts are fenced.
	var problems []error
	var displays nodeDisplaySet
	for i, node := range p.ActiveNodes() {
		err := t.deliverPolicy(ctx, p, i, node)
		if err != nil {
			if len(problems) == 0 {
				displays = t.server.nodeDisplaySnapshot()
			}
			problems = append(problems, fmt.Errorf("Agent %s bandwidth: %w", displays.lookup(node.ID, node.Address).DisplayLabel, err))
		}
	}
	return errors.Join(problems...)
}

// Stop every execution member even when the scanner or another member is offline.
// A missing acknowledgement keeps the durable parent in STOPPING for reconciliation.
func (t *taskRuntime) stopMembers(ctx context.Context, p task.Parent) error {
	t.mu.Lock()
	delete(t.sharedProofs, p.ID)
	t.mu.Unlock()
	displays := t.server.nodeDisplaySnapshot()
	var workers sync.WaitGroup
	results := make(chan error, len(p.Spec.Nodes)+1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if p.Listening() {
			return
		}
		stopped, err := t.nodeLeaseStopped(p, p.ScannerNode())
		if err != nil {
			results <- err
			return
		}
		if stopped {
			return
		}
		err = t.server.agentCall(callCtx, nodeSession(p.ScannerNode()), "scan_stop", true, agentservice.ScanRequest{ParentID: p.ID, Generation: p.Generation, Epoch: p.ScannerEpoch()}, nil)
		if err != nil {
			results <- fmt.Errorf("scanner stop: %w", err)
		}
	}()
	for i, node := range p.ActiveNodes() {
		workers.Add(1)
		go func() {
			defer workers.Done()
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			stopped, err := t.nodeLeaseStopped(p, node)
			if err != nil {
				results <- err
				return
			}
			if stopped {
				return
			}
			err = t.server.agentCall(callCtx, nodeSession(node), "parent_stop", true, agentservice.ParentRequest{ParentID: p.ID, Generation: p.Generation}, nil)
			if err != nil {
				results <- fmt.Errorf("Agent %s stop: %w", displays.lookup(node.ID, node.Address).DisplayLabel, err)
				return
			}
			err = t.deliverPolicy(callCtx, p, i, node)
			if err != nil {
				results <- fmt.Errorf("Agent %s stopped budget: %w", displays.lookup(node.ID, node.Address).DisplayLabel, err)
			}
		}()
	}
	workers.Wait()
	close(results)
	var problems []error
	for err := range results {
		problems = append(problems, err)
	}
	return t.stopControlProblem(p, errors.Join(problems...))
}
func (t *taskRuntime) scanSpec(p task.Parent) discovery.Spec {
	spec := discovery.Spec{Filters: p.Spec.Filters, OwnerEpoch: p.NodeEpoch(p.ScannerNode().ID), InventoryID: p.Spec.InventoryID, ParentID: p.ID, Generation: p.Generation, Epoch: p.ScannerEpoch(), Source: p.Spec.Source, Prefix: p.Spec.Prefix, SingleKey: p.Spec.ObjectKey, StartKey: p.Spec.StartKey, EndKey: p.Spec.EndKey}
	// Recovery retains the source prefix/single key only for destination
	// naming. Discovery is always restricted to the sealed inventory.
	if p.Spec.RecoveryOf != 0 {
		spec.Prefix, spec.SingleKey = "", ""
	}
	if p.Legacy != nil && p.Legacy.RecoveryStarted {
		spec.LegacyManifestID = p.Legacy.MigrationID
	}
	if spec.Source.Kind == "LOCAL" {
		spec.Source.Root = p.ScannerNode().LocalRoot
	}
	if p.Spec.ModifiedFrom != nil {
		spec.ModifiedFrom = *p.Spec.ModifiedFrom
	}
	if p.Spec.ModifiedUntil != nil {
		spec.ModifiedUntil = *p.Spec.ModifiedUntil
	}
	return spec
}

// memberProblem is why an active node could not be prepared in a step.
type memberProblem struct {
	// err is the task's runtime problem, which names the node.
	err error
	// updating marks a node being updated, whose work is never taken over.
	updating bool
	// answered marks an Agent that replied with an error: it is connected
	// and keeps renewing its lease, so its lease does not expire.
	answered bool
}

// joinMemberProblems joins the problems in the order of the active nodes.
func joinMemberProblems(p task.Parent, problems map[string]memberProblem) error {
	var errs []error
	for _, node := range p.ActiveNodes() {
		if problem, ok := problems[node.ID]; ok {
			errs = append(errs, problem.err)
		}
	}
	return errors.Join(errs...)
}

// Prepare peers independently: one unavailable Agent must not consume the
// entire reconciliation deadline before healthy peers can report or accept work.
func (t *taskRuntime) prepareMembers(ctx context.Context, p task.Parent, snapshot storageconfig.Snapshot) (map[string]bool, error) {
	available, problems := t.prepareMemberProblems(ctx, p, snapshot)
	return available, joinMemberProblems(p, problems)
}

// A listener may have no work for hours and then receive a burst while a
// member reconnects. Skip the disconnected member for this turn only. Its
// assignments still belong to it until the existing lease fence is satisfied.
func (t *taskRuntime) syncDisconnected(p task.Parent, node task.Node) bool {
	return p.Status == "RUNNING" && p.Listening() && t.server.agents != nil &&
		t.server.agents.broker != nil && t.server.agents.broker.PollInterrupted(nodeSession(node))
}

func (t *taskRuntime) prepareMemberProblems(ctx context.Context, p task.Parent, snapshot storageconfig.Snapshot) (map[string]bool, map[string]memberProblem) {
	available := map[string]bool{}
	var mu sync.Mutex
	var workers sync.WaitGroup
	problems := map[string]memberProblem{}
	slots := make(chan struct{}, 8)
	displays := t.server.nodeDisplaySnapshot()
	for i, node := range p.ActiveNodes() {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if t.server.softwareUpdateBlocksNode(node.ID) {
				t.notePolicyDelivery(p, node.ID, errors.New("Agent update is in progress"))
				mu.Lock()
				problems[node.ID] = memberProblem{err: fmt.Errorf("Agent %s is updating; its assigned work remains on that node", displays.lookup(node.ID, node.Address).DisplayLabel), updating: true}
				mu.Unlock()
				return
			}
			if t.syncDisconnected(p, node) {
				t.notePolicyDelivery(p, node.ID, errAgentOffline)
				mu.Lock()
				problems[node.ID] = memberProblem{err: fmt.Errorf("Agent %s is unavailable; its assigned work remains on that node: %w", displays.lookup(node.ID, node.Address).DisplayLabel, errAgentOffline)}
				mu.Unlock()
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			err := t.server.syncStorage(callCtx, cluster.Member{ID: node.ID, EnrollmentID: node.EnrollmentID}, snapshot)
			if err == nil {
				// The bandwidth result is recorded on its own: a later local
				// preparation failure must not lose this acknowledgement.
				err = t.deliverPolicy(callCtx, p, i, node)
				if staleLimit(err) {
					err = t.redeliverStale(callCtx, p, node, err)
				}
			}
			if err == nil && p.Spec.Destination.Kind == "LOCAL" {
				err = t.server.agentCall(callCtx, nodeSession(node), "local_prepare", true, agentservice.PathRequest{Path: node.LocalRoot}, nil)
			}
			t.notePolicyDelivery(p, node.ID, err)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				problems[node.ID] = memberProblem{err: fmt.Errorf("Agent %s is unavailable; its assigned work remains on that node: %w", displays.lookup(node.ID, node.Address).DisplayLabel, err), answered: !agentSilent(err)}
			} else {
				available[node.ID] = true
			}
		}()
	}
	workers.Wait()
	return available, problems
}

// failoverProblems explains why active nodes of a task with lease fencing,
// prepared in this step, cannot work. Only a node that stopped answering
// waits for its lease to expire, after which another node takes over its
// work. A node that answered with an error keeps renewing its lease in the
// background, so its lease does not expire and its work stays on it until
// the cause is fixed; its cause is reported. A node being updated, by the
// online updater or by an installer that asked the Master to hold its tasks,
// is never taken over meanwhile.
func (t *taskRuntime) failoverProblems(p task.Parent, available, prepared map[string]bool, problems map[string]memberProblem) error {
	var errs []error
	var waiting []string
	displays := t.server.nodeDisplaySnapshot()
	for _, node := range p.ActiveNodes() {
		if available[node.ID] || !prepared[node.ID] || plannedLeaving(p, node.ID) {
			continue
		}
		label := displays.lookup(node.ID, node.Address).DisplayLabel
		problem := problems[node.ID]
		maintained, err := t.server.agentUnderMaintenance(node.ID)
		switch {
		case problem.updating || err == nil && maintained:
			errs = append(errs, fmt.Errorf("Agent %s is updating; its assigned work remains on that node", label))
		case problem.answered:
			errs = append(errs, problem.err)
		default:
			waiting = append(waiting, label)
		}
	}
	if len(waiting) > 0 {
		errs = append(errs, fmt.Errorf("Waiting for the execution lease of unavailable node %s to expire", strings.Join(waiting, ", ")))
	}
	return errors.Join(errs...)
}

func (t *taskRuntime) step(ctx context.Context, id int64) (resultErr error) {
	p, err := t.repo.Get(id)
	if err != nil {
		return err
	}
	if p.Deleted || task.Ended(p.Status) {
		t.forgetStopObservation(p.ID)
		t.forgetPolicyDeliveries(p.ID)
		return nil
	}
	// A previous step may have committed every child result but failed a
	// subsequent RPC. Finalizing the recorded run needs no new Agent work.
	// Continuous tasks still go through the transition to listening below.
	if p.Sync == nil && p.ScanComplete && p.ReadyToFinish() {
		_, err = t.finishIfReady(p.ID, p.Generation)
		return err
	}
	// A listening task does not poll storage or Agents. The ordinary lease
	// loop continues fencing ownership. Node changes still run immediately.
	if t.idleSync(p) {
		return nil
	}
	if p.Status == "RESUMING" && (p.ActiveTime == nil || (p.ResumeAfter == nil && p.Scheduling == nil)) {
		p, err = t.repo.Resume(p.ID)
		if err != nil {
			return err
		}
	}
	if p.Status == "RESUMING" && p.ResumeAfter != nil {
		ready := false
		for pages := 0; pages < 16 && !ready; pages++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			ready, err = t.repo.PrepareResume(p.ID, p.Generation)
			if err != nil {
				return err
			}
		}
		if !ready {
			return nil
		}
		p, err = t.repo.Get(id)
		if err != nil {
			return err
		}
	}
	s := t.server
	scanner := nodeSession(p.ScannerNode())
	control := agentservice.ParentRequest{ParentID: p.ID, Generation: p.Generation, RetryFailed: true, InventorySource: p.Spec.InventoryID != ""}
	scanControl := agentservice.ScanRequest{ParentID: p.ID, Generation: p.Generation, Epoch: p.ScannerEpoch()}
	if p.Status == "STOPPING" {
		// Agents keep draining until the stop is observed, so keep live bytes
		// fresh meanwhile. A stopped parent is no longer live; skip that RPC.
		stopped := false
		defer func() {
			if !stopped {
				t.sampleRates(ctx, p)
			}
		}()
		if err := t.stopMembers(ctx, p); err != nil {
			return err
		}
		ready, err := t.observeStopped(ctx, p)
		if err != nil || !ready {
			return err
		}
		if err := t.repo.Stopped(p.ID, p.Generation); err != nil {
			return err
		}
		stopped = true
		t.forgetStopObservation(p.ID)
		return nil
	}
	// A completed run has already frozen its final chart. A later RPC
	// cannot contribute another live sample to that window.
	ended := false
	defer func(sample task.Parent) {
		if !ended {
			t.sampleRates(ctx, sample)
		}
	}(p)
	t.takeNoRoom(p.ID)
	defer t.takeNoRoom(p.ID)
	snapshot, err := storageconfig.NewMaster(s.store).Snapshot()
	if err != nil {
		return err
	}
	available, problems := t.prepareMemberProblems(ctx, p, snapshot)
	memberErr := joinMemberProblems(p, problems)
	// Members admitted later in this step (a joining or returning node) are
	// prepared by the next step; they are not unavailable.
	prepared := map[string]bool{}
	for _, node := range p.ActiveNodes() {
		prepared[node.ID] = true
	}
	// Divide the limits by demand before anything below can end the step.
	p = t.reallocateShares(ctx, p, available)
	p, err = t.reconcileFailover(ctx, p, available)
	if err != nil {
		return err
	}
	p, membershipErr := t.reconcileMembership(ctx, p, available)
	if err := t.rebalanceQueued(ctx, p, available); err != nil {
		memberErr = errors.Join(memberErr, err)
	}
	p, err = t.repo.Get(p.ID)
	if err != nil {
		return err
	}
	scanner = nodeSession(p.ScannerNode())
	scanControl.Epoch = p.ScannerEpoch()
	if p.Failover != nil && p.Failover.Enabled {
		// Retired peers are no longer required for progress or control ACKs.
		// A node the user is removing leaves through the same lease fence when
		// it is offline; the node view reports that wait as removal progress.
		memberErr = t.failoverProblems(p, available, prepared, problems)
	}
	defer func() { resultErr = errors.Join(memberErr, membershipErr, resultErr) }()
	// A node that refused a child task for lack of room waits, which the
	// step says unless the task has ended.
	defer func() {
		if !ended {
			memberErr = errors.Join(memberErr, t.noRoomProblems(p, t.takeNoRoom(p.ID)))
		}
	}()
	// Observations do not require the scanner. Preserve healthy peers' progress
	// even when the original scanner is down or a shared-mount check must wait.
	scannerPrepared := available[p.ScannerNode().ID]
	if p.Status == "RUNNING" {
		if err := t.observeAvailable(ctx, p, observationsFor(t.observeWindows(p, available)), available); err != nil {
			memberErr = errors.Join(memberErr, err)
		}
	}
	if p.Failover != nil && p.Failover.ScannerSeeding {
		ready, seedErr := t.seedTakeoverScanner(ctx, p)
		if seedErr != nil {
			return seedErr
		}
		if !ready {
			return nil
		}
		p, err = t.repo.Get(p.ID)
		if err != nil {
			return err
		}
	}
	if !available[p.ScannerNode().ID] && !p.Listening() {
		// A completed persisted manifest and confirmed child outcomes are
		// sufficient to finish; the scanner need not reconnect just to repeat them.
		finished, err := t.finishIfReady(p.ID, p.Generation)
		if err != nil {
			return err
		}
		if finished {
			memberErr, ended = nil, true
			return nil
		}
		if removedScannerDone(p) {
			return nil
		}
		if scannerPrepared && scanner == nodeSession(p.ScannerNode()) && !s.agents.broker.PollInterrupted(scanner) {
			// A failed child observation takes this node out of placement
			// for the step. Keep the actual error in memberErr. The node
			// passed preparation and a read failure alone is no disconnect.
			return nil
		}
		if plannedScannerHandoff(p) && !t.waitsForScanUpgrade(p) {
			// The scan moves once the leaving scanner is fenced; the node view
			// shows this as a scan handoff, not as a reconnect wait.
			return nil
		}
		problem := problems[p.ScannerNode().ID]
		// A node that answered with an error or is being updated is not
		// disconnected; its own problem says why it cannot work.
		return t.scannerWait(p, problem.updating || problem.answered)
	}
	if p.Status == "RESUMING" && len(available) != len(p.ActiveNodes()) {
		return errors.New("Waiting for all task nodes to acknowledge recovery")
	}
	if ready, err := t.syncInventory(ctx, p); err != nil {
		return err
	} else if !ready {
		return nil
	}
	proofParent := p
	proofParent.Spec.Nodes = nil
	for _, node := range p.ActiveNodes() {
		if available[node.ID] {
			proofParent.Spec.Nodes = append(proofParent.Spec.Nodes, node)
		}
	}
	if p.Failover != nil && p.Failover.Enabled {
		if err := t.verifyTaskStorage(ctx, p, proofParent.Spec.Nodes, false); err != nil {
			return err
		}
	} else if err := t.ensureSharedSource(ctx, proofParent); err != nil {
		return err
	}
	if p.Status == "RESUMING" {
		for _, node := range p.ActiveNodes() {
			err := s.agentCall(ctx, nodeSession(node), "parent_resume", true, control, nil)
			if agentStatus(err, 404) {
				old := control
				old.Generation--
				if err = s.agentCall(ctx, nodeSession(node), "parent_stop", true, old, nil); err == nil {
					err = s.agentCall(ctx, nodeSession(node), "parent_resume", true, control, nil)
				}
			}
			if err != nil {
				return err
			}
		}
		if !p.Listening() {
			err := s.agentCall(ctx, scanner, "scan_resume", true, scanControl, nil)
			if agentStatus(err, 404) {
				err = s.agentCall(ctx, scanner, "scan_start", true, t.scanSpec(p), nil)
			}
			if err != nil {
				return err
			}
		}
		if err := t.repo.Resumed(p.ID, p.Generation); err != nil {
			return err
		}
		p.Status = "RUNNING"
		if err := t.observeAvailable(ctx, p, observationsFor(t.observeWindows(p, available)), available); err != nil {
			memberErr = errors.Join(memberErr, err)
		}
	}
	if p.Listening() {
		// Observing the previous page can release blocked destinations and
		// free assignment slots. Use those fresh counters in this step.
		p, err = t.repo.Get(id)
		if err != nil {
			return err
		}
		if p.Status != "RUNNING" || !p.SyncDue(t.now()) {
			return nil
		}
		return t.probeChanges(ctx, p, available)
	}
	var reply agentservice.ScanReply
	err = s.agentCall(ctx, scanner, "scan_start", true, t.scanSpec(p), &reply)
	t.recordScan(p, reply, err)
	if err != nil {
		return err
	}
	scan := reply.State
	if err := t.repo.ScanProgressForScanner(p.ID, p.Generation, p.ScannerEpoch(), scan.TotalObjects, scan.TotalBytes, int(scan.LastBatch), scan.ScanComplete, scan.Error, scan.TransferCheckpoint); err != nil {
		return err
	}
	p, err = t.repo.Get(p.ID)
	if err != nil {
		return err
	}
	if err := t.reconcileScanAck(ctx, p, scan); err != nil {
		return err
	}
	// Keep a bounded amount of queued work in front of Agents. The scanner may
	// continue writing its manifest on disk while execution applies backpressure.
	if plan := t.planDispatch(p, available, false); plan.capacity == 0 && !scanFinished(p) {
		// Nodes whose reserve or bound leaves the task no room say so.
		for _, node := range plan.waiting {
			t.noteNoRoom(p.ID, node)
		}
	} else if plan.capacity > 0 {
		if err := t.dispatchPages(ctx, p, scanControl, available); err != nil {
			return err
		}
		// Work placed on a node whose share was released raises it now,
		// not one step later.
		if current, err := t.repo.Get(p.ID); err == nil && t.releasedNowBusy(current) {
			t.reallocateWoken(ctx, current, available)
		}
	}
	finished, err := t.finishIfReady(p.ID, p.Generation)
	if finished {
		memberErr, ended = nil, true
	}
	return err
}

// Read a small dispatch page, persist its assignments together, then deliver.
// The existing outstanding reconciliation retries any undelivered assignments.
func (t *taskRuntime) dispatch(ctx context.Context, p task.Parent, control agentservice.ScanRequest) error {
	return t.dispatchAvailable(ctx, p, control, nil)
}

func (t *taskRuntime) dispatchAvailable(ctx context.Context, p task.Parent, control agentservice.ScanRequest, available map[string]bool) error {
	_, err := t.dispatchPage(ctx, p, control, available)
	return err
}

// dispatchPages sends up to one page per 64 of the task's windows in a step
// (dispatchPagesFor), each acknowledged to the scanner on its own. It stops
// once the room is taken, the scanner has no batch ready, a page fails or
// the step has less than dispatchTimeFloor left.
func (t *taskRuntime) dispatchPages(ctx context.Context, p task.Parent, control agentservice.ScanRequest, available map[string]bool) error {
	pages := dispatchPagesFor(t.dispatchWindows(p, available))
	for page := 0; page < pages; page++ {
		if page > 0 {
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < dispatchTimeFloor {
				return nil
			}
			current, err := t.repo.Get(p.ID)
			if err != nil {
				return err
			}
			p = current
		}
		sent, err := t.dispatchPage(ctx, p, control, available)
		if err != nil || sent == 0 {
			return err
		}
	}
	return nil
}

// dispatchPage reads one page of up to 16 batches within the task's room,
// assigns, delivers and acknowledges them, and reports how many it sent.
func (t *taskRuntime) dispatchPage(ctx context.Context, p task.Parent, control agentservice.ScanRequest, available map[string]bool) (int, error) {
	scanner := nodeSession(p.ScannerNode())
	control.Number = int64(p.DispatchedThrough)
	plan := t.planDispatch(p, available, true)
	defer t.dropUnsent(plan)
	limit := min(16, plan.capacity)
	if limit <= 0 {
		return 0, nil
	}
	if p.DispatchedThrough == 0 {
		limit = 1 // Start the first transfer without collecting the rest of a page.
	}
	batches, collectionErr := t.collectBatches(ctx, p, control, limit)
	if len(batches) > 0 {
		control.Number = int64(batches[len(batches)-1].Number)
	}
	if collectionErr == nil {
		collectionErr = ctx.Err()
	}
	if len(batches) == 0 {
		return 0, collectionErr
	}
	// Retain the validated prefix even when a slow or unavailable scanner ends
	// this collection. Otherwise every retry could reread the same prefix and
	// never dispatch it. AssignPage still fences stopped/newer generations.
	var children []task.Child
	var err error
	if available == nil {
		available = map[string]bool{}
		for _, node := range p.ActiveNodes() {
			available[node.ID] = true
		}
	}
	children, err = t.repo.AssignPageWithin(p.ID, p.Generation, p.ScannerEpoch(), batches, available, plan.room)
	if err != nil {
		return 0, errors.Join(collectionErr, err)
	}
	if collectionErr != nil {
		return 0, collectionErr
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	// A node without room keeps its children assigned; observation sends
	// them once it has room, so the page is still acknowledged.
	if err := t.deliverPromised(ctx, p, children, promisesOf(plan, children)); err != nil {
		return 0, err
	}
	var acknowledged discovery.State
	if err := t.server.agentCall(ctx, scanner, "scan_ack", true, control, &acknowledged); err != nil {
		return 0, err
	}
	return len(batches), t.releaseScanPrefix(ctx, p, acknowledged)
}

func pendingDispatchCapacity(p task.Parent) int {
	// Counters cover the entire task; a 256-row query cannot enforce this
	// bound once five or more nodes have outstanding assignments.
	return max(0, 64*len(p.ActiveNodes())-(p.ChildCount-p.FinishedChildren))
}

func (t *taskRuntime) observe(ctx context.Context, p task.Parent, limit int) (err error) {
	return t.observeAvailable(ctx, p, limit, nil)
}

func (t *taskRuntime) observeAvailable(ctx context.Context, p task.Parent, limit int, available map[string]bool) (err error) {
	t.mu.Lock()
	after := t.observeAfter[p.ID]
	t.mu.Unlock()
	if p.Listening() && p.ChildCount-p.FinishedChildren <= limit {
		after = 0
	}
	children, err := t.repo.Outstanding(p.ID, after, limit)
	if err == nil && len(children) == 0 && after > 0 {
		children, err = t.repo.Outstanding(p.ID, 0, limit)
	}
	if err != nil {
		return err
	}
	if len(children) == 0 {
		return nil
	}
	// Advance the whole bounded page, including unavailable peers. A slow
	// member must not keep the next reconciliation at the same prefix.
	t.mu.Lock()
	if t.observeAfter == nil {
		t.observeAfter = map[int64]int{}
	}
	t.observeAfter[p.ID] = children[len(children)-1].Job.Number
	t.mu.Unlock()
	groups := groupChildrenByNode(children)
	observed := make([][]task.Observation, len(groups))
	unavailable := make([]bool, len(groups))
	err = parallelChildNodes(ctx, groups, func(index int, children []task.Child) error {
		if available != nil && !available[children[0].Node.ID] {
			return nil
		}
		var nodeErr error
		observed[index], nodeErr = t.observeNode(ctx, p, children, available != nil)
		unavailable[index] = nodeErr != nil
		return nodeErr
	})
	observations := make([]task.Observation, 0, len(children))
	for index, group := range groups {
		observations = append(observations, observed[index]...)
		if available != nil && unavailable[index] {
			delete(available, group[0].Node.ID)
		}
	}
	// Persist healthy peers' reports even when a different peer times out.
	err = errors.Join(err, t.repo.ObserveBatch(p.ID, p.Generation, observations))
	return err
}

func (s *Server) checkTaskEnrollments(p task.Parent) error {
	members, err := s.agents.registry.Members()
	if err != nil {
		return err
	}
	enrolled := map[string]string{}
	for _, m := range members {
		enrolled[m.ID] = m.EnrollmentID
	}
	for _, node := range p.ActiveNodes() {
		if enrolled[node.ID] != node.EnrollmentID {
			name := s.nodeDisplaySnapshot().lookup(node.ID, node.Address).DisplayLabel
			return fmt.Errorf("Agent %s has been removed or re-enrolled; the original task cannot resume on that identity", name)
		}
	}
	return nil
}
