package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus"
	mns "github.com/aliyun/aliyun-mns-go-sdk"
	v2 "github.com/apache/rocketmq-clients/golang/v5/protocol/v2"
	"google.golang.org/grpc"
)

// The service must settle only the second delivery of this pair. The first
// simulates a process losing the HTTP result after a successful Master write.
func exerciseReplay(t *testing.T, d driver, body string, settled func() int) {
	t.Helper()
	ordinary := errors.New("end of test")
	failed := errors.New("unconfirmed")
	for _, ok := range []bool{false, true} {
		calls := 0
		err := d.consume(t.Context(), func(ctx context.Context, b []byte) error {
			calls++
			if calls > 1 {
				return ordinary
			}
			if string(b) != body || settled() != 0 {
				t.Error("payload changed or confirmed early")
			}
			if !ok {
				return failed
			}
			return nil
		})
		if !ok && (!errors.Is(err, failed) || settled() != 0 || calls != 1) {
			t.Fatalf("settlement on failure: %d %d %v", calls, settled(), err)
		}
		if ok && (!errors.Is(err, ordinary) || settled() != 1 || calls != 2) {
			t.Fatalf("settlement on success: %d %d %v", calls, settled(), err)
		}
	}
}

func TestSQSReceiptAndFIFODeduplication(t *testing.T) {
	var mu sync.Mutex
	var receipts int
	keys := map[string]bool{}
	const queue = "https://sqs.us-east-1.amazonaws.com/000000000000/events.fifo"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var obj map[string]any
		if json.NewDecoder(r.Body).Decode(&obj) != nil || obj["QueueUrl"] != queue || r.Header.Get("Authorization") == "" {
			t.Error("bad SQS request")
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		response := map[string]any{}
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.SendMessage":
			id, _ := obj["MessageDeduplicationId"].(string)
			if obj["MessageBody"] != hint || obj["MessageGroupId"] != "one" || id == "" || keys[id] {
				t.Error("duplicate FIFO id or bad body")
			}
			keys[id] = true
			response["MessageId"] = "m1"
		case "AmazonSQS.ReceiveMessage":
			if obj["VisibilityTimeout"] != float64(60) || obj["MaxNumberOfMessages"] != float64(1) {
				t.Error("bad visibility settings")
			}
			response["Messages"] = []map[string]any{{"MessageId": "m1", "ReceiptHandle": "opaque", "Body": hint}}
		case "AmazonSQS.DeleteMessage":
			if obj["ReceiptHandle"] != "opaque" {
				t.Error("wrong receipt handle")
			}
			receipts++
		default:
			t.Error("unexpected SQS operation")
			w.WriteHeader(400)
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer srv.Close()
	for k, v := range map[string]string{
		"AWS_ENDPOINT_URL_SQS": srv.URL, "AWS_ENDPOINT_URL": srv.URL,
		"AWS_EC2_METADATA_DISABLED": "true", "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS": "false",
		"AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_SESSION_TOKEN": "",
		"AWS_CONFIG_FILE": os.DevNull, "AWS_SHARED_CREDENTIALS_FILE": os.DevNull,
		"AWS_PROFILE": "", "AWS_DEFAULT_PROFILE": "", "AWS_MAX_ATTEMPTS": "1",
	} {
		t.Setenv(k, v)
	}
	d, err := sqsDriver([]byte(`{"type":"sqs","url":"`+queue+`","region":"us-east-1","messageGroup":"one"}`), true, true)
	if err != nil {
		t.Fatal(err)
	}
	p := newPublisher(d)
	defer p.close()
	for range 2 {
		if err := p.write(t.Context(), []byte(hint)); err != nil {
			t.Fatal(err)
		}
	}
	exerciseReplay(t, d, hint, func() int { mu.Lock(); defer mu.Unlock(); return receipts })
	mu.Lock()
	defer mu.Unlock()
	if len(keys) != 2 {
		t.Error("same-key overwrites deduplicated")
	}
}

type mnsStub struct {
	mns.AliMNSQueue
	body, receipt    string
	renewed, deleted int
}

func (s *mnsStub) SendMessage(m mns.MessageSendRequest) (mns.MessageSendResponse, error) {
	s.body = m.MessageBody
	return mns.MessageSendResponse{MessageId: "id"}, nil
}
func (s *mnsStub) ReceiveMessage(out chan mns.MessageReceiveResponse, fail chan error, wait ...int64) {
	s.receipt = "one"
	out <- mns.MessageReceiveResponse{MessageBody: s.body, ReceiptHandle: s.receipt}
}
func (s *mnsStub) ChangeMessageVisibility(old string, seconds int64) (mns.MessageVisibilityChangeResponse, error) {
	if old != s.receipt || seconds != 60 {
		return mns.MessageVisibilityChangeResponse{}, errUnconfirmed
	}
	s.renewed++
	s.receipt += "x"
	return mns.MessageVisibilityChangeResponse{ReceiptHandle: s.receipt}, nil
}
func (s *mnsStub) DeleteMessage(id string) error {
	if id != s.receipt {
		return errUnconfirmed
	}
	s.deleted++
	return nil
}
func TestSMQRotatingReceipts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &mnsStub{}
		d := smqQueue("unit", func() mns.AliMNSQueue { return q })
		p := newPublisher(d)
		defer p.close()
		if err := p.write(t.Context(), []byte(hint)); err != nil || q.body != base64.StdEncoding.EncodeToString([]byte(hint)) {
			t.Fatalf("body: %v", err)
		}
		exerciseReplay(t, d, hint, func() int { return q.deleted })
		q.body = hint
		done := errors.New("done")
		err := d.consume(t.Context(), func(ctx context.Context, b []byte) error {
			if q.deleted == 2 {
				return done
			}
			if string(b) != hint {
				t.Error("changed JSON")
			}
			time.Sleep(25 * time.Second)
			return nil
		})
		if !errors.Is(err, done) || q.renewed != 2 || q.deleted != 2 {
			t.Fatal(err, q.renewed, q.deleted)
		}
	})
}

