package master

import (
	"errors"
	"log"
	"slices"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func (w *queueWorker) observe(rt *queueRuntime, source task.IngressSource, online bool) error {
	changed, err := rt.server.tasks.repo.ObserveIngress(w.route.TaskID, w.route.ID, source, online)
	return w.observed(rt, string(source), changed, err)
}

func (w *queueWorker) session(rt *queueRuntime, starting bool) error {
	changed, err := rt.server.tasks.repo.CallbackSession(w.route.TaskID, w.route.ID, starting)
	return w.observed(rt, "callback", changed, err)
}

func (w *queueWorker) observed(rt *queueRuntime, source string, changed bool, err error) error {
	if err != nil && !errors.Is(err, task.ErrState) && !errors.Is(err, task.ErrNotFound) {
		log.Printf("task %d: could not persist %s availability", w.route.TaskID, source)
	}
	if changed {
		log.Printf("task %d: %s interruption, source reconciliation requested", w.route.TaskID, source)
		rt.server.tasks.signalEvents(w.route.TaskID)
	}
	return err
}

func (r *receiverRegistry) anyReady(group, callback string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, beat := range r.beats[group] {
		if beat.ready && now.Sub(beat.checked) < q.ReceiverFresh && slices.Contains(beat.applied, callback) {
			return true
		}
	}
	return false
}

func (w *queueWorker) watchReceivers(rt *queueRuntime) {
	// Give live replicas one complete heartbeat window to reach a newly
	// started Master. Losing only one replica is not a group outage.
	start := rt.server.options.Now()
	var known, previous bool
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for w.ctx.Err() == nil {
		now := rt.server.options.Now()
		// A heartbeat for another grant in the same group cannot serve
		// this task. Read the current ID here because it can rotate while
		// the queue worker and its subscription stay alive.
		p, err := rt.server.tasks.repo.Get(w.route.TaskID)
		bound := err == nil && p.Sync != nil && p.Sync.QueueID == w.route.ID && p.Sync.Callback != nil
		online := bound && rt.receivers.anyReady(w.route.Binding.ReceiverID, p.Sync.Callback.ID, now)
		if bound && (online || now.Sub(start) >= q.ReceiverFresh) && (!known || online != previous) {
			if err := w.observe(rt, task.ReplicaIngress, online); err == nil {
				known, previous = true, online
			}
		}
		select {
		case <-w.ctx.Done():
			return
		case <-tick.C:
		}
	}
}
