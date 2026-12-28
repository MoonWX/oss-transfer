package execution

import (
	"context"
	"errors"
)

const (
	DefaultChildConcurrency  = 32
	DefaultObjectConcurrency = 4
)

// SetConcurrency updates admission for both existing and future children.
// Transfers already admitted finish normally when either limit is lowered.
func (e *Engine) SetConcurrency(children, objects int) error {
	return e.SetConcurrencyLimits(children, objects, nil)
}

// SetConcurrencyLimits applies one node edit atomically. An omitted
// confirmation setting retains its current value, including automatic mode.
func (e *Engine) SetConcurrencyLimits(children, objects int, confirmations *int) error {
	return e.SetConcurrencyPolicy(children, objects, confirmations, nil)
}

// SetConcurrencyPolicy publishes the ceilings and mode in a single admission
// transaction. Previously granted objects and confirmations keep their slots.
func (e *Engine) SetConcurrencyPolicy(children, objects int, confirmations *int, adaptive *bool) error {
	if children < 1 || children > 1024 || objects < 1 || objects > 128 {
		return errors.New("invalid execution bounds")
	}
	if confirmations != nil && (*confirmations < 0 || *confirmations > MaxFinalizationConcurrency) {
		return errors.New("invalid finalization concurrency")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	changed := e.opts.MaxConcurrentJobs != children || e.opts.WorkersPerJob != objects
	e.opts.MaxConcurrentJobs, e.opts.WorkersPerJob = children, objects
	if confirmations != nil {
		e.opts.FinalizationConcurrency = *confirmations
	}
	if adaptive != nil && *adaptive != e.opts.AdaptiveConcurrency {
		changed = true
		e.opts.AdaptiveConcurrency = *adaptive
	}
	if changed {
		e.resetAdmissionLocked()
	}
	e.dispatchFinalizationsLocked()
	e.dispatchTransfersLocked()
	e.wakeConcurrency()
	for _, attempt := range e.active {
		attempt.wakeObjects()
	}
	return nil
}

// IdleObjectSlots is unused effective capacity. Borrowers must also respect
// a reduced adaptive limit. It is lock-free and may be briefly stale.
func (e *Engine) IdleObjectSlots() int {
	return int(max(0, e.objectSlots.Load()-e.activeObjects.Load()))
}

func (e *Engine) ObjectConcurrency() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.opts.WorkersPerJob
}

func (e *Engine) wakeConcurrency() {
	close(e.changed)
	e.changed = make(chan struct{})
}

// Each child has at most one producer waiting for a transfer slot.
// Wake only the selected producer after each object.
type transferWaiter struct {
	attempt *activeAttempt
	ctx     context.Context
	ready   chan struct{}
	granted bool
}

func (e *Engine) capacityLocked() bool {
	// Lowering the job limit leaves old children running. Even in manual
	// mode their per-child limits can then add up to more than the node cap.
	return e.activeObjects.Load() < e.objectSlots.Load() && e.openCapacityLocked()
}

func (e *Engine) grantTransferLocked(attempt *activeAttempt) {
	if !attempt.preparing && attempt.unissued > 0 {
		attempt.unissued--
		if attempt.turnLeft > 0 {
			attempt.turnLeft--
		}
	}
	if e.transferShares == nil {
		e.transferShares = make(map[int64]transferShare)
	}
	e.transferTurn++
	share := e.transferShares[attempt.parentID]
	share.active++
	share.last = e.transferTurn
	e.transferShares[attempt.parentID] = share
	attempt.objects++
	e.activeObjects.Add(1)
}

func (e *Engine) dispatchTransfersLocked() {
	for !e.closed && e.transferQueue.Len() > 0 && e.capacityLocked() {
		w := e.transferQueue.Remove(e.nextTransferLocked()).(*transferWaiter)
		// A concurrent configuration edit can lower a per-child limit.
		// Let that child wait on its own counter without blocking others.
		if w.ctx.Err() == nil && w.attempt.objects < e.opts.WorkersPerJob {
			e.grantTransferLocked(w.attempt)
			w.granted = true
		}
		close(w.ready)
	}
}

func (e *Engine) acquireObject(ctx context.Context, attempt *activeAttempt) error {
	for {
		e.mu.Lock()
		if err := ctx.Err(); err != nil {
			e.mu.Unlock()
			return err
		}
		if e.closed {
			e.mu.Unlock()
			return ErrClosed
		}
		if attempt.shouldYield() {
			e.mu.Unlock()
			return errYield
		}
		if attempt.objects >= e.opts.WorkersPerJob {
			changed := attempt.objectsChanged
			e.mu.Unlock()
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if e.transferQueue.Len() == 0 && e.capacityLocked() {
			e.grantTransferLocked(attempt)
			e.mu.Unlock()
			return nil
		}
		w := &transferWaiter{attempt: attempt, ctx: ctx, ready: make(chan struct{})}
		elem := e.transferQueue.PushBack(w)
		e.mu.Unlock()
		select {
		case <-w.ready:
			if w.granted {
				return nil
			}
		case <-ctx.Done():
			e.mu.Lock()
			e.transferQueue.Remove(elem)
			if w.granted {
				// Cancellation raced a grant. There will be no worker to
				// return this slot, so return it here.
				e.releaseTransferLocked(attempt)
			}
			e.mu.Unlock()
			return ctx.Err()
		}
	}
}

func (e *Engine) releaseObject(attempt *activeAttempt) {
	e.mu.Lock()
	e.releaseTransferLocked(attempt)
	e.mu.Unlock()
}
func (e *Engine) releaseTransferLocked(attempt *activeAttempt) {
	share := e.transferShares[attempt.parentID]
	share.active--
	e.transferShares[attempt.parentID] = share
	attempt.objects--
	e.activeObjects.Add(-1)
	attempt.wakeObjects()
	e.dispatchTransfersLocked()
}

func (attempt *activeAttempt) wakeObjects() {
	close(attempt.objectsChanged)
	attempt.objectsChanged = make(chan struct{})
}
