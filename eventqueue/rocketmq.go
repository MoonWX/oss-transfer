package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"time"

	rocket "github.com/apache/rocketmq-clients/golang/v5"
	"github.com/apache/rocketmq-clients/golang/v5/credentials"
	v2 "github.com/apache/rocketmq-clients/golang/v5/protocol/v2"
	"google.golang.org/grpc"
)

// RocketMQ Go v5.1.4 builds new RPC clients during broker discovery,
// bypassing ClientOptions. Install the SDK transport hook once before any
// clients start. Verify server certificates on every connection, including
// discovered proxies. Restrict the SDK's explicit non-TLS mode to loopback.
func init() {
	drivers["rocketmq"] = rocketDriver
	open := rocket.NewRpcClient
	rocket.NewRpcClient = func(target string, opts ...rocket.RpcClientOption) (rocket.RpcClient, error) {
		dial := []grpc.DialOption{grpc.WithChainUnaryInterceptor(checkRocketAck)}
		if !rocket.EnableSsl {
			dial = append(dial, grpc.WithContextDialer(localDial))
		}
		return open(target, append(opts, rocket.WithRpcClientConnOption(
			rocket.WithTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}),
			rocket.WithDialOptions(dial...)))...)
	}
}

// The SDK converts some negative acknowledgements to metrics and drops
// per-entry send status when building SendReceipt. Check both on the wire.
func checkRocketAck(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if err := invoke(ctx, method, req, reply, conn, opts...); err != nil {
		return err
	}
	if ack, ok := reply.(*v2.AckMessageResponse); ok {
		if ack.GetStatus().GetCode() != v2.Code_OK || len(ack.Entries) != 1 || ack.Entries[0].GetStatus().GetCode() != v2.Code_OK {
			return errUnconfirmed
		}
	}
	// Keep top-level send errors intact for the SDK's retry/backoff policy.
	// We send a single message. A successful aggregate and a nonempty ID
	// are sufficient only if the server omitted the optional entry status.
	if sent, ok := reply.(*v2.SendMessageResponse); ok && sent.GetStatus().GetCode() == v2.Code_OK {
		if len(sent.Entries) != 1 || sent.Entries[0].GetMessageId() == "" {
			return errUnconfirmed
		}
		if status := sent.Entries[0].GetStatus(); status != nil && status.GetCode() != v2.Code_OK {
			return errUnconfirmed
		}
	}
	return nil
}

type rocketSettings struct {
	options
	Endpoint     string `json:"endpoint"`
	Namespace    string `json:"namespace"`
	Topic        string `json:"topic"`
	Group        string `json:"group"`
	AccessKeyEnv string `json:"accessKeyEnv"`
	SecretKeyEnv string `json:"secretKeyEnv"`
	TokenEnv     string `json:"tokenEnv"`
}

// A short first lease limits recovery delay after process loss. In-flight
// deliveries are renewed until the Master accepts the current record.
const rocketLease = 30 * time.Second

func rocketDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o rocketSettings
	if !strict(raw, &o) || o.Topic == "" || read && o.Group == "" {
		return driver{}, errSettings
	}
	host, port, err := net.SplitHostPort(o.Endpoint)
	if err != nil || host == "" || !validPort(port) || !rocket.EnableSsl && !loopback(host) {
		return driver{}, errSettings
	}
	ak, e1 := secret(o.AccessKeyEnv)
	sk, e2 := secret(o.SecretKeyEnv)
	token, e3 := secret(o.TokenEnv)
	if e1 != nil || e2 != nil || e3 != nil || (ak == "") != (sk == "") || (token != "" && ak == "") {
		return driver{}, errSettings
	}
	settings := func(group string) *rocket.Config {
		return &rocket.Config{Endpoint: o.Endpoint, NameSpace: o.Namespace, ConsumerGroup: group,
			Credentials: &credentials.SessionCredentials{AccessKey: ak, AccessSecret: sk, SecurityToken: token}}
	}
	return driver{identity: o.Endpoint + "/" + o.Namespace + "/" + o.Topic,
		probe: func(ctx context.Context) error { return probeTransport(ctx, o.Endpoint, !rocket.EnableSsl) },
		publish: func(ctx context.Context) (*sender, error) {
			p, err := rocket.NewProducer(settings(""), rocket.WithTopics(o.Topic))
			if err != nil {
				return nil, err
			}
			if err = p.Start(); err != nil {
				return nil, err
			}
			return &sender{close: func() { _ = p.GracefulStop() }, send: func(ctx context.Context, b []byte) error {
				receipts, err := p.Send(ctx, &rocket.Message{Topic: o.Topic, Body: b})
				if err != nil {
					return err
				}
				if len(receipts) != 1 || receipts[0] == nil || receipts[0].MessageID == "" {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			c, err := rocket.NewSimpleConsumer(settings(o.Group), rocket.WithSimpleAwaitDuration(5*time.Second),
				rocket.WithSimpleSubscriptionExpressions(map[string]*rocket.FilterExpression{o.Topic: rocket.SUB_ALL}))
			if err != nil {
				return err
			}
			if err = c.Start(); err != nil {
				return err
			}
			defer c.GracefulStop()
			for ctx.Err() == nil {
				rows, err := c.Receive(ctx, 1, rocketLease)
				if status, ok := rocket.AsErrRpcStatus(err); ok && status.Code == int32(v2.Code_MESSAGE_NOT_FOUND) {
					continue
				}
				if err != nil {
					return err
				}
				for _, m := range rows {
					if err := underLease(ctx, accept, m.GetBody(), rocketLease/3, func(context.Context) error {
						return c.ChangeInvisibleDuration(m, rocketLease)
					}); err != nil {
						return err
					}
					if err := c.Ack(ctx, m); err != nil {
						return err
					}
				}
			}
			return ctx.Err()
		},
	}, nil
}
