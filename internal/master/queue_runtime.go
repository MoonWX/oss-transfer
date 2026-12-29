package master

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/eventoutbox"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/queuebridge"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// The durable route index lives in the task transaction. An advisory wake
// makes new routes available immediately. The periodic pass also reconciles
// after deletion, restore and restart without scanning the task history.
type queueRuntime struct {
	receivers  receiverRegistry
	server     *Server
	path       string
	wake       chan struct{}
	probeSlots chan struct{}
	mu         sync.Mutex
	routes     map[int64]*queueWorker
}
type queueWorker struct {
	outbox *eventoutbox.Pump
	route  q.Route
	ctx    context.Context
	cancel context.CancelFunc
	ready  chan struct{}
	mu     sync.Mutex
	client *queuebridge.Client
	status string
	// These operations can recover in any order. Only the corresponding
	// success may clear an error, particularly for a pending publication.
	brokerOffline, consumerRetrying, publishRetrying bool
}

func newQueueRuntime(s *Server) *queueRuntime {
	return &queueRuntime{server: s, path: queuebridge.Companion(), wake: make(chan struct{}, 1), probeSlots: make(chan struct{}, 3), routes: make(map[int64]*queueWorker)}
}
func (rt *queueRuntime) signal() {
	select {
	case rt.wake <- struct{}{}:
	default:
	}
}
func (rt *queueRuntime) worker(id int64) *queueWorker {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.routes[id]
}
func (rt *queueRuntime) run(ctx context.Context) {
	var workers sync.WaitGroup
	defer workers.Wait()
	defer func() {
		rt.mu.Lock()
		for _, w := range rt.routes {
			w.cancel()
		}
		clear(rt.routes)
		rt.mu.Unlock()
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		routes, err := q.Routes(rt.server.store)
		if err == nil {
			rt.mu.Lock()
			seen := make(map[int64]bool, len(routes))
			for _, route := range routes {
				id := route.TaskID
				seen[id] = true
				if old := rt.routes[id]; old != nil {
					if old.route == route {
						continue
					}
					old.cancel()
				}
				child, cancel := context.WithCancel(ctx)
				w := &queueWorker{route: route, ctx: child, cancel: cancel, ready: make(chan struct{}), status: "starting"}
				if route.Binding.Mode == q.Callback {
					j := rt.server.tasks.repo.Publications(id, route.ID)
					w.outbox = eventoutbox.New(j, 1, w.sendPublication)
					workers.Go(func() { w.outbox.Run(child) })
				} else if route.Binding.Mode == q.Receiver {
					workers.Go(func() { w.watchReceivers(rt) })
				}
				rt.routes[id] = w
				workers.Go(func() { w.run(rt) })
			}
			for id, w := range rt.routes {
				if !seen[id] {
					w.cancel()
					delete(rt.routes, id)
				}
			}
			rt.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-rt.wake:
		case <-tick.C:
		}
	}
}
func (w *queueWorker) problem(name string) { w.mu.Lock(); w.status = name; w.mu.Unlock() }
func (w *queueWorker) snapshot() (*queuebridge.Client, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == "waiting" && (w.brokerOffline || w.consumerRetrying || w.publishRetrying) {
		return w.client, "retrying"
	}
	return w.client, w.status
}

func (w *queueWorker) brokerStatus(online bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.brokerOffline = !online
	// Older drivers send an untyped problem and no consumer transitions.
	if online && w.status == "retrying" {
		w.status = "waiting"
	}
}

func (w *queueWorker) consumerStatus(online bool) {
	w.mu.Lock()
	w.consumerRetrying = !online
	w.mu.Unlock()
}

func (w *queueWorker) publicationResult(err error) {
	w.mu.Lock()
	w.publishRetrying = err != nil
	w.mu.Unlock()
}

