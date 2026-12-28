package execution

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type activeAttempt struct {
	parentID   int64
	generation uint64
	// cancel ends the attempt with a cause (see transferstore.ErrInterrupted).
	cancel         context.CancelCauseFunc
	done           chan struct{}
	objects        int
	objectsChanged chan struct{}
	// Only copies spend a turn. A yield stops the producer, never
	// verification, transfers or confirmations already in progress.
	unissued  int
	turnLeft  int
	preparing bool
	yieldTo   int64
	progress  *attemptProgress
	local     localPaths
	// probe marks the one attempt a probing task runs (see backoff.go).
	probe bool
}

// Engine owns task lifetimes, independently of the short-lived RPC contexts
// passed to Accept and Start. One Engine may own a given Agent database at a time.
type Engine struct {
	repo                      *Repository
	factory                   StoreFactory
	opts                      Options
	ctx                       context.Context
	cancel                    context.CancelCauseFunc
	changed                   chan struct{}
	mu                        sync.Mutex
	finalize                  finalizationQueue
	transferQueue             list.List
	transferShares            map[int64]transferShare
	transferTurn              uint64
	adaptive                  adaptiveState
	sourceBytes               atomic.Int64
	transferBytes, localBytes atomic.Int64
	bufferWaiters             atomic.Int64
	adaptiveDone              chan struct{}
	active                    map[string]*activeAttempt
	lifetimes                 sync.Map // child ID -> activeAttempt; cancellation never waits for DB admission.
	closed                    bool
	cleanupWake               chan struct{}
	cleanupDone               chan struct{}
	// Mirrors of admission state for IdleObjectSlots, which storage consults
	// per borrowed part and must never wait behind e.mu.
	objectSlots, activeObjects atomic.Int64
	// running counts the attempts in active per parent. holds and
	// parentHolds space out children and tasks that keep failing without
	// progress (see backoff.go). All three are guarded by mu.
	running     map[int64]int
	holds       map[string]*childHold
	parentHolds map[int64]*parentHold
}

func (e *Engine) Concurrency() (active, capacity int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.active), e.opts.MaxConcurrentJobs
}

// RunningByParent counts the attempts each parent task runs on this node.
func (e *Engine) RunningByParent() map[int64]int {
	e.mu.Lock()
	defer e.mu.Unlock()
	counts := make(map[int64]int, len(e.running))
	for parent, running := range e.running {
		counts[parent] = running
	}
	return counts
}

// CapacityChanged closes when an attempt exits or the concurrency limit changes.
// Schedulers take the channel before checking capacity to avoid losing a wakeup.
func (e *Engine) CapacityChanged() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.changed
}

func NewEngine(repo *Repository, factory StoreFactory, opts Options) (*Engine, error) {
	if repo == nil || factory == nil {
		return nil, errors.New("repository and storage factory are required")
	}
	if opts.MaxConcurrentJobs == 0 {
		opts.MaxConcurrentJobs = DefaultChildConcurrency
	}
	if opts.WorkersPerJob == 0 {
		opts.WorkersPerJob = DefaultObjectConcurrency
	}
	if opts.QueueSize == 0 {
		opts.QueueSize = 16
	}
	if opts.CommitBatchSize == 0 {
		opts.CommitBatchSize = 128
	}
	if opts.CommitInterval == 0 {
		opts.CommitInterval = time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.OpenObjectBudget < 0 || opts.FinalizationConcurrency < 0 || opts.FinalizationConcurrency > MaxFinalizationConcurrency || opts.MaxConcurrentJobs < 1 || opts.MaxConcurrentJobs > 1024 || opts.WorkersPerJob < 1 || opts.WorkersPerJob > 128 || opts.QueueSize < 1 || opts.QueueSize > 128 || opts.CommitBatchSize < 1 || opts.CommitBatchSize > 128 || opts.CommitInterval < time.Millisecond {
		return nil, errors.New("invalid execution bounds")
	}
	if err := repo.recoverRunning(context.Background()); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	e := &Engine{repo: repo, factory: factory, opts: opts, ctx: ctx, cancel: cancel, changed: make(chan struct{}), active: make(map[string]*activeAttempt), cleanupWake: make(chan struct{}, 1), cleanupDone: make(chan struct{}), running: map[int64]int{}, holds: map[string]*childHold{}, parentHolds: map[int64]*parentHold{}}
	e.resetAdmissionLocked()
	go e.cleanupLoop()
	return e, nil
}

func (e *Engine) Accept(ctx context.Context, job Job, inventorySource ...bool) (Record, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Record{}, ErrClosed
	}
	if _, err := e.jobContext(job); err != nil {
		return Record{}, err
	}
	return e.repo.Accept(ctx, job, inventorySource...)
}
func (e *Engine) Get(ctx context.Context, child string) (Record, error) {
	return e.repo.Get(ctx, child)
}
func (e *Engine) Seal(ctx context.Context, child string, generation uint64) (Record, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Record{}, ErrClosed
	}
	return e.repo.Seal(ctx, child, generation)
}

