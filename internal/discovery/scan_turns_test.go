package discovery

import (
	"context"
	"errors"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
	"path/filepath"
	"testing"
)

// Expose real LOCAL page boundaries. The first page is held until every
// parent has started, so none of the observed order depends on the clock.
type turnFactory struct{ *limitGate }

type turnStore struct {
	*transferstore.Local
	gate *limitGate
	root string
}

func (f turnFactory) OpenEndpoint(ctx context.Context, ep execution.Endpoint) (transferstore.Store, error) {
	local, err := transferstore.NewLocal(ep.Root)
	if err != nil {
		return nil, err
	}
	return &turnStore{local, f.limitGate, ep.Root}, nil
}

func (s *turnStore) ScanPages(ctx context.Context, opt transferstore.ListOptions, emit func(transferstore.Page) error) error {
	opt.Limit = 1
	return s.Local.ScanPages(ctx, opt, func(p transferstore.Page) error {
		if len(p.Objects) > 0 {
			select {
			case s.gate.entered <- s.root:
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case <-s.gate.release[s.root]:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return emit(p)
	})
}

func TestScanTurnsRotateAtRealLocalPageBoundaries(t *testing.T) {
	held := newLimitGate()
	scanner, _ := newScanner(t, filepath.Join(t.TempDir(), "agent.db"), turnFactory{held}, Options{MaxConcurrentScans: 1, ShareScanSlots: true})
	roots := []string{held.source(t), held.source(t), held.source(t), held.source(t)}
	for i, root := range roots {
		spec := limitSpec(int64(i+1), root)
		first, err := scanner.Start(t.Context(), spec)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := scanner.Start(t.Context(), spec); err != nil || again.Attempt != first.Attempt {
			t.Fatalf("duplicate start: %v", err)
		}
	}
	for page := range 3 {
		for i, root := range roots {
			if got := held.waitEntered(t); got != root {
				t.Fatalf("page %d task %d: got %s want %s", page, i+1, got, root)
			}
			if page == 0 {
				if n, max := scanner.Concurrency(); n != 1 || max != 1 {
					t.Fatalf("counted waiting scans: %d/%d", n, max)
				}
				held.finish(root)
			}
		}
	}
	for i := range roots {
		id := int64(i + 1)
		waitLimitScanEnded(t, scanner, id)
		assertLimitScanCompleted(t, scanner, id)
	}
	if n, _ := scanner.Concurrency(); n != 0 {
		t.Fatal(n)
	}
}

func TestScanTurnsStopLeaseAndLiveLimit(t *testing.T) {
	held := newLimitGate()
	s, _ := newScanner(t, filepath.Join(t.TempDir(), "agent.db"), held, Options{MaxConcurrentScans: 1, ShareScanSlots: true})
	roots := []string{held.source(t), held.source(t), held.source(t), held.source(t)}
	ctx := t.Context()
	for i, root := range roots {
		if _, err := s.Start(ctx, limitSpec(int64(i+1), root)); err != nil {
			t.Fatal(err)
		}
	}
	if got := held.waitEntered(t); got != roots[0] {
		t.Fatal(got)
	}
	if _, err := s.Stop(ctx, 2, 1); err != nil {
		t.Fatal(err)
	}
	waitLimitScanEnded(t, s, 2)
	if err := s.QuiesceParent(ctx, 3); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]Status{2: Stopped, 3: Recoverable} {
		if r, err := s.Status(ctx, id); err != nil || r.Status != want || held.context(roots[id-1]) != nil {
			t.Fatalf("task %d reached source or has wrong status: %s, %v", id, r.Status, err)
		}
	}
	if err := s.SetConcurrency(2); err != nil {
		t.Fatal(err)
	}
	if got := held.waitEntered(t); got != roots[3] {
		t.Fatal(got)
	}
	if _, err := s.Resume(ctx, 2, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, limitSpec(3, roots[2])); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConcurrency(1); err != nil {
		t.Fatal(err)
	}
	held.finish(roots[0])
	waitLimitScanEnded(t, s, 1)
	if n, max := s.Concurrency(); n != 1 || max != 1 {
		t.Fatalf("limit %d/%d", n, max)
	}
	for _, i := range []int{3, 1, 2} {
		if i != 3 {
			if got := held.waitEntered(t); got != roots[i] {
				t.Fatal(got)
			}
		}
		held.finish(roots[i])
		waitLimitScanEnded(t, s, int64(i+1))
	}
	for i := range roots {
		assertLimitScanCompleted(t, s, int64(i+1))
	}
}

func TestScanTurnsBoundLiveCursors(t *testing.T) {
	held := newLimitGate()
	s, _ := newScanner(t, filepath.Join(t.TempDir(), "agent.db"), held, Options{MaxConcurrentScans: 1, ShareScanSlots: true})
	root := held.source(t)
	for i := 1; i <= nodecontrol.MaxScanConcurrency; i++ {
		if _, err := s.Start(t.Context(), limitSpec(int64(i), root)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Start(t.Context(), limitSpec(nodecontrol.MaxScanConcurrency+1, root)); !errors.Is(err, ErrCapacity) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Concurrency(); n != 0 {
		t.Fatalf("leaked %d slots", n)
	}
}
