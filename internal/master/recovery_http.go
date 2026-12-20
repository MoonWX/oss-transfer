package master

import (
	"errors"
	"net/http"

	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

var errProbeUnavailable = errors.New("Upgrade the Agent to check the destination before recovery")

func installRecoveryRoutes(s *Server) {
	s.mux.HandleFunc("POST /api/master/task-recovery/export", s.adminOnly(s.exportRecoveryHTTP))
	s.mux.HandleFunc("POST /api/master/task-recovery/preview", s.adminOnly(s.recoveryHTTP(false)))
	s.mux.HandleFunc("POST /api/master/task-recovery/create", s.adminOnly(s.recoveryHTTP(true)))
}

func (s *Server) recoveryHTTP(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req recoveryRequest
		if !readLimitedJSON(w, r, &req, 256<<10) {
			return
		}
		if create && !inventory.ValidID(req.PlanID) || !create && req.PlanID != "" {
			fail(w, 400, errRecoveryStale.Error())
			return
		}
		user, ok, err := s.authenticated(r)
		if err != nil || !ok {
			fail(w, 401, "Sign in required")
			return
		}
		receipt := inventoryDigest([]any{user.Username, req})
		success := func(ids []int64) { writeJSON(w, 200, map[string]any{"success": true, "taskIds": ids}) }
		if create {
			ids, err := s.tasks.repo.RecoveryReceipt(receipt)
			if err != nil {
				fail(w, 500, "Cannot read task")
				return
			}
			if len(ids) > 0 {
				success(ids)
				return
			}
		}
		plan, err := s.planRecovery(r.Context(), user.Username, req.Groups)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		if !create {
			writeJSON(w, 200, map[string]any{"success": true, "data": plan})
			return
		}
		if plan.PlanID != req.PlanID {
			fail(w, 409, errRecoveryStale.Error())
			return
		}
		ids, err := s.createRecovery(r, receipt, plan)
		if err != nil {
			if errors.Is(err, task.ErrConflict) || errors.Is(err, inventory.ErrConflict) {
				fail(w, 409, errRecoveryStale.Error())
			} else {
				fail(w, 500, "Cannot create the recovery tasks")
			}
			return
		}
		s.tasks.wakeLoop()
		success(ids)
	}
}

func (s *Server) createRecovery(r *http.Request, receipt string, plan recoveryPlan) ([]int64, error) {
	s.topologyMu.Lock()
	defer s.topologyMu.Unlock()
	members, err := s.onlineAgents()
	if err != nil {
		return nil, err
	}
	online := map[string]string{}
	for _, m := range members {
		online[m.ID] = m.EnrollmentID
	}
	for _, b := range plan.bindings {
		for _, n := range b.Spec.Nodes {
			if online[n.ID] != n.EnrollmentID {
				return nil, task.ErrConflict
			}
		}
	}
	return s.tasks.repo.CreateRecovery(r.Context(), receipt, plan.sources, plan.parts, func(tx *state.Tx) error {
		for _, b := range plan.bindings {
			if err := s.inventoryFinalizeCheck(r, b)(tx); err != nil {
				return err
			}
		}
		return nil
	})
}
