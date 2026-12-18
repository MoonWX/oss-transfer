package transferstore

import (
	"errors"
	"runtime"
	"sync"
)

// Writers sharing a verified staging namespace hold handles to the same
// two directories. Sync the destination and the staging directory separately.
// Neither grouping changes the per-file data sync before publication.
var publishedDirectories, temporaryDirectories directorySyncs

type directorySyncs struct {
	mu     sync.Mutex
	active map[LocalTempNamespace]*directoryBatch
}

type directoryBatch struct {
	done chan struct{}
	err  error
	next *directoryBatch
}

// A sync already in progress might have missed our rename, link or removal.
// Only join the NEXT batch, which cannot start until after we leave the lock.
// The first caller in each batch supplies the still-open directory handle.
func (g *directorySyncs) join(ns LocalTempNamespace) (previous, batch *directoryBatch, leader bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	previous = g.active[ns]
	if previous != nil && previous.next != nil {
		return previous, previous.next, false
	}
	batch = &directoryBatch{done: make(chan struct{})}
	if previous == nil {
		if g.active == nil {
			g.active = make(map[LocalTempNamespace]*directoryBatch)
		}
		g.active[ns] = batch
	} else {
		previous.next = batch
	}
	return previous, batch, true
}

// A failure may have consumed a writeback error affecting the pending batch
// too. Fail both batches, keeping the recovery path available to every writer.
func (g *directorySyncs) finish(ns LocalTempNamespace, b *directoryBatch, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b.err = err
	if b.next == nil || err != nil {
		delete(g.active, ns)
		if b.next != nil {
			b.next.err = err
			close(b.next.done)
		}
	} else {
		g.active[ns] = b.next
	}
	close(b.done)
}

// Only for non-cancellable publication and cleanup. Callers wait outside
// the file gate, with no permit held. Windows flushes a file by name.
func (g *directorySyncs) run(ns LocalTempNamespace, flush func() error) error {
	if runtime.GOOS == "windows" || ns.ID == "" {
		return flush()
	}
	prev, b, leader := g.join(ns)
	if !leader {
		<-b.done
		return b.err
	}
	if prev != nil {
		<-prev.done
		if prev.err != nil {
			return prev.err
		}
	}
	// Even a panic in a filesystem hook must release every waiting writer.
	err := errDirectorySyncInterrupted
	defer func() { g.finish(ns, b, err) }()
	err = flush()
	return err
}

var errDirectorySyncInterrupted = errors.New("directory sync interrupted")
