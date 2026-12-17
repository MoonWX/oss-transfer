package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"regexp"
	"time"

	mns "github.com/aliyun/aliyun-mns-go-sdk"
)

// The MNS SDK expects an account-specific regional endpoint and panics
// on malformed input. Only construct it from an explicitly verified shape.
var smqOrigin = regexp.MustCompile(`^https://[0-9]+\.mns\.[a-z0-9-]+\.aliyuncs\.com$`)
var smqName = regexp.MustCompile(`^[A-Za-z][a-zA-Z0-9-]{0,255}$`)

func init() { drivers["smq"] = smqDriver }

type smqSettings struct {
	options
	Endpoint string `json:"endpoint"`
	Queue    string `json:"queue"`
}

func smqDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o smqSettings
	if !strict(raw, &o) || !smqOrigin.MatchString(o.Endpoint) || !smqName.MatchString(o.Queue) {
		return driver{}, errSettings
	}
	ak, err := secret(mns.AliyunAkEnvKey)
	if err != nil {
		return driver{}, err
	}
	sk, err := secret(mns.AliyunSkEnvKey)
	if err != nil {
		return driver{}, err
	}
	open := func() mns.AliMNSQueue {
		c := mns.NewAliMNSClientWithConfig(mns.AliMNSClientConfig{EndPoint: o.Endpoint, AccessKeyId: ak, AccessKeySecret: sk, Token: os.Getenv("ALIBABA_CLOUD_SECURITY_TOKEN"), TimeoutSecond: 10})
		return mns.NewMNSQueue(o.Queue, c)
	}
	d := smqQueue(o.Endpoint+"/"+o.Queue, open)
	d.observe = queueDepth(func(ctx context.Context) (int64, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		c := mns.NewAliMNSClientWithConfig(mns.AliMNSClientConfig{EndPoint: o.Endpoint, AccessKeyId: ak, AccessKeySecret: sk, Token: os.Getenv("ALIBABA_CLOUD_SECURITY_TOKEN"), TimeoutSecond: 4})
		v, err := mns.NewMNSQueueManager(c).GetQueueAttributes(o.Queue)
		return v.ActiveMessages + v.InactiveMessages + v.DelayMessages, err
	})
	d.ready = func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c := mns.NewAliMNSClientWithConfig(mns.AliMNSClientConfig{EndPoint: o.Endpoint, AccessKeyId: ak, AccessKeySecret: sk, Token: os.Getenv("ALIBABA_CLOUD_SECURITY_TOKEN"), TimeoutSecond: 4})
		_, err := mns.NewMNSQueueManager(c).GetQueueAttributes(o.Queue)
		return err
	}
	return d, nil
}

func smqQueue(identity string, open func() mns.AliMNSQueue) driver {
	return driver{identity: identity,
		publish: func(ctx context.Context) (*sender, error) {
			q := open()
			return &sender{close: func() {}, send: func(ctx context.Context, b []byte) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				r, err := q.SendMessage(mns.MessageSendRequest{MessageBody: base64.StdEncoding.EncodeToString(b), Priority: 8})
				if err != nil {
					return err
				}
				if r.MessageId == "" {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			q := open()
			for ctx.Err() == nil {
				// ReceiveMessage sends synchronously to either channel.
				msg, fail := make(chan mns.MessageReceiveResponse, 1), make(chan error, 1)
				q.ReceiveMessage(msg, fail, 5)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case err := <-fail:
					if !mns.ERR_MNS_MESSAGE_NOT_EXIST.IsEqual(err) {
						return err
					}
				case m := <-msg:
					if m.ReceiptHandle == "" {
						return errMalformed
					}
					body := []byte(m.MessageBody)
					if b, err := base64.StdEncoding.DecodeString(m.MessageBody); err == nil {
						body = b
					}
					// Each renewal replaces the receipt handle. Never delete
					// using a superseded receipt, even if handoff was successful.
					interval := 10 * time.Second
					if m.NextVisibleTime > 0 {
						interval = max(time.Second, min(interval, time.Until(time.UnixMilli(m.NextVisibleTime))/3))
					}
					if err := underLease(ctx, accept, body, interval, func(context.Context) error {
						next, err := q.ChangeMessageVisibility(m.ReceiptHandle, 60)
						if err != nil || next.ReceiptHandle == "" {
							return errUnconfirmed
						}
						m.ReceiptHandle = next.ReceiptHandle
						return nil
					}); err != nil {
						return err
					}
					if err := q.DeleteMessage(m.ReceiptHandle); err != nil {
						return err
					}
				}
			}
			return ctx.Err()
		},
	}
}
