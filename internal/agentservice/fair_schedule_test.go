package agentservice

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/ratelimit"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func head(parent int64) execution.Record {
	return execution.Record{Job: execution.Job{ChildID: fmt.Sprintf("%d-1", parent), ParentID: parent}}
}

func parents(records []execution.Record) []int64 {
	out := make([]int64, len(records))
	for i, record := range records {
		out[i] = record.Job.ParentID
	}
	return out
}

// The parent running the fewest children goes first; on a tie, the one that
// started a child least recently; parents that could not start wait.
func TestFairOrderRanksByRunningChildrenThenByTurn(t *testing.T) {
	heads := []execution.Record{head(1), head(2), head(3)}
	got := parents(fairOrder(heads, map[int64]int{1: 3, 2: 1, 3: 2}, nil, nil))
	if fmt.Sprint(got) != "[2 3 1]" {
		t.Fatalf("by running children: %v", got)
	}
	got = parents(fairOrder(heads, map[int64]int{}, map[int64]uint64{1: 7, 3: 2}, nil))
	if fmt.Sprint(got) != "[2 3 1]" {
		t.Fatalf("by last start: %v", got)
	}
	got = parents(fairOrder(heads, map[int64]int{}, nil, map[int64]bool{2: true}))
	if fmt.Sprint(got) != "[1 3]" {
		t.Fatalf("without the blocked parent: %v", got)
	}
}

// With one run slot, a later task with a single child starts as soon as the
// slot frees, although an earlier task has many children waiting: the two
// take turns instead of the earlier one running all of its children first.
func TestTasksTakeTurnsForANodesRunSlots(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := state.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := New(db, Options{Execution: execution.Options{MaxConcurrentJobs: 1, WorkersPerJob: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	source, target := t.TempDir(), t.TempDir()
	if err = os.WriteFile(filepath.Join(source, "data"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := transferstore.NewLocal(source)
	if err != nil {
		t.Fatal(err)
	}
	object, err := store.Stat(ctx, "data")
	store.Close()
	if err != nil {
		t.Fatal(err)
	}
	for parent := int64(1); parent <= 2; parent++ {
		if err = s.Limits.ApplyParent(ctx, ratelimit.ParentLimit{ParentID: parent, Generation: 1, Revision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	accept := func(parent int64, number int) {
		job := execution.Job{ChildID: fmt.Sprintf("%d-%d", parent, number), ParentID: parent, Number: number, Generation: 1, Source: execution.Endpoint{Kind: "LOCAL", Root: source}, Destination: execution.Endpoint{Kind: "LOCAL", Root: target}, ConflictPolicy: "OVERWRITE", DiscoveryComplete: true, Items: []execution.Item{{ID: "data", Source: object, DestinationKey: fmt.Sprintf("%d-%d", parent, number)}}}
		if _, err := s.Engine.Accept(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	// Hold admission while both tasks' children arrive, the earlier task's first.
	s.softwareMu.Lock()
	const earlier = 40
	for number := 1; number <= earlier; number++ {
		accept(1, number)
	}
	accept(2, 1)
	s.softwareMu.Unlock()
	s.signal()
	started := func(child string) time.Time {
		for {
			record, err := s.Engine.Get(ctx, child)
			if err != nil {
				t.Fatal(err)
			}
			if record.Status == execution.Completed && record.StartedAt != nil {
				return *record.StartedAt
			}
			if record.Status == execution.Failed {
				t.Fatalf("%s failed: %+v", child, record)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s did not complete: %v", child, ctx.Err())
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	later := started("2-1")
	if second := started("1-2"); !later.Before(second) {
		t.Fatalf("the later task started at %v, after the earlier task's second child at %v", later, second)
	}
	started(fmt.Sprintf("1-%d", earlier))
}
