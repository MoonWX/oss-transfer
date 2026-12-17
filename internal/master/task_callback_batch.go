package master

import (
	"errors"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Only combine verified notifications with identical authorization and routing.
// The repository checks these again in the transaction. A different bucket or
// a stale URL must never change the outcome of an unrelated POST.
type callbackScope struct {
	task.CallbackTarget
	bucket string
}

const (
	// Producers with only one or two outstanding requests are gated on
	// each durable response. Leave more time for grouping only when
	// several independent POSTs have already joined the same write.
	callbackJoinWindow  = 2 * time.Millisecond
	callbackBurstWindow = 4 * time.Millisecond
)

type callbackBatch struct {
	posts  int
	events []task.Notification
	done   chan struct{}
	err    error
}

type callbackBatches struct {
	mu      sync.Mutex
	pending map[callbackScope]*callbackBatch
}

// Each request still occupies a callback slot until its own commit returns.
// The first handler owns the short collection window and the durable write.
// No background sender or unacknowledged queue survives the HTTP handlers.
func (b *callbackBatches) enqueue(key callbackScope, events []task.Notification, commit func([]task.Notification) error) error {
	if len(events) >= changes.MaxBatch {
		return commit(events)
	}
	b.mu.Lock()
	if batch := b.pending[key]; batch != nil && len(batch.events)+len(events) <= changes.MaxBatch {
		batch.posts++
		batch.events = append(batch.events, events...)
		b.mu.Unlock()
		<-batch.done
		return batch.err
	}
	if b.pending == nil {
		b.pending = make(map[callbackScope]*callbackBatch)
	}
	batch := &callbackBatch{posts: 1, events: events, done: make(chan struct{}), err: errors.New("callback batch interrupted")}
	b.pending[key] = batch
	b.mu.Unlock()
	defer close(batch.done)

	// Each window runs at most once. New arrivals cannot restart it.
	time.Sleep(callbackJoinWindow)
	b.mu.Lock()
	if b.pending[key] == batch && batch.posts >= 3 && len(batch.events) < changes.MaxBatch {
		b.mu.Unlock()
		time.Sleep(callbackBurstWindow)
		b.mu.Lock()
	}
	if b.pending[key] == batch {
		delete(b.pending, key)
	}
	b.mu.Unlock()
	batch.err = commit(batch.events)
	return batch.err
}
