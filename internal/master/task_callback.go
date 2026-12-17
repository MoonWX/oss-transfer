package master

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Only issuance returns a credential. Never trust a Host or forwarded
// origin header when composing a bearer URL.
func issueCallback(data map[string]any, provider, route, token string) {
	path := "/api/hooks/" + provider + "/" + route
	if objectevent.Auth(provider) == objectevent.Header {
		data["headerName"] = objectevent.TokenHeader
		data["headerValue"] = token
	} else {
		path += "/" + token
	}
	data["path"] = path
}

func (s *Server) callbackAdminHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	p, err := s.tasks.repo.Get(id)
	if errors.Is(err, task.ErrNotFound) || err == nil && (p.Deleted || p.Purged) {
		fail(w, 404, "Task not found")
		return
	}
	if err != nil {
		fail(w, 500, "Cannot read task")
		return
	}
	if p.Sync == nil || p.Spec.Sync == nil {
		fail(w, 409, "Task does not accept changes")
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	info := p.Sync.Callback
	data := map[string]any{"sourceBucket": p.Spec.Source.Bucket, "prefix": p.Spec.Prefix, "objectKey": p.Spec.ObjectKey}
	if p.Spec.Sync.Queue != nil {
		data["queue"] = s.queueSummary(p)
		if p.Spec.Sync.Queue.Mode == "direct" && r.Method == http.MethodPost {
			fail(w, 409, "This task reads events directly from a queue")
			return
		}
	}
	if r.Method == http.MethodPost {
		var change struct {
			Provider string `json:"provider"`
			Action   string `json:"action"`
			RuleID   string `json:"ruleId"`
			Expected string `json:"expectedId"`
		}
		if !readJSON(w, r, &change) {
			return
		}
		if change.Provider == "" {
			change.Provider = info.SourceProvider()
		}
		var token string
		switch change.Action {
		case "create", "rotate":
			if (change.Action == "create") != (change.Expected == "") || change.Provider == objectevent.JDCloud && change.RuleID == "" {
				fail(w, 400, "Invalid callback settings")
				return
			}
			token, err = randomToken()
			if err != nil {
				fail(w, 500, "Cannot update callback")
				return
			}
		case "disable":
			if change.Expected == "" || change.RuleID != "" {
				fail(w, 400, "Invalid callback settings")
				return
			}
		default:
			fail(w, 400, "Invalid callback settings")
			return
		}
		info, err = s.tasks.repo.ReplaceProviderCallback(id, change.Expected, change.Provider, change.RuleID, token)
		switch {
		case errors.Is(err, task.ErrInvalidEvent):
			fail(w, 400, "Invalid callback settings")
			return
		case errors.Is(err, task.ErrConflict), errors.Is(err, task.ErrState), errors.Is(err, task.ErrNotFound):
			fail(w, 409, "Callback settings changed. Refresh and try again.")
			return
		case err != nil:
			fail(w, 500, "Cannot update callback")
			return
		}
		if token != "" {
			issueCallback(data, info.SourceProvider(), strconv.FormatInt(id, 10), token)
		}
	}
	data["enabled"] = info != nil
	data["provider"] = info.SourceProvider()
	data["auth"] = objectevent.Auth(info.SourceProvider())
	if info != nil {
		data["callback"] = info
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": data})
}

func (s *Server) callbackDraftHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	id := r.PathValue("id")
	var d task.CallbackDraft
	var err error
	var token, replaces string
	switch r.Method {
	case http.MethodPost:
		if id != "" {
			// The original draft is the sole source of provider, rule and
			// bucket scope. Never take replacements from a stale form.
			if !readJSON(w, r, &struct{}{}) {
				return
			}
			token, err = randomToken()
			if err == nil {
				d, err = s.tasks.repo.RotateCallbackDraft(id, token)
			}
			break
		}
		var input struct {
			task.CallbackSource
			Provider string `json:"provider"`
			RuleID   string `json:"ruleId"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if objectevent.Auth(input.Provider) == "" {
			fail(w, 400, "Invalid callback settings")
			return
		}
		snapshot, e := storageconfig.NewMaster(s.store).Snapshot()
		if e != nil {
			fail(w, 500, "Cannot update callback")
			return
		}
		valid := false
		for _, conn := range snapshot.Connections {
			if conn.Alias == input.Alias {
				_, e := conn.S3Config(input.Bucket)
				valid = e == nil
				break
			}
		}
		if !valid {
			fail(w, 400, "Check the source connection and bucket")
			return
		}
		token, err = randomToken()
		if err == nil {
			d, err = s.tasks.repo.PrepareCallback(input.CallbackSource, input.Provider, input.RuleID, token)
		}
	case http.MethodGet:
		d, err = s.tasks.repo.CallbackDraft(id)
		if errors.Is(err, task.ErrCallback) && r.URL.Query().Get("recover") == "1" {
			d, err = s.tasks.repo.CallbackReplacement(id)
			replaces = id
		}
	case http.MethodDelete:
		err = s.tasks.repo.DiscardCallbackDraft(id)
		if err == nil {
			writeJSON(w, 200, map[string]any{"success": true})
			return
		}
	}
	switch {
	case errors.Is(err, task.ErrCallback):
		fail(w, 404, task.ErrCallbackDraft.Error())
		return
	case errors.Is(err, task.ErrInvalidEvent):
		fail(w, 400, "Invalid callback settings")
		return
	case errors.Is(err, task.ErrConflict):
		fail(w, 409, "Callback settings changed. Refresh and try again.")
		return
	case errors.Is(err, task.ErrEventCapacity):
		fail(w, 429, "Too many unused callback addresses")
		return
	case err != nil:
		fail(w, 500, "Cannot update callback")
		return
	}
	provider := d.Callback.SourceProvider()
	data := map[string]any{"callback": d.Callback, "provider": provider, "auth": objectevent.Auth(provider),
		"sourceS3Alias": d.Alias, "sourceBucket": d.Bucket, "prefix": d.Prefix, "objectKey": d.ObjectKey,
		"pending": d.Pending}
	if replaces != "" {
		data["replaces"] = replaces
	}
	if d.TaskID > 0 {
		data["taskId"] = d.TaskID
	} else {
		data["expiresAt"] = d.ExpiresAt
	}
	if token != "" {
		issueCallback(data, provider, "r"+d.Callback.ID, token)
	}
	writeJSON(w, 200, map[string]any{"success": true, "data": data})
}