// Start returns after an execution slot and the durable attempt have been
// acquired. A full slot pool applies backpressure, without deleting the ACKed job.
func (e *Engine) Start(ctx context.Context, child string, generation uint64) error {
	return e.start(ctx, child, generation, false, false, false, false)
}

// TryStart admits waiting work without waiting behind occupied execution slots.
// Schedulers use it while holding short admission fences, such as an upgrade.
func (e *Engine) TryStart(ctx context.Context, child string, generation uint64) error {
	return e.start(ctx, child, generation, false, false, false, true)
}

// Resume waits for any cancelled old attempt to exit. It rechecks completed
// object ledger entries against the target before granting them progress credit.
func (e *Engine) Resume(ctx context.Context, child string, generation uint64, retryFailed bool) error {
	return e.start(ctx, child, generation, true, retryFailed, false, false)
}

// TryRecover only admits an interrupted job when a normal execution slot is
// free. It never revives a stopped/finished job or waits behind other transfers.
// A person asks for it, so it does not wait out the child's hold after
// failures without progress, and it clears that hold (see backoff.go).
func (e *Engine) TryRecover(ctx context.Context, child string, generation uint64) error {
	err := e.start(ctx, child, generation, true, false, true, true)
	if err == nil {
		e.mu.Lock()
		delete(e.holds, child)
		e.mu.Unlock()
	}
	return err
}

func (e *Engine) start(ctx context.Context, child string, generation uint64, resume, retryFailed, recoverOnly, nonblocking bool) error {
	for {
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			return ErrClosed
		}
		if err := ctx.Err(); err != nil {
			e.mu.Unlock()
			return err
		}
		if old := e.active[child]; old != nil {
			if old.generation != generation {
				e.mu.Unlock()
				return ErrGeneration
			}
			record, err := e.repo.Get(ctx, child)
			e.mu.Unlock()
			if err != nil {
				return err
			}
			if record.Status == Running {
				return nil
			}
			if !resume {
				return ErrRunning
			}
			if nonblocking {
				return ErrCapacity
			}
			if err := wait(ctx, old.done); err != nil {
				return err
			}
			continue
		}
		if len(e.active) < e.opts.MaxConcurrentJobs {
			break // Hold the lock through the durable start and slot reservation.
		}
		changed := e.changed
		e.mu.Unlock()
		if nonblocking {
			return ErrCapacity
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		case <-e.ctx.Done():
			return ErrClosed
		}
	}
	defer e.mu.Unlock()
	current, err := e.repo.Get(ctx, child)
	if err != nil {
		return err
	}
	if current.ReleasedAssignment != nil {
		return ErrAssignment
	}
	if current.Job.Generation != generation && !(resume && current.Job.Generation < generation) {
		return ErrGeneration
	}
	if recoverOnly && current.Status != Recoverable {
		return ErrNotRecoverable
	}
	if terminal(current.Status) && !resume {
		if current.Status == Deleted {
			return ErrDeleted
		}
		return nil
	}
	admission := current.Job
	admission.Generation = generation
	parentCtx, err := e.jobContext(admission)
	if err != nil {
		return err
	}
	record, err := e.repo.begin(ctx, child, generation, resume, retryFailed)
	if err != nil {
		return err
	}
	e.launch(record, parentCtx)
	return nil
}

// TryStartChild starts a scheduler's ready child without waiting: a
// recoverable child as TryRecover does, any other as TryStart does. It reads
// the child's record once, in the transaction that begins the attempt.
// started reports that this call began an attempt. busy reports that the
// child's previous attempt has not left the engine yet, though it may have
// recorded its outcome already: the child can start once that attempt exits,
// which CapacityChanged announces. ErrCapacity means every run slot is taken.
// A child that runs already, or has finished, is neither started nor busy.
func (e *Engine) TryStartChild(ctx context.Context, child string, generation uint64, recoverable bool) (started, busy bool, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return false, false, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	if e.active[child] != nil {
		record, err := e.repo.Get(ctx, child)
		if err != nil {
			return false, false, err
		}
		return false, record.Status != Running, nil
	}
	if len(e.active) >= e.opts.MaxConcurrentJobs {
		return false, false, ErrCapacity
	}
	var parentCtx context.Context
	record, err := e.repo.beginScheduled(ctx, child, generation, recoverable, func(job Job) (err error) {
		parentCtx, err = e.jobContext(job)
		return err
	})
	if errors.Is(err, errFinished) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	e.launch(record, parentCtx)
	return true, false, nil
}

