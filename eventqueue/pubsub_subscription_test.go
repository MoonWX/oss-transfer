package main

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"

	pb "cloud.google.com/go/pubsub/v2/apiv1/pubsubpb"
	"google.golang.org/grpc"
)

func TestPubSubPullSubscriptionType(t *testing.T) {
	for _, sub := range []*pb.Subscription{
		nil,
		{Topic: testTopic, Detached: true},
		{Topic: testTopic, State: pb.Subscription_RESOURCE_ERROR},
		{Topic: testTopic, PushConfig: &pb.PushConfig{PushEndpoint: "https://example.invalid"}},
		{Topic: testTopic, CloudStorageConfig: &pb.CloudStorageConfig{}},
		{Topic: testTopic, BigqueryConfig: &pb.BigQueryConfig{}},
		{Topic: testTopic, BigtableConfig: &pb.BigtableConfig{}},
	} {
		if pubsubPullCompatible(sub, testTopic) {
			t.Error("accepted non-pull or detached subscription", sub)
		}
	}
}

type filteredPubsubLab struct {
	*pubsubLab
	checks atomic.Int32
}

func (s *filteredPubsubLab) GetSubscription(ctx context.Context, req *pb.GetSubscriptionRequest) (*pb.Subscription, error) {
	s.checks.Add(1)
	sub, err := s.pubsubLab.GetSubscription(ctx, req)
	sub.Filter = "attributes.eventType = \"OBJECT_FINALIZE\""
	return sub, err
}

func TestPubSubRefusesFilteredCallbackWithoutBlockingNativeDelivery(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PUBSUB_EMULATOR_HOST", l.Addr().String())
	lab := &filteredPubsubLab{pubsubLab: &pubsubLab{t: t}}
	server := grpc.NewServer()
	pb.RegisterPublisherServer(server, lab)
	pb.RegisterSubscriberServer(server, lab)
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(l) }()
	defer func() { server.Stop(); <-done }()
	open := func(read, write bool) driver {
		t.Helper()
		d, err := pubsubDriver([]byte(`{"type":"pubsub","project":"isolated","topic":"write","subscription":"read"}`), read, write)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ctx := t.Context()
	p := newPublisher(open(true, true))
	defer p.close()
	if err := p.write(ctx, []byte(hint)); !errors.Is(err, errSettings) {
		t.Fatal("callback could have been silently filtered", err)
	}
	lab.mu.Lock()
	if lab.published != 0 {
		t.Error("published to an incompatible subscription")
	}
	lab.mu.Unlock()
	// Native GCS delivery may intentionally use attributes. A publish-only
	// quarantine destination does not need access to the source subscription.
	exerciseReplay(t, open(true, false), hint, func() int { lab.mu.Lock(); defer lab.mu.Unlock(); return lab.accepted })
	before := lab.checks.Load()
	q := newPublisher(open(false, true))
	defer q.close()
	if err := q.write(ctx, []byte(hint)); err != nil || lab.checks.Load() != before {
		t.Fatal("publish-only path checked a subscription", err)
	}
}
