package task

import (
	"slices"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// A notification normally becomes eligible immediately. Only a change that
// overtook a HEAD or invalidated a running copy enters the quiet window.
// The persisted deadline bounds postponement by further notifications.
const (
	changeQuietPeriod = 150 * time.Millisecond
	maxChangeDelay    = 750 * time.Millisecond
)

func (e *queuedChange) settle(now time.Time) {
	if e.SettleBy == 0 {
		e.SettleBy = now.Add(maxChangeDelay).UnixMilli()
	}
	e.Due = min(e.SettleBy, now.Add(changeQuietPeriod).UnixMilli())
}

// Update both indexes in the same write transaction, including on a restart
// in the middle of a burst. A changed due time must not leave an old entry.
func storeChange(tx *state.Tx, id int64, e queuedChange, previous *queuedChange) error {
	if previous != nil && previous.Due != e.Due {
		if err := tx.Delete(syncQueue, queueKey(id, *previous)); err != nil {
			return err
		}
	}
	if err := tx.Put(syncIndex, indexKey(id, e.Key), e); err != nil {
		return err
	}
	return tx.Put(syncQueue, queueKey(id, e), e)
}

// Keep the fresher notification pending. In particular, a stale "unchanged"
// result cannot clear an open failure, even if no copy was requested.
func dropSuperseded(result *changes.Result, newer map[string]bool) {
	if len(newer) == 0 {
		return
	}
	result.Objects = slices.DeleteFunc(slices.Clone(result.Objects), func(o transferstore.Object) bool { return newer[o.Key] })
	result.Unchanged = slices.DeleteFunc(slices.Clone(result.Unchanged), func(k string) bool { return newer[k] })
}
