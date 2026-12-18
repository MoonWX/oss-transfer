package execution

import (
	"context"
	"math"
	"time"
)

// WriteTimings counts successful writes only. Aggregates are persisted once
// per child alongside existing result batches. A single PUT includes its
// response in TransferMicros and has no separate commit interval.
type WriteTimings struct {
	Writes         int64 `json:"writes"`
	Confirmations  int64 `json:"confirmations"`
	TransferMicros int64 `json:"transferMicros"`
	WaitMicros     int64 `json:"waitMicros"`
	FinalizeMicros int64 `json:"finalizeMicros"`
	// FileSyncMicros is part of FinalizeMicros, never added to it.
	FileSyncMicros int64 `json:"fileSyncMicros,omitempty"`
}

func (t WriteTimings) valid() bool {
	return t.Writes >= 0 && t.Confirmations >= 0 && t.Confirmations <= t.Writes &&
		t.TransferMicros >= 0 && t.WaitMicros >= 0 && t.FileSyncMicros >= 0 && t.FinalizeMicros >= t.FileSyncMicros &&
		(t.Confirmations != 0 || t.WaitMicros == 0 && t.FinalizeMicros == 0)
}

// Observe counts only advances of the same durable child record. A dropped
// or invalid sample must not reset the baseline for the next observation.
func (t *WriteTimings) Observe(next, old WriteTimings) bool {
	if next.Writes <= old.Writes || !old.valid() || !next.valid() {
		return false
	}
	add := WriteTimings{Writes: next.Writes - old.Writes, Confirmations: next.Confirmations - old.Confirmations,
		TransferMicros: next.TransferMicros - old.TransferMicros, WaitMicros: next.WaitMicros - old.WaitMicros,
		FinalizeMicros: next.FinalizeMicros - old.FinalizeMicros, FileSyncMicros: next.FileSyncMicros - old.FileSyncMicros}
	if !add.valid() {
		return false
	}
	increase := func(n, delta int64) int64 { return n + min(math.MaxInt64-n, delta) }
	t.Writes = increase(t.Writes, add.Writes)
	t.Confirmations = increase(t.Confirmations, add.Confirmations)
	t.TransferMicros = increase(t.TransferMicros, add.TransferMicros)
	t.WaitMicros = increase(t.WaitMicros, add.WaitMicros)
	t.FinalizeMicros = increase(t.FinalizeMicros, add.FinalizeMicros)
	t.FileSyncMicros = increase(t.FileSyncMicros, add.FileSyncMicros)
	return true
}

// The worker is the sole writer. Snapshots use the existing progress mutex.
// Durations are taken from Go's monotonic clock, not from wall-clock epochs.
type writeClock struct {
	start, queued, admitted, synced time.Time
}

func (c writeClock) elapsed(now time.Time) WriteTimings {
	t := WriteTimings{Writes: 1, TransferMicros: now.Sub(c.start).Microseconds()}
	if !c.admitted.IsZero() {
		t.Confirmations = 1
		t.TransferMicros = c.queued.Sub(c.start).Microseconds()
		t.WaitMicros = c.admitted.Sub(c.queued).Microseconds()
		t.FinalizeMicros = now.Sub(c.admitted).Microseconds()
		if !c.synced.IsZero() {
			t.FileSyncMicros = c.synced.Sub(c.admitted).Microseconds()
		}
	}
	return t
}

func (o *objectProgress) beforeFinalize(ctx context.Context) error {
	o.counts.Lock()
	o.clock.queued = time.Now()
	o.confirmed = true // Includes a zero-length local file after EOF.
	o.counts.Unlock()
	if err := o.slot.enter(ctx); err != nil {
		return err
	}
	o.counts.Lock()
	o.clock.admitted = time.Now()
	o.counts.Unlock()
	return nil
}
func (o *objectProgress) fileSynced() {
	o.counts.Lock()
	o.clock.synced = time.Now()
	o.counts.Unlock()
}
func (o *objectProgress) elapsed() *WriteTimings {
	t := o.clock.elapsed(time.Now())
	return &t
}

const PhaseWaitFinalize = "WAITING_FINALIZATION"

type StageCounts struct {
	Transferring int `json:"transferring"`
	Waiting      int `json:"waiting"`
	Finalizing   int `json:"finalizing"`
}

func (c writeClock) stage(counts *StageCounts, item *ObjectProgress) {
	since := c.start
	switch {
	case !c.admitted.IsZero():
		since = c.admitted
		counts.Finalizing++
	case !c.queued.IsZero():
		since = c.queued
		counts.Waiting++
	default:
		counts.Transferring++
	}
	if item == nil {
		return
	}
	if !c.queued.IsZero() {
		item.Stage = "FINALIZING"
		if c.admitted.IsZero() {
			item.Phase = PhaseWaitFinalize
		}
	}
	if !since.IsZero() {
		item.StageMillis = time.Since(since).Milliseconds()
	}
}