// launch runs an attempt that begin has recorded. The caller holds e.mu.
func (e *Engine) launch(record Record, parentCtx context.Context) {
	child, generation := record.Job.ChildID, record.Job.Generation
	// The attempt ends with its lease, for the lease's reason.
	// The lease's callback uses cancelIO, never cancel, which is assigned
	// after the callback may already run.
	ioCtx, cancelIO := context.WithCancelCause(e.ctx)
	stopLease := context.AfterFunc(parentCtx, func() { cancelIO(context.Cause(parentCtx)) })
	if parentCtx.Err() != nil {
		cancelIO(context.Cause(parentCtx))
	}
	cancel := func(cause error) { stopLease(); cancelIO(cause) }
	attempt := &activeAttempt{parentID: record.Job.ParentID, generation: generation, cancel: cancel, done: make(chan struct{}), objectsChanged: make(chan struct{}), probe: e.probing(record.Job.ParentID)}
	attempt.beginTurn(record)
	attempt.local = pathsFor(record.Job)
	// Retain identifiers only, not the full manifest. Count the same
	// destination bytes as the chart, even across a mode change mid-file.
	job := Job{ParentID: record.Job.ParentID, Generation: record.Job.Generation, ChildID: record.Job.ChildID}
	count := e.opts.CountTransferred
	rate := func(n int64) {
		e.transferBytes.Add(n)
		if count != nil {
			count(job, n)
		}
	}
	attempt.progress = newAttemptProgress(ioCtx, record, rate)
	e.active[child] = attempt
	e.observeWorkloadLocked(attempt.local)
	e.running[attempt.parentID]++
	e.lifetimes.Store(child, attempt)
	go e.runAttempt(ioCtx, record, attempt)
}

// logf writes a service log line when the engine has a log.
func (e *Engine) logf(format string, args ...any) {
	if e.opts.Logf != nil {
		e.opts.Logf(format, args...)
	}
}

// childName is how operators see a child task: #<task>-<number>.
func childName(job Job) string {
	return fmt.Sprintf("task #%d-%d (child %s)", job.ParentID, job.Number, job.ChildID)
}

func (e *Engine) runAttempt(ctx context.Context, record Record, attempt *activeAttempt) {
	var runErr error
	var finalResults []ItemResult
	c := record.Counters
	e.logf("%s: attempt %d started: %d of %d objects to transfer (%d succeeded, %d skipped, %d failed before)", childName(record.Job), record.Attempt, c.Total-c.Succeeded-c.Skipped-c.Failed, c.Total, c.Succeeded, c.Skipped, c.Failed)
	defer func() {
		if recovered := recover(); recovered != nil {
			runErr = fmt.Errorf("execution panic: %v", recovered)
		}
		// This uses an independent context so graceful process shutdown records a
		// recoverable attempt. An explicit stop fence will reject the old attempt.
		// Cancelled from outside: a stop, a deletion, a lease change or
		// shutdown, not the attempt's own failure.
		interrupted := ctx.Err() != nil
		ended, finishErr := e.repo.finish(context.Background(), record.Job.ChildID, record.Job.Generation, record.Attempt, runErr, finalResults...)
		if runErr == errYield {
			runErr = nil
		}
		recorded := finishErr == nil
		completed := completedOnly(finalResults)
		if (errors.Is(finishErr, ErrStopped) || errors.Is(finishErr, ErrAttempt)) && len(completed) > 0 {
			// A stop fenced the attempt out after it completed these
			// objects, whether its cancel ended the attempt or the attempt
			// ended on its own first. They are at the destination: record
			// them before done closes, which the stop waits for.
			if stopped, err := e.repo.commitAfterStop(context.Background(), record.Job.ChildID, record.Job.Generation, record.Attempt, completed); err == nil {
				c := stopped.Counters
				e.logf("%s: attempt %d stopped; recorded %d objects it completed before the stop: %d succeeded, %d skipped, %d failed of %d objects", childName(record.Job), record.Attempt, len(completed), c.Succeeded, c.Skipped, c.Failed, c.Total)
				finishErr = nil
			}
		} else if finishErr == nil {
			c := ended.Counters
			line := fmt.Sprintf("%s: attempt %d ended %s: %d succeeded, %d skipped, %d failed of %d objects", childName(record.Job), record.Attempt, ended.Status, c.Succeeded, c.Skipped, c.Failed, c.Total)
			if runErr != nil {
				line += ": " + transferstore.LogText(runErr.Error())
			}
			e.logf("%s", line)
		}
		if finishErr != nil {
			e.logf("%s: attempt %d ended without recording its outcome: %s", childName(record.Job), record.Attempt, transferstore.LogText(finishErr.Error()))
		}
		if finishErr != nil && len(finalResults) > 0 {
			// A transient ledger failure must not turn a confirmed multipart
			// write into a skip on restart. A separate, fenced transaction may
			// retain its receipt, but never marks the interrupted job complete.
			// Resume still verifies each destination before completing the job.
			cause := fmt.Errorf("persist object results: %w", finishErr)
			if receipts := recoveryWrites(record.Job, finalResults); runErr == nil && len(receipts) > 0 {
				if saved, err := e.repo.finish(context.Background(), record.Job.ChildID, record.Job.Generation, record.Attempt, cause, receipts...); err == nil {
					ended, recorded = saved, true
				}
			}
			if !recorded {
				_, _ = e.repo.finish(context.Background(), record.Job.ChildID, record.Job.Generation, record.Attempt, cause)
			}
		}
		attempt.cancel(nil)
		if e.opts.BeforeExit != nil {
			e.opts.BeforeExit(record.Job)
		}
		e.lifetimes.Delete(record.Job.ChildID)
		e.mu.Lock()
		delete(e.active, record.Job.ChildID)
		if e.running[attempt.parentID]--; e.running[attempt.parentID] <= 0 {
			delete(e.running, attempt.parentID)
			delete(e.transferShares, attempt.parentID)
		}
		e.noteOutcome(attempt, record, ended, recorded, interrupted)
		e.wakeConcurrency()
		close(attempt.done)
		e.mu.Unlock()
	}()
	finalResults, runErr = e.run(ctx, record, attempt)
}

