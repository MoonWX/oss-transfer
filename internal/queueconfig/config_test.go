package queueconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestQueueProfilesArePrivateAndDurable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	if err := db.ClaimRole("master"); err != nil {
		t.Fatal(err)
	}
	c := Connection{Profile: Profile{Name: "test-profile", Type: "kafka", Address: "test.example:9093", Auth: "scram-sha-512", Username: "user"}, Password: "saved-password-test-opaque"}
	saved, err := Save(db, c)
	if err != nil || !ValidID(saved.ID) {
		t.Fatal(saved, err)
	}
	if again, e := Save(db, c); e != nil || again != saved {
		t.Fatal("non-idempotent save", e)
	}
	dup := c
	dup.Password = "another"
	if _, e := Save(db, dup); !errors.Is(e, ErrName) {
		t.Fatal("name rebound", e)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte(c.Password)) || bytes.Contains(raw, []byte(c.Name)) {
		t.Fatal("connection stored without encryption", err)
	}
	db, err = state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := Profiles(db)
	if err != nil || len(profiles) != 1 || profiles[0] != saved {
		t.Fatal(profiles, err)
	}
	b, err := json.Marshal(profiles)
	if err != nil || bytes.Contains(b, []byte("password")) {
		t.Fatal("secret in response", err)
	}
	c.ID = saved.ID
	if got, err := Lookup(db, c.ID); err != nil || got != c {
		t.Fatal("reopen encrypted connection", err)
	}
	if err := Delete(db, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(db, c.ID); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
}

func TestQueueCompetingConsumersAreReservedAtomically(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ClaimRole("master"); err != nil {
		t.Fatal(err)
	}
	a, e := Save(db, Connection{Profile: Profile{Type: "kafka", Name: "a", Address: "a:9093,b:9093"}})
	if e != nil {
		t.Fatal(e)
	}
	b, e := Save(db, Connection{Profile: Profile{Type: "kafka", Name: "b", Address: "B:9093,c:9093"}})
	if e != nil {
		t.Fatal(e)
	}
	in := Binding{ConnectionID: a.ID, Channel: "events", Mode: Direct, Format: "minio", Group: "shared", Quarantine: "bad"}
	add := func(id int64, tag string, binding Binding) error {
		return db.Update(func(tx *state.Tx) error {
			return Register(tx, Route{TaskID: id, Bucket: "source", ID: strings.Repeat(tag, 32), Binding: binding})
		})
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i, profile := range []Profile{a, b} {
		wg.Go(func() {
			chosen := in
			chosen.ConnectionID = profile.ID
			results <- add(int64(i+1), string(rune('a'+i)), chosen)
		})
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrInUse) {
			t.Fatal(err)
		}
	}
	registered, err := Routes(db)
	if ok != 1 || err != nil || len(registered) != 1 {
		t.Fatal(registered, ok, err)
	}
	r := registered[0]
	if err := Delete(db, r.Binding.ConnectionID); !errors.Is(err, ErrInUse) {
		t.Fatal(err)
	}
	in.Channel = "more"
	if err := add(3, "c", in); !errors.Is(err, ErrInUse) {
		t.Fatal("consumer group shared across topics", err)
	}
	in.Group = ""
	in.Channel = "bad"
	in.Quarantine = ""
	if e := add(3, "c", in); !errors.Is(e, ErrInUse) {
		t.Fatal("quarantine fed the next subscription", e)
	}
	in.Channel = "events"
	in.Format = ""
	in.Mode = Callback
	if e := add(3, "c", in); !errors.Is(e, ErrInUse) {
		t.Fatal("mixed native and callback topics", e)
	}
	in.Mode = Direct
	in.Format = "minio"
	if e := add(3, "c", in); e != nil {
		t.Fatal(e)
	}
	registered, err = Routes(db)
	if err != nil || len(registered) != 2 || registered[1].Binding.Group != "oss-transfer-"+strings.Repeat("c", 32) {
		t.Fatal(registered, err)
	}
}

func TestQueueAddressesAndSubscriptions(t *testing.T) {
	id := strings.Repeat("e", 32)
	for _, p := range []Profile{
		{Type: "redis", Address: "redis://external.example:6379"},
		{Type: "redis", Address: "rediss://user:password@private.example:6379"},
		{Type: "jetstream", Address: "tls://broker:4222?token=value"},
		{Type: "kafka", Address: "127.0.0.1:9092,external:9092", Plaintext: true},
		{Type: "kafka", Address: "host:9093", Auth: "plaintext"},
		{Type: "kafka", Address: "host:9093", SessionSeconds: 301},
		{Type: "sqs", Address: "https://endpoint.example"},
		{Type: "redis", Address: "rediss://user.example:70000"},
		{Type: "unknown", Address: "unknown"},
	} {
		p.Name = "test"
		if (Connection{Profile: p}).Validate() == nil {
			t.Error("accepted invalid", p.Type)
		}
	}
	c := Connection{Profile: Profile{ID: id, Name: "events", Type: "redis", Address: "rediss://example.org:6380"}}
	in := Binding{ConnectionID: id, Mode: Direct, Channel: "tasks", Format: "s3"}
	r, err := in.Resolve(c, id)
	if err != nil || r.Consumer == "" || r.Group == "" {
		t.Fatal(r, err)
	}
	for _, mutate := range []func(*Binding){
		func(b *Binding) { b.Mode = "other" }, func(b *Binding) { b.Quarantine = b.Channel }, func(b *Binding) { b.Subject = "other" }, func(b *Binding) { b.Group = "a?token=private" },
		func(b *Binding) { b.Format = "jdcloud" }, func(b *Binding) { b.Mode = Callback }, func(b *Binding) { b.RuleID = "test" }, func(b *Binding) { b.Format = "unknown" },
	} {
		bad := in
		mutate(&bad)
		if _, err := bad.Resolve(c, id); err == nil {
			t.Fatal("accepted invalid subscription", bad)
		}
	}
}
