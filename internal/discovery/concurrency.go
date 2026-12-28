package discovery

import (
	"context"
	"slices"

	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
)

// SetConcurrency leaves in-flight pages alone and makes additional slots
// available immediately.
func (s *Scanner) SetConcurrency(scans int) error {
	if err := nodecontrol.ValidateScanConcurrency(scans); err != nil {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.options.MaxConcurrentScans = scans
	s.dispatchLocked()
	return nil
}

// A paused scan retains its cursor and store. Bound live attempts by the
// same maximum the node supports even when there are hundreds of tasks.
func (s *Scanner) fullLocked() bool {
	limit := s.options.MaxConcurrentScans
	if s.options.ShareScanSlots {
		limit = max(limit, nodecontrol.MaxScanConcurrency)
	}
	return len(s.active) >= limit
}

func (s *Scanner) scanningLocked() int { return len(s.active) - len(s.waiting) }

func (s *Scanner) enqueueLocked(run *running) <-chan struct{} {
	run.turn = make(chan struct{})
	s.waiting = append(s.waiting, run)
	return run.turn
}

func (s *Scanner) dispatchLocked() {
	for !s.closed && len(s.waiting) > 0 && s.scanningLocked() < s.options.MaxConcurrentScans {
		next := s.waiting[0]
		s.waiting = slices.Delete(s.waiting, 0, 1)
		close(next.turn)
		next.turn = nil
	}
}

func (s *Scanner) releaseLocked(parentID int64, run *running) {
	if run.turn != nil {
		i := slices.Index(s.waiting, run)
		s.waiting = slices.Delete(s.waiting, i, i+1)
	}
	if s.active[parentID] == run {
		delete(s.active, parentID)
	}
	s.dispatchLocked()
}

// rotate runs between source pages, after the previous page and cursor
// entered the same ordered committer. No request is interrupted or replayed.
func (s *Scanner) rotate(ctx context.Context, run *running) error {
	if !s.options.ShareScanSlots {
		return ctx.Err()
	}
	s.mu.Lock()
	if len(s.waiting) == 0 && s.scanningLocked() <= s.options.MaxConcurrentScans {
		s.mu.Unlock()
		return ctx.Err()
	}
	turn := s.enqueueLocked(run)
	s.dispatchLocked()
	s.mu.Unlock()
	return waitForTurn(ctx, turn)
}

func waitForTurn(ctx context.Context, turn <-chan struct{}) error {
	select {
	case <-turn:
	case <-ctx.Done():
	}
	return ctx.Err()
}
