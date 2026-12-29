package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func init() { drivers["jetstream"] = natsDriver }

type natsSettings struct {
	options
	URL      string `json:"url"`
	TokenEnv string `json:"tokenEnv"`
	Stream   string `json:"stream"`
	Subject  string `json:"subject"`
	Durable  string `json:"durable"`
}

// A PubAck can be successful even when the stream immediately discards this
// event (no interest) or evicts an earlier, unacknowledged delivery. Check
// these limits on publishers only. Existing backlogs must remain drainable.
func jetStreamPublishRisk(c jetstream.StreamConfig) string {
	switch {
	case c.Storage != jetstream.FileStorage:
		return "use file storage"
	case c.NoAck || c.Sealed:
		return "use a writable stream with publish acknowledgements"
	case c.Discard == jetstream.DiscardOld && (c.MaxMsgs > 0 || c.MaxBytes > 0):
		return "use discard=new to avoid evicting unacknowledged messages"
	case c.MaxMsgsPerSubject > 0 && !c.DiscardNewPerSubject:
		return "enable discard_new_per_subject or remove the per-subject cap"
	}
	return ""
}

func (o natsSettings) pullSettings(c jetstream.ConsumerConfig) (time.Duration, string) {
	wait := c.AckWait
	if len(c.BackOff) > 0 {
		wait = c.BackOff[0]
	}
	switch {
	case c.HeadersOnly:
		return 0, "disable headers_only to preserve the message body"
	case c.MemoryStorage || c.Durable != o.Durable || c.AckPolicy != jetstream.AckExplicitPolicy ||
		c.FilterSubject != o.Subject || len(c.FilterSubjects) > 0:
		return 0, "use a file-backed durable pull consumer with explicit ACK and an exact subject filter"
	case wait < time.Second:
		return 0, "set the initial acknowledgement wait to at least one second"
	}
	return wait, ""
}

func jetStreamRecoveryRisk(c jetstream.ConsumerConfig) string {
	switch {
	case c.MaxDeliver > 0:
		return "use max_deliver=-1 so a failed handoff can always be retried"
	case c.InactiveThreshold > 0:
		return "disable inactive_threshold to keep the durable subscription during outages"
	}
	return ""
}

// A reconnect can deliver B while A is still awaiting redelivery. In that
// case B's DoubleAck proves nothing about A. Consult the durable consumer
// only while recovering outstanding deliveries, after a successful pull.
func jetStreamProgress(ctx context.Context, c jetstream.Consumer, health *consumerHealth) func() {
	pending := health.changes != nil && c.CachedInfo().NumAckPending > 0
	if pending {
		health.report(false)
	}
	var retryAt time.Time
	return func() {
		if ctx.Err() != nil || health.changes == nil {
			return
		}
		if pending {
			if time.Now().Before(retryAt) {
				return
			}
			query, cancel := context.WithTimeout(ctx, 2*time.Second)
			info, err := c.Info(query)
			cancel()
			if err != nil || info.NumAckPending != 0 {
				retryAt = time.Now().Add(2 * time.Second)
				return
			}
			pending = false
		}
		health.settled()
	}
}

func natsDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o natsSettings
	if !strict(raw, &o) || o.Stream == "" || o.Subject == "" || strings.ContainsAny(o.Subject, "* >\t\r\n") || read && o.Durable == "" {
		return driver{}, errSettings
	}
	u, err := endpoint(o.URL, "tls", "nats")
	if err != nil || u.Path != "" || strings.Contains(o.URL, ",") {
		return driver{}, errSettings
	}
	token, err := secret(o.TokenEnv)
	if err != nil {
		return driver{}, err
	}
	opts := []nats.Option{nats.Name("oss-transfer-queue"), nats.NoReconnect(), nats.IgnoreDiscoveredServers(), nats.Timeout(5 * time.Second)}
	if token != "" {
		opts = append(opts, nats.Token(token))
	}
	if u.Scheme == "tls" {
		opts = append(opts, nats.Secure(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}))
	}
	var publishRisk atomic.Value
	publishRisk.Store("")
	check := func(ctx context.Context, js jetstream.JetStream, publishing bool) error {
		stream, err := js.Stream(ctx, o.Stream)
		if err != nil {
			return err
		}
		cfg := stream.CachedInfo().Config
		if !publishing {
			if cfg.Storage != jetstream.FileStorage {
				return errSettings
			}
			return nil
		}
		risk := jetStreamPublishRisk(cfg)
		// A publish-only receiver normally needs no consumer permissions.
		// Interest retention additionally requires a known durable subscriber.
		if risk == "" && (read || cfg.Retention == jetstream.InterestPolicy) {
			if o.Durable == "" {
				risk = "use limits retention or specify an existing durable consumer for interest retention"
			} else if sub, e := js.Consumer(ctx, o.Stream, o.Durable); e != nil {
				risk = "verify the durable pull consumer and consumer info permission"
			} else {
				c := sub.CachedInfo().Config
				if _, risk = o.pullSettings(c); risk == "" {
					risk = jetStreamRecoveryRisk(c)
				}
			}
		}
		if last := publishRisk.Swap(risk); risk != "" {
			if last != risk {
				slog.Warn("JetStream publication refused", "reason", risk)
			}
			return errSettings
		}
		return nil
	}
	connect := func(ctx context.Context, publishing bool) (jetstream.JetStream, func(), error) {
		c, err := nats.Connect(o.URL, opts...)
		if err != nil {
			return nil, nil, err
		}
		js, err := jetstream.New(c)
		if err != nil {
			c.Close()
			return nil, nil, err
		}
		if err := check(ctx, js, publishing); err != nil {
			c.Close()
			return nil, nil, err
		}
		return js, c.Close, nil
	}
	var health consumerHealth
	return driver{identity: u.Host + "/" + o.Stream + "/" + o.Subject, consumer: &health,
		observe: func(ctx context.Context, grants []q.Grant, _ string) map[string]q.QueueSample {
			js, close, err := connect(ctx, false)
			if err != nil {
				return nil
			}
			defer close()
			out := make(map[string]q.QueueSample)
			for _, a := range grants {
				sub, e := js.Consumer(ctx, o.Stream, a.Group)
				if e != nil {
					continue
				}
				v := sub.CachedInfo()
				if v.Config.FilterSubject != o.Subject || len(v.Config.FilterSubjects) > 0 || v.Config.HeadersOnly {
					continue
				}
				n := int64(v.NumPending) + int64(v.NumAckPending)
				// Finite redelivery can silently retire an unacknowledged
				// message. Keep visible backlog but avoid reporting a false zero.
				if n > 0 || n == 0 && v.Config.MaxDeliver <= 0 {
					out[a.Route] = q.QueueSample{Lag: n}
				}
			}
			return out
		},
		probe: func(ctx context.Context) error {
			c, err := nats.Connect(o.URL, opts...)
			if err != nil {
				return err
			}
			defer c.Close()
			return c.FlushWithContext(ctx)
		},
		ready: func(ctx context.Context) error {
			_, done, err := connect(ctx, true)
			if err == nil {
				done()
			}
			return err
		},
		publish: func(ctx context.Context) (*sender, error) {
			js, done, err := connect(ctx, true)
			if err != nil {
				return nil, err
			}
			// The publisher serializes sends. Recheck long-lived connections
			// periodically, and respect a negative receiver probe immediately.
			checked := time.Now()
			return &sender{close: done, send: func(ctx context.Context, b []byte) error {
				if publishRisk.Load() != "" {
					return errSettings
				}
				if time.Since(checked) >= probeMaxAge {
					if err := check(ctx, js, true); err != nil {
						return err
					}
					checked = time.Now()
				}
				ack, err := js.Publish(ctx, o.Subject, b, jetstream.WithExpectStream(o.Stream))
				if err != nil {
					return err
				}
				if ack == nil || ack.Stream != o.Stream || ack.Sequence == 0 {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			js, done, err := connect(ctx, false)
			if err != nil {
				return err
			}
			defer done()
			// Bind an existing, dedicated, explicit-ack pull consumer. Never update
			// a shared consumer's filters or reset its starting sequence.
			c, err := js.Consumer(ctx, o.Stream, o.Durable)
			if err != nil {
				return err
			}
			cfg := c.CachedInfo().Config
			wait, risk := o.pullSettings(cfg)
			if risk != "" {
				slog.Warn("JetStream consumption refused", "reason", risk)
				return errSettings
			}
			if risk := jetStreamRecoveryRisk(cfg); risk != "" {
				slog.Warn("JetStream redelivery is limited", "reason", risk)
			}
			// Next maps both an empty pull and the SDK's local expiry to
			// ErrTimeout. With heartbeats a silent server fails the pull
			// instead, even when stream metadata remains reachable.
			opts := []jetstream.FetchOpt{jetstream.FetchMaxWait(2 * time.Second)}
			if health.changes != nil {
				opts = append(opts, jetstream.FetchHeartbeat(750*time.Millisecond))
			}
			progress := jetStreamProgress(ctx, c, &health)
			for ctx.Err() == nil {
				m, err := c.Next(opts...)
				if errors.Is(err, nats.ErrTimeout) {
					progress()
					continue
				}
				if err != nil {
					return err
				}
				if m.Subject() != o.Subject {
					return errMalformed
				}
				if err := underLease(ctx, accept, m.Data(), wait/3, func(context.Context) error {
					return m.InProgress()
				}); err != nil {
					return err
				}
				ack, done := context.WithTimeout(ctx, 5*time.Second)
				err = m.DoubleAck(ack)
				done()
				if err != nil {
					return err
				}
				progress()
			}
			return ctx.Err()
		},
	}, nil
}
