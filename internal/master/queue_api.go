package master

import (
	"errors"
	"net/http"

	"github.com/MoonWX/oss-transfer/internal/queuebridge"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func installQueueRoutes(s *Server) {
	s.queues = newQueueRuntime(s)
	installReceiverRoutes(s)
	const root = "/api/master/queue-connections"
	for _, pattern := range []string{"GET " + root, "POST " + root, "POST " + root + "/test", "POST " + root + "/{id}/test", "DELETE " + root + "/{id}"} {
		s.mux.HandleFunc(pattern, s.adminOnly(s.queueConnectionsHTTP))
	}
}

func queueFailure(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, q.ErrName), errors.Is(err, q.ErrConnection), errors.Is(err, q.ErrBinding), errors.Is(err, q.ErrReceiver):
		status = http.StatusBadRequest
	case errors.Is(err, q.ErrInUse):
		status = http.StatusConflict
	case errors.Is(err, q.ErrMissing):
		status = http.StatusNotFound
	case errors.Is(err, q.ErrProbe):
		status = http.StatusBadGateway
	case errors.Is(err, q.ErrUnavailable), errors.Is(err, q.ErrReceiverOffline):
		status = http.StatusServiceUnavailable
	case errors.Is(err, q.ErrFull):
		status = http.StatusTooManyRequests
	}
	fail(w, status, q.PublicError(err))
}

// Project to the four fields used by the picker. Neither an authentication
// identity nor provider-specific options belong in an administrative listing.
func queueProfile(p q.Profile) q.Profile {
	return q.Profile{ID: p.ID, Name: p.Name, Type: p.Type, Address: p.Address}
}

func (s *Server) queueConnectionsHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	if r.Method == http.MethodGet {
		profiles, err := q.Profiles(s.store)
		if err != nil {
			queueFailure(w, err)
			return
		}
		for i, p := range profiles {
			profiles[i] = queueProfile(p)
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": profiles, "available": queuebridge.Available(s.queues.path)})
		return
	}
	if r.Method == http.MethodDelete {
		if err := q.Delete(s.store, id); err != nil {
			queueFailure(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"success": true})
		return
	}
	var c q.Connection
	if id != "" {
		if !readJSON(w, r, &struct{}{}) {
			return
		}
		found, err := q.Lookup(s.store, id)
		if err != nil {
			queueFailure(w, err)
			return
		}
		c = found
	} else {
		if !readJSON(w, r, &c) {
			return
		}
		if c.ID != "" {
			queueFailure(w, q.ErrConnection)
			return
		}
	}
	if r.URL.Path == "/api/master/queue-connections" {
		profile, err := q.Save(s.store, c)
		if err != nil {
			queueFailure(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": queueProfile(profile)})
		return
	}
	if c.Name == "" {
		c.Name = "test"
	}
	if err := c.Validate(); err != nil {
		queueFailure(w, err)
		return
	}
	select {
	case s.queues.probeSlots <- struct{}{}:
		defer func() { <-s.queues.probeSlots }()
	default:
		w.Header().Set("Retry-After", "3")
		queueFailure(w, q.ErrFull)
		return
	}
	partial, err := queuebridge.Probe(r.Context(), s.queues.path, c)
	if err != nil {
		queueFailure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"success": true, "transportOnly": partial})
}

func (s *Server) queueSummary(p task.Parent) map[string]any {
	b := p.Spec.Sync.Queue
	out := map[string]any{"mode": b.Mode, "channel": b.Channel, "format": b.Format, "state": "starting"}
	if b.Mode == q.Callback {
		if st, err := s.tasks.repo.Publications(p.ID, p.Sync.QueueID).Stats(); err == nil {
			out["outboxPending"] = st.Pending
			out["outboxBytes"] = st.Bytes
		}
	}
	if b.Mode == q.Receiver {
		out["receiverId"] = b.ReceiverID
		out["quarantine"] = b.Quarantine
		out["subject"] = b.Subject
		out["field"] = b.Field
		if g, err := q.LookupReceiver(s.store, b.ReceiverID); err == nil {
			var id string
			if p.Sync.Callback != nil {
				id = p.Sync.Callback.ID
			}
			out["receiver"] = s.queues.receivers.summary(g, id, p.Sync.QueueID, s.options.Now())
		}
	}
	if c, err := q.Lookup(s.store, b.ConnectionID); err == nil {
		out["name"] = c.Name
		out["type"] = c.Type
		if eff, e := b.Resolve(c, p.Sync.QueueID); e == nil {
			out["group"] = eff.Group
		}
	}
	if worker := s.queues.worker(p.ID); worker != nil && worker.route.ID == p.Sync.QueueID {
		_, out["state"] = worker.snapshot()
	}
	return out
}