type busStub struct {
	renewals, complete int
	message            *azservicebus.ReceivedMessage
}

func (q *busStub) ReceiveMessages(ctx context.Context, max int, opt *azservicebus.ReceiveMessagesOptions) ([]*azservicebus.ReceivedMessage, error) {
	if max != 1 {
		return nil, errUnconfirmed
	}
	end := time.Now().Add(time.Minute)
	q.message = &azservicebus.ReceivedMessage{Body: []byte(hint), LockedUntil: &end}
	return []*azservicebus.ReceivedMessage{q.message}, nil
}
func (q *busStub) RenewMessageLock(ctx context.Context, m *azservicebus.ReceivedMessage, _ *azservicebus.RenewMessageLockOptions) error {
	if m != q.message {
		return errUnconfirmed
	}
	q.renewals++
	return nil
}
func (q *busStub) CompleteMessage(ctx context.Context, m *azservicebus.ReceivedMessage, _ *azservicebus.CompleteMessageOptions) error {
	if m != q.message {
		return errUnconfirmed
	}
	q.complete++
	return nil
}
func TestServiceBusLockBeforeCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &busStub{}
		d := driver{consume: func(ctx context.Context, accept deliver) error { return consumeBus(ctx, q, accept) }}
		exerciseReplay(t, d, hint, func() int { return q.complete })
		done := errors.New("done")
		err := d.consume(t.Context(), func(ctx context.Context, _ []byte) error {
			if q.complete == 2 {
				return done
			}
			time.Sleep(65 * time.Second)
			return nil
		})
		if !errors.Is(err, done) || q.renewals != 3 || q.complete != 2 {
			t.Fatal(err, q.renewals, q.complete)
		}
	})
}

func TestRocketRejectsPartialNegativeOrMissingAck(t *testing.T) {
	ok := &v2.Status{Code: v2.Code_OK}
	good := &v2.AckMessageResultEntry{Status: ok}
	invoke := func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error { return nil }
	for i, ack := range []*v2.AckMessageResponse{
		{}, {Status: ok}, {Entries: []*v2.AckMessageResultEntry{good}},
		{Status: ok, Entries: []*v2.AckMessageResultEntry{nil}},
		{Status: ok, Entries: []*v2.AckMessageResultEntry{good, good}},
		{Status: ok, Entries: []*v2.AckMessageResultEntry{{Status: &v2.Status{Code: v2.Code_MESSAGE_NOT_FOUND}}}},
		{Status: ok, Entries: []*v2.AckMessageResultEntry{good}},
	} {
		err := checkRocketAck(t.Context(), "", nil, ack, nil, invoke)
		if (err == nil) != (i == 6) {
			t.Errorf("case %d: %v", i, err)
		}
	}
	for _, addr := range []string{"mq.example.com:1234", "192.0.2.4:88", strings.Repeat("x", 4)} {
		if _, err := localDial(t.Context(), addr); !errors.Is(err, errSettings) {
			t.Error("accepted nonlocal peer")
		}
	}
}
