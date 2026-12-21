package master

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Store only the numeric chart samples. They are disposable observations,
// separate from execution, leases, and the durable success ledger. Each task
// owns eleven rotating one-minute pages and 25 one-hour pages, including
// the two partial pages at the boundaries of the visible window.
const (
	historyBucket        = "master-transfer-history"
	historyRawSlots      = maxTransferPoints/60 + 1
	historyMinuteSlots   = maxTransferMinutes/60 + 1
	historyFlushInterval = 5 * time.Second
)

type transferPage struct {
	ID         int64           `json:"id"`
	Generation uint64          `json:"generation"`
	Minutes    bool            `json:"minutes,omitempty"`
	Points     []transferPoint `json:"points"`
}

func (p transferPage) key() string {
	unit, slots, kind := time.Minute, historyRawSlots, "s"
	if p.Minutes {
		unit, slots, kind = time.Hour, historyMinuteSlots, "m"
	}
	slot := p.Points[0].At / unit.Milliseconds() % int64(slots)
	return fmt.Sprintf("%d/%s/%d", p.ID, kind, slot)
}

// Snapshot only pages touched since the previous flush. transferPoint values
// and the numbers they reference are immutable after publication.
func (r *transferRing) takePages(id int64, gen uint64, minutes bool) []transferPage {
	if r.dirtyFrom == 0 {
		return nil
	}
	unit, window := time.Minute.Milliseconds(), transferWindow
	if minutes {
		unit, window = time.Hour.Milliseconds(), transferLongWindow
	}
	// Sparse samples or a delayed flush can span more than a full rotation.
	// Never let an expired page overwrite a newer page in the same slot.
	since := max(r.dirtyFrom, r.at(len(r.points)-1).At-window.Milliseconds())
	var pages []transferPage
	for end := len(r.points); end > 0; {
		at := r.at(end - 1).At
		if at < since {
			break
		}
		start := end - 1
		for start > 0 && r.at(start-1).At/unit == at/unit {
			start--
		}
		page := transferPage{ID: id, Generation: gen, Minutes: minutes, Points: make([]transferPoint, end-start)}
		for i := start; i < end; i++ {
			page.Points[i-start] = r.at(i)
		}
		pages = append(pages, page)
		end = start
	}
	r.dirtyFrom = 0
	return pages
}

func (t *taskRuntime) clearTransferPages(id int64) {
	if t.historyClear == nil {
		t.historyClear = map[int64]bool{}
	}
	t.historyClear[id] = true
}

func (t *taskRuntime) dropTransferLocked(id int64) {
	delete(t.history, id)
	t.clearTransferPages(id)
}

// The ticker is the only writer. Shutdown waits for it before the final flush.
// Neither serialization nor disk I/O runs with the scheduler lock held.
func (t *taskRuntime) flushHistory() error {
	t.mu.Lock()
	cleared := t.historyClear
	t.historyClear = nil
	var pages []transferPage
	for id, s := range t.history {
		pages = append(pages, s.takePages(id, s.generation, false)...)
		pages = append(pages, s.minutes.takePages(id, s.generation, true)...)
	}
	t.mu.Unlock()
	if len(cleared) == 0 && len(pages) == 0 {
		return nil
	}
	err := t.server.store.Update(func(tx *state.Tx) error {
		for id := range cleared {
			var keys []string
			err := tx.ScanKeys(historyBucket, fmt.Sprintf("%d/", id), "", historyRawSlots+historyMinuteSlots, func(k string, _ int64) error {
				keys = append(keys, k)
				return nil
			})
			if err != nil {
				return err
			}
			for _, k := range keys {
				if err := tx.Delete(historyBucket, k); err != nil {
					return err
				}
			}
		}
		for _, p := range pages {
			if err := tx.Put(historyBucket, p.key(), p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.mu.Lock()
		for id := range cleared {
			t.clearTransferPages(id)
		}
		for _, p := range pages {
			if s := t.history[p.ID]; s != nil && s.generation == p.Generation {
				r := &s.transferRing
				if p.Minutes {
					r = &s.minutes
				}
				if r.dirtyFrom == 0 || r.dirtyFrom > p.Points[0].At {
					r.dirtyFrom = p.Points[0].At
				}
			}
		}
		t.mu.Unlock()
	}
	return err
}

func (t *taskRuntime) historyLoop() {
	tick := time.NewTicker(historyFlushInterval)
	defer tick.Stop()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-tick.C:
			if err := t.flushHistory(); err != nil {
				log.Printf("save transfer charts: %v", err)
			}
		}
	}
}

func (r *transferRing) restore(limit int, since int64) {
	sort.Slice(r.points, func(i, j int) bool { return r.points[i].At < r.points[j].At })
	first := sort.Search(len(r.points), func(i int) bool { return r.points[i].At >= since })
	r.points = r.points[max(first, len(r.points)-limit):]
}

// Called before the server starts accepting requests. Wall-clock time does
// not erase a completed task's final window during downtime. The next live
// point starts a new segment, even after a very short restart.
func (t *taskRuntime) restoreHistory() error {
	if t.server.store == nil {
		return nil
	}
	loaded := map[int64]*transferSeries{}
	err := t.server.store.View(func(tx *state.Tx) error {
		return tx.Scan(historyBucket, "", "", maxTransferHistories*(historyRawSlots+historyMinuteSlots), func(key string, raw json.RawMessage) error {
			var page transferPage
			if json.Unmarshal(raw, &page) != nil || page.ID <= 0 || len(page.Points) == 0 || len(page.Points) > maxTransferPoints || page.key() != key {
				return nil
			}
			s := loaded[page.ID]
			if s == nil {
				if len(loaded) >= maxTransferHistories {
					return nil
				}
				s = &transferSeries{generation: page.Generation, resume: true}
				loaded[page.ID] = s
			}
			if s.generation != page.Generation {
				return nil
			}
			if page.Minutes {
				s.minutes.points = append(s.minutes.points, page.Points...)
			} else {
				s.points = append(s.points, page.Points...)
				s.last = max(s.last, page.Points[len(page.Points)-1].At)
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	for id, s := range loaded {
		if len(s.points) == 0 {
			delete(loaded, id)
			t.clearTransferPages(id)
			continue
		}
		s.restore(maxTransferPoints, s.last-transferWindow.Milliseconds())
		s.minutes.restore(maxTransferMinutes, s.last-transferLongWindow.Milliseconds())
	}
	t.history = loaded
	// Upgrade surviving pre-snapshot histories before new live jobs can
	// evict them. Only the bounded hot set is inspected on startup.
	for id, series := range loaded {
		if err := t.freezeChart(id, series.generation, true); err != nil && !errors.Is(err, task.ErrNotFound) {
			log.Printf("restore final transfer chart for task %d: %v", id, err)
		}
	}
	return nil
}
