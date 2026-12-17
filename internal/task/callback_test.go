package task

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestCallbackRotationDurabilityAndRecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	p, _, err := r.Create(syncTestSpec(), "jd")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 43)
	next := strings.Repeat("b", 43)
	if _, err := r.ReplaceCallback(p.ID, "", "bad/rule", token); !errors.Is(err, ErrInvalidEvent) {
		t.Fatal(err)
	}
	b, err := r.ReplaceCallback(p.ID, "", "rule1", token)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	if _, err := r.ReplaceCallback(p.ID, "", "rule2", next); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	if err = r.ConfirmCallback(p.ID, token); err != nil {
		t.Fatal(err)
	}
	if _, err = r.EnqueueCallback(p.ID, token, "rule1", []Notification{notify("media/a"), {Bucket: "wrong", Key: "media/b"}}); !errors.Is(err, ErrEventBucket) {
		t.Fatal(err)
	}
	if _, err = r.EnqueueCallback(p.ID, token, "rule2", []Notification{notify("media/a")}); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Pending != 0 || p.Sync.Callback.ConfirmedAt.IsZero() {
		t.Fatal(p.Sync, err)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), token) || strings.Contains(string(raw), callbackDigest(token)) {
		t.Fatal("callback authorization exposed in parent")
	}
	receipt, err := r.EnqueueCallback(p.ID, token, "rule1", []Notification{notify("media/a"), notify("media/a"), notify("media/a.tmp"), notify("other/b")})
	if err != nil || receipt != (EventReceipt{Accepted: 2, Coalesced: 1, Ignored: 2, Pending: 1}) {
		t.Fatal(receipt, err)
	}
	if _, err := r.ReplaceCallback(p.ID, b.ID, "rule2", next); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReplaceCallback(p.ID, b.ID, "", ""); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := r.ConfirmCallback(p.ID, token); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if _, err := r.EnqueueCallback(p.ID, token, "rule2", []Notification{notify("media/a")}); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if _, err := r.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Stopped(p.ID, p.Generation); err != nil {
		t.Fatal(err)
	}
	if receipt, err := r.EnqueueCallback(p.ID, next, "rule2", []Notification{notify("media/b")}); err != nil || receipt.Pending != 2 {
		t.Fatal(receipt, err)
	}
	for _, deleted := range []bool{true, false} {
		p, err = r.Recycle(p.ID, deleted)
		if err != nil || p.Sync.Callback != nil || p.Sync.Pending != 2 {
			t.Fatal(p.Sync, err)
		}
		if _, err := r.EnqueueCallback(p.ID, next, "rule2", []Notification{notify("media/c")}); !errors.Is(err, ErrCallback) {
			t.Fatal(err)
		}
	}
	if err := db.View(func(tx *state.Tx) error {
		var x string
		found, err := tx.Get(callbackBucket, callbackKey(p.ID, "jdcloud"), &x)
		if found {
			t.Fatal("subscription verifier survived deletion")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCallbackConcurrentDisableAndEnqueueAreAtomic(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	p, _, err := r.Create(syncTestSpec(), "race")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("t", 43)
	b, err := r.ReplaceCallback(p.ID, "", "rule", token)
	if err != nil {
		t.Fatal(err)
	}
	const n = 24
	start := make(chan struct{})
	results := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			<-start
			_, err := r.EnqueueCallback(p.ID, token, "rule", []Notification{notify("media/a")})
			results <- err
		})
	}
	close(start)
	if _, err = r.ReplaceCallback(p.ID, b.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	close(results)
	var committed int64
	for e := range results {
		if e == nil {
			committed++
		} else if !errors.Is(e, ErrCallback) {
			t.Fatal(e)
		}
	}
	if _, err = r.EnqueueCallback(p.ID, token, "rule", []Notification{notify("media/b")}); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	p, err = r.Get(p.ID)
	if err != nil || p.Sync.Callback != nil || p.Sync.Received != committed || (committed > 0) != (p.Sync.Pending == 1) {
		t.Fatal(p.Sync, err)
	}
}
