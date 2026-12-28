package agentservice

import (
	"container/heap"
	"errors"
	"path/filepath"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
)

// maxScheduledParents bounds the parent tasks one scheduling round looks at;
// the next round continues after the last of them.
const maxScheduledParents = 4096

// laterReadyChildren bounds the later ready children one look at a task
// reads when its first ready child cannot start.
const laterReadyChildren = 8

// scheduler is the state of the goroutine that gives this node's run slots to
// ready children. Only that goroutine, or a test running its rounds, uses it.
type scheduler struct {
	every time.Duration
	// seq counts the children started; lastStart is each task's last start
	// in that count, which decides between tasks running as many children.
	seq       uint64
	lastStart map[int64]uint64
	// resume is where the next look at a task's later ready children goes
	// on, after the children it has looked at could not start.
	resume map[int64]string
	// shared holds the shared directories a task's child waited to have
	// verified; the task is passed over until they are.
	shared map[int64]sharedWait
	// after is the task after which the next round lists tasks.
	after int64
	// roundDone, in tests, hears of each round, and with ran false of each
	// ended attempt an idle scheduler passed over.
	roundDone func(ran, idle bool)
	// saturated, in tests, replaces the tasks their own limits hold back.
	saturated func() map[int64]bool
}

type sharedWait struct {
	generation uint64
	roots      []string
}

// startOutcome is what one look at a task or child came to.
type startOutcome int

const (
	notStarted startOutcome = iota
	startedChild
	// busyChild: a child's previous attempt has not left the engine yet.
	busyChild
	// sharedWaiting: a child waits for its shared directory to be verified.
	sharedWaiting
	// slotsFull: every run slot is taken.
	slotsFull
	// updating ends the round: a software update or backup cleanup fences
	// new attempts.
	updating
	// closing ends the scheduler.
	closing
)

func (s *Service) schedule() {
	defer s.workers.Done()
	timer := time.NewTicker(s.sched.every)
	defer timer.Stop()
	capacityChanged := s.Engine.CapacityChanged()
	idle := false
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
			if idle {
				// The last round found free slots that no ready child could
				// take; an attempt ending changes none of that. A signal or
				// the timer starts the next round.
				capacityChanged = s.Engine.CapacityChanged()
				if s.sched.roundDone != nil {
					s.sched.roundDone(false, true)
				}
				continue
			}
		case <-timer.C:
		}
		// Subscribe before admission; an attempt may finish while this round
		// is still starting children. Replacing this channel after admission
		// would lose it.
		capacityChanged = s.Engine.CapacityChanged()
		var done bool
		idle, done = s.scheduleRound()
		if s.sched.roundDone != nil {
			s.sched.roundDone(true, idle)
		}
		if done {
			return
		}
	}
}

