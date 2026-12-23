package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const hint = `{"bucket":"photos","keys":["目录/a +%2F&b"]}`
const input = `{"Records":[{"eventName":"ObjectCreated:Put","eventSource":"aws:s3","s3":{"bucket":{"name":"photos"},"object":{"key":"%E7%9B%AE%E5%BD%95/a+%2B%252F%26b","versionId":"stale"}}}]}`

var ingressSecret = strings.Repeat("a", 43)
var masterSecret = strings.Repeat("b", 43)

func testService(send deliver) *service {
	d := driver{publish: func(context.Context) (*sender, error) { return &sender{send: send, close: func() {}}, nil }}
	return &service{cfg: config{Bucket: "photos", Ingress: &ingressConfig{Provider: "aws", token: ingressSecret}, Delivery: &deliveryConfig{Format: "webhook", token: masterSecret}},
		producer: newPublisher(d), slots: make(chan struct{}, 4), http: deliveryClient()}
}
func (s *service) request(path, raw string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(raw))
	for i := 0; i < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	out := httptest.NewRecorder()
	s.receive(out, req)
	return out
}

func TestPublicIngressWaitsForConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := make(chan string, 1)
		confirm := make(chan error)
		result := make(chan int, 1)
		s := testService(func(ctx context.Context, b []byte) error {
			body <- string(b)
			return <-confirm
		})
		defer s.producer.close()
		for _, want := range []int{503, 200} {
			go func() { result <- s.request("/events", input, "X-Oss-Transfer-Token", ingressSecret).Code }()
			if b := <-body; b != hint {
				t.Fatalf("unexpected queued payload: %s", b)
			}
			synctest.Wait()
			select {
			case <-result:
				t.Fatal("replied before broker confirmation")
			default:
			}
			var err error
			if want == 503 {
				err = errUnconfirmed
			}
			confirm <- err
			if got := <-result; got != want {
				t.Fatalf("HTTP %d, want %d", got, want)
			}
		}
		if s.stats.failed.Load() != 1 || s.stats.published.Load() != 1 {
			t.Fatal("incorrect counters")
		}
	})
}

func TestIngressAuthorizationAndLimits(t *testing.T) {
	var writes int
	s := testService(func(context.Context, []byte) error { writes++; return nil })
	auth := "X-Oss-Transfer-Token"
	for _, c := range []struct {
		path, body string
		headers    []string
		code       int
	}{
		{"/events", input, nil, 404},
		{"/events", input, []string{auth, ingressSecret, auth, ingressSecret}, 404},
		{"/events", input, []string{auth, ingressSecret, "Authorization", "Bearer " + ingressSecret}, 404},
		{"/%65vents", input, []string{auth, ingressSecret}, 404},
		{"/events?", input, []string{auth, ingressSecret}, 404},
		{"/events", input, []string{auth, ingressSecret, "Content-Encoding", "gzip"}, 404},
		{"/events", strings.Repeat("x", maxMessage+1), []string{auth, ingressSecret}, 413},
		{"/events", strings.Replace(input, "photos", "other", 1), []string{auth, ingressSecret}, 400},
		{"/events", strings.Replace(input, `"key":`, `"key":"x","key":`, 1), []string{auth, ingressSecret}, 400},
		{"/events", strings.Replace(input, "ObjectCreated:Put", "ObjectRemoved:Delete", 1), []string{auth, ingressSecret}, 200},
		{"/events", input, []string{"Authorization", "Bearer " + ingressSecret}, 200},
	} {
		out := s.request(c.path, c.body, c.headers...)
		if out.Code != c.code || out.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("path %s: got %d, want %d", c.path, out.Code, c.code)
		}
	}
	if writes != 1 || s.stats.ignored.Load() != 1 {
		t.Fatal(writes)
	}
	s.cfg.Ingress.Provider = "azure"
	body := `[{"eventType":"Microsoft.EventGrid.SubscriptionValidationEvent","data":{"validationCode":"validate"}}]`
	if out := s.request("/events/"+ingressSecret, body, "aeg-event-type", "SubscriptionValidation"); out.Code != 200 || !strings.Contains(out.Body.String(), `"validationResponse":"validate"`) || writes != 1 {
		t.Fatal(out.Code)
	}
}

func TestFailedOrAmbiguousReceiptNeverAdvances(t *testing.T) {
	var count atomic.Int64
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, []byte(hint)) || r.Header.Get("X-Oss-Transfer-Token") != masterSecret || r.Method != "POST" || r.URL.Path != "/api/hooks/webhook/5" {
			t.Error("incorrect delivery")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		switch count.Add(1) {
		case 1:
			w.WriteHeader(429)
		case 2:
			w.WriteHeader(503)
		case 3:
			w.WriteHeader(404)
		case 4:
			http.Redirect(w, r, "/login", 307)
		case 5:
			_, _ = io.WriteString(w, "login")
		case 6:
			w.Header().Del("Referrer-Policy")
		case 7:
			w.Header().Set("Content-Type", "text/html")
		case 8:
			w.WriteHeader(204)
		case 9:
			w.Header().Set("Content-Length", "13")
			w.WriteHeader(200)
		default:
			w.WriteHeader(200)
		}
	}))
	defer srv.Close()
	s := testService(nil)
	s.cfg.Delivery.URL = srv.URL + "/api/hooks/webhook/5"
	var quarantined int
	s.quarantine = testService(func(context.Context, []byte) error { quarantined++; return nil }).producer
	for i := 0; i < 9; i++ {
		if !errors.Is(s.forward(t.Context(), []byte(hint)), errDelivery) {
			t.Fatal("acknowledged failure", i)
		}
	}
	if err := s.forward(t.Context(), []byte(hint)); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 10 || s.stats.delivered.Load() != 1 || quarantined != 0 {
		t.Fatal("unexpected redirect, acknowledgment or quarantine")
	}
}

