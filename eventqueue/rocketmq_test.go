package main

import (
	"context"
	"errors"
	"testing"

	v2 "github.com/apache/rocketmq-clients/golang/v5/protocol/v2"
	"google.golang.org/grpc"
)

func TestRocketRejectsNegativeSendEntryBeforeReceiptConversion(t *testing.T) {
	ok := &v2.Status{Code: v2.Code_OK}
	invoke := func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error { return nil }
	good := &v2.SendResultEntry{MessageId: "id", Status: ok}
	for _, tc := range []struct {
		entries []*v2.SendResultEntry
		accept  bool
	}{
		{nil, false},
		{[]*v2.SendResultEntry{nil}, false},
		{[]*v2.SendResultEntry{good, good}, false},
		{[]*v2.SendResultEntry{{Status: ok}}, false},
		{[]*v2.SendResultEntry{{MessageId: "id", Status: &v2.Status{Code: v2.Code_INTERNAL_ERROR}}}, false},
		{[]*v2.SendResultEntry{{MessageId: "id", Status: &v2.Status{}}}, false},
		{[]*v2.SendResultEntry{{MessageId: "id"}}, true},
		{[]*v2.SendResultEntry{good}, true},
	} {
		reply := &v2.SendMessageResponse{Status: ok, Entries: tc.entries}
		err := checkRocketAck(t.Context(), "", nil, reply, nil, invoke)
		if (err == nil) != tc.accept || err != nil && !errors.Is(err, errUnconfirmed) {
			t.Errorf("entries %v: %v", tc.entries, err)
		}
	}
	// SendMessage handles throttling separately; do not mask that response.
	throttled := &v2.SendMessageResponse{Status: &v2.Status{Code: v2.Code_TOO_MANY_REQUESTS}}
	if err := checkRocketAck(t.Context(), "", nil, throttled, nil, invoke); err != nil {
		t.Fatal(err)
	}
}