// scheduleRound fills the free run slots one child at a time. When all
// slots are taken, an eligible task may ask a peer to yield at an object
// boundary instead of waiting for a whole batch. Each slot goes
// to a task that its own bandwidth or request limits do not hold back, if any
// can take it; among those, to the task running the fewest children on this
// node; on a tie, to the task that started a child least recently, so tasks
// take turns even with one slot; then to the older task. A task held back by
// its own limits still takes a slot no other task can use. A task's own
// children start in number order.
// The ranking reads index keys and task fences only; a task stopped, deleted,
// without its lease, waiting for a shared directory or probing after its
// children failed without progress (see execution.Engine.ParentHold) is passed
// over without reading any child record, and a look at a task reads at most
// one child record plus a few more when that child cannot start, such as one
// waiting out its own hold after failing without progress. idle reports a round
// that left slots free with nothing started and no child waiting for its last
// attempt to exit; done reports that the service is closing.
func (s *Service) scheduleRound() (idle, done bool) {
	sch := &s.sched
	if s.ctx.Err() != nil {
		return false, true
	}
	if s.softwareUpdating() {
		return false, false
	}
	active, capacity := s.Engine.Concurrency()
	free := capacity - active
	if free < 0 || free == 0 && capacity == 1 {
		return false, false
	}
	running := s.Engine.RunningByParent()
	largest := 0
	for _, n := range running {
		largest = max(largest, n)
	}
	if free == 0 && largest < 2 {
		return false, false
	}
	from := sch.after
	parents, complete, err := s.Jobs.ReadyParents(s.ctx, from, maxScheduledParents)
	if err != nil {
		return false, s.ctx.Err() != nil
	}
	sch.after = 0
	if !complete {
		sch.after = parents[len(parents)-1].ParentID
	}
	if from == 0 && complete {
		sch.forget(parents, running)
	}
	saturated := s.saturatedParents()
	ranked := make(rankedParents, 0, len(parents))
	for _, parent := range parents {
		ranked = append(ranked, rankedParent{ReadyParent: parent, saturated: saturated[parent.ParentID], running: running[parent.ParentID], last: sch.lastStart[parent.ParentID]})
	}
	heap.Init(&ranked)
	started, busy := false, false
	// Only the first few eligible contenders could take a freed slot.
	// Bound the extra child reads on full nodes with a large ready set.
	handoffs := min(capacity-1, execution.DefaultChildConcurrency)
	for ranked.Len() > 0 {
		next := heap.Pop(&ranked).(rankedParent)
		// In a full round only inspect candidates that could use a
		// handoff. Keep all normal admission checks, including leases,
		// shared storage, retry holds and the software update fence.
		if free == 0 && (next.saturated || next.running+1 >= largest) {
			break
		}
		switch s.startFrom(next.ReadyParent) {
		case startedChild:
			started = true
			free--
			sch.seq++
			if sch.lastStart == nil {
				sch.lastStart = map[int64]uint64{}
			}
			sch.lastStart[next.ParentID] = sch.seq
			if free <= 0 {
				return false, false
			}
			next.running++
			next.last = sch.seq
			heap.Push(&ranked, next)
		case busyChild:
			busy = true
		case slotsFull:
			if free > 0 {
				return false, false
			}
			s.Engine.YieldFor(next.ParentID)
			handoffs--
			if handoffs == 0 {
				return false, false
			}
		case updating:
			return false, false
		case closing:
			return false, true
		}
	}
	return free > 0 && !started && !busy, false
}

// forget drops what the scheduler keeps about tasks with nothing ready and
// nothing running on this node. parents lists every task with a ready child.
func (sch *scheduler) forget(parents []execution.ReadyParent, running map[int64]int) {
	ready := make(map[int64]bool, len(parents))
	for _, parent := range parents {
		ready[parent.ParentID] = true
	}
	idle := func(parent int64) bool { return !ready[parent] && running[parent] == 0 }
	for parent := range sch.lastStart {
		if idle(parent) {
			delete(sch.lastStart, parent)
		}
	}
	for parent := range sch.resume {
		if idle(parent) {
			delete(sch.resume, parent)
		}
	}
	for parent := range sch.shared {
		if idle(parent) {
			delete(sch.shared, parent)
		}
	}
}

// startFrom starts one ready child of a task: its first ready child, or when
// that cannot start, one of the next few after where the last look stopped.
func (s *Service) startFrom(parent execution.ReadyParent) startOutcome {
	sch := &s.sched
	if !parent.Fenced || parent.Fence.Deleted || parent.Fence.Stopped {
		return notStarted
	}
	id, generation := parent.ParentID, parent.Fence.Generation
	if s.Leases.Admission(id, generation) != nil || s.Engine.ParentHold(id) {
		return notStarted
	}
	if wait, ok := sch.shared[id]; ok {
		if wait.generation == generation && !s.sharedVerified(id, wait) {
			return notStarted
		}
		delete(sch.shared, id)
	}
	first, err := s.Jobs.ReadyChildren(s.ctx, id, "", 1)
	if err != nil || len(first) == 0 {
		return notStarted
	}
	outcome := s.tryChild(generation, first[0])
	switch outcome {
	case startedChild:
		delete(sch.resume, id)
		return outcome
	case sharedWaiting:
		s.waitShared(id, generation, first[0].Job)
		return notStarted
	case slotsFull, updating, closing:
		return outcome
	}
	busy := outcome == busyChild
	after := sch.resume[id]
	if after == "" {
		after = first[0].Job.ChildID
	}
	later, err := s.Jobs.ReadyChildren(s.ctx, id, after, laterReadyChildren)
	if err != nil {
		return notStarted
	}
	for _, record := range later {
		if record.Job.ChildID == first[0].Job.ChildID {
			continue
		}
		switch outcome := s.tryChild(generation, record); outcome {
		case startedChild:
			if sch.resume == nil {
				sch.resume = map[int64]string{}
			}
			sch.resume[id] = record.Job.ChildID
			return outcome
		case sharedWaiting:
			s.waitShared(id, generation, record.Job)
			if busy {
				return busyChild
			}
			return notStarted
		case slotsFull, updating, closing:
			return outcome
		case busyChild:
			busy = true
		}
	}
	if len(later) < laterReadyChildren {
		delete(sch.resume, id)
	} else {
		if sch.resume == nil {
			sch.resume = map[int64]string{}
		}
		sch.resume[id] = later[len(later)-1].Job.ChildID
	}
	if busy {
		return busyChild
	}
	return notStarted
}

