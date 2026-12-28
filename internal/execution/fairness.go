package execution

import (
	"container/list"
	"errors"
)

var errYield = errors.New("return remaining objects to the scheduler")

// YieldFor asks a parent with excess children to give up one slot for a
// runnable peer. The scheduler still admits the next child normally, after
// all outstanding writes and their results have settled. No slot is borrowed.
func (e *Engine) YieldFor(parent int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || parent <= 0 || len(e.active) != e.opts.MaxConcurrentJobs {
		return
	}
	// A second scheduler wake may precede the first handoff. Count the
	// outstanding requests against their donors and never issue two for
	// the same recipient.
	var leaving map[int64]int
	for _, a := range e.active {
		if a.yieldTo == parent {
			return
		}
		if a.yieldTo != 0 {
			if leaving == nil {
				leaving = make(map[int64]int)
			}
			leaving[a.parentID]++
		}
	}
	var donor *activeAttempt
	// A difference of one is already fair. Never take the last child
	// from a running task. Prefer children still waiting for their first
	// object over ones that need to drain open streams.
	most := e.running[parent] + 2
	for _, a := range e.active {
		if a.unissued == 0 || a.yieldTo != 0 || a.probe {
			continue
		}
		n := e.running[a.parentID] - leaving[a.parentID]
		if n < most {
			continue
		}
		if donor == nil || n > most || a.objects < donor.objects ||
			a.objects == donor.objects && a.unissued > donor.unissued {
			donor, most = a, n
		}
	}
	if donor == nil {
		return
	}
	donor.yieldTo = parent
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
