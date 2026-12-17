package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"os"
	"time"

	pubsub "cloud.google.com/go/pubsub/v2/apiv1"
	pb "cloud.google.com/go/pubsub/v2/apiv1/pubsubpb"
	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus/admin"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	mns "github.com/aliyun/aliyun-mns-go-sdk"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"google.golang.org/api/iterator"
)

// Never create a topic, publish test data, join a live group or acknowledge a
// message during a connection check. Where authentication requires a resource
// name, report transport-only verification instead of inventing a topic.
func probeConnection(parent context.Context, c q.Connection) (bool, error) {
	if c.Validate() != nil {
		return false, errSettings
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	switch c.Type {
	case "kafka", "redis", "rabbitmq", "amqp10", "jetstream":
		d, err := managedDriver(c, q.Binding{Channel: "probe", Group: "probe", Consumer: "probe", Subject: "probe", Mode: q.Direct}, false)
		if err != nil || d.probe == nil {
			return false, errSettings
		}
		return false, d.probe(ctx)
	case "pulsar", "rocketmq":
		addr := c.Address
		plain := false
		if c.Type == "pulsar" {
			u, _ := url.Parse(c.Address)
			addr = u.Host
			plain = u.Scheme == "pulsar"
		} else {
			plain = os.Getenv("rocketmq.client.enableSsl") == "false"
		}
		return true, probeTransport(ctx, addr, plain)
	case "smq":
		client := mns.NewAliMNSClientWithConfig(mns.AliMNSClientConfig{EndPoint: c.Address, AccessKeyId: c.AccessKey, AccessKeySecret: c.SecretKey, Token: c.Token, TimeoutSecond: 8})
		_, err := mns.NewMNSQueueManager(client).ListQueue("", 1, "")
		return false, err
	case "sqs":
		cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(c.Address))
		if err != nil {
			return false, err
		}
		n := int32(1)
		_, err = sqs.NewFromConfig(cfg).ListQueues(ctx, &sqs.ListQueuesInput{MaxResults: &n})
		return false, err
	case "pubsub":
		client, err := pubsub.NewTopicAdminClient(ctx)
		if err != nil {
			return false, err
		}
		defer client.Close()
		_, err = client.ListTopics(ctx, &pb.ListTopicsRequest{Project: "projects/" + c.Address, PageSize: 1}).Next()
		if errors.Is(err, iterator.Done) {
			err = nil
		}
		return false, err
	case "servicebus":
		client, err := admin.NewClientFromConnectionString(c.ConnectionString, nil)
		if err != nil {
			return false, err
		}
		_, entity, _ := c.ServiceBus()
		if entity != "" {
			_, err = client.GetQueueRuntimeProperties(ctx, entity, nil)
		} else {
			_, err = client.GetNamespaceProperties(ctx, nil)
		}
		return false, err
	}
	return false, errSettings
}

func probeTransport(ctx context.Context, addr string, plain bool) error {
	var conn net.Conn
	var err error
	if plain {
		conn, err = localDial(ctx, addr)
	} else {
		conn, err = (&tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	return conn.Close()
}