func (w *queueWorker) run(rt *queueRuntime) {
	if w.route.Binding.Mode == q.Callback {
		if err := w.session(rt, true); err == nil {
			defer w.session(rt, false)
		}
	}
	delay := time.Second
	initial := true
	for w.ctx.Err() == nil {
		conn, err := q.Lookup(rt.server.store, w.route.Binding.ConnectionID)
		var client *queuebridge.Client
		if err == nil {
			client, err = queuebridge.Open(w.ctx, rt.path, conn, w.route)
		}
		w.mu.Lock()
		w.client = client
		w.status = "unavailable"
		if err == nil {
			// Opening the private RPC pipe says nothing about the broker.
			// A supporting driver sends an initial consumer observation.
			if !client.ConsumerHealth {
				w.consumerRetrying = false
			}
			w.status = "waiting"
		}
		w.mu.Unlock()
		if initial {
			close(w.ready)
			initial = false
		}
		if err == nil {
			for w.ctx.Err() == nil {
				msg, err := client.Next()
				if err != nil {
					break
				}
				if msg.Broker != nil {
					if w.observe(rt, task.BrokerIngress, msg.Broker.Online) != nil {
						break
					}
					w.brokerStatus(msg.Broker.Online)
					continue
				}
				if msg.Consumer != nil {
					w.consumerStatus(msg.Consumer.Online)
					continue
				}
				if msg.Problem != "" && msg.Sequence == 0 {
					w.problem("retrying")
					continue
				}
				err = rt.receive(w.route, msg)
				if err == nil {
					delay = time.Second
					w.problem("waiting")
				} else {
					w.problem("blocked")
				}
				// No other delivery is read while settlement is outstanding. A failed
				// transaction, connection loss or late lease reply cannot advance it.
				if client.Settle(msg.Sequence, err == nil) != nil {
					break
				}
			}
			w.mu.Lock()
			w.client = nil
			w.status = "unavailable"
			w.mu.Unlock()
			client.Close()
		}
		select {
		case <-w.ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func (rt *queueRuntime) receive(r q.Route, m q.Message) error {
	if m.Problem != "" {
		return task.ErrInvalidEvent
	}
	if m.Gap != nil {
		if len(m.Body) != 0 || m.CallbackID != "" || m.Sequence == 0 {
			return task.ErrInvalidEvent
		}
		changed, err := rt.server.tasks.repo.RecordQueueGap(r.TaskID, r.ID, *m.Gap)
		if err == nil && changed {
			log.Printf("task %d: unread queue history expired, source reconciliation requested", r.TaskID)
			rt.server.tasks.signalEvents(r.TaskID)
		}
		return err
	}
	events, err := objectevent.Decode(objectevent.Webhook, m.Body)
	if err != nil {
		return err
	}
	receipt, err := rt.server.tasks.repo.EnqueueDelivery(r.TaskID, r.ID, m.CallbackID, events)
	if err == nil && receipt.Accepted > 0 {
		rt.server.tasks.signalEvents(r.TaskID)
	}
	return err
}

func (w *queueWorker) sendPublication(ctx context.Context, batch [][]byte) error {
	var event q.Envelope
	if len(batch) != 1 || json.Unmarshal(batch[0], &event) != nil || event.RouteID != w.route.ID || event.Bucket != w.route.Bucket {
		w.problem("blocked")
		return task.ErrInvalidEvent
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.ready:
	}
	client, _ := w.snapshot()
	if client == nil {
		w.publicationResult(q.ErrUnavailable)
		return q.ErrUnavailable
	}
	err := client.Publish(ctx, event)
	w.publicationResult(err)
	return err
}

func (rt *queueRuntime) publish(p *task.Publication) error {
	if len(p.Keys) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(rt.server.tasks.ctx, 20*time.Second)
	defer cancel()
	w := rt.worker(p.TaskID)
	if w == nil {
		rt.signal()
		// A callback may arrive between committing a creation and starting its
		// worker. Only the initial registration needs this bounded wait.
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for w == nil {
			select {
			case <-ctx.Done():
				return q.ErrUnavailable
			case <-tick.C:
				w = rt.worker(p.TaskID)
			}
		}
	}
	if w.route.ID != p.RouteID || w.route.Bucket != p.Bucket || w.route.Binding.Mode != q.Callback {
		return task.ErrCallback
	}
	if w.outbox == nil || w.outbox.Wait(ctx, p.Ticket) != nil {
		return q.ErrUnavailable
	}
	return nil
}

func (s *Server) acceptCallback(target task.CallbackTarget, events []task.Notification) error {
	receipt, id, err := s.tasks.repo.EnqueueSourceCallback(target, events)
	var publish *task.Publication
	if errors.As(err, &publish) {
		return s.queues.publish(publish)
	}
	if err == nil && id > 0 && receipt.Accepted > 0 {
		s.tasks.signalEvents(id)
	}
	return err
}