// QuiesceParent only interrupts live work, for cause: transferstore's
// ErrInterrupted when the same Agent may continue, ErrMoved when the work
// moves to another. The lease gate already prevents new attempts; ledgers
// settle as Recoverable and retain their committed results.
func (e *Engine) QuiesceParent(ctx context.Context, parentID int64, cause error) error {
	var pending []chan struct{}
	e.lifetimes.Range(func(_, value any) bool {
		a := value.(*activeAttempt)
		if a.parentID == parentID {
			a.cancel(cause)
			pending = append(pending, a.done)
		}
		return true
	})
	for _, done := range pending {
		if err := wait(ctx, done); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) Stop(ctx context.Context, child string, generation uint64) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	_, err := e.repo.stop(ctx, child, generation)
	if err != nil {
		e.mu.Unlock()
		return err
	}
	active := e.active[child]
	if active != nil {
		active.cancel(transferstore.ErrStopRequested)
	}
	e.mu.Unlock()
	if active != nil {
		return wait(ctx, active.done)
	}
	return nil
}
func (e *Engine) StopParent(ctx context.Context, parentID int64, generation uint64) error {
	return e.stopParent(ctx, parentID, generation, false)
}
func (e *Engine) DeleteParent(ctx context.Context, parentID int64, generation uint64) error {
	if err := e.RequestDeleteParent(ctx, parentID, generation); err != nil {
		return err
	}
	timer := time.NewTicker(20 * time.Millisecond)
	defer timer.Stop()
	for {
		progress, err := e.DeletionProgress(ctx, parentID, generation)
		if err != nil || progress.Done {
			return err
		}
		if progress.Error != "" {
			return errors.New(progress.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.ctx.Done():
			return ErrClosed
		case <-timer.C:
		}
	}
}
func (e *Engine) stopParent(ctx context.Context, parentID int64, generation uint64, deleted bool, fenceOnly ...bool) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	if err := e.repo.fenceParent(ctx, parentID, generation, deleted, fenceOnly...); err != nil {
		e.mu.Unlock()
		return err
	}
	e.forgetHolds(parentID)
	var pending []chan struct{}
	var stopErr error
	cause := transferstore.ErrStopRequested
	if deleted {
		cause = transferstore.ErrTaskDeleted
	} else if len(fenceOnly) > 0 && fenceOnly[0] {
		cause = transferstore.ErrInterrupted
	}
	for child, a := range e.active {
		if a.parentID == parentID {
			if len(fenceOnly) > 0 && fenceOnly[0] {
				// Recovery fences history lazily, but each live attempt must stop
				// its execution clock when it is canceled, before queueing again.
				_, err := e.repo.stop(ctx, child, generation)
				stopErr = errors.Join(stopErr, err)
			}
			a.cancel(cause)
			pending = append(pending, a.done)
		}
	}
	e.mu.Unlock()
	for _, done := range pending {
		if err := wait(ctx, done); err != nil {
			return err
		}
	}
	if stopErr != nil {
		return stopErr
	}
	if deleted {
		return e.repo.purgeDeleted(ctx, parentID, generation)
	}
	return nil
}

