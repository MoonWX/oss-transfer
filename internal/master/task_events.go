package master

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/MoonWX/oss-transfer/internal/jdnotify"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// The default bridge accepts the existing S3, OSS, TOS and literal-key
// envelopes. Explicit formats use the same parser as their public endpoint.
func decodeTaskEvents(raw []byte) ([]task.Notification, error) {
	events, err := objectevent.DecodeBridge(raw)
	if err != nil {
		return nil, task.ErrInvalidEvent
	}
	return events, nil
}

func (s *Server) taskEventsHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		fail(w, 400, "Cannot read the change notification")
		return
	}
	var events []task.Notification
	if names, ok := r.URL.Query()["provider"]; ok {
		if len(names) != 1 || objectevent.Auth(names[0]) == "" {
			fail(w, 400, "Invalid change notification")
			return
		}
		if names[0] == objectevent.JDCloud {
			// The bridge is authorized by adminOnly. Only public JD deliveries
			// use the per-address verifier and signed HTTP headers.
			_, events, err = jdnotify.Decode(raw)
		} else {
			events, err = objectevent.Decode(names[0], raw)
		}
	} else {
		events, err = decodeTaskEvents(raw)
	}
	if err != nil {
		fail(w, 400, "Invalid change notification")
		return
	}
	receipt, err := s.tasks.repo.EnqueueChanges(id, events)
	switch {
	case errors.Is(err, task.ErrNotFound):
		fail(w, 404, "Task not found")
	case errors.Is(err, task.ErrEventCapacity):
		w.Header().Set("Retry-After", "5")
		fail(w, 429, "Change queue is full")
	case errors.Is(err, task.ErrInvalidEvent), errors.Is(err, task.ErrEventBucket):
		fail(w, 400, "Invalid change notification or source bucket")
	case errors.Is(err, task.ErrState):
		fail(w, 409, "Task does not accept changes")
	case err != nil:
		fail(w, 500, "Cannot record changes")
	default:
		if receipt.Accepted > 0 {
			s.tasks.signalEvents(id)
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": receipt})
	}
}

func (s *Server) taskReconcileHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var input struct {
		Generation uint64 `json:"expectedGeneration"`
		Rounds     *int64 `json:"expectedRounds"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Generation == 0 || input.Rounds == nil || *input.Rounds < 0 {
		fail(w, http.StatusBadRequest, "Expected generations must match the selected tasks")
		return
	}
	accepted, err := s.tasks.repo.RequestRecheck(id, input.Generation, input.Rounds)
	switch {
	case errors.Is(err, task.ErrNotFound):
		fail(w, http.StatusNotFound, "Task not found")
	case errors.Is(err, task.ErrGeneration), errors.Is(err, task.ErrConflict):
		fail(w, http.StatusConflict, "Task changed. Refresh and try again.")
	case errors.Is(err, task.ErrState):
		fail(w, http.StatusConflict, "Reconciliation requires an active sync task after its first scan.")
	case err != nil:
		fail(w, http.StatusInternalServerError, "Cannot schedule reconciliation")
	default:
		s.tasks.signalEvents(id)
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{
			"taskId": id, "generation": input.Generation, "rounds": *input.Rounds, "accepted": accepted,
		}})
	}
}

func syncView(p task.Parent) map[string]any {
	s := p.Sync
	phase := "INITIAL"
	switch {
	case p.Status != "RUNNING":
		phase = p.Status
	case !s.Ready:
	case p.ChildCount > p.FinishedChildren:
		phase = "TRANSFERRING"
	case s.Pending > 0:
		phase = "PENDING"
	case s.Reconciling():
		phase = "RECONCILING"
	default:
		phase = "LISTENING"
	}
	view := map[string]any{"phase": phase, "ready": s.Ready, "pending": s.Pending, "received": s.Received, "checked": s.Checked, "scheduled": s.Scheduled, "missing": s.Missing, "rounds": s.Rounds}
	if s.ExtraHeadChecks > 0 {
		view["extraHeadChecks"] = s.ExtraHeadChecks
		view["extraHeadWins"] = s.ExtraHeadWins
	}
	if s.Callback != nil {
		view["callback"] = s.Callback
		if s.Callback.SourceProvider() == objectevent.JDCloud {
			view["jdcloudCallback"] = s.Callback
		}
	}
	view["retrying"] = s.Retrying
	view["unresolved"] = s.Unresolved
	view["failedAttempts"] = p.Counters.Failed
	if !s.RetryEventsAt.IsZero() {
		view["retryEventsAt"] = s.RetryEventsAt.UnixMilli()
	}
	if !s.LastReceived.IsZero() {
		view["lastReceived"] = s.LastReceived.UnixMilli()
	}
	if !s.LastChecked.IsZero() {
		view["lastChecked"] = s.LastChecked.UnixMilli()
	}
	if s.Reconciling() {
		view["reconciling"] = true
	}
	if s.QueueGaps != 0 {
		view["queueGaps"] = s.QueueGaps
	}
	if s.IngressGaps != 0 {
		view["ingressGaps"] = s.IngressGaps
	}
	if s.QueueGaps != 0 || s.IngressGaps != 0 {
		view["gapRepairPending"] = !s.GapPendingAt.IsZero()
	}
	next := s.ReconcileDeadline(time.Now())
	if !s.ScheduledReconcile.IsZero() {
		next = s.ScheduledReconcile
	}
	if !next.IsZero() {
		view["nextReconcile"] = next.UnixMilli()
	}
	if !s.LastReconcile.IsZero() {
		view["lastReconcile"] = s.LastReconcile.UnixMilli()
	}
	if s.LastProblem != "" {
		view["lastProblem"] = s.LastProblem
	}
	return view
}
