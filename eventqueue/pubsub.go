package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	pubsub "cloud.google.com/go/pubsub/v2/apiv1"
	pb "cloud.google.com/go/pubsub/v2/apiv1/pubsubpb"
)

func init() { drivers["pubsub"] = pubsubDriver }

type pubsubSettings struct {
	options
	Project      string `json:"project"`
	Topic        string `json:"topic"`
	Subscription string `json:"subscription"`
}

func pubsubPullCompatible(sub *pb.Subscription, topic string) bool {
	return sub.GetTopic() == topic && !sub.GetDetached() && sub.GetState() != pb.Subscription_RESOURCE_ERROR &&
		sub.GetPushConfig().GetPushEndpoint() == "" && sub.GetBigqueryConfig() == nil &&
		sub.GetCloudStorageConfig() == nil && sub.GetBigtableConfig() == nil
}

// GCS notifications carry the authoritative key in Pub/Sub attributes.
// Pull subscriptions do not include the push wrapper parsed by the Master.
func pubsubBody(m *pb.PubsubMessage) []byte {
	a := m.GetAttributes()
	if a["eventType"] != "" && a["bucketId"] != "" && a["objectId"] != "" {
		body, _ := json.Marshal(map[string]any{"message": map[string]any{"attributes": map[string]string{
			"eventType": a["eventType"], "objectId": a["objectId"], "bucketId": a["bucketId"],
		}}})
		return body
	}
	return m.GetData()
}
func pubsubDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o pubsubSettings
	if !strict(raw, &o) || o.Project == "" || o.Topic == "" || read && o.Subscription == "" || strings.ContainsAny(o.Project+o.Topic+o.Subscription, "/ \r\n\t") {
		return driver{}, errSettings
	}
	topic := "projects/" + o.Project + "/topics/" + o.Topic
	sub := "projects/" + o.Project + "/subscriptions/" + o.Subscription
	return driver{identity: topic,
		ready: func(ctx context.Context) error {
			c, err := pubsub.NewTopicAdminClient(ctx)
			if err != nil {
				return err
			}
			defer c.Close()
			_, err = c.GetTopic(ctx, &pb.GetTopicRequest{Topic: topic})
			return err
		},
		publish: func(ctx context.Context) (*sender, error) {
			c, err := pubsub.NewTopicAdminClient(ctx)
			if err != nil {
				return nil, err
			}
			// Only a combined relay knows the subscription receiving its
			// publications. A standalone publisher (including quarantine) must
			// not require read permission on an unrelated subscription.
			var reader *pubsub.SubscriptionAdminClient
			if read {
				reader, err = pubsub.NewSubscriptionAdminClient(ctx)
				if err != nil {
					_ = c.Close()
					return nil, err
				}
			}
			closeClients := func() {
				if reader != nil {
					_ = reader.Close()
				}
				_ = c.Close()
			}
			var checked time.Time
			return &sender{close: closeClients, send: func(ctx context.Context, b []byte) error {
				if reader != nil && time.Since(checked) >= probeMaxAge {
					current, err := reader.GetSubscription(ctx, &pb.GetSubscriptionRequest{Subscription: sub})
					if err != nil {
						return err
					}
					// Normalized callbacks carry no Pub/Sub attributes. The topic
					// can confirm a publish even if the subscription filters it out.
					if !pubsubPullCompatible(current, topic) || current.GetFilter() != "" {
						slog.Warn("Pub/Sub publication refused; use an attached, unfiltered pull subscription on this topic")
						return errSettings
					}
					checked = time.Now()
				}
				r, err := c.Publish(ctx, &pb.PublishRequest{Topic: topic, Messages: []*pb.PubsubMessage{{Data: b}}})
				if err != nil {
					return err
				}
				if len(r.GetMessageIds()) != 1 || r.MessageIds[0] == "" {
					return errUnconfirmed
				}
				return nil
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			c, err := pubsub.NewSubscriptionAdminClient(ctx)
			if err != nil {
				return err
			}
			defer c.Close()
			current, err := c.GetSubscription(ctx, &pb.GetSubscriptionRequest{Subscription: sub})
			if err != nil {
				return err
			}
			// Native storage subscriptions can intentionally select GCS
			// attributes. Leave their filters and existing backlogs intact.
			if !pubsubPullCompatible(current, topic) {
				return errSettings
			}
			for ctx.Err() == nil {
				r, err := c.Pull(ctx, &pb.PullRequest{Subscription: sub, MaxMessages: 1})
				if err != nil {
					return err
				}
				for _, m := range r.GetReceivedMessages() {
					if m.GetAckId() == "" || m.GetMessage() == nil {
						return errMalformed
					}
					// Start with a full lease, including on a subscription whose
					// initial deadline is shorter than one HTTP attempt.
					ids := []string{m.AckId}
					renew := func(ctx context.Context) error {
						return c.ModifyAckDeadline(ctx, &pb.ModifyAckDeadlineRequest{Subscription: sub, AckIds: ids, AckDeadlineSeconds: 60})
					}
					if err := renew(ctx); err != nil {
						return err
					}
					if err := underLease(ctx, accept, pubsubBody(m.Message), 20*time.Second, renew); err != nil {
						return err
					}
					ack, done := context.WithTimeout(ctx, 10*time.Second)
					err = c.Acknowledge(ack, &pb.AcknowledgeRequest{Subscription: sub, AckIds: ids})
					done()
					if err != nil {
						return err
					}
				}
			}
			return ctx.Err()
		},
	}, nil
}