// ResumeParent advances the ownership generation after every old attempt exits.
// Child ledgers stay untouched until the Master readmits each unfinished child.
func (e *Engine) ResumeParent(ctx context.Context, parentID int64, newGeneration uint64, retryFailed bool, inventorySource ...bool) error {
	p, err := e.repo.Parent(ctx, parentID)
	if err != nil {
		return err
	}
	if p.Deleted {
		return ErrDeleted
	}
	if newGeneration == p.Generation && !p.Stopped {
		return nil
	}
	if newGeneration <= p.Generation {
		return ErrGeneration
	}
	if err := e.stopParent(ctx, parentID, p.Generation, false, true); err != nil {
		// A replay can race with the first acknowledgement after its fence was
		// advanced. It must acknowledge that same generation, not stop it again.
		if errors.Is(err, ErrGeneration) {
			current, readErr := e.repo.Parent(ctx, parentID)
			if readErr == nil && current.Generation == newGeneration && !current.Stopped && !current.Deleted {
				return nil
			}
		}
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	return e.repo.resumeParent(ctx, parentID, p.Generation, newGeneration, retryFailed, inventorySource...)
}

func (e *Engine) Wait(ctx context.Context, child string) (Record, error) {
	e.mu.Lock()
	a := e.active[child]
	e.mu.Unlock()
	if a != nil {
		if err := wait(ctx, a.done); err != nil {
			return Record{}, err
		}
	}
	return e.repo.Get(ctx, child)
}

// Close cancels and waits for all I/O. If ctx expires the Engine remains closed
// and a later Close can finish waiting; callers must not close the DB before then.
func (e *Engine) Close(ctx context.Context) error {
	e.mu.Lock()
	e.closed = true
	e.cancel(transferstore.ErrInterrupted)
	adaptiveDone := e.adaptiveDone
	pending := make([]chan struct{}, 0, len(e.active))
	for _, a := range e.active {
		pending = append(pending, a.done)
	}
	e.mu.Unlock()
	for _, done := range pending {
		if err := wait(ctx, done); err != nil {
			return err
		}
	}
	if adaptiveDone != nil {
		if err := wait(ctx, adaptiveDone); err != nil {
			return err
		}
	}
	return wait(ctx, e.cleanupDone)
}
func wait(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) run(parentCtx context.Context, record Record, attempt *activeAttempt) ([]ItemResult, error) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, target, err := e.factory.Open(ctx, record.Job)
	if source != nil {
		defer source.Close()
	}
	if target != nil {
		defer target.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("open storage: %w", err)
	}
	if source == nil || target == nil {
		return nil, errors.New("storage factory returned a nil handle")
	}
	invalid, err := e.verifyCompleted(ctx, record, attempt, target)
	if err != nil {
		return nil, err
	}
	if len(invalid) > 0 {
		record, err = e.repo.invalidate(ctx, record.Job.ChildID, record.Job.Generation, record.Attempt, invalid)
		if err != nil {
			return nil, fmt.Errorf("update recovery ledger: %w", err)
		}
	}
	attempt.progress.initialize(record.Counters.SucceededBytes, reportsProgress(target))
	pending := record.Counters.Total - record.Counters.Succeeded - record.Counters.Skipped - record.Counters.Failed
	e.mu.Lock()
	attempt.preparing = false
	if len(invalid) > 0 {
		// A write-only destination can invalidate every receipt on
		// every resume. Finish this repair without another handoff.
		attempt.unissued, attempt.yieldTo = 0, 0
	}
	e.mu.Unlock()
	results := make(chan ItemResult, e.opts.QueueSize)
	var failures atomic.Int64
	defer func() {
		if unlogged := failures.Load() - LoggedObjectFailures; unlogged > 0 {
			e.logf("%s: %d more object failures not logged; the task's exception records list them all", childName(record.Job), unlogged)
		}
	}()
	var yielded bool // The producer sets this before workers.Wait closes results.
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		for i, item := range record.Job.Items {
			if record.Results[i].Status != ItemPending {
				continue
			}
			if err := e.acquireObject(ctx, attempt); err != nil {
				yielded = err == errYield
				return
			}
			workers.Add(1)
			go func(item Item) {
				defer workers.Done()
				slot := objectSlot{engine: e, attempt: attempt}
				defer slot.release()
				if ctx.Err() != nil {
					return
				}
				result := e.copyResolvedItem(ctx, record, item, source, target, &slot)
				if ctx.Err() != nil {
					if keptOnInterrupt(ctx, result) {
						results <- result // Received until the channel closes.
					}
					return
				}
				if result.Status == ItemFailed && failures.Add(1) <= LoggedObjectFailures {
					e.logf("%s: object %q failed: %s", childName(record.Job), item.Source.Key, transferstore.LogText(result.Error))
				}
				select {
				case results <- result:
				case <-ctx.Done():
					if keptOnInterrupt(ctx, result) {
						results <- result
					}
				}
			}(item)
		}
	}()
	go func() { workers.Wait(); close(results) }()
	ticker := time.NewTicker(e.opts.CommitInterval)
	defer ticker.Stop()
	batch := make([]ItemResult, 0, e.opts.CommitBatchSize)
	var received int64
	var commitErr error
	fenced := false
	flush := func() {
		if len(batch) == 0 || commitErr != nil || fenced || ctx.Err() != nil {
			return
		}
		_, err := e.repo.commit(ctx, record.Job.ChildID, record.Job.Generation, record.Attempt, batch)
		switch {
		case err == nil:
			batch = batch[:0]
		case ctx.Err() != nil:
			// Cancelled meanwhile: the batch stays for the attempt's end.
		case errors.Is(err, ErrStopped) || errors.Is(err, ErrAttempt):
			// A stop fenced the attempt out and cancels it next. The batch
			// stays for the attempt's end, which records it after the stop.
			fenced = true
		default:
			commitErr = fmt.Errorf("persist object results: %w", err)
			cancel()
		}
	}
	for {
		select {
		case result, ok := <-results:
			if !ok {
				if commitErr != nil {
					return recoveryWrites(record.Job, batch), commitErr
				}
				if err := ctx.Err(); err != nil {
					if transferstore.Interrupted(ctx) {
						// The attempt's end records the objects it completed.
						return completedOnly(batch), err
					}
					return nil, err
				}
				if yielded {
					return batch, errYield
				}
				return batch, nil
			}
			batch = append(batch, result)
			if commitErr == nil {
				received++
				// Once all pending objects have returned, finish persists the
				// last batch with the job state instead of rewriting it twice.
				if len(batch) >= e.opts.CommitBatchSize && received < pending {
					flush()
				}
			}
		case <-ticker.C:
			flush()
		}
	}
}

