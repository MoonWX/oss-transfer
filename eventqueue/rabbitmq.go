package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

func init() { drivers["rabbitmq"] = rabbitDriver }

type amqpReceipt interface {
	WaitContext(context.Context) (bool, error)
}

func rabbitConfirmation(ctx context.Context, receipt amqpReceipt, rejected <-chan amqp.Return) error {
	if ack, err := receipt.WaitContext(ctx); err != nil || !ack {
		return errUnconfirmed
	}
	select {
	case <-rejected: // A return or a closed channel makes this acknowledgement unsafe.
		return errUnconfirmed
	default:
		return nil
	}
}

type rabbitSettings struct {
	options
	URL         string `json:"url"`
	Queue       string `json:"queue"`
	Username    string `json:"username"`
	PasswordEnv string `json:"passwordEnv"`
	QueueType   string `json:"queueType"`
}

func rabbitDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o rabbitSettings
	if !strict(raw, &o) || o.Queue == "" || o.Username == "" {
		return driver{}, errSettings
	}
	u, err := endpoint(o.URL, "amqps", "amqp")
	if err != nil {
		return driver{}, err
	}
	password, err := secret(o.PasswordEnv)
	if err != nil || password == "" {
		return driver{}, errSettings
	}
	var args amqp.Table
	if o.QueueType != "" {
		if o.QueueType != "quorum" && o.QueueType != "classic" {
			return driver{}, errSettings
		}
		args = amqp.Table{"x-queue-type": o.QueueType}
	}
	connect := func() (*amqp.Connection, error) {
		return amqp.DialConfig(u.String(), amqp.Config{SASL: []amqp.Authentication{&amqp.PlainAuth{Username: o.Username, Password: password}},
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}, Dial: amqp.DefaultDial(5 * time.Second), Heartbeat: 10 * time.Second})
	}
	dial := func() (*amqp.Channel, func(), error) {
		c, err := connect()
		if err != nil {
			return nil, nil, err
		}
		closeConn := func() { _ = c.CloseDeadline(time.Now().Add(2 * time.Second)) }
		ch, err := c.Channel()
		// Require a durable queue. A conflicting declaration fails closed.
		if err == nil {
			_, err = ch.QueueDeclare(o.Queue, true, false, false, false, args)
		}
		if err != nil {
			closeConn()
			return nil, nil, err
		}
		return ch, closeConn, nil
	}
	var health consumerHealth
	return driver{identity: u.Host + u.Path + "/" + o.Queue, consumer: &health,
		observe: queueDepth(func(ctx context.Context) (int64, error) {
			c, err := connect()
			if err != nil {
				return 0, err
			}
			stop := context.AfterFunc(ctx, func() { _ = c.CloseDeadline(time.Now()) })
			defer stop()
			defer func() { _ = c.CloseDeadline(time.Now().Add(time.Second)) }()
			ch, err := c.Channel()
			if err != nil {
				return 0, err
			}
			v, err := ch.QueueInspect(o.Queue)
			return int64(v.Messages), err
		}),
		probe: func(ctx context.Context) error {
			c, err := connect()
			if err != nil {
				return err
			}
			return c.CloseDeadline(time.Now().Add(2 * time.Second))
		},
		publish: func(ctx context.Context) (*sender, error) {
			ch, done, err := dial()
			if err != nil {
				return nil, err
			}
			if err = ch.Confirm(false); err != nil {
				done()
				return nil, err
			}
			rejected := ch.NotifyReturn(make(chan amqp.Return, 1))
			return &sender{close: done, send: func(ctx context.Context, b []byte) error {
				// For mandatory publications basic.return precedes basic.ack, even
				// if the queue was removed just after declaration.
				dc, err := ch.PublishWithDeferredConfirmWithContext(ctx, "", o.Queue, true, false, amqp.Publishing{DeliveryMode: amqp.Persistent, ContentType: "application/json", Body: b})
				if err != nil || dc == nil {
					return errUnconfirmed
				}
				return rabbitConfirmation(ctx, dc, rejected)
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			ch, done, err := dial()
			if err != nil {
				return err
			}
			defer done()
			if err = ch.Qos(1, 0, false); err != nil {
				return err
			}
			msgs, err := ch.ConsumeWithContext(ctx, o.Queue, "", false, false, false, false, nil)
			if err != nil {
				return err
			}
			// noWait is false: the server confirmed this subscription.
			health.report(true)
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case m, ok := <-msgs:
					if !ok {
						return errUnconfirmed
					}
					// Closing the channel requeues any delivery not acknowledged here.
					health.unsettled = true
					if err := accept(ctx, m.Body); err != nil {
						return err
					}
					if err := m.Ack(false); err != nil {
						return err
					}
					health.settled()
				}
			}
		},
	}, nil
}
