package master

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func historyFixture(t *testing.T, path string) *taskRuntime {
	t.Helper()
	store, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := newTaskRuntime(&Server{store: store})
	t.Cleanup(func() {
		rt.close()
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return rt
}
func historyEntry(p task.Parent, at time.Time, rate float64) taskRateCache {
	return taskRateCache{generation: p.Generation, observed: at, valid: true, total: rate, basis: execution.BasisTarget, requests: &nodecontrol.TaskRequestRates{Get: rate / 2, Head: 1}}
}

func TestTransferArchiveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	p := task.Parent{ID: 53, Generation: 1, Status: "RUNNING"}
	start := time.Unix(1700000040, 0).Truncate(time.Minute)
	t.Run("periodic and shutdown flush", func(t *testing.T) {
		rt := historyFixture(t, path)
		for i := range 1234 {
			p.Counters.Succeeded = int64(i)
			e := historyEntry(p, start.Add(time.Duration(i)*time.Second), float64(i))
			if i == 72 {
				e.valid = false
			}
			rt.recordTransfer(p, e)
			if i%47 == 0 {
				if err := rt.flushHistory(); err != nil {
					t.Fatal(err)
				}
			}
		}
		if len(rt.transferHistory(p)) != 601 {
			t.Fatal("wrong raw history size")
		}
		if err := rt.server.store.View(func(tx *state.Tx) error {
			n := 0
			err := tx.ScanKeys(historyBucket, "", "", 50, func(string, int64) error { n++; return nil })
			if n != historyRawSlots+1 {
				t.Fatalf("got %d pages", n)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
	rt := historyFixture(t, path)
	short := rt.transferHistory(p)
	long := rt.transferHistoryFor(p, 24*time.Hour)
	if len(short) != 601 || short[0].Objects != 633 || short[600].Objects != 1233 || *short[600].Speed != 1233 {
		t.Fatal("raw points not restored")
	}
	if len(long) != 21 || *long[0].Speed != 29.5 || long[0].Requests.Get != 14.75 || long[0].Objects != 59 || long[1].Speed != nil || long[1].Requests != nil || long[20].Objects != 1233 {
		t.Fatal("minute aggregates not restored")
	}
	if len(rt.transferHistoryFor(p, 1*time.Minute)) != 61 {
		t.Fatal("short zoom")
	}
	if _, ok := rt.rateSnapshot(p); ok {
		t.Fatal("archive used for current speed")
	}
	rt.recordTransfer(p, historyEntry(p, start.Add(1234*time.Second), 7))
	if !rt.transferHistory(p)[600].BreakBefore || rt.transferHistoryFor(p, time.Hour)[20].Speed != nil {
		t.Fatal("missing restart boundary")
	}
	rt.recordTransfer(p, historyEntry(p, start.Add(125*time.Minute), 1))
	if len(rt.transferHistory(p)) != 1 || len(rt.transferHistoryFor(p, time.Hour)) != 1 || len(rt.transferHistoryFor(p, 6*time.Hour)) != 22 {
		t.Fatal("idle window lost")
	}
	old := p
	p.Generation++
	rt.recordTransfer(p, historyEntry(p, start.Add(126*time.Minute), 25))
	if err := rt.flushHistory(); err != nil {
		t.Fatal(err)
	}
	if err := rt.restoreHistory(); err != nil {
		t.Fatal(err)
	}
	if len(rt.transferHistoryFor(p, transferLongWindow)) != 1 || rt.transferHistory(old) != nil {
		t.Fatal("previous generation leaked")
	}
	rt.dropTransferLocked(p.ID)
	if err := rt.flushHistory(); err != nil {
		t.Fatal(err)
	}
	if err := rt.restoreHistory(); err != nil || len(rt.history) > 0 {
		t.Fatal(err, "purged chart reappeared")
	}
}

func TestTransferArchiveRangesAndBounds(t *testing.T) {
	rt := historyFixture(t, filepath.Join(t.TempDir(), "master.db"))
	p := task.Parent{ID: 9, Generation: 1, Status: "RUNNING"}
	epoch := time.Unix(1700000000, 0).Truncate(time.Hour)
	for i := range 60*29 + 1 {
		p.Counters.Succeeded = int64(i)
		rt.recordTransfer(p, historyEntry(p, epoch.Add(time.Duration(i)*time.Minute), float64(i)))
		if i%60 == 0 {
			if err := rt.flushHistory(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := rt.restoreHistory(); err != nil {
		t.Fatal(err)
	}
	got := rt.transferHistoryFor(p, transferLongWindow)
	if len(got) != maxTransferMinutes || got[0].Objects != 300 || got[len(got)-1].Objects != 1740 {
		t.Fatalf("window length %d", len(got))
	}
	if err := rt.server.store.View(func(tx *state.Tx) error {
		n := 0
		err := tx.ScanKeys(historyBucket, "", "", 100, func(string, int64) error { n++; return nil })
		if n > historyMinuteSlots+historyRawSlots {
			t.Fatal("page leak")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
func TestTransferArchiveConcurrentSampling(t *testing.T) {
	rt := historyFixture(t, filepath.Join(t.TempDir(), "master.db"))
	p := task.Parent{ID: 5, Generation: 2}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 903 {
			rt.mu.Lock()
			rt.recordTransfer(p, historyEntry(p, time.Unix(1700000000+int64(i), 0), float64(i)))
			rt.mu.Unlock()
		}
	})
	for range 20 {
		_ = rt.transferHistoryFor(p, transferLongWindow)
		if err := rt.flushHistory(); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if err := rt.flushHistory(); err != nil {
		t.Fatal(err)
	}
	if err := rt.restoreHistory(); err != nil {
		t.Fatal(err)
	}
	if got := rt.transferHistory(p); len(got) != maxTransferPoints || *got[len(got)-1].Speed != 902 {
		t.Fatal("last point lost")
	}
}
func TestTransferHistoryRangeHTTP(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	rt := f.master.tasks
	for i := range 31 {
		rt.recordTransfer(p, historyEntry(p, time.Unix(1700000040+int64(i*60), 0), 1))
	}
	for query, want := range map[string]int{"": 11, "1": 2, "10": 11, "30": 31, "60": 31, "360": 31, "1440": 31, "-1": 0, "abc": 0, "1441": 0} {
		path := fmt.Sprintf("%s/api/master/tasks/%d?historyMinutes=%s", f.http.URL, p.ID, query)
		status, body := request(t, f.http.Client(), "GET", path, f.admin, nil)
		if want == 0 {
			if status != 400 {
				t.Fatalf("range %s accepted", query)
			}
		} else if status != 200 || len(body["data"].(map[string]any)["transferHistory"].([]any)) != want {
			t.Fatalf("range %s", query)
		}
	}
}
func TestTransferETAUsesNetProgress(t *testing.T) {
	rt := new(taskRuntime)
	p := task.Parent{ID: 1, Generation: 1, Status: "RUNNING", ScanComplete: true, ScannedBytes: 1200}
	p.Counters.SkippedBytes = 200
	add := func(i int, done int64, rate float64) any {
		e := historyEntry(p, time.Unix(1700000000+int64(i), 0), rate)
		e.progress = &task.ProgressProjection{Parent: p, TotalBytes: done}
		if rate < 0 {
			e.valid = false
			e.partial = true
		}
		rt.recordTransfer(p, e)
		row := map[string]any{"listObjectSize": p.ScannedBytes, "transferredBytes": done, "progressPercent": 1.0, "progressBasis": "BYTES", "liveProgress": "LIVE"}
		rt.estimateRemaining(p, row)
		return row["estimatedRemainingSeconds"]
	}
	if add(0, 0, 1000) != nil || add(4, 400, 1000) != nil || add(5, 500, 1000) != int64(5) {
		t.Fatal("gross traffic or skipped bytes counted")
	}
	if add(6, 600, 0) != nil || add(7, 700, -1) != nil || add(8, 800, 1) != nil || add(14, 600, 1) != nil {
		t.Fatal("zero, gap or retry inferred an ETA")
	}
	if add(20, 900, 1) != int64(2) || add(31, 950, 1) != nil || add(37, 950, 1) != nil || add(43, 1000, 1) != nil {
		t.Fatal("stale estimate")
	}
	p.ScanComplete = false
	if add(50, 112, 3) != nil || add(56, 124, 3) != nil {
		t.Fatal("unknown task size")
	}
}
