package master

import (
	"math"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"

	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// The raw series is small enough for interactive zoom. Long views use one
// sample per minute. Both windows end with the latest run of the task.
const (
	transferWindow       = 10 * time.Minute
	maxTransferPoints    = int(transferWindow/time.Second) + 1
	maxTransferHistories = 256
	transferLongWindow   = 24 * time.Hour
	maxTransferMinutes   = int(transferLongWindow/time.Minute) + 1
)

// No object names, progress projections or per-node maps are retained.
// The object count is durable even when missing nodes make both rates unknown.
type transferPoint struct {
	At          int64                         `json:"at"`
	Objects     int64                         `json:"objects"`
	Speed       *float64                      `json:"bytesPerSecond,omitempty"`
	Basis       string                        `json:"basis,omitempty"`
	Requests    *nodecontrol.TaskRequestRates `json:"requests,omitempty"`
	BreakBefore bool                          `json:"breakBefore,omitempty"`
	// Only contiguous live, complete progress can drive an ETA. Never persist
	// these bytes as transfer credit or reuse them across a restart.
	net *int64
}

type transferSeries struct {
	transferRing
	minutes    transferRing
	resume     bool
	generation uint64
	last       int64
}
type transferRing struct {
	start     int
	points    []transferPoint
	dirtyFrom int64
}

func (r *transferRing) at(i int) transferPoint {
	return r.points[(r.start+i)%len(r.points)]
}
func (r *transferRing) push(point transferPoint, limit int) {
	n := len(r.points)
	switch {
	case n > 0 && point.At == r.at(n-1).At:
		r.points[(r.start+n-1)%n] = point
	case n < limit:
		r.points = append(r.points, point)
	default:
		r.points[r.start] = point
		r.start = (r.start + 1) % n
	}
	if r.dirtyFrom == 0 {
		r.dirtyFrom = point.At
	}
}
func transferMinute(at int64) int64 { return at / time.Minute.Milliseconds() }

// Average observed rates, never sum them. Counts are cumulative, so keep
// the last one. A missing report is not a zero or a reason to draw through
// the gap, and different reporting bases cannot be averaged together.
func (s *transferSeries) rollup() transferPoint {
	n := len(s.points)
	last := s.at(n - 1)
	first := n - 1
	for first > 0 && transferMinute(s.at(first-1).At) == transferMinute(last.At) {
		first--
	}
	out := transferPoint{At: last.At, Objects: last.Objects, BreakBefore: s.at(first).BreakBefore}
	var rate float64
	var requests nodecontrol.TaskRequestRates
	complete, hasRequests := true, true
	for i := first; i < n; i++ {
		v := s.at(i)
		if i != first && v.BreakBefore || v.Speed == nil || v.Basis != last.Basis {
			complete = false
		} else {
			rate += *v.Speed
		}
		if v.Requests == nil {
			hasRequests = false
			continue
		}
		requests.List += v.Requests.List
		requests.Get += v.Requests.Get
		requests.Head += v.Requests.Head
		requests.Put += v.Requests.Put
	}
	count := float64(n - first)
	if complete && validTaskRate(rate) {
		rate /= count
		out.Speed, out.Basis = &rate, last.Basis
		if hasRequests {
			requests.List /= count
			requests.Get /= count
			requests.Head /= count
			requests.Put /= count
			out.Requests = &requests
		}
	}
	return out
}

// Called with t.mu held, only for the winning sample in sampleRates.
func (t *taskRuntime) recordTransfer(p task.Parent, entry taskRateCache) {
	if entry.progress != nil {
		p = entry.progress.Parent
	}
	if t.closed || p.Deleted || p.Purged || p.Generation != entry.generation || entry.observed.IsZero() {
		return
	}
	point := transferPoint{At: entry.observed.UnixMilli(), Objects: p.Counters.Succeeded}
	if entry.valid && validTaskRate(entry.total) {
		speed := entry.total
		point.Speed, point.Basis = &speed, entry.basis
		if entry.progress != nil && entry.basis == execution.BasisTarget && !entry.partial && p.ScanComplete && !p.Listening() && p.Status == "RUNNING" {
			done := entry.progress.TotalBytes
			point.net = &done
		}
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
			t.dropTransferLocked(evict)
		}
		series = &transferSeries{}
		t.history[p.ID] = series
	}
	if series.generation != p.Generation || point.At < series.last || point.At-series.last > transferLongWindow.Milliseconds() {
		if len(series.points) > 0 {
			t.clearTransferPages(p.ID)
		}
		*series = transferSeries{generation: p.Generation}
	}
	if len(series.points) > 0 {
		if transferMinute(series.last) != transferMinute(point.At) {
			series.minutes.push(series.rollup(), maxTransferMinutes)
		}
		point.BreakBefore = series.resume || point.At-series.last > taskRateMaxAge.Milliseconds()
		if point.At == series.last {
			point.BreakBefore = series.at(len(series.points) - 1).BreakBefore
		}
		series.resume = false
		if point.At-series.last > transferWindow.Milliseconds() {
			series.transferRing = transferRing{}
		}
	}
	series.push(point, maxTransferPoints)
	series.last = point.At
}

