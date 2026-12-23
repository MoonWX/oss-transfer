package eventoutbox

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrPending = errors.New("notification is awaiting broker confirmation")

// Pump sends the oldest batch first. Concurrent handlers can wait for their
// own receipts without holding a database transaction or owning the retry.
// Neither an HTTP timeout nor a disconnected sender cancels a saved event.
type Pump struct {
	j       Journal
	limit   int
	send    func(context.Context, [][]byte) error
	wake    chan struct{}
	stopped chan struct{}
	mu      sync.Mutex
	settled uint64
	blocked bool
	changed chan struct{}
}

func New(j Journal, limit int, send func(context.Context, [][]byte) error) *Pump {
	return &Pump{j: j, limit: max(1, limit), send: send, wake: make(chan struct{}, 1), stopped: make(chan struct{}), changed: make(chan struct{})}
}

func (p *Pump) Notify() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *Pump) Wait(ctx context.Context, ticket uint64) error {
	if ticket == 0 {
		return ErrInvalid
	}
	p.Notify()
	for {
		p.mu.Lock()
		done, blocked, changed := p.settled, p.blocked, p.changed
		p.mu.Unlock()
		if ticket <= done {
			return nil
		}
		if blocked {
			return ErrPending
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.stopped:
			return ErrPending
		case <-changed:
		}
	}
}

func (p *Pump) result(done uint64, blocked bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if done <= p.settled && blocked == p.blocked {
		return
	}
	p.settled = max(done, p.settled)
	p.blocked = blocked
	close(p.changed)
	p.changed = make(chan struct{})
}

func (p *Pump) Run(ctx context.Context) {
	defer close(p.stopped)
	const initial = time.Second
	backoff := initial
	for ctx.Err() == nil {
		b, err := p.j.read(p.limit)
		if err == nil && len(b.bodies) == 0 {
			p.result(b.after, false)
			select {
			case <-ctx.Done():
				return
			case <-p.wake:
			}
			continue
		}
		if err == nil {
			err = p.send(ctx, b.bodies)
			if err == nil {
				err = p.j.settle(b)
			}
		}
		if err != nil {
			p.result(b.after, true)
			// New arrivals cannot bypass backoff or exhaust the HTTP slots
			// with a full broker timeout on every retry.
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(15*time.Second, 2*backoff)
			continue
		}
		backoff = initial
		p.result(b.after+uint64(len(b.bodies)), false)
	}
}
