package queueconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/MoonWX/oss-transfer/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiverRegistrationProtectsQueueAndCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, e := state.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { db.Close() }()
	if e = db.ClaimRole("master"); e != nil {
		t.Fatal(e)
	}
	saved, e := Save(db, Connection{Profile: Profile{Type: "kafka", Name: "cluster", Address: "kafka.example:9093"}})
	if e != nil {
		t.Fatal(e)
	}
	g := ReceiverGroup{Name: "photos", Alias: "source", Bucket: "images", Prefix: "user/", PublicURL: "https://events.example.org/", Provider: "jdcloud", Replicas: []string{"a", "b"}, Queue: Binding{ConnectionID: saved.ID, Channel: "put", Quarantine: "bad"}}
	for _, bad := range []string{"https://user:pass@events.example", "https://example.com/path", "http://private.test", "http://127.0.0.1:0", "https://foo?x=1", "https://foo/#x", "ftp://127.0.0.1", "//host", "https://host:65536"} {
		in := g
		in.PublicURL = bad
		if _, _, err := RegisterReceiver(db, in); !errors.Is(err, ErrReceiver) {
			t.Errorf("allowed %s: %v", bad, err)
		}
	}
	bad := g
	bad.Replicas = []string{"A", "a"}
	if _, _, err := RegisterReceiver(db, bad); !errors.Is(err, ErrReceiver) {
		t.Fatal("ambiguous identities", err)
	}
	group, keys, e := RegisterReceiver(db, g)
	if e != nil || !ValidID(group.ID) || group.Queue.ReceiverID != group.ID || group.Queue.Mode != Receiver || group.PublicURL != "https://events.example.org" || len(keys) != 2 || len(keys["a"]) != 43 || keys["a"] == keys["b"] {
		t.Fatal("bad registration", e)
	}
	if _, _, e = RegisterReceiver(db, g); !errors.Is(e, ErrName) {
		t.Fatal("duplicate group", e)
	}
	if _, e = AuthenticateReplica(db, group.ID, "a", keys["b"]); !errors.Is(e, ErrReceiver) {
		t.Fatal("replica crossover")
	}
	if _, e = AuthenticateReplica(db, group.ID, "a", keys["a"]); e != nil {
		t.Fatal(e)
	}
	if e = Delete(db, saved.ID); !errors.Is(e, ErrInUse) {
		t.Fatal("removed a bound connection", e)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	data, e := os.ReadFile(path)
	if e != nil || bytes.Contains(data, []byte(keys["a"])) || bytes.Contains(data, []byte(group.PublicURL)) {
		t.Fatal("unencrypted state", e)
	}
	db, e = state.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	groups, e := ReceiverGroups(db)
	if e != nil || len(groups) != 1 || groups[0].ID != group.ID {
		t.Fatal("missing receiver", e)
	}
	raw, _ := json.Marshal(groups)
	if bytes.Contains(raw, []byte(keys["b"])) || bytes.Contains(raw, []byte("hashes")) {
		t.Fatal("leaked replica credentials")
	}
	if _, e = AuthenticateReplica(db, group.ID, "b", keys["b"]); e != nil {
		t.Fatal("not durable", e)
	}
	route := Route{ID: strings.Repeat("1", 32), TaskID: 1, Binding: group.Queue, Bucket: g.Bucket}
	register := func(r Route) error { return db.Update(func(tx *state.Tx) error { return Register(tx, r) }) }
	for _, topic := range []string{"put", "bad"} {
		other := route
		other.Binding = Binding{Mode: Direct, ConnectionID: saved.ID, Format: "minio", Channel: topic}
		if e = register(other); !errors.Is(e, ErrInUse) {
			t.Fatal("conflicting consumer before first task", topic, e)
		}
		collision := g
		collision.Name = "another"
		collision.PublicURL = "https://other.example.org"
		collision.Queue.Channel = topic
		collision.Queue.Quarantine = ""
		if _, _, e = RegisterReceiver(db, collision); !errors.Is(e, ErrInUse) {
			t.Fatal("conflicting receiver", e)
		}
	}
	tampered := route
	tampered.Binding.Channel = "other"
	if e = register(tampered); !errors.Is(e, ErrBinding) {
		t.Fatal("accepted override", e)
	}
	if e = register(route); e != nil {
		t.Fatal(e)
	}
	route.TaskID = 2
	route.ID = strings.Repeat("2", 32)
	if e = register(route); e != nil {
		t.Fatal("independent consumer group", e)
	}
	if e = db.Update(func(tx *state.Tx) error { return DeleteReceiver(tx, group.ID) }); !errors.Is(e, ErrInUse) {
		t.Fatal("deleted group with task", e)
	}
	if e = db.Update(func(tx *state.Tx) error {
		if e := Remove(tx, 1); e != nil {
			return e
		}
		if e := Remove(tx, 2); e != nil {
			return e
		}
		return DeleteReceiver(tx, group.ID)
	}); e != nil {
		t.Fatal(e)
	}
	if _, e = AuthenticateReplica(db, group.ID, "a", keys["a"]); !errors.Is(e, ErrReceiver) {
		t.Fatal("stale replica")
	}
	route.Binding = Binding{Mode: Direct, ConnectionID: saved.ID, Format: "minio", Channel: "bad"}
	if e = register(route); e != nil {
		t.Fatal(e)
	}
	if _, _, e = RegisterReceiver(db, g); !errors.Is(e, ErrInUse) {
		t.Fatal("registration hijacked existing route", e)
	}
}

func TestReceiverBrokerKey(t *testing.T) {
	profile := Connection{Profile: Profile{Type: "kafka", Address: "one:9092, TWO:9092"}}
	a := profile.BrokerKey()
	profile.Address = "two:9092,one:9092"
	profile.Password = "rotated"
	if a == "" || a != profile.BrokerKey() {
		t.Fatal("order or password should not affect cluster identity")
	}
	profile.Address = "two:9092"
	if profile.BrokerKey() == a {
		t.Fatal("ignored broker configuration")
	}
	profile = Connection{Profile: Profile{Type: "servicebus"}, ConnectionString: "Endpoint=sb://bus.example.org/;SharedAccessKeyName=reader;SharedAccessKey=private"}
	b := profile.BrokerKey()
	profile.ConnectionString = "Endpoint=sb://bus.example.org/;SharedAccessKeyName=writer;SharedAccessKey=other"
	if b == "" || b != profile.BrokerKey() {
		t.Fatal("expected namespace match")
	}
}
