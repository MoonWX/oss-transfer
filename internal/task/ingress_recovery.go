package task

import (
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Ingress interruptions are evidence of a possible missed notification, not
// proof that retained queue history expired. Keep the two counters separate.
type IngressSource string

const (
	BrokerIngress  IngressSource = "broker"
	ReplicaIngress IngressSource = "replicas"
	masterIngress  IngressSource = "master"
)

type ingressMarker struct {
	Route   string
	Stopped time.Time `json:"stopped,omitzero"`
}

// ObserveIngress records transitions only. Persist the outage before recovery
// so a Master crash during the outage cannot forget it. Repeated healthy
// observations (including companion restarts) cannot trigger more listings.
func (r *Repository) ObserveIngress(id int64, route string, source IngressSource, online bool) (bool, error) {
	if source != BrokerIngress && source != ReplicaIngress {
		return false, ErrState
	}
	return r.ingressTransition(id, route, source, online)
}

// CallbackSession is specific to callbacks served by this Master. A running
// marker left over from an earlier process, or an extended clean shutdown,
// means upstream notifications may never have reached an HTTP handler.
// An independent receiver can keep serving while the Master is down.
func (r *Repository) CallbackSession(id int64, route string, starting bool) (bool, error) {
	return r.ingressTransition(id, route, masterIngress, starting)
}

func (r *Repository) ingressTransition(id int64, route string, source IngressSource, online bool) (bool, error) {
	if id <= 0 || !q.ValidID(route) {
		return false, ErrState
	}
	repair := false
	err := r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if !callbackAllowed(p) || !p.external() || p.Sync.QueueID != route {
			return ErrState
		}
		mode := p.Spec.Sync.Queue.Mode
		if source == masterIngress && mode != q.Callback || source == ReplicaIngress && mode != q.Receiver {
			return ErrState
		}
		name := key(id) + "/ingress-" + string(source)
		var old ingressMarker
		found, err := tx.Get(queueGapBucket, name, &old)
		if err != nil {
			return err
		}
		if found && old.Route != route {
			return ErrConflict
		}
		now := r.now().UTC()
		if source == masterIngress {
			next := ingressMarker{Route: route}
			if !online {
				next.Stopped = now
			} else {
				repair = found && p.Sync.Callback != nil && (old.Stopped.IsZero() || now.Sub(old.Stopped) >= q.ReceiverFresh)
			}
			if err := tx.Put(queueGapBucket, name, next); err != nil {
				return err
			}
		} else if !online {
			if found {
				return nil
			}
			return tx.Put(queueGapBucket, name, ingressMarker{Route: route, Stopped: now})
		} else {
			if !found {
				return nil
			}
			if err := tx.Delete(queueGapBucket, name); err != nil {
				return err
			}
			repair = true
		}
		if !repair {
			return nil
		}
		// A broker probe and the first receiver heartbeat after restart
		// can be seconds apart. Only wait for a known overlapping outage.
		// The second recovery advances this deadline. If it never arrives,
		// the first repair still runs after one heartbeat window.
		at := now
		var peer IngressSource
		switch {
		case source != BrokerIngress:
			peer = BrokerIngress
		case mode == q.Receiver:
			peer = ReplicaIngress
		}
		if peer != "" {
			var other ingressMarker
			waiting, err := tx.Get(queueGapBucket, key(id)+"/ingress-"+string(peer), &other)
			if err != nil {
				return err
			}
			if waiting && other.Route == route {
				at = now.Add(q.ReceiverFresh)
			}
		}
		p.Sync.IngressGaps++
		p.Sync.requestGapScan(at)
		return r.save(tx, p)
	})
	return repair && err == nil, err
}