// tryChild starts one ready child of a task at generation, its fence's. Only
// the start itself holds the software update fence, so an update or backup
// cleanup waits for one start at most.
func (s *Service) tryChild(generation uint64, record execution.Record) startOutcome {
	job := record.Job
	if job.Generation != generation {
		// Not readmitted since the task resumed: the start would fail.
		return notStarted
	}
	if !s.Shared.Allows(job) {
		return sharedWaiting
	}
	if s.Leases.AdmissionJob(job) != nil || s.Engine.ChildHold(job.ChildID) {
		return notStarted
	}
	s.softwareMu.RLock()
	defer s.softwareMu.RUnlock()
	if s.softwareUpdating() {
		return updating
	}
	started, busy, err := s.Engine.TryStartChild(s.ctx, job.ChildID, job.Generation, record.Status == execution.Recoverable)
	switch {
	case started:
		return startedChild
	case busy:
		return busyChild
	case errors.Is(err, execution.ErrCapacity):
		return slotsFull
	case errors.Is(err, execution.ErrClosed), s.ctx.Err() != nil:
		return closing
	}
	return notStarted
}

// waitShared passes a task over until the shared directories its child needs
// are verified for the task's generation.
func (s *Service) waitShared(parent int64, generation uint64, job execution.Job) {
	wait := sharedWait{generation: generation}
	if job.SharedLocalSource && job.Source.Kind == "LOCAL" {
		wait.roots = append(wait.roots, job.Source.Root)
	}
	if job.SharedLocalDestination && job.Destination.Kind == "LOCAL" {
		wait.roots = append(wait.roots, job.Destination.Root)
	}
	if len(wait.roots) == 0 {
		return // Not a shared directory: look at the task again next time.
	}
	if s.sched.shared == nil {
		s.sched.shared = map[int64]sharedWait{}
	}
	s.sched.shared[parent] = wait
}

func (s *Service) sharedVerified(parent int64, wait sharedWait) bool {
	for _, root := range wait.roots {
		if !filepath.IsAbs(root) || !s.Shared.Verified(parent, wait.generation, root) {
			return false
		}
	}
	return true
}

// saturatedParents lists the tasks their own bandwidth or request limits
// hold back now (see ratelimit.Limiter.SaturatedParents).
func (s *Service) saturatedParents() map[int64]bool {
	if s.sched.saturated != nil {
		return s.sched.saturated()
	}
	return s.Limits.SaturatedParents(time.Now())
}

// rankedParent is a task competing for a run slot in one round.
type rankedParent struct {
	execution.ReadyParent
	saturated bool
	running   int
	last      uint64
}

// rankedParents orders tasks for the next run slot: tasks their own limits do
// not hold back first, then fewest running children, then the oldest last
// start (a task that never started one first), then the older task.
type rankedParents []rankedParent

func (r rankedParents) Len() int { return len(r) }
func (r rankedParents) Less(i, j int) bool {
	a, b := r[i], r[j]
	if a.saturated != b.saturated {
		return !a.saturated
	}
	if a.running != b.running {
		return a.running < b.running
	}
	if a.last != b.last {
		return a.last < b.last
	}
	return a.ParentID < b.ParentID
}
func (r rankedParents) Swap(i, j int) { r[i], r[j] = r[j], r[i] }
func (r *rankedParents) Push(x any)   { *r = append(*r, x.(rankedParent)) }
func (r *rankedParents) Pop() any {
	old := *r
	last := old[len(old)-1]
	*r = old[:len(old)-1]
	return last
}
