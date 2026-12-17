package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus"
	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus/admin"
)

func init() { drivers["servicebus"] = busDriver }

type busSettings struct {
	options
	ConnectionEnv string `json:"connectionEnv"`
	Queue         string `json:"queue"`
}

func busDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o busSettings
	if !strict(raw, &o) || o.Queue == "" {
		return driver{}, errSettings
	}
	conn, err := secret(o.ConnectionEnv)
	if err != nil || conn == "" {
		return driver{}, errSettings
	}
	var namespace string
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(conn, ";") {
		if part == "" {
			continue
		}
		name, val, ok := strings.Cut(part, "=")
		if !ok || val == "" || seen[strings.ToLower(name)] {
			return driver{}, errSettings
		}
		seen[strings.ToLower(name)] = true
		if strings.EqualFold(name, "Endpoint") {
			namespace = strings.ToLower(strings.TrimSuffix(val, "/"))
		}
		if strings.EqualFold(name, "EntityPath") && val != o.Queue {
			return driver{}, errSettings
		}
	}
	u, err := endpoint(namespace, "sb", "")
	if err != nil || u.Path != "" || (!seen["sharedaccesssignature"] && !(seen["sharedaccesskeyname"] && seen["sharedaccesskey"])) {
		return driver{}, errSettings
	}
	open := func() (*azservicebus.Client, error) { return azservicebus.NewClientFromConnectionString(conn, nil) }
	closeClient := func(c *azservicebus.Client) {
		ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = c.Close(ctx)
	}
	return driver{identity: namespace + "/" + strings.ToLower(o.Queue),
		observe: queueDepth(func(ctx context.Context) (int64, error) {
			c, err := admin.NewClientFromConnectionString(conn, nil)
			if err != nil {
				return 0, err
			}
			v, err := c.GetQueueRuntimeProperties(ctx, o.Queue, nil)
			if err != nil {
				return 0, err
			}
			return int64(v.ActiveMessageCount), nil
		}),
		ready: func(ctx context.Context) error {
			c, err := admin.NewClientFromConnectionString(conn, nil)
			if err != nil {
				return err
			}
			_, err = c.GetQueueRuntimeProperties(ctx, o.Queue, nil)
			return err
		},
		publish: func(ctx context.Context) (*sender, error) {
			c, err := open()
			if err != nil {
				return nil, err
			}
			p, err := c.NewSender(o.Queue, nil)
			if err != nil {
				closeClient(c)
				return nil, err
			}
			return &sender{close: func() { closeClient(c) }, send: func(ctx context.Context, b []byte) error {
				return p.SendMessage(ctx, &azservicebus.Message{Body: b}, nil)
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			c, err := open()
			if err != nil {
				return err
			}
			defer closeClient(c)
			sub, err := c.NewReceiverForQueue(o.Queue, &azservicebus.ReceiverOptions{ReceiveMode: azservicebus.ReceiveModePeekLock})
			if err != nil {
				return err
			}
			return consumeBus(ctx, sub, accept)
		},
	}, nil
}

type peekReceiver interface {
	ReceiveMessages(context.Context, int, *azservicebus.ReceiveMessagesOptions) ([]*azservicebus.ReceivedMessage, error)
	RenewMessageLock(context.Context, *azservicebus.ReceivedMessage, *azservicebus.RenewMessageLockOptions) error
	CompleteMessage(context.Context, *azservicebus.ReceivedMessage, *azservicebus.CompleteMessageOptions) error
}

func consumeBus(ctx context.Context, sub peekReceiver, accept deliver) error {
	for ctx.Err() == nil {
		msgs, err := sub.ReceiveMessages(ctx, 1, nil)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m == nil || m.LockedUntil == nil {
				return errUnconfirmed
			}
			interval := max(time.Second, min(20*time.Second, time.Until(*m.LockedUntil)/3))
			if err := underLease(ctx, accept, m.Body, interval, func(ctx context.Context) error {
				return sub.RenewMessageLock(ctx, m, nil)
			}); err != nil {
				return err
			}
			if err := sub.CompleteMessage(ctx, m, nil); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
