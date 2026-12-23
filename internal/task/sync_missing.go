package task

import (
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
)

// A notification can precede visibility on the Agent's storage endpoint.
// Keep pending keys until a later HEAD sees them or the short retry window
// expires. Count one missing object only when its event actually drains.
func (plan ChangePlan) missingSources(result *changes.Result) (keys map[string]bool, ambiguous bool) {
	if result.Missing == 0 {
		return nil, false
	}
	// Older Agents included missing sources in Unchanged and sent only a
	// count. Never use such a reply to close an existing write exception.
	if len(result.MissingKeys) == 0 {
		result.Unchanged = nil
	}
	if plan.Request.Reconcile {
		// The only repair that can report a 404 probes one named source.
		// It doesn't consume a pending notification or need a new one.
		return nil, false
	}
	keys = make(map[string]bool, result.Missing)
	for _, k := range result.MissingKeys {
		keys[k] = true
	}
	if len(keys) == 0 {
		// Keep successful assignments and ordinary failures independent.
		// If the other keys mix missing and unchanged, recheck just those
		// keys individually to disambiguate even with a legacy Agent.
		for _, e := range plan.events {
			keys[e.Key] = true
		}
		for _, obj := range result.Objects {
			delete(keys, obj.Key)
		}
		for _, k := range result.Failed {
			delete(keys, k)
		}
		ambiguous = len(keys) != result.Missing
	}
	result.Missing = 0
	return keys, ambiguous
}

func (e *queuedChange) retryProbe(now time.Time, failed, missing, ambiguous bool) bool {
	var delay time.Duration
	switch {
	case failed:
		e.Attempts = min(e.Attempts+1, 8)
		delay = time.Second << e.Attempts
	case missing && ambiguous:
		e.ProbeAlone = true
	case missing:
		// A genuinely deleted source must not occupy the queue forever.
		delays := [...]time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}
		if int(e.Misses) >= len(delays) {
			return false
		}
		delay = delays[e.Misses]
		e.Misses++
	default:
		return false
	}
	e.Attempts = max(1, e.Attempts)
	e.SettleBy = 0
	e.Due = now.Add(delay).UnixMilli()
	return true
}
