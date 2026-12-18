package task

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
)

func TestWriteTimingsPersistAndCountOnlyFreshObservations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, repo := openTest(t, path)
	defer func() { _ = db.Close() }()
	p, rows := observationPage(t, repo, 2, 2)
	r := rows[0].Record
	r.Timings = execution.WriteTimings{Writes: 2, Confirmations: 2, TransferMicros: 12, WaitMicros: 4, FinalizeMicros: 6, FileSyncMicros: 3}
	partial := r
	partial.UpdatedAt = r.UpdatedAt.Add(-time.Second)
	partial.Status = execution.Running
	partial.Counters.Succeeded = 1
	partial.Counters.SucceededBytes = 1024
	partial.Results = append([]execution.ItemResult(nil), r.Results...)
	partial.Results[1] = execution.PendingResult(partial.Results[1])
	partial.Timings = execution.WriteTimings{Writes: 1, Confirmations: 1, TransferMicros: 9, WaitMicros: 3, FinalizeMicros: 4, FileSyncMicros: 2}
	if err := repo.Observe(p.ID, p.Generation, 1, partial); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []execution.WriteTimings{{}, {Writes: 2, Confirmations: 1, TransferMicros: -1}, {Writes: 2, Confirmations: 3}} {
		incomplete := partial
		incomplete.Timings = bad
		assertNoTaskCommit(t, path, func() error { return repo.Observe(p.ID, p.Generation, 1, incomplete) })
	}
	rows[0].Record = r
	rows[1].Record.Timings = execution.WriteTimings{Writes: 2, TransferMicros: 10}
	if err := repo.ObserveBatch(p.ID, p.Generation, rows); err != nil {
		t.Fatal(err)
	}
	assertNoTaskCommit(t, path, func() error { return repo.ObserveBatch(p.ID, p.Generation, rows) })
	if err := repo.Observe(p.ID, p.Generation, 1, partial); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, repo = openTest(t, path)
	saved, err := repo.Get(p.ID)
	want := execution.WriteTimings{Writes: 4, Confirmations: 2, TransferMicros: 22, WaitMicros: 4, FinalizeMicros: 6, FileSyncMicros: 3}
	if err != nil || saved.Timings != want || saved.Counters.Succeeded != 4 {
		t.Fatalf("after restart: %+v, %v", saved.Timings, err)
	}
	job := r.Job
	job.Assignment++
	seed, err := failoverSeed(job, r, r.UpdatedAt)
	if err != nil || seed.Timings != (execution.WriteTimings{}) || seed.Counters != r.Counters {
		t.Fatalf("reassigned work: %+v, %v", seed, err)
	}
}
