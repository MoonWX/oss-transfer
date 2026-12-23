package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestManagedKafkaEOFWaitsForLeaveWithoutSettlingPendingMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		leaving, release := make(chan struct{}), make(chan struct{})
		old := drivers["kafka"]
		defer func() { drivers["kafka"] = old }()
		drivers["kafka"] = func(json.RawMessage, bool, bool) (driver, error) {
			return driver{consume: func(ctx context.Context, accept deliver) error {
				err := accept(ctx, []byte(`{"bucket":"source","keys":["unconfirmed"]}`))
				if !errors.Is(err, context.Canceled) {
					t.Errorf("consumer returned %v for an unsettled delivery", err)
				}
				close(leaving)
				<-release
				return err
			}}, nil
		}
		m := &managedQueue{ctx: ctx, messages: make(chan q.Message)}
		conn := q.Connection{Profile: q.Profile{ID: strings.Repeat("1", 32), Name: "test", Type: "kafka", Address: "127.0.0.1:9092", Plaintext: true}}
		r := q.Route{ID: strings.Repeat("2", 32), TaskID: 1, Bucket: "source", Binding: q.Binding{
			ConnectionID: conn.ID, Mode: q.Direct, Channel: "input", Group: "test", Format: "webhook",
		}}
		var result q.Result
		if err := m.Open(q.Launch{Version: q.Protocol, Connection: conn, Route: r}, &result); err != nil || !result.OK {
			t.Fatalf("open: %v, %+v", err, result)
		}
		msg := <-m.messages
		input := cancelOnEOF{controlPipe{Reader: strings.NewReader("")}, cancel}
		_, _ = input.Read(make([]byte, 1))
		<-leaving
		exited := make(chan struct{})
		go func() { m.waitForKafka(); close(exited) }()
		synctest.Wait()
		select {
		case <-exited:
			t.Error("returned before the consumer left the group")
		default:
		}
		close(release)
		synctest.Wait()
		select {
		case <-exited:
		default:
			t.Error("did not return when the consumer finished")
		}
		var ok bool
		if err := m.Settle(q.Receipt{Sequence: msg.Sequence, Success: true}, &ok); err != nil || ok {
			t.Fatalf("late receipt after cancellation: %v, %t", err, ok)
		}
	})
}

func TestManagedKafkaLeaveDoesNotWaitForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &managedQueue{kafkaDone: make(chan struct{})}
		before := time.Now()
		m.waitForKafka()
		if !time.Now().After(before) {
			t.Fatal("skipped the shutdown grace period")
		}
	})
}

func TestManagedDriverFieldsAndQuarantine(t *testing.T) {
	for _, k := range []string{"OSS_QUEUE_PASSWORD", "OSS_QUEUE_TOKEN", "OSS_QUEUE_AK", "OSS_QUEUE_SK", "OSS_QUEUE_BUS", "ALIBABA_CLOUD_ACCESS_KEY_ID", "ALIBABA_CLOUD_ACCESS_KEY_SECRET", "ALIBABA_CLOUD_SECURITY_TOKEN"} {
		t.Setenv(k, "")
	}
	id := strings.Repeat("c", 32)
	type example struct{ kind, address, channel, group, quarantine string }
	cases := []example{
		{"kafka", "mq.example:9093", "events", "", "broken"},
		{"rabbitmq", "amqps://mq.example:5671", "events", "", "broken"},
		{"redis", "rediss://mq.example:6380", "events", "", "broken"},
		{"rocketmq", "mq.example:8081", "Events", "group", "Broken"},
		{"jetstream", "tls://mq.example:4222", "EVENTS", "transfer", "jobs.invalid"},
		{"pulsar", "pulsar+ssl://mq.example:6651", "persistent://test/ns/events", "", "persistent://test/ns/broken"},
		{"amqp10", "amqps://mq.example:5671", "events", "", "broken"},
		{"sqs", "us-east-1", "https://sqs.us-east-1.amazonaws.com/000000000000/events", "", "https://sqs.us-east-1.amazonaws.com/000000000000/broken"},
		{"smq", "https://0000000000000000.mns.cn-hangzhou.aliyuncs.com", "Events", "", "Broken"},
		{"pubsub", "my-project", "events", "subscription", "broken"},
		{"servicebus", "", "events", "", "broken"},
	}
	if len(cases) != len(drivers) {
		t.Fatal("add a managed binding for the new driver")
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			c := q.Connection{Profile: q.Profile{Name: "test", ID: id, Type: tc.kind, Address: tc.address}}
			b := q.Binding{ConnectionID: id, Channel: tc.channel, Group: tc.group, Mode: q.Callback, Quarantine: tc.quarantine}
			switch tc.kind {
			case "kafka", "rabbitmq", "amqp10", "redis":
				c.Username = "user"
				c.Password = "password"
				if tc.kind == "kafka" {
					c.Auth = "scram-sha-256"
				}
				if tc.kind == "rabbitmq" {
					b.QueueType = "quorum"
				}
			case "jetstream", "pulsar":
				c.Token = "placeholder"
				if tc.kind == "jetstream" {
					b.Subject = "jobs.events"
				}
			case "rocketmq", "smq":
				c.AccessKey = "ak"
				c.SecretKey = "sk"
				c.Token = "session"
			case "servicebus":
				c.ConnectionString = "Endpoint=sb://unit.servicebus.windows.net/;SharedAccessKeyName=unit;SharedAccessKey=ZXhhbXBsZQ=="
			}
			for _, mode := range []string{q.Callback, q.Direct} {
				b.Mode = mode
				if mode == q.Direct {
					b.Format = "minio"
				}
				eff, err := b.Resolve(c, id)
				if err != nil {
					t.Fatal(err)
				}
				d, err := managedDriver(c, eff, false)
				if err != nil || d.name != tc.kind || d.consume == nil || d.publish == nil || d.identity == "" {
					t.Fatal("could not open driver", mode, err)
				}
				dlq, err := managedDriver(c, eff, true)
				if err != nil || d.identity == dlq.identity || dlq.publish == nil {
					t.Fatal("quarantine", mode, err)
				}
			}
		})
	}
}

