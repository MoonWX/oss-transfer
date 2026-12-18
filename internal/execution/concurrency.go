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
	e.opts.MaxConcurrentJobs, e.opts.WorkersPerJob = children, objects
	if confirmations != nil {
		e.opts.FinalizationConcurrency = *confirmations
	}
	e.objectSlots.Store(int64(children * objects))
	e.dispatchFinalizationsLocked()
	e.notifyOpenLocked()
	e.wakeConcurrency()
	for _, attempt := range e.active {
		attempt.wakeObjects()
	}
	return nil
}

// IdleObjectSlots is node object capacity (children x objects) not currently
// copying an object. It is lock-free and may be briefly stale.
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
		changed := attempt.objectsChanged
		if attempt.objects < e.opts.WorkersPerJob && !e.openCapacityLocked() {
			if e.finalize.openChanged == nil {
				e.finalize.openChanged = make(chan struct{})
			}
			changed = e.finalize.openChanged
		} else if attempt.objects < e.opts.WorkersPerJob {
			attempt.objects++
			e.activeObjects.Add(1)
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (e *Engine) releaseObject(attempt *activeAttempt) {
	e.mu.Lock()
	e.releaseTransferLocked(attempt)
	e.notifyOpenLocked()
	e.mu.Unlock()
}
func (e *Engine) releaseTransferLocked(attempt *activeAttempt) {
	attempt.objects--
	e.activeObjects.Add(-1)
	attempt.wakeObjects()
}

func (attempt *activeAttempt) wakeObjects() {
	close(attempt.objectsChanged)
	attempt.objectsChanged = make(chan struct{})
}
