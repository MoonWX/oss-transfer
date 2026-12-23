package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

type controlTransport func(*http.Request) (*http.Response, error)

func (f controlTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const controlNotice = `{"bucket":"photos","keys":["incoming/one"]}`

func TestReceiverCredentialRolloverAndControlOutage(t *testing.T) {
	synctest.Test(t, exerciseControlOutage)
}

func exerciseControlOutage(t *testing.T) {
	c := testConsole(t)
	next := snapshotFor(c, time.Now())
	status, calls, published := 200, 0, 0
	c.client.Transport = controlTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		_ = r.Body.Close()
		raw, err := json.Marshal(next)
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(raw))}, err
	})
	s := testService(func(_ context.Context, b []byte) error {
		published++
		return nil
	})
	defer s.producer.close()
	s.console = c
	s.cfg.Ingress.Provider = objectevent.Webhook
	post := func(token string, want int) {
		t.Helper()
		before, writes := calls, published
		out := s.request("/events", controlNotice, objectevent.TokenHeader, token)
		if out.Code != want || (out.Header().Get("Retry-After") != "") != (want == 503) {
			t.Fatalf("got %d, retry=%q, want %d", out.Code, out.Header().Get("Retry-After"), want)
		}
		if want == 200 {
			writes++
		}
		if calls != before || writes != published {
			t.Fatal("request triggered control traffic or unexpected publication")
		}
	}
	heartbeat := func(code int) {
		t.Helper()
		status = code
		if err := c.heartbeat(t.Context(), true); (err == nil) != (code == 200) {
			t.Fatalf("control response %d: %v", code, err)
		}
	}
	post(ingressSecret, 503) // cold start
	heartbeat(200)
	post(masterSecret, 404)
	post(ingressSecret, 200)
	time.Sleep(q.ReceiverFresh)
	post(masterSecret, 503)
	heartbeat(200)
	post(masterSecret, 404)
	heartbeat(503)
	post(ingressSecret, 200) // valid offline authorization
	post(masterSecret, 503)  // the other replica may already know this grant
	post("invalid-token", 404)

	reloaded := testConsole(t)
	reloaded.config = c.config
	if !reloaded.load(time.Now()) {
		t.Fatal("cannot load offline grant")
	}
	s.console = reloaded
	post(ingressSecret, 200)
	post(masterSecret, 503)
	s.console = c
	next.Grants[0] = consoleTestGrant(masterSecret)
	heartbeat(200)
	post(masterSecret, 200)
	post(ingressSecret, 404)
	heartbeat(503)
	post(ingressSecret, 404) // previously withdrawn by Master
	post(strings.Repeat("k", 43), 503)
	for _, status := range []int{403, 409, 410} {
		heartbeat(status)
		post(masterSecret, 404)
		heartbeat(503)
		post(masterSecret, 404)
		if reloaded.load(time.Now()) {
			t.Fatal("revoked lease reloaded")
		}
		s.console = reloaded
		post(masterSecret, 404)
		s.console = c
		heartbeat(200)
		post(masterSecret, 200)
	}
}

func TestReceiverRetriesSavingRevocation(t *testing.T) {
	c := testConsole(t)
	if err := c.update(snapshotFor(c, time.Now())); err != nil {
		t.Fatal(err)
	}
	original := c.config.StateFile
	c.config.StateFile = filepath.Join(t.TempDir(), "missing", "file")
	if err := c.update(q.ReceiverSnapshot{}); err == nil || c.valid(time.Now()) {
		t.Fatal("revocation must take effect even if persistence fails")
	}
	c.config.StateFile = original
	if err := c.update(q.ReceiverSnapshot{}); err != nil {
		t.Fatal(err)
	}
	reloaded := testConsole(t)
	reloaded.config = c.config
	if reloaded.load(time.Now()) || !reloaded.revoked {
		t.Fatal("a failed revocation write left a usable offline grant")
	}
}

func TestReceiverExpiredLeaseOrDraftDoesNotAcknowledge(t *testing.T) {
	c := testConsole(t)
	s := testService(func(context.Context, []byte) error {
		t.Fatal("an expired grant must never authorize a publish")
		return nil
	})
	defer s.producer.close()
	s.console = c
	s.cfg.Ingress.Provider = objectevent.Webhook
	for _, lease := range []bool{true, false} {
		next := snapshotFor(c, time.Now())
		if lease {
			next.Until = 1
		} else {
			next.Grants[0].Active, next.Grants[0].Expires = false, 1
		}
		if err := c.update(next); err != nil {
			t.Fatal(err)
		}
		out := s.request("/events", controlNotice, objectevent.TokenHeader, ingressSecret)
		if out.Code != 503 || out.Header().Get("Retry-After") == "" || len(c.verified) > 0 {
			t.Fatal("expired grant was confirmed or rejected permanently")
		}
	}
}

func TestReceiverOfflineRejectsInvalidRequestsAndWithholdsChallenges(t *testing.T) {
	s := testService(func(context.Context, []byte) error {
		t.Fatal("unverified request was published")
		return nil
	})
	defer s.producer.close()
	s.console = testConsole(t)
	s.cfg.Ingress.Provider = objectevent.Webhook
	for _, req := range []struct{ path, body string }{
		{"/events?query", controlNotice}, {"/other", controlNotice}, {"/events", "{"}, {"/events", "{}"},
		{"/events", strings.Repeat("x", maxMessage+1)},
	} {
		out := s.request(req.path, req.body, objectevent.TokenHeader, ingressSecret)
		if out.Code != 404 || out.Header().Get("Retry-After") != "" {
			t.Errorf("malformed callback returned %d", out.Code)
		}
	}
	s.cfg.Ingress.Provider = objectevent.Azure
	body := `[{"eventType":"Microsoft.EventGrid.SubscriptionValidationEvent","data":{"validationCode":"validate"}}]`
	out := s.request("/events/"+ingressSecret, body, "aeg-event-type", "SubscriptionValidation")
	if out.Code != 503 || out.Body.Len() != 0 || len(s.console.verified) > 0 {
		t.Fatal("unauthorized challenge answered or permanently rejected")
	}
}

type revokingBody struct {
	io.Reader
	revoke func()
}

func (r *revokingBody) Read(b []byte) (int, error) {
	if r.revoke != nil {
		r.revoke()
		r.revoke = nil
	}
	return r.Reader.Read(b)
}

func TestReceiverRevokedWhileReadingNotice(t *testing.T) {
	c := testConsole(t)
	if err := c.update(snapshotFor(c, time.Now())); err != nil {
		t.Fatal(err)
	}
	s := testService(func(context.Context, []byte) error {
		t.Fatal("revoked grant was published")
		return nil
	})
	defer s.producer.close()
	s.console = c
	s.cfg.Ingress.Provider = objectevent.Webhook
	r := httptest.NewRequest("POST", "/events", &revokingBody{strings.NewReader(controlNotice), func() {
		if err := c.update(q.ReceiverSnapshot{}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Header.Set(objectevent.TokenHeader, ingressSecret)
	out := httptest.NewRecorder()
	s.receive(out, r)
	if out.Code != 404 || len(c.verified) != 0 {
		t.Fatal("credential still accepted after revocation")
	}
}
