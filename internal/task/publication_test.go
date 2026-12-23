package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/eventoutbox"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestPublicationJournalScopeRotationRestartAndPurge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	spec := externalSpec(t, db, q.Callback)
	d, target := newTestDraft(t, r, objectevent.Webhook, strings.Repeat("a", 43))
	p, _, err := r.CreateConfigured(spec, "first", CreateOptions{CallbackDraftID: d.Callback.ID})
	if err != nil {
		t.Fatal(err)
	}
	j := r.Publications(p.ID, p.Sync.QueueID)
	if _, _, err := r.EnqueueSourceCallback(target, []Notification{notify("media/good"), {Bucket: "wrong", Key: "media/hack"}}); err == nil {
		t.Fatal("wrong bucket")
	}
	if st, err := j.Stats(); err != nil || st.Pending != 0 {
		t.Fatal(st, err)
	}
	good := "media/中&+%2F"
	var receipt *Publication
	_, _, err = r.EnqueueSourceCallback(target, []Notification{notify(good), notify("media/not.tmp"), notify("outside"), notify(good)})
	if !errors.As(err, &receipt) || receipt.Ticket != 1 {
		t.Fatal(receipt, err)
	}
	if _, err := r.ReplaceProviderCallback(p.ID, d.Callback.ID, target.Provider, "", strings.Repeat("b", 43)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.EnqueueSourceCallback(target, []Notification{notify("media/invalid")}); err == nil {
		t.Fatal("retired token admitted")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	j = r.Publications(p.ID, p.Sync.QueueID)
	if st, err := j.Stats(); err != nil || st.Pending != 1 {
		t.Fatal(st, err)
	}
	if _, err := r.Publications(p.ID, "wrong").Stats(); err == nil {
		t.Fatal("wrong group")
	}
	publisher := func(_ context.Context, bodies [][]byte) error {
		var msg q.Envelope
		if len(bodies) != 1 || json.Unmarshal(bodies[0], &msg) != nil || !slices.Equal(msg.Keys, []string{good, good}) ||
			msg.Bucket != p.Spec.Source.Bucket || msg.RouteID != p.Sync.QueueID || msg.CallbackID != target.DraftID ||
			bytes.Contains(bodies[0], []byte(target.Token)) {
			return ErrInvalidEvent
		}
		_, err := r.EnqueueDelivery(p.ID, msg.RouteID, msg.CallbackID, []Notification{notify(good)})
		return err
	}
	pump := eventoutbox.New(j, 1, publisher)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); pump.Run(ctx) }()
	err = pump.Wait(ctx, receipt.Ticket)
	cancel()
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if st, err := j.Stats(); err != nil || st.Pending != 0 {
		t.Fatal(st, err)
	}
	got, err := r.Get(p.ID)
	if err != nil || got.Sync.Pending != 1 || got.Sync.Callback.Accepted != 0 {
		t.Fatal(got.Sync, err)
	}
	target = CallbackTarget{TaskID: p.ID, Token: strings.Repeat("b", 43), Provider: objectevent.Webhook}
	_, _, err = r.EnqueueSourceCallback(target, []Notification{notify("media/recycle")})
	if !errors.As(err, &receipt) {
		t.Fatal(err)
	}
	recycleQueueTask(t, r, p)
	if _, err := j.Stats(); !errors.Is(err, ErrState) {
		t.Fatal("recycled task active", err)
	}
	if _, err := r.Recycle(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if st, err := j.Stats(); err != nil || st.Pending != 1 {
		t.Fatal(st, err)
	}
	if _, err := r.Recycle(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Purge(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		return tx.Scan(eventoutbox.Bucket, key(p.ID)+"/", "", 1, func(string, json.RawMessage) error { return errors.New("orphan publication") })
	}); err != nil {
		t.Fatal(err)
	}
}
