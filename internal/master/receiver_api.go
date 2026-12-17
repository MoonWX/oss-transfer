package master

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func installReceiverRoutes(s *Server) {
	const root = "/api/master/receivers"
	for _, p := range []string{"GET " + root, "POST " + root, "DELETE " + root + "/{id}"} {
		s.mux.HandleFunc(p, s.adminOnly(s.receiverHTTP))
	}
	// Replica credentials can pull only a single group's verifier set. They
	// cannot administer tasks, publish through Master or read broker secrets.
	s.mux.HandleFunc("POST /api/receivers/{id}/replicas/{name}/sync", s.syncReceiver)
}

type replicaReadout struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	CheckedAt int64  `json:"checkedAt,omitempty"`
}
type receiverStatus struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	PublicURL string           `json:"publicUrl"`
	Provider  string           `json:"provider"`
	Ready     int              `json:"ready"`
	Replicas  []replicaReadout `json:"replicas"`
	Sample    *q.QueueSample   `json:"sample,omitempty"`
	History   []q.QueueSample  `json:"history,omitempty"`
}
type receiverBeat struct {
	checked time.Time
	ready   bool
	applied []string
	history map[string][]q.QueueSample
}
type receiverRegistry struct {
	mu    sync.Mutex
	beats map[string]map[string]receiverBeat
}

func (r *receiverRegistry) observe(id, name string, now time.Time, report q.ReplicaReport) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.beats == nil {
		r.beats = make(map[string]map[string]receiverBeat)
	}
	if r.beats[id] == nil {
		r.beats[id] = make(map[string]receiverBeat)
	}
	old, known := r.beats[id][name]
	// Normal heartbeats carry only the newest value. A new Master requests
	// one full replay. Multi-point reports replace this replica's window.
	history := make(map[string][]q.QueueSample, len(report.History))
	for route, h := range report.History {
		if prev := old.history[route]; len(prev) > 0 && len(h) == 1 {
			last := prev[len(prev)-1]
			if h[0].At == last.At {
				h = prev
			} else if h[0].At > last.At {
				if len(prev) == q.MaxSamples {
					prev = prev[1:]
				}
				h = append(prev, h[0])
			}
		}
		history[route] = h
	}
	r.beats[id][name] = receiverBeat{now, report.Ready, report.Applied, history}
	return !known || now.Sub(old.checked) >= q.ReceiverFresh
}

// Multiple replicas observe the same subscription. Retain the peak in
// each sampling interval and the freshest observation as the final point.
// A newly restarted replica must not erase the outage from the chart.
func receiverHistory(beats map[string]receiverBeat, route string, current q.QueueSample) []q.QueueSample {
	const step = int64(q.SampleInterval / time.Millisecond)
	bins := make(map[int64]q.QueueSample, q.MaxSamples)
	for _, rep := range beats {
		for _, point := range rep.history[route] {
			if point.At > current.At || point.At <= current.At-q.MaxSamples*step {
				continue
			}
			slot := point.At / step
			if old, ok := bins[slot]; !ok || old.Lag < point.Lag || old.Lag == point.Lag && old.At < point.At {
				bins[slot] = point
			}
		}
	}
	out := make([]q.QueueSample, 0, len(bins)+1)
	for _, point := range bins {
		if point.At < current.At {
			out = append(out, point)
		}
	}
	slices.SortFunc(out, func(a, b q.QueueSample) int { return cmp.Compare(a.At, b.At) })
	out = append(out, current)
	if len(out) > q.MaxSamples {
		out = out[len(out)-q.MaxSamples:]
	}
	return out
}

func (r *receiverRegistry) summary(g q.ReceiverGroup, id, route string, now time.Time) receiverStatus {
	out := receiverStatus{ID: g.ID, Name: g.Name, Provider: g.Provider, PublicURL: g.PublicURL}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range g.Replicas {
		hit, found := r.beats[g.ID][name]
		rep := replicaReadout{Name: name, State: "offline"}
		if found {
			rep.CheckedAt = hit.checked.UnixMilli()
			if now.Sub(hit.checked) < q.ReceiverFresh {
				switch {
				case !hit.ready:
					rep.State = "unavailable"
				case id != "" && !slices.Contains(hit.applied, id):
					rep.State = "updating"
				default:
					rep.State = "ready"
					out.Ready++
				}
				// A queue is shared by all replicas. Never sum their observations.
				if h := hit.history[route]; hit.ready && route != "" && len(h) > 0 {
					last := h[len(h)-1]
					if now.Sub(time.UnixMilli(last.At)) < q.ReceiverFresh && (out.Sample == nil || last.At > out.Sample.At) {
						out.Sample = &last
					}
				}
			}
		}
		out.Replicas = append(out.Replicas, rep)
	}
	if out.Sample != nil {
		out.History = receiverHistory(r.beats[g.ID], route, *out.Sample)
	}
	return out
}

