package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"strings"
	"time"

	"github.com/Azure/go-amqp"
)

func init() { drivers["amqp10"] = amqpDriver }

type amqpSettings struct {
	options
	URL         string `json:"url"`
	Queue       string `json:"queue"`
	Username    string `json:"username"`
	PasswordEnv string `json:"passwordEnv"`
}

// Use a pre-provisioned, durable anycast queue. A link with pre-settled
// deliveries would lose notifications when the relay stops before handoff.
func amqpDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o amqpSettings
	if !strict(raw, &o) || o.Queue == "" || o.Username == "" || strings.ContainsAny(o.Queue, "\r\n") {
		return driver{}, errSettings
	}
	u, err := endpoint(o.URL, "amqps", "amqp")
	if err != nil || u.Path != "" {
		return driver{}, errSettings
	}
	password, err := secret(o.PasswordEnv)
	if err != nil || password == "" {
		return driver{}, errSettings
	}
	dial := func(ctx context.Context) (*amqp.Session, func(), error) {
		opts := amqp.ConnOptions{SASLType: amqp.SASLTypePlain(o.Username, password)}
		if u.Scheme == "amqps" {
			opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
		}
		c, err := amqp.Dial(ctx, o.URL, &opts)
		if err != nil {
			return nil, nil, err
		}
		closeConn := func() { _ = c.Close() }
		session, err := c.NewSession(ctx, nil)
		if err != nil {
			closeConn()
			return nil, nil, err
		}
		return session, closeConn, nil
	}
	return driver{identity: u.Host + "/" + o.Queue,
		probe: func(ctx context.Context) error {
			_, done, err := dial(ctx)
			if err == nil {
				done()
			}
			return err
		},
		publish: func(ctx context.Context) (*sender, error) {
			session, done, err := dial(ctx)
			if err != nil {
				return nil, err
			}
			mode := amqp.SenderSettleModeUnsettled
			tx, err := session.NewSender(ctx, o.Queue, &amqp.SenderOptions{SettlementMode: &mode, TargetCapabilities: []string{"queue"}})
			if err != nil {
				done()
				return nil, err
			}
			return &sender{close: done, send: func(ctx context.Context, b []byte) error {
				msg := amqp.NewMessage(b)
				msg.Header = &amqp.MessageHeader{Durable: true}
				receipt, err := tx.SendWithReceipt(ctx, msg, nil)
				if err != nil {
					return err
				}
				state, err := receipt.Wait(ctx)
				if err != nil {
					return err
				}
				// Released and Modified, like Rejected, are not confirmations.
				if _, ok := state.(*amqp.StateAccepted); !ok {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			connect, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			session, done, err := dial(connect)
			if err != nil {
				return err
			}
			defer done()
			mode := amqp.SenderSettleModeUnsettled
			rx, err := session.NewReceiver(connect, o.Queue, &amqp.ReceiverOptions{Credit: 1, RequestedSenderSettleMode: &mode, SourceCapabilities: []string{"queue"}, MaxMessageSize: maxMessage + 64<<10})
			cancel()
			if err != nil {
				return err
			}
			for ctx.Err() == nil {
				m, err := rx.Receive(ctx, nil)
				if err != nil {
					return err
				}
				body, err := amqpBody(m)
				if err != nil {
					return err
				}
				if err := accept(ctx, body); err != nil {
					return err
				}
				ack, finish := context.WithTimeout(ctx, 10*time.Second)
				err = rx.AcceptMessage(ack, m)
				finish()
				if err != nil {
					return err
				}
			}
			return ctx.Err()
		},
	}, nil
}

// AMQP producers may send multiple DATA sections or one JMS text value.
func amqpBody(m *amqp.Message) ([]byte, error) {
	if m == nil || len(m.Sequence) != 0 {
		return nil, errMalformed
	}
	if len(m.Data) > 0 {
		if m.Value != nil {
			return nil, errMalformed
		}
		return bytes.Join(m.Data, nil), nil
	}
	switch v := m.Value.(type) {
	case string:
		return []byte(v), nil
	case []byte:
		return v, nil
	}
	return nil, errMalformed
}