// Only the changed-object policy depends on a write receipt when metadata
// is ambiguous. Preserve the retry behavior of skip and always-overwrite jobs.
func recoveryWrites(job Job, results []ItemResult) []ItemResult {
	if job.ConflictPolicy != ConflictOverwriteChanged {
		return nil
	}
	var writes []ItemResult
	for _, r := range results {
		if r.Status == ItemSucceeded && r.TargetCommitted {
			writes = append(writes, r)
		}
	}
	return writes
}

// keptOnInterrupt reports whether an attempt an interruption cancelled still
// records result: an object it completed, which is at the destination. A
// failure is not kept, since the interruption may have caused it; the object
// stays pending.
func keptOnInterrupt(ctx context.Context, result ItemResult) bool {
	return transferstore.Interrupted(ctx) && (result.Status == ItemSucceeded || result.Status == ItemSkipped)
}

// completedOnly keeps the succeeded and skipped results.
func completedOnly(results []ItemResult) []ItemResult {
	kept := make([]ItemResult, 0, len(results))
	for _, result := range results {
		if result.Status == ItemSucceeded || result.Status == ItemSkipped {
			kept = append(kept, result)
		}
	}
	return kept
}

func changed(actual, saved transferstore.Object) bool {
	return actual.Key != saved.Key || actual.Size != saved.Size || (saved.ETag != "" && !transferstore.EqualETag(actual.ETag, saved.ETag)) || (saved.VersionID != "" && actual.VersionID != saved.VersionID) || (!saved.ModifiedAt.IsZero() && !actual.ModifiedAt.Equal(saved.ModifiedAt))
}