// Estimate from newly credited bytes, not gross upload traffic (which can
// include retries). Skip bytes shrink the denominator, not the measured rate.
func (t *taskRuntime) estimateRemaining(p task.Parent, row map[string]any) {
	if p.Status != "RUNNING" || !p.ScanComplete || p.Listening() || p.Counters.Failed > 0 || row["liveProgress"] != "LIVE" || row["progressBasis"] != "BYTES" || row["progressPercent"] == nil {
		return
	}
	total, _ := row["listObjectSize"].(int64)
	done, _ := row["transferredBytes"].(int64)
	remaining := total - p.Counters.SkippedBytes - done
	if remaining <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.history[p.ID]
	if s == nil || s.generation != p.Generation || len(s.points) < 2 || s.resume {
		return
	}
	last := s.at(len(s.points) - 1)
	if last.net == nil || last.Speed == nil || *last.Speed <= 0 {
		return
	}
	first := last
	for i := len(s.points) - 2; i >= 0; i-- {
		v := s.at(i)
		if first.BreakBefore || v.net == nil || *v.net > *first.net || last.At-v.At > 30000 {
			break
		}
		first = v
	}
	if last.At-first.At < 5000 || *last.net <= *first.net {
		return
	}
	seconds := math.Ceil(float64(remaining) / float64(*last.net-*first.net) * float64(last.At-first.At) / 1000)
	if seconds > 0 && seconds < math.MaxInt64 {
		row["estimatedRemainingSeconds"] = int64(seconds)
	}
}

func (t *taskRuntime) transferHistory(p task.Parent) []transferPoint {
	return t.transferHistoryFor(p, transferWindow)
}
func (t *taskRuntime) transferHistoryFor(p task.Parent, window time.Duration) []transferPoint {
	if p.Deleted || p.Purged {
		return nil
	}
	t.mu.Lock()
	var points []transferPoint
	var restored bool
	if s := t.history[p.ID]; s != nil && s.generation == p.Generation {
		points = s.window(p, window)
		restored = s.resume
	}
	t.mu.Unlock()
	// A restart can load the previous periodic checkpoint even though the
	// final snapshot has already committed. Prefer the snapshot in that case.
	if p.Status == "COMPLETED" && (restored || len(points) < 2) {
		if saved := t.savedChart(p, window); len(saved) >= 2 || len(saved) > len(points) {
			return saved
		}
	}
	return points
}

func (s *transferSeries) window(p task.Parent, window time.Duration) []transferPoint {
	// JSON encoding must never see slots being overwritten by the sampler.
	// Completion can overtake the next rate sample. Use the durable result
	// at the actual finish time without manufacturing a final rate or
	// extending the window each time the operator opens the drawer.
	ended := task.Ended(p.Status) && p.FinishedAt != nil
	last := s.last
	if ended {
		last = p.FinishedAt.UnixMilli()
	}
	since := last - window.Milliseconds()
	ring, limit := &s.transferRing, maxTransferPoints
	if window > transferWindow {
		ring, limit = &s.minutes, maxTransferMinutes
	}
	out := make([]transferPoint, 0, len(ring.points)+2)
	for i := range ring.points {
		v := ring.at(i)
		if v.At >= since && v.At <= last {
			out = append(out, v)
		}
	}
	if window > transferWindow && len(s.points) > 0 && s.last >= since && s.last <= last {
		out = append(out, s.rollup())
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	if n := len(out); ended && n > 0 {
		if out[n-1].At == last {
			out[n-1].Objects = p.Counters.Succeeded
		} else {
			if n == limit {
				out = out[1:]
			}
			out = append(out, transferPoint{At: last, Objects: p.Counters.Succeeded})
		}
	}
	return out
}
