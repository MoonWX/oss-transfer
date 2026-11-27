package execution

import (
	"time"
)

// A child that fails without progress, such as one whose LOCAL root is not
// mounted, would otherwise restart each time a run slot frees, writing two
// durable records and two log lines each time. These holds space such
// restarts out. They live in memory only and start empty when the Agent does.

// maxHold bounds the wait between attempts of a child or probes of a task.
const maxHold = time.Minute

// holdFor is the wait after the n-th consecutive failure: 1 s doubling to at
// most maxHold.
func holdFor(n int) time.Duration {
	if n < 1 {
		return 0
	}
	if n > 7 {
		return maxHold
	}
	return min(maxHold, time.Second<<(n-1))
}

// childHold spaces out the attempts of one child that keeps failing without
// progress.
type childHold struct {
	parentID int64
	failures int
	until    time.Time
}

// parentHold is a task whose children fail without progress one after
// another. Once two different children have failed in a row, the task
// probes: no child starts until the hold expires, then one child at a time,
// until one makes progress.
type parentHold struct {
	// lastFailed is the child of the last failure since any progress.
	lastFailed string
	probing    bool
	probes     int
	until      time.Time
}

// finished counts a child's ended objects: succeeded, skipped and failed.
func finished(c Counters) int64 { return c.Succeeded + c.Skipped + c.Failed }

// noteOutcome updates the holds after an attempt left the engine. before is
// the attempt's record when it began; ended is the outcome it recorded, when
// recorded. An attempt cancelled from outside (a stop, a deletion, a lease
// change or shutdown) neither progressed nor failed on its own account. The
// caller holds e.mu.
func (e *Engine) noteOutcome(attempt *activeAttempt, before Record, ended Record, recorded, interrupted bool) {
	child, parent := before.Job.ChildID, before.Job.ParentID
	progress := recorded && finished(ended.Counters) > finished(before.Counters)
	if progress {
		delete(e.holds, child)
		delete(e.parentHolds, parent)
		return
	}
	if recorded && terminal(ended.Status) {
		delete(e.holds, child)
	}
	if !recorded || interrupted || ended.Status != Recoverable {
		return
	}
	now := e.opts.Now()
	hold := e.holds[child]
	if hold == nil {
		hold = &childHold{parentID: parent}
		e.holds[child] = hold
	}
	hold.failures++
	hold.until = now.Add(holdFor(hold.failures))
	p := e.parentHolds[parent]
	if p == nil {
		p = &parentHold{}
		e.parentHolds[parent] = p
	}
	switch {
	case attempt.probe:
		// The probe failed: wait twice as long for the next one.
		p.probes++
		p.until = now.Add(holdFor(p.probes))
	case p.probing:
		// Started before the task began probing: only the child waits.
	case p.lastFailed != "" && p.lastFailed != child:
		p.probing = true
		p.probes = 1
		p.until = now.Add(holdFor(p.probes))
	default:
		p.lastFailed = child
	}
}

// ChildHold reports whether a child waits out its hold after failing without
// progress. Its task's other children may start meanwhile.
func (e *Engine) ChildHold(child string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	hold := e.holds[child]
	return hold != nil && e.opts.Now().Before(hold.until)
}

// ParentHold reports whether a probing task's children wait: until its hold
// expires, and then while any child of the task runs, so the next probe is
// one child at a time.
func (e *Engine) ParentHold(parentID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.parentHolds[parentID]
	return p != nil && p.probing && (e.opts.Now().Before(p.until) || e.running[parentID] > 0)
}

// probing reports whether a start of the task's child is its next probe. The
// caller holds e.mu.
func (e *Engine) probing(parentID int64) bool {
	p := e.parentHolds[parentID]
	return p != nil && p.probing
}

// forgetHolds drops a task's holds when it is stopped, resumed or deleted.
// The caller holds e.mu.
func (e *Engine) forgetHolds(parentID int64) {
	delete(e.parentHolds, parentID)
	for child, hold := range e.holds {
		if hold.parentID == parentID {
			delete(e.holds, child)
		}
	}
}
