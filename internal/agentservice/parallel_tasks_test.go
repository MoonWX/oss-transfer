package agentservice

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type gatedBatchTarget struct {
	transferstore.Store
	before func(context.Context, string) error
}

func (g gatedBatchTarget) Write(ctx context.Context, key string, src io.Reader, options transferstore.WriteOptions) (transferstore.WriteResult, error) {
	if err := g.before(ctx, key); err != nil {
		return transferstore.WriteResult{}, err
	}
	return g.Store.Write(ctx, key, src, options)
}

// A first task owns every child and has a write in progress on each.
// Later arrivals must run before any of its batches can finish, without
// losing, cancelling or repeating any of the writes already in flight.
func TestLateTasksShareFullNodeAtObjectBoundaries(t *testing.T) {
	const slots = 4
	f := newScheduleFixture(t, slots, Options{scheduleEvery: -1})
	e := f.service.Engine
	entered := make(chan string, slots*2)
	first, rest := make(chan struct{}), make(chan struct{})
	releaseFirst, releaseRest := sync.OnceFunc(func() { close(first) }), sync.OnceFunc(func() { close(rest) })
	defer releaseFirst()
	defer releaseRest()
	var mu sync.Mutex
	writes := map[string]int{}
	f.stores.wrapTarget = func(target transferstore.Store) transferstore.Store {
		return gatedBatchTarget{target, func(ctx context.Context, key string) error {
			mu.Lock()
			writes[key]++
			mu.Unlock()
			if !strings.HasPrefix(key, "1-") {
				return nil
			}
			gate := first
			if strings.Contains(key, ".") {
				gate = rest
			}
			entered <- key
			select {
			case <-gate:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}
	}
	for i := 1; i <= slots; i++ {
		f.acceptBatch(1, i, 1, 2)
	}
	f.round()
	for range slots {
		f.stores.release(f.opened())
	}
	nextWrite := func() string {
		t.Helper()
		select {
		case key := <-entered:
			return key
		case <-f.ctx.Done():
			t.Fatal("waiting for write")
			return ""
		}
	}
	for range slots {
		if key := nextWrite(); strings.Contains(key, ".") {
			t.Fatalf("unexpected second write %s", key)
		}
	}
	for p := int64(2); p <= slots; p++ {
		f.accept(p, 1, 1)
	}
	// Repeated wakes must not cancel open writes or overcommit the node.
	for range slots {
		f.round()
	}
	if running := e.RunningByParent(); running[1] != slots || len(running) != 1 {
		t.Fatal(running)
	}
	f.noneOpened()
	releaseFirst()
	only := strings.TrimSuffix(nextWrite(), ".1")
	for {
		changed := e.CapacityChanged()
		if active, _ := e.Concurrency(); active == 1 {
			break
		}
		select {
		case key := <-entered:
			t.Fatalf("another child got a second write before late tasks: %s", key)
		case <-changed:
		case <-f.ctx.Done():
			t.Fatal("other children did not yield")
		}
	}
	for i := 1; i <= slots; i++ {
		child := fmt.Sprintf("1-%d", i)
		if child == only {
			continue
		}
		r, err := f.service.Jobs.Get(f.ctx, child)
		if err != nil || r.Status != execution.Waiting || r.Error != "" || r.Counters.Succeeded != 1 || r.Counters.Failed != 0 {
			t.Fatalf("%s: %s %s %+v, %v", child, r.Status, r.Error, r.Counters, err)
		}
	}
	f.round()
	running := e.RunningByParent()
	for p := int64(1); p <= slots; p++ {
		if running[p] != 1 {
			t.Fatalf("no slot for task %d: %v", p, running)
		}
	}
	for range slots - 1 {
		f.finish(f.opened())
	}
	f.round()
	releaseRest()
	for i := 1; i <= slots; i++ {
		child := fmt.Sprintf("1-%d", i)
		r, err := e.Wait(f.ctx, child)
		if err != nil || r.Status != execution.Completed || r.Counters.Succeeded != 2 {
			t.Fatalf("%s: %s %+v, %v", child, r.Status, r.Counters, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != slots*2+slots-1 {
		t.Fatal(writes)
	}
	for key, n := range writes {
		content, err := os.ReadFile(filepath.Join(f.target, key))
		if err != nil || n != 1 || string(content) != "data" {
			t.Fatalf("%q writes=%d content=%q err=%v", key, n, content, err)
		}
	}
}