func TestManagedDeliveryNeedsMatchingReceipt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := &managedQueue{ctx: ctx, messages: make(chan q.Message)}
	result := make(chan error, 1)
	go func() { result <- m.deliver(ctx, "", []byte("one")) }()
	first := <-m.messages
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, yes := range []bool{false, true} {
		go func() { result <- m.deliver(t.Context(), "", []byte("two")) }()
		second := <-m.messages
		var ok bool
		if err := m.Settle(q.Receipt{Sequence: first.Sequence, Success: true}, &ok); err != nil || ok {
			t.Fatal("stale receipt settled pending record", err)
		}
		if err := m.Settle(q.Receipt{Sequence: second.Sequence, Success: yes}, &ok); err != nil || !ok {
			t.Fatal("receipt rejected", err)
		}
		if err := <-result; yes && err != nil || !yes && !errors.Is(err, errDelivery) {
			t.Fatal(err)
		}
		ok = false
		if err := m.Settle(q.Receipt{Sequence: second.Sequence, Success: true}, &ok); err != nil || ok {
			t.Fatal("duplicate receipt accepted", err)
		}
	}
}
func TestManagedGapSharesReceiptFence(t *testing.T) {
	m := &managedQueue{ctx: t.Context(), messages: make(chan q.Message)}
	result := make(chan error, 1)
	late, cancel := context.WithCancel(t.Context())
	cancel()
	loss := q.QueueGap{Partition: 2, Offset: 12}
	for i := 0; i < 2; i++ {
		go func() { result <- m.transfer(t.Context(), q.Message{Gap: &loss}) }()
		next := <-m.messages
		if next.Sequence != uint64(i+1) || next.Gap == nil || *next.Gap != loss || len(next.Body) != 0 {
			t.Fatal(next)
		}
		// A concurrent handoff must not displace this gap or claim its reply.
		if err := m.deliver(late, "", []byte("later")); !errors.Is(err, errDelivery) {
			t.Fatal(err)
		}
		var ok bool
		if err := m.Settle(q.Receipt{Sequence: next.Sequence - 1, Success: true}, &ok); err != nil || ok {
			t.Fatal("stale reply", err)
		}
		if err := m.Settle(q.Receipt{Sequence: next.Sequence, Success: i == 1}, &ok); err != nil || !ok {
			t.Fatal(err)
		}
		if err := <-result; i == 0 && !errors.Is(err, errDelivery) || i == 1 && err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagedCallbackRouteCannotCrossSubscriptions(t *testing.T) {
	id := strings.Repeat("a", 32)
	m := &managedQueue{route: q.Route{ID: id, Bucket: "source", Binding: q.Binding{Mode: q.Callback}}}
	e := q.Envelope{RouteID: id, Bucket: "source", CallbackID: strings.Repeat("b", 32), Keys: []string{"one", "folder/two"}}
	raw, _ := json.Marshal(e)
	if body, callback, err := m.decode(raw); err != nil || len(body) == 0 || callback != e.CallbackID {
		t.Fatal(err, callback)
	}
	m.route.ID = strings.Repeat("c", 32)
	if body, callback, err := m.decode(raw); err != nil || len(body) != 0 || callback != "" {
		t.Fatal("foreign message forwarded", err)
	}
	if _, _, err := m.decode([]byte(`{"bucket":"source","keys":["one"]}`)); !errors.Is(err, errMalformed) {
		t.Fatal("unscoped input accepted", err)
	}
	m.route.ID = id
	e.Bucket = "wrong"
	raw, _ = json.Marshal(e)
	if _, _, err := m.decode(raw); !errors.Is(err, errMalformed) {
		t.Fatal("wrong bucket", err)
	}
	var result q.Result
	if err := m.Open(q.Launch{Version: q.Protocol + 1}, &result); err == nil || result.OK {
		t.Fatal("accepted incompatible protocol")
	}
}
