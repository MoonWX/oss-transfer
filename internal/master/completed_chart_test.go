package master

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/task"
)

func TestCompletedChartsSurviveEvictionAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	var done task.Parent
	t.Run("finish and evict", func(t *testing.T) {
		rt := historyFixture(t, path)
		if err := rt.server.store.ClaimRole("master"); err != nil {
			t.Fatal(err)
		}
		spec, _, _, err := normalizeTaskRequest(ossTaskRequest(), "add-buckets")
		if err != nil {
			t.Fatal(err)
		}
		spec.Nodes = []task.Node{{ID: "n", EnrollmentID: "enrolled", Address: "n.example"}}
		p, _, err := rt.repo.Create(spec, "test")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now().Add(-20 * time.Minute).Truncate(time.Minute)
		for i := range 1200 {
			rt.recordTransfer(p, historyEntry(p, start.Add(time.Duration(i)*time.Second), float64(i)))
			if i == 1195 {
				if err := rt.flushHistory(); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := rt.repo.ScanProgress(p.ID, p.Generation, 0, 0, 0, true, ""); err != nil {
			t.Fatal(err)
		}
		if ok, err := rt.finishIfReady(p.ID, p.Generation); err != nil || !ok {
			t.Fatal("finalize", ok, err)
		}
		done, err = rt.repo.Get(p.ID)
		if err != nil || done.Status != "COMPLETED" {
			t.Fatal(done.Status, err)
		}
		// The final chart was committed after the last periodic checkpoint.
		// Simulate an abrupt restart before normal shutdown can flush the latter.
		if err := rt.restoreHistory(); err != nil {
			t.Fatal(err)
		}
		restored := rt.transferHistory(done)
		if len(restored) < 2 || restored[len(restored)-2].Speed == nil || *restored[len(restored)-2].Speed != 1199 {
			t.Fatal("the older periodic checkpoint hid the last four samples")
		}
		for id := int64(2); id <= maxTransferHistories+1; id++ {
			active := task.Parent{ID: id, Generation: 1, Status: "RUNNING"}
			rt.recordTransfer(active, historyEntry(active, done.FinishedAt.Add(time.Minute), 15))
		}
		if rt.history[done.ID] != nil || len(rt.history) != maxTransferHistories {
			t.Fatal("finished task retained in hot cache")
		}
		if err := rt.flushHistory(); err != nil {
			t.Fatal(err)
		}
		if chart := rt.transferHistory(done); len(chart) < 2 || chart[len(chart)-1].Speed != nil {
			t.Fatal("missing chart or fabricated final speed")
		}
	})
	rt := historyFixture(t, path)
	for _, duration := range []time.Duration{transferWindow, transferLongWindow} {
		rows := rt.transferHistoryFor(done, duration)
		if len(rows) < 2 || rows[0].At < done.FinishedAt.Add(-duration).UnixMilli() || rows[len(rows)-1].At != done.FinishedAt.UnixMilli() || rows[0].Speed == nil || rows[0].Requests == nil {
			t.Fatal("invalid frozen history", duration, len(rows))
		}
	}
	if rt.history[done.ID] != nil {
		t.Fatal("loading a completed task evicted a live task")
	}
	if _, ok := rt.rateSnapshot(done); ok {
		t.Fatal("historical rate reported as live")
	}
	other := done
	other.Generation++
	if len(rt.transferHistory(other)) > 0 {
		t.Fatal("chart leaked to new generation")
	}
	if _, err := rt.repo.Recycle(done.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.repo.Purge(done.ID); err != nil {
		t.Fatal(err)
	}
	if err := rt.repo.SaveCompletedChart(done.ID, done.Generation, []byte("late")); err != nil {
		t.Fatal(err)
	}
	if raw, err := rt.repo.CompletedChart(done.ID); err != nil || len(raw) > 0 {
		t.Fatal("purged chart was resurrected", err)
	}
}

func TestCompletedChartBackfillsOlderTaskOnRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	var p task.Parent
	t.Run("existing completion", func(t *testing.T) {
		rt := historyFixture(t, path)
		if err := rt.server.store.ClaimRole("master"); err != nil {
			t.Fatal(err)
		}
		spec, _, _, err := normalizeTaskRequest(ossTaskRequest(), "add-buckets")
		if err != nil {
			t.Fatal(err)
		}
		spec.Nodes = []task.Node{{ID: "n", EnrollmentID: "enrolled", Address: "n.example"}}
		p, _, err = rt.repo.Create(spec, "test")
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.repo.ScanProgress(p.ID, p.Generation, 0, 0, 0, true, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.repo.FinishIfReady(p.ID, p.Generation); err != nil {
			t.Fatal(err)
		}
		p, err = rt.repo.Get(p.ID)
		if err != nil || p.FinishedAt == nil {
			t.Fatal(err)
		}
		rt.recordTransfer(p, historyEntry(p, p.FinishedAt.Add(-time.Minute), 14))
		rt.recordTransfer(p, historyEntry(p, p.FinishedAt.Add(-time.Second), 20))
	})
	rt := historyFixture(t, path)
	delete(rt.history, p.ID)
	rows := rt.transferHistory(p)
	if len(rows) != 3 || *rows[1].Speed != 20 || rows[2].Speed != nil {
		t.Fatal("old task was not preserved", len(rows))
	}
}
