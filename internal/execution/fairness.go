package execution

import (
	"container/list"
	"errors"
)

var errYield = errors.New("return remaining objects to the scheduler")

// A parent with only one slot gets a useful turn before rotating. Large
// objects consume the turn sooner. These are soft boundaries, never a
// limit on a lone task or a reason to cancel an object already started.
func (a *activeAttempt) beginTurn(record Record) {
	const maxObjects = 16
	bytesLeft := int64(32 << 20)
	c := record.Counters
	a.preparing = true
	a.unissued = int(c.Total - c.Succeeded - c.Skipped - c.Failed)
	for i, item := range record.Job.Items {
		if record.Results[i].Status != ItemPending {
			continue
		}
		a.turnLeft++
		bytesLeft -= item.Source.Size
		if a.turnLeft >= maxObjects || bytesLeft <= 0 || item.Source.PendingURL != nil {
			break
		}
	}
}

func (a *activeAttempt) shouldYield() bool {
	return !a.preparing && a.yieldTo != 0 && a.turnLeft == 0
}

// YieldFor requests a slot for an eligible parent. The scheduler still
// admits the next child normally after all outstanding results settle.
func (e *Engine) YieldFor(parent int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || parent <= 0 || len(e.active) < e.opts.MaxConcurrentJobs {
		return
	}
	// A second wake may precede the first handoff. Account for every
	// outstanding request before looking for another donor.
	leaving := make(map[int64]int)
	excess := len(e.active) - e.opts.MaxConcurrentJobs
	for _, a := range e.active {
		if a.yieldTo == parent {
			return
		}
		if a.yieldTo != 0 {
			leaving[a.parentID]++
			excess--
		}
	}
	// After a live limit reduction, draining just one child may leave
	// the node over capacity. Bound work per request for very large cuts.
	for range min(max(1, excess+1), DefaultChildConcurrency) {
		donor := e.donorLocked(parent, leaving)
		if donor == nil {
			return
		}
		if e.running[donor.parentID]-leaving[donor.parentID] > 1 {
			donor.turnLeft = 0
		}
		leaving[donor.parentID]++
		donor.yieldTo = parent
		if donor.shouldYield() {
			e.wakeDonorLocked(donor)
		}
	}
}

func (e *Engine) donorLocked(parent int64, leaving map[int64]int) *activeAttempt {
	var donor *activeAttempt
	most := 0
	for _, a := range e.active {
		if a.parentID == parent || a.unissued == 0 || a.yieldTo != 0 || a.probe {
			continue
		}
		n := e.running[a.parentID] - leaving[a.parentID]
		if n == 1 {
			// Rotate a last slot only for a task with none. Never swap
			// two tasks indefinitely before either has done any work.
			if e.running[parent] != 0 || a.unissued <= a.turnLeft {
				continue
			}
		} else if n < e.running[parent]+2 {
			continue
		}
		// A child stuck opening storage or checking old receipts may
		// not reach the handoff. Prefer producers ready to yield now.
		if donor == nil || n > most || n == most && a.preferTo(donor) {
			donor, most = a, n
		}
	}
	return donor
}

func (a *activeAttempt) preferTo(other *activeAttempt) bool {
	if a.preparing != other.preparing {
		return !a.preparing
	}
	if a.objects != other.objects {
		return a.objects < other.objects
	}
	return a.unissued > other.unissued
}

func (e *Engine) wakeDonorLocked(donor *activeAttempt) {
	// The producer may be waiting on its own child limit, or on the
	// node-wide transfer limit. Wake just that producer in either case.
	donor.wakeObjects()
	for elem := e.transferQueue.Front(); elem != nil; elem = elem.Next() {
		if waiter := elem.Value.(*transferWaiter); waiter.attempt == donor {
			e.transferQueue.Remove(elem)
			close(waiter.ready)
			break
		}
	}
}

// An adaptive window can be much smaller than the number of running
// children. Share that window by parent too, so a newly admitted task
// does not wait behind every child of the previous one.
type transferShare struct {
	active int
	last   uint64
}

// Prefer the parent with the fewest transfers, then the least recently
// served one. Waiters of the same parent keep FIFO order.
func (e *Engine) nextTransferLocked() *list.Element {
	first := e.transferQueue.Front()
	if len(e.running) <= 1 || e.transferQueue.Len() <= 1 {
		return first
	}
	best := e.transferShares[first.Value.(*transferWaiter).attempt.parentID]
	for elem := first.Next(); elem != nil; elem = elem.Next() {
		share := e.transferShares[elem.Value.(*transferWaiter).attempt.parentID]
		if share.active < best.active || share.active == best.active && share.last < best.last {
			first, best = elem, share
		}
	}
	return first
}
