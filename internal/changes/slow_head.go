package changes

import (
	"context"
	"errors"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// All keys in an event page wait for the last HEAD. Allow a single extra
// read across the whole page only if another HEAD to that endpoint was fast
// and an already-sent request is still waiting for its first response byte.
// Both reads go through the normal node/task admission and signing path.
const (
	fastHead = 100 * time.Millisecond
	slowHead = 400 * time.Millisecond
)

const (
	sourceHead = iota
	destinationHead
)

type pageHeads struct {
	used atomic.Bool
	won  atomic.Bool
	fast [2]atomic.Bool
}

func (h *pageHeads) stat(ctx context.Context, s transferstore.Store, k string, side int) (transferstore.Object, error) {
	if h == nil || h.used.Load() {
		return s.Stat(ctx, k)
	}
	start := time.Now()
	var sent atomic.Bool
	var answered atomic.Bool
	trace := &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil || time.Since(start) > fastHead || !sent.CompareAndSwap(false, true) {
				// Includes transport retries and slow connection admission.
				answered.Store(true)
			}
		},
		GotFirstResponseByte: func() { answered.Store(true) },
	}
	call, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var extra transferstore.Object
	var extraErr error
	var ready bool
	t := time.AfterFunc(slowHead, func() {
		defer close(done)
		// Do not race a connection wait, a rate-limit wait or SDK backoff.
		if !sent.Load() || answered.Load() || !h.fast[side].Load() ||
			call.Err() != nil || !h.used.CompareAndSwap(false, true) {
			return
		}
		extra, extraErr = s.Stat(call, k)
		if extraErr == nil || errors.Is(extraErr, transferstore.ErrNotFound) {
			ready = true
			cancel()
		}
	})
	obj, err := s.Stat(httptrace.WithClientTrace(call, trace), k)
	cancel()
	if t.Stop() {
		if time.Since(start) < fastHead && (err == nil || errors.Is(err, transferstore.ErrNotFound)) {
			h.fast[side].Store(true)
		}
	} else {
		// The stores may close immediately after Probe returns. Never leave
		// a read running or publish a reply after the parent lease is revoked.
		<-done
		if ctx.Err() != nil {
			return transferstore.Object{}, ctx.Err()
		}
		if ready && errors.Is(err, context.Canceled) {
			h.won.Store(true)
			return extra, extraErr
		}
	}
	return obj, err
}
