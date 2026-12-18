package execution

import (
	"container/list"
	"context"
	"errors"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// Confirmation is a node-wide limit shared by all children. Keep some of
// the file-call budget available for transfers and scans even on hosts
// with a small OS thread limit.
const MaxFinalizationConcurrency = 128

type FinalizationStatus struct {
	Configured int `json:"finalizationConcurrency"`
	Limit      int `json:"maxConcurrentFinalizations"`
	Active     int `json:"activeFinalizations"`
	Waiting    int `json:"waitingFinalizations"`
}

// The queue and the transfer counters change under the same engine lock.
// Waiters still own their transfer slots. Only a granted confirmation can
// start another file, so slow storage cannot accumulate an unbounded queue.
type finalizationQueue struct {
	active  int
	pending list.List
	// openChanged is allocated only when the open-file budget is exhausted.
	openChanged chan struct{}
}

type objectSlot struct {
	engine     *Engine
	attempt    *activeAttempt
	confirming bool
}
type finalizationWaiter struct {
	slot  *objectSlot
	ctx   context.Context
	ready chan struct{}
}

func (e *Engine) finalizationLimitLocked() int {
	limit := e.opts.FinalizationConcurrency
	if limit == 0 {
		// On small nodes allow a second wave to reach confirmation
		// while a slow first wave is still syncing to disk.
		limit = min(64, max(4, 2*e.opts.MaxConcurrentJobs*e.opts.WorkersPerJob))
	}
	calls, _, _ := transferstore.FileCalls()
	return min(limit, max(1, calls/2))
}

func (e *Engine) Finalizations() FinalizationStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return FinalizationStatus{Configured: e.opts.FinalizationConcurrency, Limit: e.finalizationLimitLocked(), Active: e.finalize.active, Waiting: e.finalize.pending.Len()}
}

func (e *Engine) SetFinalizationConcurrency(limit int) error {
	if limit < 0 || limit > MaxFinalizationConcurrency {
		return errors.New("invalid finalization concurrency")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	e.opts.FinalizationConcurrency = limit
	e.dispatchFinalizationsLocked()
	return nil
}

// Enter only after the body has been consumed and validated and no part
// worker holds buffers or file-call permits. The original worker keeps its
// cancellation, lease and result ownership through publication and cleanup.
func (s *objectSlot) enter(ctx context.Context) error {
	e := s.engine
	e.mu.Lock()
	if err := ctx.Err(); err != nil {
		e.mu.Unlock()
		return err
	}
	if e.closed || s.confirming {
		e.mu.Unlock()
		return ErrClosed
	}
	if e.finalize.pending.Len() == 0 && e.finalize.active < e.finalizationLimitLocked() {
		s.promoteLocked()
		e.mu.Unlock()
		return nil
	}
	ready := make(chan struct{})
	elem := e.finalize.pending.PushBack(finalizationWaiter{s, ctx, ready})
	e.mu.Unlock()
	select {
	case <-ready:
		return ctx.Err()
	case <-ctx.Done():
		// A simultaneous grant belongs to this slot even on cancellation.
		// Its deferred release returns exactly the permit it now owns.
		e.mu.Lock()
		e.finalize.pending.Remove(elem)
		e.mu.Unlock()
		return ctx.Err()
	}
}

func (s *objectSlot) promoteLocked() {
	s.confirming = true
	s.engine.finalize.active++
	s.engine.releaseTransferLocked(s.attempt)
}

func (e *Engine) dispatchFinalizationsLocked() {
	q := &e.finalize
	for !e.closed && q.pending.Len() > 0 && q.active < e.finalizationLimitLocked() {
		w := q.pending.Remove(q.pending.Front()).(finalizationWaiter)
		if w.ctx.Err() == nil {
			w.slot.promoteLocked()
		}
		close(w.ready)
	}
}

func (s *objectSlot) release() {
	e := s.engine
	e.mu.Lock()
	if s.confirming {
		e.finalize.active--
		e.dispatchFinalizationsLocked()
	} else {
		e.releaseTransferLocked(s.attempt)
	}
	e.notifyOpenLocked()
	e.mu.Unlock()
}

// Moving into confirmation leaves the file open. Do not allocate an extra
// descriptor set just because a transfer slot has become available. A legacy
// setting above the calculated headroom may keep its original concurrency
// but receives no additional overlap.
func (e *Engine) openCapacityLocked() bool {
	limit := e.opts.OpenObjectBudget
	return limit == 0 || int(e.activeObjects.Load())+e.finalize.active < max(limit, e.opts.MaxConcurrentJobs*e.opts.WorkersPerJob)
}
func (e *Engine) notifyOpenLocked() {
	if e.finalize.openChanged != nil && e.openCapacityLocked() {
		close(e.finalize.openChanged)
		e.finalize.openChanged = nil
	}
}
