package master

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log"
	"time"

	"github.com/MoonWX/oss-transfer/internal/task"
)

// The live cache has a fixed task limit. Freeze only the final windows of
// completed runs. Their snapshots are read on demand, never into the rate or
// ETA caches, and are removed with the task.
type completedChart struct {
	Generation uint64          `json:"generation"`
	Raw        []transferPoint `json:"raw"`
	Minutes    []transferPoint `json:"minutes"`
}

func (t *taskRuntime) finishIfReady(id int64, generation uint64) (bool, error) {
	ended, err := t.repo.FinishIfReady(id, generation)
	if ended && err == nil {
		if saveErr := t.freezeChart(id, generation, false); saveErr != nil {
			// Losing a chart must not fail a transfer that was already committed.
			log.Printf("save final transfer chart for task %d: %v", id, saveErr)
		}
	}
	return ended, err
}

func (t *taskRuntime) freezeChart(id int64, generation uint64, restoring bool) error {
	p, err := t.repo.Get(id)
	if err != nil {
		return err
	}
	if p.Generation != generation || p.Purged || p.Status != "COMPLETED" || p.FinishedAt == nil {
		return nil
	}
	if restoring {
		if data, err := t.repo.CompletedChart(id); err != nil || len(data) > 0 {
			return err
		}
	}
	// Take immutable copies under the scheduler lock. All compression and
	// storage work runs outside it.
	t.mu.Lock()
	s := t.history[id]
	c := completedChart{Generation: generation}
	if s != nil && s.generation == generation {
		c.Raw = s.window(p, transferWindow)
		c.Minutes = s.window(p, transferLongWindow)
	}
	t.mu.Unlock()
	if len(c.Raw) < 2 && len(c.Minutes) < 2 {
		return nil
	}
	var out bytes.Buffer
	z, err := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(z).Encode(c); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	return t.repo.SaveCompletedChart(id, generation, out.Bytes())
}

func (t *taskRuntime) savedChart(p task.Parent, window time.Duration) []transferPoint {
	if p.Status != "COMPLETED" || p.FinishedAt == nil || t.repo == nil || t.server == nil || t.server.store == nil {
		return nil
	}
	raw, err := t.repo.CompletedChart(p.ID)
	if err != nil || len(raw) == 0 {
		return nil
	}
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, 2<<20))
	var c completedChart
	if err != nil || json.Unmarshal(data, &c) != nil || c.Generation != p.Generation || len(c.Raw) > maxTransferPoints || len(c.Minutes) > maxTransferMinutes {
		return nil
	}
	points := c.Raw
	if window > transferWindow {
		points = c.Minutes
	}
	end := p.FinishedAt.UnixMilli()
	if len(points) == 0 || points[len(points)-1].At != end {
		return nil
	}
	first := 0
	for i, v := range points {
		if i > 0 && v.At <= points[i-1].At {
			return nil
		}
		if v.At < end-window.Milliseconds() {
			first = i + 1
		}
	}
	return points[first:]
}
