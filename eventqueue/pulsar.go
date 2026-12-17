package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/apache/pulsar-client-go/pulsar"
	pulsarlog "github.com/apache/pulsar-client-go/pulsar/log"
)

func init() { drivers["pulsar"] = pulsarDriver }

type pulsarSettings struct {
	options
	URL          string `json:"url"`
	Topic        string `json:"topic"`
	Subscription string `json:"subscription"`
	TokenEnv     string `json:"tokenEnv"`
}

func pulsarDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o pulsarSettings
	if !strict(raw, &o) || read && o.Subscription == "" {
		return driver{}, errSettings
	}
	path, ok := strings.CutPrefix(o.Topic, "persistent://")
	if !ok || strings.Count(path, "/") != 2 || strings.Contains(path, "//") || strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") || strings.ContainsAny(path, "?# \r\n\t") {
		return driver{}, errSettings
	}
	u, err := endpoint(o.URL, "pulsar+ssl", "pulsar")
	if err != nil || u.Path != "" || u.Port() == "" || strings.Contains(o.URL, ",") {
		return driver{}, errSettings
	}
	token, err := secret(o.TokenEnv)
	if err != nil {
		return driver{}, err
	}
	connect := func() (pulsar.Client, error) {
		opts := pulsar.ClientOptions{URL: o.URL, TLSValidateHostname: true, ConnectionTimeout: 5 * time.Second, OperationTimeout: 10 * time.Second,
			Logger: pulsarlog.NewLoggerWithSlog(slog.New(slog.DiscardHandler))}
		if token != "" {
			opts.Authentication = pulsar.NewAuthenticationToken(token)
		}
		return pulsar.NewClient(opts)
	}
	return driver{identity: u.Host + "/" + o.Topic,
		probe: func(ctx context.Context) error { return probeTransport(ctx, u.Host, u.Scheme == "pulsar") },
		publish: func(ctx context.Context) (*sender, error) {
			c, err := connect()
			if err != nil {
				return nil, err
			}
			p, err := c.CreateProducer(pulsar.ProducerOptions{Topic: o.Topic, DisableBatching: true, SendTimeout: 10 * time.Second})
			if err != nil {
				c.Close()
				return nil, err
			}
			return &sender{close: func() { p.Close(); c.Close() }, send: func(ctx context.Context, b []byte) error {
				id, err := p.Send(ctx, &pulsar.ProducerMessage{Payload: b})
				if err != nil {
					return err
				}
				if id == nil {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			c, err := connect()
			if err != nil {
				return err
			}
			defer c.Close()
			sub, err := c.Subscribe(pulsar.ConsumerOptions{Topic: o.Topic, SubscriptionName: o.Subscription, Type: pulsar.Exclusive,
				SubscriptionInitialPosition: pulsar.SubscriptionPositionEarliest, ReceiverQueueSize: 1, AckWithResponse: true, EnableBatchIndexAcknowledgment: true})
			if err != nil {
				return err
			}
			defer sub.Close()
			for ctx.Err() == nil {
				m, err := sub.Receive(ctx)
				if err != nil {
					return err
				}
				if err := accept(ctx, m.Payload()); err != nil {
					return err
				}
				if err := sub.Ack(m); err != nil {
					return err
				}
			}
			return ctx.Err()
		},
	}, nil
}
