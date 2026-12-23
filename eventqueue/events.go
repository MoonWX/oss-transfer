package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/jdnotify"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

const maxMessage = 2 << 20

// Decode vendor-specific key escaping exactly once. Queue only literal
// keys, never the signed request, receipt credentials or an object URL.
func normalize(format, rule, bucket string, raw []byte) ([]byte, error) {
	return normalizePrefix(format, rule, bucket, "", raw)
}

func normalizePrefix(format, rule, bucket, prefix string, raw []byte) ([]byte, error) {
	return normalizeRoute(format, rule, bucket, prefix, raw, nil)
}

func normalizeRoute(format, rule, bucket, prefix string, raw []byte, grant *q.Grant) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxMessage {
		return nil, errMalformed
	}
	var events []objectevent.Event
	var err error
	if format == objectevent.JDCloud {
		var id string
		id, events, err = jdnotify.Decode(raw)
		if id != rule {
			return nil, errMalformed
		}
	} else {
		events, err = objectevent.Decode(format, raw)
	}
	if err != nil || len(events) == 0 || len(events) > objectevent.MaxRecords {
		return nil, errMalformed
	}
	msg := struct {
		Bucket string   `json:"bucket"`
		Keys   []string `json:"keys"`
	}{Bucket: bucket}
	for _, e := range events {
		if e.Bucket != bucket {
			return nil, errMalformed
		}
		if !e.Removed && !e.Test && !e.SkipProbe && strings.HasPrefix(e.Key, prefix) &&
			(grant == nil || (grant.ObjectKey == "" || e.Key == grant.ObjectKey) && strings.HasPrefix(e.Key, grant.Prefix)) {
			msg.Keys = append(msg.Keys, e.Key)
		}
	}
	if len(msg.Keys) == 0 {
		return nil, nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	var payload any = msg
	if grant != nil {
		payload = q.Envelope{RouteID: grant.Route, CallbackID: grant.ID, Bucket: bucket, Keys: msg.Keys}
	}
	if enc.Encode(payload) != nil || b.Len()-1 > maxMessage {
		return nil, errMalformed
	}
	return b.Bytes()[:b.Len()-1], nil
}

func (i *ingressConfig) message(bucket string, raw []byte) ([]byte, error) {
	if i.QueueFormat == objectevent.JDCloud {
		b, err := objectevent.JDCloudHints(raw, i.RuleID, bucket, i.Prefix)
		if err != nil || len(b) > maxMessage {
			return nil, errMalformed
		}
		return b, nil
	}
	return normalizePrefix(i.Provider, i.RuleID, bucket, i.Prefix, raw)
}

func (i *ingressConfig) credential(r *http.Request) string {
	if r.Method != http.MethodPost || r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.Header.Values("Content-Encoding")) != 0 {
		return ""
	}
	var token string
	if objectevent.Auth(i.Provider) == objectevent.Header {
		if r.URL.Path != "/events" {
			return ""
		}
		direct, bearer := r.Header.Values(objectevent.TokenHeader), r.Header.Values("Authorization")
		switch {
		case len(direct) == 1 && len(bearer) == 0:
			token = direct[0]
		case len(direct) == 0 && len(bearer) == 1 && strings.HasPrefix(bearer[0], "Bearer "):
			token = strings.TrimPrefix(bearer[0], "Bearer ")
		default:
			return ""
		}
	} else {
		var found bool
		token, found = strings.CutPrefix(r.URL.Path, "/events/")
		if !found {
			return ""
		}
	}
	return token
}

func (i *ingressConfig) readNotice(w http.ResponseWriter, r *http.Request) ([]byte, bool, int) {
	signed := i.Provider == objectevent.JDCloud
	challenge := false
	if signed {
		if len(r.Header.Values("X-Jdcloud-Message-Type")) != 1 {
			return nil, false, http.StatusBadRequest
		}
		switch strings.ToLower(r.Header.Get("X-Jdcloud-Message-Type")) {
		case "subscriptionconfirmation", "subscriptionconfiguration":
			challenge = true
		case "notification":
		default:
			return nil, false, http.StatusBadRequest
		}
	} else if i.Provider == objectevent.Azure && strings.EqualFold(r.Header.Get("Aeg-Event-Type"), "SubscriptionValidation") {
		challenge = true
	}
	limit := int64(maxMessage)
	if challenge {
		limit = 16 << 10
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, false, http.StatusRequestEntityTooLarge
		}
		return nil, false, http.StatusBadRequest
	}
	if signed && !i.verifier.Verify(r, raw, time.Now()) {
		return nil, false, http.StatusForbidden
	}
	return raw, challenge, 0
}