func (s *Server) receiverHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	switch r.Method {
	case http.MethodGet:
		groups, err := q.ReceiverGroups(s.store)
		if err != nil {
			queueFailure(w, err)
			return
		}
		type item struct {
			q.ReceiverGroup
			Ready int `json:"ready"`
		}
		rows := make([]item, 0, len(groups))
		for _, g := range groups {
			detail := s.queues.receivers.summary(g, "", "", s.options.Now())
			rows = append(rows, item{g, detail.Ready})
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": rows})
	case http.MethodDelete:
		id := r.PathValue("id")
		if err := s.tasks.repo.DeleteReceiver(id); err != nil {
			queueFailure(w, err)
			return
		}
		reg := &s.queues.receivers
		reg.mu.Lock()
		delete(reg.beats, id)
		reg.mu.Unlock()
		writeJSON(w, 200, map[string]any{"success": true})
	default:
		var g q.ReceiverGroup
		if !readJSON(w, r, &g) {
			return
		}
		if !s.validReceiverSource(g.Alias, g.Bucket) {
			queueFailure(w, q.ErrReceiver)
			return
		}
		group, tokens, err := q.RegisterReceiver(s.store, g)
		if err != nil {
			queueFailure(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": group, "replicaTokens": tokens})
	}
}
func (s *Server) validReceiverSource(alias, bucket string) bool {
	snap, err := storageconfig.NewMaster(s.store).Snapshot()
	if err != nil {
		return false
	}
	for _, conn := range snap.Connections {
		if conn.Alias == alias {
			_, err := conn.S3Config(bucket)
			return err == nil
		}
	}
	return false
}

func scrubReport(report *q.ReplicaReport, grants []q.Grant, now time.Time) bool {
	if len(report.Applied) > q.MaxGrants || len(report.Confirmed) > q.MaxGrants || len(report.History) > q.MaxGrants {
		return false
	}
	ids, live := map[string]bool{}, map[string]bool{}
	for _, a := range grants {
		if !a.MonitorOnly {
			ids[a.ID] = true
		}
		if a.Active {
			live[a.Route] = true
		}
	}
	report.Applied = slices.DeleteFunc(report.Applied, func(id string) bool { return !ids[id] })
	for k, h := range report.History {
		if !live[k] {
			delete(report.History, k)
			continue
		}
		if len(h) > q.MaxSamples {
			return false
		}
		var previous int64
		for _, v := range h {
			if v.At <= previous || v.At > now.Add(5*time.Second).UnixMilli() || v.Lag < 0 || v.Quarantine != nil && *v.Quarantine < 0 {
				return false
			}
			if (v.End == nil) != (v.Committed == nil) || v.End != nil && (*v.Committed < 0 || *v.End < *v.Committed || v.Lag != *v.End-*v.Committed) {
				return false
			}
			previous = v.At
		}
	}
	return true
}
func (s *Server) syncReceiver(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, name := r.PathValue("id"), r.PathValue("name")
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(r.Header.Values("Authorization")) != 1 || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path {
		fail(w, 403, "Invalid receiver credentials")
		return
	}
	g, err := q.AuthenticateReplica(s.store, id, name, key)
	if err != nil {
		fail(w, 403, "Invalid receiver credentials")
		return
	}
	var report q.ReplicaReport
	if !readLimitedJSON(w, r, &report, 1<<20) {
		return
	}
	c, err := q.Lookup(s.store, g.Queue.ConnectionID)
	if err != nil {
		queueFailure(w, err)
		return
	}
	field := g.Queue.Field
	if field == "" && c.Type == "redis" {
		field = "body"
	}
	if report.BrokerKey == "" || report.BrokerKey != c.BrokerKey() || report.QueueType != g.Queue.QueueType ||
		report.MessageGroup != g.Queue.MessageGroup || report.Type != c.Type || report.Provider != g.Provider || report.Channel != g.Queue.Channel || report.Bucket != g.Bucket ||
		report.Prefix != g.Prefix || report.Subject != g.Queue.Subject || report.Field != field {
		fail(w, 409, "Receiver settings do not match")
		return
	}
	grants, err := s.tasks.repo.ReceiverGrants(id)
	if err != nil {
		queueFailure(w, err)
		return
	}
	now := s.options.Now().UTC()
	if !scrubReport(&report, grants, now) {
		queueFailure(w, q.ErrReceiver)
		return
	}
	for i, a := range grants {
		if !a.MonitorOnly && !a.Confirmed && slices.Contains(report.Confirmed, a.ID) && slices.Contains(report.Applied, a.ID) {
			if err := s.tasks.repo.ConfirmReceiver(id, a.ID); err == nil {
				grants[i].Confirmed = true
			} else if err != task.ErrCallback {
				queueFailure(w, err)
				return
			}
		}
	}
	refill := s.queues.receivers.observe(id, name, now, report)
	writeJSON(w, 200, q.ReceiverSnapshot{Refill: refill, ReceiverID: id, Grants: grants, Until: now.Add(q.ReceiverLease).UnixMilli(), Quarantine: g.Queue.Quarantine})
}
