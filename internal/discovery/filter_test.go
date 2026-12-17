package discovery

import (
	"context"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"path/filepath"
	"testing"
)

func TestObjectFiltersPrecedeBatchingAndSurviveResume(t *testing.T) {
	scanner, db := newScanner(t, filepath.Join(t.TempDir(), "agent.db"), &localFactory{}, Options{MaxBatchObjects: 2})
	if err := db.ClaimRole("agent"); err != nil {
		t.Fatal(err)
	}
	spec := localSpec(sourceFiles(t, 11))
	spec.Filters = []objectfilter.Rule{
		{Action: "INCLUDE", Type: "REGEX", Pattern: `^000[1-5]\.txt$`},
		{Action: "INCLUDE", Type: "GLOB", Pattern: "001?.txt"},
		{Action: "EXCLUDE", Type: "PREFIX", Pattern: "0003"},
	}
	ctx := context.Background()
	if _, err := scanner.Start(ctx, spec); err != nil {
		t.Fatal(err)
	}
	current := waitStatus(t, scanner, Completed)
	if current.TotalObjects != 5 || current.LastBatch != 3 {
		t.Fatalf("objects=%d batches=%d", current.TotalObjects, current.LastBatch)
	}
	assertBatches(t, scanner, 1, 5)
	if next, err := scanner.Resume(ctx, 1, 2); err != nil || !next.ScanComplete || next.TotalObjects != 5 || !sameSpec(next.Spec, spec) {
		t.Fatal(next, err)
	}
	spec.Filters[0].Pattern = "("
	if _, err := scanner.Start(ctx, spec); err != ErrInvalid {
		t.Fatal(err)
	}
}

func TestObjectFiltersCanExcludeEntireScan(t *testing.T) {
	scanner, db := newScanner(t, filepath.Join(t.TempDir(), "agent.db"), &localFactory{}, Options{})
	if err := db.ClaimRole("agent"); err != nil {
		t.Fatal(err)
	}
	spec := localSpec(sourceFiles(t, 5))
	spec.Filters = []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "**"}}
	if _, err := scanner.Start(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	current := waitStatus(t, scanner, Completed)
	if current.TotalObjects != 0 || !current.ScanComplete || current.LastBatch != 0 {
		t.Fatal(current)
	}
}
