package master

import (
	"time"

	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// At most one rate collection starts per second per task. Keep the last ten
// minutes of the latest run, even if the detail drawer was never opened.
// Completed tasks can still be inspected until busier tasks displace them.
const (
	transferWindow       = 10 * time.Minute
	maxTransferPoints    = int(transferWindow/time.Second) + 1
	maxTransferHistories = 256
)

// No object names, progress projections or per-node maps are retained.
// The object count is durable even when missing nodes make both rates unknown.
type transferPoint struct {
	At       int64                         `json:"at"`
	Objects  int64                         `json:"objects"`
	Speed    *float64                      `json:"bytesPerSecond,omitempty"`
	Basis    string                        `json:"basis,omitempty"`
	Requests *nodecontrol.TaskRequestRates `json:"requests,omitempty"`
}

type transferSeries struct {
	generation uint64
	last       int64
	start      int
	points     []transferPoint
}

// Called with t.mu held, only for the winning sample in sampleRates.
func (t *taskRuntime) recordTransfer(p task.Parent, entry taskRateCache) {
	if entry.progress != nil {
		p = entry.progress.Parent
	}
	if p.Deleted || p.Purged || p.Generation != entry.generation || entry.observed.IsZero() {
		return
	}
	point := transferPoint{At: entry.observed.UnixMilli(), Objects: p.Counters.Succeeded}
	if entry.valid && validTaskRate(entry.total) {
		speed := entry.total
		point.Speed, point.Basis = &speed, entry.basis
		if entry.requests != nil {
			rates := *entry.requests
			point.Requests = &rates
		}
	}
	series := t.history[p.ID]
	if series != nil && series.generation > p.Generation {
		return
	}
	if series == nil {
		if t.history == nil {
			t.history = make(map[int64]*transferSeries)
		}
		if len(t.history) >= maxTransferHistories {
			var oldest *transferSeries
			var evict int64
			for id, s := range t.history {
				if oldest == nil || s.last < oldest.last {
					oldest, evict = s, id
				}
			}
			delete(t.history, evict)
		}
		series = &transferSeries{}
		t.history[p.ID] = series
	}
	// The x axis is wall time. Do not join unrelated runs, a clock rollback,
	// or the two sides of a long idle period.
	if series.generation != p.Generation || point.At < series.last || point.At-series.last > transferWindow.Milliseconds() {
		*series = transferSeries{generation: p.Generation}
	}
	n := len(series.points)
	switch {
	case n > 0 && point.At == series.last:
		series.points[(series.start+n-1)%n] = point
	case n < maxTransferPoints:
		series.points = append(series.points, point)
	default:
		series.points[series.start] = point
		series.start = (series.start + 1) % n
	}
	series.last = point.At
}

func (t *taskRuntime) transferHistory(p task.Parent) []transferPoint {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.history[p.ID]
	if s == nil || s.generation != p.Generation || p.Deleted || p.Purged {
		return nil
	}
	// JSON encoding must never see slots being overwritten by the sampler.
	// Completion can overtake the next rate sample. Use the durable result
	// at the actual finish time without manufacturing a final rate or
	// extending the window each time the operator opens the drawer.
	ended := task.Ended(p.Status) && p.FinishedAt != nil
	last := s.last
	if ended {
		last = p.FinishedAt.UnixMilli()
	}
	since := last - transferWindow.Milliseconds()
	out := make([]transferPoint, 0, len(s.points)+1)
	for i := range s.points {
		v := s.points[(s.start+i)%len(s.points)]
		if v.At >= since && v.At <= last {
			out = append(out, v)
		}
	}
	if n := len(out); ended && n > 0 {
		if out[n-1].At == last {
			out[n-1].Objects = p.Counters.Succeeded
		} else {
			if n == maxTransferPoints {
				out = out[1:]
			}
			out = append(out, transferPoint{At: last, Objects: p.Counters.Succeeded})
		}
	}
	return out
}
