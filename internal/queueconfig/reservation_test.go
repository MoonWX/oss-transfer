package queueconfig

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestQueueRecycledRoutesDoNotConsumeWorkerSlots(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ClaimRole("master"); err != nil {
		t.Fatal(err)
	}
	profile, err := Save(db, Connection{Profile: Profile{Name: "test", Type: "kafka", Address: "test.example:9093"}})
	if err != nil {
		t.Fatal(err)
	}
	route := func(id int64) Route {
		return Route{ID: fmt.Sprintf("%032x", id), TaskID: id, Bucket: "photos",
			Binding: Binding{Mode: Callback, Channel: "photos", ConnectionID: profile.ID}}
	}
	if err := db.Update(func(tx *state.Tx) error {
		// One topic can have many independent, automatically named groups.
		for i := int64(1); i <= maxSubscriptions+2; i++ {
			if err := Recycle(tx, route(i)); err != nil {
				return err
			}
		}
		return Register(tx, route(100))
	}); err != nil {
		t.Fatal(err)
	}
	if live, err := Routes(db); err != nil || len(live) != 1 || live[0].TaskID != 100 {
		t.Fatal(live, err)
	}
	if err := db.View(func(tx *state.Tx) error {
		for i := int64(1); i <= maxSubscriptions+2; i++ {
			other := route(101)
			other.Binding.Group = "oss-transfer-" + route(i).ID
			if _, err := Check(tx, other); !errors.Is(err, ErrInUse) {
				return fmt.Errorf("missed group reservation for %d: %v", i, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestQueueBrokerAliasesAndRedisFields(t *testing.T) {
	for _, tc := range []struct {
		kind, a, b string
		same       bool
	}{
		{"rabbitmq", "amqps://host", "amqps://HOST:5671/", true},
		{"rabbitmq", "amqps://host/v1", "amqps://host:5671/v2", false},
		{"amqp10", "amqp://127.0.0.1", "amqp://127.0.0.1:5672", true},
		{"jetstream", "tls://host", "tls://host:4222", true},
		{"jetstream", "tls://host", "tls://host:4242", false},
		{"redis", "rediss://host.:6379", "rediss://host:6379", true},
		{"kafka", "host.:9092,other:9092", "HOST:09092", true},
		{"kafka", "host:9092", "host:9093", false},
		{"rocketmq", "[2001:db8::1]:8081", "[2001:0db8::1]:8081", true},
	} {
		left := Connection{Profile: Profile{Type: tc.kind, Address: tc.a}}
		right := Connection{Profile: Profile{Type: tc.kind, Address: tc.b}}
		if left.sameBroker(right) != tc.same || right.sameBroker(left) != tc.same {
			t.Error(tc)
		}
	}
	a := Binding{Mode: Callback, Channel: "photos", Group: "first"}
	b := Binding{Mode: Callback, Channel: "photos", Group: "second", Field: "body"}
	if conflict("redis", a, b) {
		t.Fatal("default field collided with explicit body")
	}
	b.Field = "message"
	if !conflict("redis", a, b) || !conflict("redis", b, a) {
		t.Fatal("incompatible Redis entries can block each other's consumer group")
	}
}
