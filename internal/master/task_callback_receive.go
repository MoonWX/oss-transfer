package master

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/jdnotify"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// The provider is part of both the address and the stored credential.
// Never infer the authentication scheme from the posted JSON.
func callbackTarget(r *http.Request) (task.CallbackTarget, bool) {
	t := task.CallbackTarget{Provider: r.PathValue("provider"), Token: r.PathValue("token")}
	route := r.PathValue("id")
	if draft, ok := strings.CutPrefix(route, "r"); ok {
		if len(draft) != 32 {
			return t, false
		}
		t.DraftID = draft
	} else {
		id, err := strconv.ParseInt(route, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != route {
			return t, false
		}
		t.TaskID = id
	}
	switch objectevent.Auth(t.Provider) {
	case objectevent.Signed:
		if len(r.Header.Values("X-Jdcloud-Message-Type")) != 1 {
			return t, false
		}
	case objectevent.Link:
	case objectevent.Header:
		if t.Token != "" {
			return t, false
		}
		keys, auth := r.Header.Values(objectevent.TokenHeader), r.Header.Values("Authorization")
		switch {
		case len(keys) == 1 && len(auth) == 0:
			t.Token = keys[0]
		case len(keys) == 0 && len(auth) == 1 && strings.HasPrefix(auth[0], "Bearer "):
			t.Token = strings.TrimPrefix(auth[0], "Bearer ")
		default:
			return t, false
		}
	default:
		return t, false
	}
	return t, len(t.Token) == 43
}

// A provider POST grants no console privileges. A valid JD signature is
// mandatory on JD paths, including both subscription challenges.
func (s *Server) callbackHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	defer r.Body.Close()
	target, ok := callbackTarget(r)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path || len(r.Header.Values("Content-Encoding")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	challenge := false
	signed := target.Provider == objectevent.JDCloud
	if signed {
		switch strings.ToLower(r.Header.Get("X-Jdcloud-Message-Type")) {
		case "subscriptionconfirmation", "subscriptionconfiguration":
			challenge = true
		case "notification":
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	} else if target.Provider == objectevent.Azure && strings.EqualFold(r.Header.Get("Aeg-Event-Type"), "SubscriptionValidation") {
		challenge = true
	}
	limit := int64(2 << 20)
	if challenge {
		limit = 16 << 10
	}
	select {
	case s.callbackSlots <- struct{}{}:
		defer func() { <-s.callbackSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if r.ContentLength > limit {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}

	if !signed {
		if err := s.tasks.repo.VerifyCallback(target); err != nil {
			callbackFailure(w, err)
			return
		}
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	_ = controller.SetReadDeadline(time.Time{})
	if err != nil {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}

	if signed && !s.jdVerifier.Verify(r, raw, s.options.Now()) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if challenge {
		var code string
		if !signed {
			code, err = objectevent.AzureValidation(raw)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		if err = s.tasks.repo.ConfirmSourceCallback(target); err != nil {
			callbackFailure(w, err)
			return
		}
		if signed {
			_, _ = io.WriteString(w, base64.StdEncoding.EncodeToString(raw))
		} else {
			writeJSON(w, 200, map[string]string{"validationResponse": code})
		}
		return
	}
	var events []task.Notification
	if signed {
		target.RuleID, events, err = jdnotify.Decode(raw)
	} else {
		events, err = objectevent.Decode(target.Provider, raw)
	}
	if err != nil || len(events) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	scope := callbackScope{target, events[0].Bucket}
	err = s.callbackBatches.enqueue(scope, events, func(batch []task.Notification) error {
		receipt, id, err := s.tasks.repo.EnqueueSourceCallback(target, batch)
		if err == nil && id > 0 && receipt.Accepted > 0 {
			s.tasks.signalEvents(id)
		}
		return err
	})
	if err != nil {
		callbackFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func callbackFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, task.ErrCallback), errors.Is(err, task.ErrNotFound), errors.Is(err, task.ErrState):
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, task.ErrInvalidEvent), errors.Is(err, task.ErrEventBucket):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, task.ErrEventCapacity):
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)

	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}