func (e *Engine) copyItem(ctx context.Context, job Job, item Item, source, target transferstore.Store, progress ...*objectProgress) (result ItemResult) {
	result = ItemResult{ID: item.ID, Status: ItemFailed}
	defer func() {
		if recovered := recover(); recovered != nil {
			result.Error = fmt.Sprintf("object execution panic: %v", recovered)
		}
	}()
	fail := func(stage string, err error) ItemResult {
		result.Error = objectErrorText(fmt.Errorf("%s %q: %w", stage, item.Source.Key, err))
		return result
	}
	if item.Legacy != nil && item.Legacy.Missing {
		// The legacy recovery scan did not find this key. Every attempt, a
		// retry included, looks at the source again before calling it
		// missing: a volume that was not mounted or an object restored at
		// the source is reconciled as if the scan had listed it now.
		actual, err := source.Stat(ctx, item.Source.Key)
		if errors.Is(err, transferstore.ErrNotFound) {
			result.Reconciliation = ReasonSourceMissing
		}
		if err != nil {
			return fail("reconcile source", err)
		}
		legacy := *item.Legacy
		legacy.Missing = false
		item.Source, item.Legacy = actual, &legacy
	}
	expected := item.Source
	if job.SharedLocalSource && job.Source.Kind == "LOCAL" {
		// A verified shared mount can expose different device/inode IDs on each
		// Agent. Keep the portable discovery fingerprint; Local.Open still pins
		// the local file handle and rechecks its identity/size/mtime at EOF.
		if !strings.HasPrefix(expected.ETag, "local:") || expected.ModifiedAt.IsZero() || expected.VersionID != "" {
			return fail("open source", errors.New("shared local source requires a complete local discovery fingerprint"))
		}
		expected.ETag = ""
	}
	if item.Legacy != nil {
		actual, err := source.Stat(ctx, item.Source.Key)
		if err != nil {
			return fail("reconcile source", err)
		}
		if changed(actual, expected) {
			return fail("reconcile source", transferstore.ErrSourceChanged)
		}
		if item.Legacy.Successful {
			verified, existing, reason, err := e.verifyLegacy(ctx, job, item, source, target, actual)
			result.Reconciliation = reason
			if err != nil {
				return fail("reconcile legacy result", err)
			}
			if verified {
				result.Status, result.Target = ItemSucceeded, existing
				return result
			}
		} else {
			result.Reconciliation = "LEGACY_REPROCESSED"
		}
	}
	destinationAbsent := false
	var replaceOnly *transferstore.Object
	overwrite := job.ConflictPolicy == ConflictOverwrite
	if !overwrite {
		existing, err := target.Stat(ctx, item.DestinationKey)
		if err == nil {
			switch job.ConflictPolicy {
			case ConflictOverwriteChanged:
				overwrite = item.destinationOutdated(existing)
				if overwrite && item.PreviousCopy != nil {
					// A receipt authorizes replacement of this destination only.
					// Carry the condition through source reads and finalization.
					replaceOnly = &existing
				}
			case ConflictOverwriteSize:
				overwrite = item.Source.Size != existing.Size
			}
			if !overwrite {
				result.Status, result.Target = ItemSkipped, existing
				return result
			}
		} else if !errors.Is(err, transferstore.ErrNotFound) {
			return fail("check destination", err)
		} else {
			destinationAbsent = true
		}
	}
	var object *objectProgress
	if len(progress) > 0 {
		object = progress[0]
	}
	var closers []io.Closer
	defer func() {
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i].Close()
		}
	}()
	// A source missing when its transfer runs was deleted after discovery:
	// there is nothing left to copy, so the object is skipped, not failed.
	// A key that never had an identity (an inventory entry not found) and
	// legacy reconciliation keep their own outcomes. So does a local source:
	// a missing file there can be a volume that is not mounted, which must
	// not complete the task as if every file had been deleted.
	deletable := sourceDeletable(job, item)
	sourceFailure := func(stage string, err error) ItemResult {
		if deletable && errors.Is(err, transferstore.ErrNotFound) {
			if expected.VersionID == "" {
				return sourceDeleted(item)
			}
			// A read pinned to a version finds that version missing
			// (NoSuchVersion) also when only the version was removed and
			// the key now has another one. Only a key that is gone was
			// deleted; otherwise the source changed, and a retry reads
			// its current version.
			_, statErr := source.Stat(ctx, item.Source.Key)
			switch {
			case errors.Is(statErr, transferstore.ErrNotFound):
				return sourceDeleted(item)
			case statErr == nil:
				err = fmt.Errorf("%w: version %s no longer exists: %w", transferstore.ErrSourceChanged, expected.VersionID, err)
			default:
				return fail(stage, err)
			}
		}
		if errors.Is(err, transferstore.ErrSourceChanged) && result.Reconciliation == "" {
			result.Reconciliation = ReasonSourceChanged
		}
		return fail(stage, err)
	}
	reader, ranges, budget, metadata, stage, err := e.openSource(ctx, job, item, expected, source, target, object, &closers)
	if err != nil {
		if stage == "open source" {
			return sourceFailure(stage, err)
		}
		return fail(stage, err)
	}
	options := transferstore.WriteOptions{Size: item.Source.Size, Overwrite: overwrite, DestinationAbsent: destinationAbsent, ReplaceOnly: replaceOnly, ContentType: metadata.ContentType, ContentEncoding: metadata.ContentEncoding, ContentDisposition: metadata.ContentDisposition, CacheControl: metadata.CacheControl, Metadata: metadata.Metadata, Ranges: ranges, RangeBudget: budget}
	if object != nil && object.targetCounted {
		options.Progress = object
		if object.slot != nil {
			options.BeforeFinalize = object.beforeFinalize
			options.FileSynced = object.fileSynced
		}
	}
	write, err := target.Write(ctx, item.DestinationKey, reader, options)
	result.TargetCommitted = write.Committed
	result.Target = write.Object
	if err != nil {
		var fault *sourceFault
		if errors.As(err, &fault) && !write.Committed {
			return sourceFailure("read source", fault.err)
		}
		return fail("write destination", err)
	}
	if write.Skipped {
		result.Status = ItemSkipped
		return result
	}
	if !write.Committed || write.Object.Key != item.DestinationKey || write.Object.Size != item.Source.Size {
		return fail("verify write", errors.New("destination did not confirm the complete object"))
	}
	result.Status = ItemSucceeded
	return result
}

