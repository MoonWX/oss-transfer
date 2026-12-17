package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"strings"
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
	connect := func(ctx context.Context) (jetstream.JetStream, func(), error) {
		c, err := nats.Connect(o.URL, opts...)
		if err != nil {
			return nil, nil, err
		}
		js, err := jetstream.New(c)
		if err != nil {
			c.Close()
			return nil, nil, err
		}
		stream, err := js.Stream(ctx, o.Stream)
		if err != nil || stream.CachedInfo().Config.Storage != jetstream.FileStorage {
			c.Close()
			return nil, nil, errSettings
		}
		return js, c.Close, nil
	}
	return driver{identity: u.Host + "/" + o.Stream + "/" + o.Subject,
		observe: func(ctx context.Context, grants []q.Grant, _ string) map[string]q.QueueSample {
			js, close, err := connect(ctx)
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
				if v.Config.FilterSubject == o.Subject && len(v.Config.FilterSubjects) == 0 {
					n := int64(v.NumPending) + int64(v.NumAckPending)
					if n >= 0 {
						out[a.Route] = q.QueueSample{Lag: n}
					}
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
		publish: func(ctx context.Context) (*sender, error) {
			js, done, err := connect(ctx)
			if err != nil {
				return nil, err
			}
			return &sender{close: done, send: func(ctx context.Context, b []byte) error {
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
			js, done, err := connect(ctx)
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
			if cfg.MemoryStorage || cfg.Durable != o.Durable || cfg.AckPolicy != jetstream.AckExplicitPolicy || cfg.FilterSubject != o.Subject || len(cfg.FilterSubjects) > 0 {
				return errSettings
			}
			wait := cfg.AckWait
			if len(cfg.BackOff) > 0 {
				wait = cfg.BackOff[0]
			}
			if wait < time.Second {
				return errSettings
			}
			for ctx.Err() == nil {
				m, err := c.Next(jetstream.FetchMaxWait(2 * time.Second))
				if errors.Is(err, nats.ErrTimeout) {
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
			}
			return ctx.Err()
		},
	}, nil
}
