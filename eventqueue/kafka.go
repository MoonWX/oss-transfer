package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

func init() { drivers["kafka"] = kafkaDriver }

type kafkaSettings struct {
	options
	Brokers        []string `json:"brokers"`
	Topic          string   `json:"topic"`
	Group          string   `json:"group"`
	SessionSeconds int      `json:"sessionTimeoutSeconds,omitempty"`
	Plaintext      bool     `json:"plaintext"`
	Username       string   `json:"username"`
	PasswordEnv    string   `json:"passwordEnv"`
	SASL           string   `json:"sasl"`
}

func kafkaDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o kafkaSettings
	if !strict(raw, &o) || len(o.Brokers) == 0 || o.Topic == "" || read && o.Group == "" {
		return driver{}, errSettings
	}
	if o.SessionSeconds == 0 {
		o.SessionSeconds = 12
	}
	if o.SessionSeconds < 9 || o.SessionSeconds > 300 {
		return driver{}, errSettings
	}
	for _, addr := range o.Brokers {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || host == "" || !validPort(port) || o.Plaintext && !loopback(host) {
			return driver{}, errSettings
		}
	}
	base := []kgo.Opt{kgo.SeedBrokers(o.Brokers...), kgo.DialTimeout(5 * time.Second)}
	if o.Plaintext {
		// Broker discovery can return addresses other than the bootstrap seed.
		base = append(base, kgo.Dialer(func(ctx context.Context, _ string, addr string) (net.Conn, error) {
			return localDial(ctx, addr)
		}))
	} else {
		base = append(base, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	if o.Username != "" || o.PasswordEnv != "" || o.SASL != "" {
		pass, err := secret(o.PasswordEnv)
		if err != nil || pass == "" || o.Username == "" {
			return driver{}, errSettings
		}
		auth := scram.Auth{User: o.Username, Pass: pass}
		switch o.SASL {
		case "scram-sha-256":
			base = append(base, kgo.SASL(auth.AsSha256Mechanism()))
		case "scram-sha-512":
			base = append(base, kgo.SASL(auth.AsSha512Mechanism()))
		default:
			return driver{}, errSettings
		}
	}
	// Publication and consumption have independent clients. Never let
	// appending options share spare backing storage across the two.
	base = base[:len(base):len(base)]
	brokers := slices.Clone(o.Brokers)
	slices.Sort(brokers)
	return driver{identity: strings.Join(brokers, ",") + "/" + o.Topic,
		probe: func(ctx context.Context) error {
			c, err := kgo.NewClient(base...)
			if err != nil {
				return err
			}
			defer c.Close()
			return c.Ping(ctx)
		},
		publish: func(ctx context.Context) (*sender, error) {
			c, err := kgo.NewClient(append(base, kgo.RequiredAcks(kgo.AllISRAcks()), kgo.ProducerBatchMaxBytes(maxMessage+4096), kgo.RecordDeliveryTimeout(10*time.Second))...)
			if err != nil {
				return nil, err
			}
			return &sender{close: c.Close, send: func(ctx context.Context, b []byte) error {
				return c.ProduceSync(ctx, &kgo.Record{Topic: o.Topic, Value: b}).FirstErr()
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			c, err := kgo.NewClient(append(base, kgo.ConsumerGroup(o.Group), kgo.ConsumeTopics(o.Topic),
				kgo.SessionTimeout(time.Duration(o.SessionSeconds)*time.Second),
				kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(),
				kgo.FetchIsolationLevel(kgo.ReadCommitted()), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))...)
			if err != nil {
				return err
			}
			defer c.CloseAllowingRebalance()
			for ctx.Err() == nil {
				fetch := c.PollRecords(ctx, 1)
				if failures := fetch.Errors(); len(failures) != 0 {
					return failures[0].Err
				}
				for _, r := range fetch.Records() {
					if r.Topic != o.Topic {
						return errMalformed
					}
					if err := accept(ctx, r.Value); err != nil {
						return err
					}
					ack, done := context.WithTimeout(ctx, 10*time.Second)
					err = c.CommitRecords(ack, r)
					done()
					if err != nil {
						return err
					}
				}
				c.AllowRebalance()
			}
			return ctx.Err()
		},
	}, nil
}