// openSource registers everything it opens in closers, which the caller closes
// in reverse order after the write. A ranged source is used only when the
// target would fetch this object in ranges and, for a LOCAL destination, the
// job allows it; otherwise one stream is opened. The returned budget reports
// what the object's range fetches may take as it changes (see
// Options.TaskLimits), so the target can bound its window to it.
func (e *Engine) openSource(ctx context.Context, job Job, item Item, expected transferstore.Object, source, target transferstore.Store, object *objectProgress, closers *[]io.Closer) (io.Reader, transferstore.RangeFunc, func() transferstore.RangeBudget, transferstore.Object, string, error) {
	var budget func() transferstore.RangeBudget
	throttled := false
	if e.opts.TaskLimits != nil {
		_, throttled = e.opts.TaskLimits(job)
		budget = func() transferstore.RangeBudget {
			current, _ := e.opts.TaskLimits(job)
			return current
		}
	}
	// A LOCAL destination ranges only on the Master's explicit "auto": a job
	// accepted without the field (an older Master or Agent) keeps streaming.
	allowed := job.Destination.Kind != "LOCAL" || job.RangedDownload == RangedDownloadAuto
	if opener, ok := source.(transferstore.RangeOpener); ok && allowed && e.rangedWrite(target, item.Source.Size, budget, throttled) {
		ranged, metadata, err := opener.OpenRanges(ctx, item.Source.Key, transferstore.OpenOptions{Expected: &expected})
		if err == nil {
			*closers = append(*closers, ranged)
			ranges := e.rangeReader(job, item, ranged, object)
			// The whole object as one range only serves a target that streams
			// after all; a ranged write never opens it.
			input := &lazyReader{open: func() (io.ReadCloser, error) { return ranges(ctx, 0, item.Source.Size) }}
			*closers = append(*closers, input)
			return input, ranges, budget, metadata, "", nil
		}
		if !errors.Is(err, transferstore.ErrUnsupported) {
			return nil, nil, nil, transferstore.Object{}, "open source", err
		}
	}
	input, metadata, err := source.Open(ctx, item.Source.Key, transferstore.OpenOptions{Expected: &expected})
	if err != nil {
		return nil, nil, nil, transferstore.Object{}, "open source", err
	}
	*closers = append(*closers, input)
	// Keep a direct cancellation path to the original input even when a limiter
	// wraps it with a ReadCloser whose Close does not delegate correctly.
	stopClosing := context.AfterFunc(ctx, func() { _ = input.Close() })
	*closers = append(*closers, closerFunc(func() error { stopClosing(); return nil }))
	var reader io.ReadCloser = input
	if e.opts.DecorateReader != nil {
		reader, err = e.opts.DecorateReader(ctx, job, item, input)
		if err != nil {
			return nil, nil, nil, transferstore.Object{}, "prepare reader", err
		}
		if reader == nil {
			return nil, nil, nil, transferstore.Object{}, "prepare reader", errors.New("nil decorated reader")
		}
		*closers = append(*closers, reader)
	}
	if object != nil {
		reader = &progressReader{ReadCloser: reader, progress: object}
	}
	return &sourceReader{ReadCloser: reader}, nil, nil, metadata, "", nil
}

func sourceDeletable(job Job, item Item) bool {
	return job.Source.Kind == "S3" && item.Legacy == nil && !SourceIdentityUnknown(item.Source)
}

// sourceDeleted is the outcome of an object whose source was deleted after
// discovery. Its target key keeps the result consistent with other skipped
// objects; no target object is recorded or checked.
func sourceDeleted(item Item) ItemResult {
	return ItemResult{ID: item.ID, Status: ItemSkipped, Target: transferstore.Object{Key: item.DestinationKey}, Reconciliation: ReasonSourceDeleted}
}

// sourceFault marks a missing or changed source found while the target was
// reading it, so it is not mistaken for a target failure such as a
// destination that disappeared during a conditional write.
type sourceFault struct{ err error }

func (f *sourceFault) Error() string { return f.err.Error() }
func (f *sourceFault) Unwrap() error { return f.err }

func markSource(err error) error {
	var fault *sourceFault
	if err == nil || errors.As(err, &fault) || !(errors.Is(err, transferstore.ErrNotFound) || errors.Is(err, transferstore.ErrSourceChanged)) {
		return err
	}
	return &sourceFault{err: err}
}

type sourceReader struct{ io.ReadCloser }

func (r *sourceReader) Read(buffer []byte) (int, error) {
	n, err := r.ReadCloser.Read(buffer)
	return n, markSource(err)
}

// rangedWrite reports whether target fetches an object of this size in
// ranges. A target that bounds its window to the budget decides within the
// budget. Any other target streams a throttled task's objects, whose ranges
// would hold shared memory while they wait on the task limit.
func (e *Engine) rangedWrite(target transferstore.Store, size int64, budget func() transferstore.RangeBudget, throttled bool) bool {
	if writer, ok := target.(transferstore.BudgetedRangeWriter); ok && budget != nil {
		return writer.RangedWriteWithin(size, budget())
	}
	if throttled {
		return false
	}
	writer, ok := target.(transferstore.RangeWriter)
	return ok && writer.RangedWrite(size)
}
