package main

import (
	"context"
	"net"
	"sync"
	"testing"

	pb "cloud.google.com/go/pubsub/v2/apiv1/pubsubpb"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

const testTopic = "projects/isolated/topics/write"
const testSubscription = "projects/isolated/subscriptions/read"

type pubsubLab struct {
	pb.UnimplementedPublisherServer
	pb.UnimplementedSubscriberServer
	t                           *testing.T
	mu                          sync.Mutex
	accepted, published, leases int
	wrongTopic                  bool
}

func (s *pubsubLab) GetSubscription(ctx context.Context, in *pb.GetSubscriptionRequest) (*pb.Subscription, error) {
	if in.GetSubscription() != testSubscription {
		s.t.Error("wrong subscription")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wrongTopic {
		return &pb.Subscription{Topic: "projects/isolated/topics/mismatch"}, nil
	}
	return &pb.Subscription{Name: testSubscription, Topic: testTopic}, nil
}
func (s *pubsubLab) Publish(ctx context.Context, in *pb.PublishRequest) (*pb.PublishResponse, error) {
	if in.GetTopic() != testTopic || len(in.Messages) != 1 || string(in.Messages[0].Data) != hint {
		s.t.Error("wrong publish target or body")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published++
	return &pb.PublishResponse{MessageIds: []string{"record"}}, nil
}
func (s *pubsubLab) Pull(ctx context.Context, in *pb.PullRequest) (*pb.PullResponse, error) {
	if in.GetSubscription() != testSubscription || in.MaxMessages != 1 {
		s.t.Error("unexpected pull")
	}
	return &pb.PullResponse{ReceivedMessages: []*pb.ReceivedMessage{{AckId: "receipt", Message: &pb.PubsubMessage{Data: []byte(hint)}}}}, nil
}
func (s *pubsubLab) ModifyAckDeadline(ctx context.Context, in *pb.ModifyAckDeadlineRequest) (*emptypb.Empty, error) {
	if in.Subscription != testSubscription || in.AckDeadlineSeconds != 60 || len(in.AckIds) != 1 || in.AckIds[0] != "receipt" {
		s.t.Error("missing lease")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leases++
	return &emptypb.Empty{}, nil
}
func (s *pubsubLab) Acknowledge(ctx context.Context, in *pb.AcknowledgeRequest) (*emptypb.Empty, error) {
	if in.Subscription != testSubscription || len(in.AckIds) != 1 || in.AckIds[0] != "receipt" {
		s.t.Error("wrong receipt")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accepted++
	return &emptypb.Empty{}, nil
}

func TestPubSubPullUsesSubscriptionAndExplicitAck(t *testing.T) {
	socket, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PUBSUB_EMULATOR_HOST", socket.Addr().String())
	lab := &pubsubLab{t: t}
	server := grpc.NewServer()
	pb.RegisterPublisherServer(server, lab)
	pb.RegisterSubscriberServer(server, lab)
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(socket) }()
	defer func() { server.Stop(); <-done }()
	d, err := pubsubDriver([]byte(`{"type":"pubsub","project":"isolated","topic":"write","subscription":"read"}`), true, true)
	if err != nil {
		t.Fatal(err)
	}
	p := newPublisher(d)
	defer p.close()
	if err := p.write(t.Context(), []byte(hint)); err != nil {
		t.Fatal(err)
	}
	exerciseReplay(t, d, hint, func() int { lab.mu.Lock(); defer lab.mu.Unlock(); return lab.accepted })
	lab.mu.Lock()
	if lab.published != 1 || lab.leases != 3 || lab.accepted != 1 {
		t.Error("unexpected lease, send or acknowledgement count")
	}
	lab.wrongTopic = true
	lab.mu.Unlock()
	if err := d.consume(t.Context(), func(context.Context, []byte) error { t.Fatal("consumed wrong topic"); return nil }); err != errSettings {
		t.Error(err)
	}
}

func TestPubSubStorageAttributesPreserveLiteralKey(t *testing.T) {
	msg := &pb.PubsubMessage{
		Data:       []byte("not a push body"),
		Attributes: map[string]string{"eventType": "OBJECT_FINALIZE", "bucketId": "photos", "objectId": "目录/a +%2F&b"},
	}
	body, err := normalize("gcs", "", "photos", pubsubBody(msg))
	if err != nil || string(body) != hint {
		t.Fatal(string(body), err)
	}
	msg.Attributes["eventType"] = "OBJECT_DELETE"
	body, err = normalize("gcs", "", "photos", pubsubBody(msg))
	if err != nil || len(body) != 0 {
		t.Fatal("propagated deletion", err)
	}
}