func TestPoisonMessageRequiresSeparateConfirmation(t *testing.T) {
	s := testService(nil)
	raw := []byte{255, 0, 1}
	if err := s.forward(t.Context(), raw); !errors.Is(err, errMalformed) {
		t.Fatal(err)
	}
	var sent int
	s.quarantine = testService(func(ctx context.Context, b []byte) error {
		sent++
		var e struct {
			Format string
			Body   []byte `json:"bodyBase64"`
		}
		if !strict(b, &e) || e.Format != "webhook" || !bytes.Equal(raw, e.Body) {
			t.Fatal("quarantine changed bytes")
		}
		if sent == 1 {
			return errUnconfirmed
		}
		return nil
	}).producer
	if err := s.forward(t.Context(), raw); !errors.Is(err, errQuarantine) {
		t.Fatal(err)
	}
	if err := s.forward(t.Context(), raw); err != nil || s.stats.rejected.Load() != 1 {
		t.Fatal(err)
	}
	raw = []byte(`{"bucket":"other","keys":["x"]}`)
	if err := s.forward(t.Context(), raw); err != nil || sent != 3 {
		t.Fatal(err)
	}
}

func TestRepeatedDeliveryHoldsOnlyCurrentMessage(t *testing.T) {
	attempts := 0
	pause := func(ctx context.Context, reason error, d time.Duration) error {
		if !errors.Is(reason, errDelivery) {
			t.Fatal(reason)
		}
		nominal := min(time.Second<<min(attempts-1, 6), 30*time.Second)
		if d < nominal || d > nominal+nominal/4 {
			t.Errorf("unexpected backoff %s", d)
		}
		return nil
	}
	err := retryDelivery(t.Context(), func() error {
		attempts++
		if attempts < 10 {
			return errDelivery
		}
		return nil
	}, pause)
	if err != nil || attempts != 10 {
		t.Fatal(err, attempts)
	}
	ctx, cancel := context.WithCancel(t.Context())
	attempts = 0
	err = retryDelivery(ctx, func() error { attempts++; return errDelivery }, func(context.Context, error, time.Duration) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatal(err, attempts)
	}
}

func TestQuarantineOutageDoesNotSpendSourceDeliveries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		raw := []byte{255, 0, 1}
		s := testService(nil)
		var tries int
		s.quarantine = testService(func(_ context.Context, b []byte) error {
			tries++
			var row struct {
				Format string
				Body   []byte `json:"bodyBase64"`
			}
			if !strict(b, &row) || row.Format != "webhook" || !bytes.Equal(raw, row.Body) {
				t.Fatal("lost original message")
			}
			if tries <= 25 {
				return errUnconfirmed
			}
			return nil
		}).producer
		if err := s.handoff(t.Context(), raw); err != nil || tries != 26 || s.stats.retries.Load() != 25 || s.stats.rejected.Load() != 1 || s.stats.delivered.Load() != 0 {
			t.Fatal(err, tries)
		}
		// Without quarantine, malformed input cannot be treated as a transient
		// handoff, silently accepted or wrapped inside another quarantine.
		s.quarantine = nil
		if err := s.handoff(t.Context(), raw); !errors.Is(err, errMalformed) {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		s.quarantine = testService(func(context.Context, []byte) error { cancel(); return errUnconfirmed }).producer
		if err := s.handoff(ctx, raw); !errors.Is(err, context.Canceled) || s.stats.rejected.Load() != 1 {
			t.Fatal(err)
		}
	})
}

func TestPublisherReconnectsAndSerializesSharedChannel(t *testing.T) {
	var opens, closes, active atomic.Int64
	p := newPublisher(driver{publish: func(ctx context.Context) (*sender, error) {
		stream := opens.Add(1)
		return &sender{send: func(ctx context.Context, b []byte) error {
			if active.Add(1) != 1 {
				t.Error("concurrent publish on confirmation channel")
			}
			defer active.Add(-1)
			if stream == 1 {
				return errUnconfirmed
			}
			var msg map[string]any
			if json.Unmarshal(b, &msg) != nil {
				t.Error("bad body")
			}
			return nil
		}, close: func() { closes.Add(1) }}, nil
	}})
	if err := p.write(t.Context(), nil); !errors.Is(err, errUnconfirmed) {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 40 {
		group.Go(func() {
			if err := p.write(t.Context(), []byte(hint)); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	p.close()
	if opens.Load() != 2 || closes.Load() != 2 {
		t.Fatal(opens.Load(), closes.Load())
	}
}
