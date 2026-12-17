package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

func init() { drivers["sqs"] = sqsDriver }

type sqsSettings struct {
	options
	URL          string `json:"url"`
	Region       string `json:"region"`
	MessageGroup string `json:"messageGroup"`
}

func sqsDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o sqsSettings
	if !strict(raw, &o) || o.Region == "" {
		return driver{}, errSettings
	}
	u, err := endpoint(o.URL, "https", "")
	if err != nil || len(strings.Split(strings.Trim(u.Path, "/"), "/")) != 2 || write && strings.HasSuffix(u.Path, ".fifo") != (o.MessageGroup != "") {
		return driver{}, errSettings
	}
	open := func(ctx context.Context) (*sqs.Client, error) {
		cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(o.Region))
		if err != nil {
			return nil, err
		}
		return sqs.NewFromConfig(cfg), nil
	}
	return driver{identity: u.Host + u.Path,
		observe: queueDepth(func(ctx context.Context) (int64, error) {
			c, err := open(ctx)
			if err != nil {
				return 0, err
			}
			keys := []types.QueueAttributeName{"ApproximateNumberOfMessages", "ApproximateNumberOfMessagesNotVisible", "ApproximateNumberOfMessagesDelayed"}
			r, e := c.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: &o.URL, AttributeNames: keys})
			if e != nil {
				return 0, e
			}
			var total int64
			for _, k := range keys {
				n, e := strconv.ParseInt(r.Attributes[string(k)], 10, 60)
				if e != nil || n < 0 {
					return 0, errUnconfirmed
				}
				total += n
			}
			return total, nil
		}),
		ready: func(ctx context.Context) error {
			c, err := open(ctx)
			if err != nil {
				return err
			}
			_, err = c.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: &o.URL})
			return err
		},
		publish: func(ctx context.Context) (*sender, error) {
			c, err := open(ctx)
			if err != nil {
				return nil, err
			}
			return &sender{close: func() {}, send: func(ctx context.Context, b []byte) error {
				in := &sqs.SendMessageInput{QueueUrl: &o.URL, MessageBody: aws.String(string(b))}
				if o.MessageGroup != "" {
					// Two updates to a single key have the same probe body. Never let
					// content-based FIFO deduplication discard the later update.
					in.MessageGroupId = &o.MessageGroup
					in.MessageDeduplicationId = aws.String(rand.Text())
				}
				out, err := c.SendMessage(ctx, in)
				if err != nil {
					return err
				}
				if aws.ToString(out.MessageId) == "" {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			c, err := open(ctx)
			if err != nil {
				return err
			}
			for ctx.Err() == nil {
				out, err := c.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{QueueUrl: &o.URL, WaitTimeSeconds: 10, VisibilityTimeout: 60, MaxNumberOfMessages: 1})
				if err != nil {
					return err
				}
				for _, m := range out.Messages {
					if aws.ToString(m.ReceiptHandle) == "" || m.Body == nil {
						return errMalformed
					}
					if err := underLease(ctx, accept, []byte(*m.Body), 20*time.Second, func(ctx context.Context) error {
						_, err := c.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{
							QueueUrl: &o.URL, ReceiptHandle: m.ReceiptHandle, VisibilityTimeout: 60})
						return err
					}); err != nil {
						return err
					}
					if _, err := c.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: &o.URL, ReceiptHandle: m.ReceiptHandle}); err != nil {
						return err
					}
				}
			}
			return ctx.Err()
		},
	}, nil
}