// During a control outage only a well-formed notification can request a
// retry. Decode locally within the normal request limits. Never consult
// Master on a credential miss or return a subscription challenge response.
func validRetryNotice(provider string, raw []byte, challenge bool) bool {
	if provider == objectevent.JDCloud {
		if challenge {
			return len(raw) != 0 // signature already checked
		}
		_, _, err := jdnotify.Decode(raw)
		return err == nil
	}
	if challenge {
		_, err := objectevent.AzureValidation(raw)
		return err == nil
	}
	_, err := objectevent.Decode(provider, raw)
	return err == nil
}

func (s *service) receive(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	i := s.cfg.Ingress
	if s.receiver != nil && s.receiver.handle(w, r) {
		return
	}
	token := i.credential(r)
	var hash string
	if s.console != nil {
		hash = callbackHash(token)
		if grant, retry := s.console.authorize(hash, time.Now()); grant == nil && !retry {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	} else if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(i.token)) != 1 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	raw, challenge, status := i.readNotice(w, r)
	var grant *q.Grant
	if s.console != nil {
		// A slow request body can outlive a lease or a revocation. Only a
		// currently verified grant can confirm a challenge or enqueue keys.
		var retry bool
		grant, retry = s.console.authorize(hash, time.Now())
		if grant == nil {
			if retry && status == 0 && validRetryNotice(i.Provider, raw, challenge) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if challenge {
		if i.Provider == objectevent.JDCloud {
			if grant != nil {
				s.console.confirm(grant.ID)
			}
			_, _ = io.WriteString(w, base64.StdEncoding.EncodeToString(raw))
			return
		}
		code, err := objectevent.AzureValidation(raw)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if grant != nil {
			s.console.confirm(grant.ID)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"validationResponse": code})
		return
	}
	var body []byte
	var err error
	if grant != nil {
		body, err = normalizeRoute(i.Provider, grant.Rule, s.cfg.Bucket, i.Prefix, raw, grant)
	} else {
		body, err = i.message(s.cfg.Bucket, raw)
	}
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(body) == 0 {
		s.stats.ignored.Add(1)
		w.WriteHeader(http.StatusOK)
		return
	}
	// A proxy may still be routing to this replica before its next check.
	// Leave the probe generation alone so new requests cannot prevent recovery.
	if s.kafkaReceiver() && !s.receiver.ready() {
		s.stats.failed.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	if s.receiver != nil {
		// Once the entire authenticated notification has arrived, finish
		// the bounded publish even if the proxy loses its client connection.
		ctx = context.WithoutCancel(ctx)
	}
	if s.enqueue(ctx, body) != nil {
		if s.receiver != nil {
			s.receiver.publishFailure()
		}
		s.stats.failed.Add(1)
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	s.stats.published.Add(1)
	if grant != nil {
		s.console.confirm(grant.ID)
	}
	w.WriteHeader(http.StatusOK)
}

func deliveryClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func (s *service) post(ctx context.Context, body []byte) error {
	d := s.cfg.Delivery
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return errDelivery
	}
	req.Header.Set(objectevent.TokenHeader, d.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return errDelivery
	}
	defer resp.Body.Close()
	// Reject login pages, redirects, and generic proxy responses. The
	// existing Master writes this empty reply only after its bbolt commit.
	mimeType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1))
	if resp.StatusCode != http.StatusOK || err != nil || mimeType != "text/plain" || resp.Header.Get("Referrer-Policy") != "no-referrer" || readErr != nil || len(data) != 0 {
		slog.Warn("unexpected Master receipt", "status", resp.StatusCode)
		return errDelivery
	}
	return nil
}
