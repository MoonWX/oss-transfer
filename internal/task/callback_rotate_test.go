package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestCallbackRotationSurvivesRestartAndFiltersCarriedEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	r.now = clock
	first, old := newTestDraft(t, r, objectevent.JDCloud, strings.Repeat("a", 43))
	if err := r.ConfirmSourceCallback(old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.EnqueueSourceCallback(old, []Notification{notify("media/x"), notify("media/x"), notify("media/only.tmp"), notify("media/shared.tmp")}); err != nil {
		t.Fatal(err)
	}
	// Collision and malformed replacement must not invalidate a working URL.
	if _, err := r.RotateCallbackDraft(old.DraftID, old.Token); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := r.RotateCallbackDraft(old.DraftID, "invalid"); !errors.Is(err, ErrInvalidEvent) {
		t.Fatal(err)
	}
	if err := r.VerifyCallback(old); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	token := strings.Repeat("b", 43)
	d, err := r.RotateCallbackDraft(old.DraftID, token)
	if err != nil || d.Callback.ID == old.DraftID || d.Callback.RuleID != first.Callback.RuleID || d.CallbackSource != first.CallbackSource || d.Pending != 3 ||
		!d.Callback.ConfirmedAt.IsZero() || !d.Callback.LastReceived.IsZero() || d.Callback.Accepted != 0 || !d.ExpiresAt.Equal(now.Add(draftLifetime)) {
		t.Fatal(d, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	r.now = clock
	recovered, err := r.CallbackReplacement(old.DraftID)
	if err != nil || recovered != d {
		t.Fatal(recovered, err)
	}
	raw, _ := json.Marshal(recovered)
	if strings.Contains(string(raw), token) || strings.Contains(string(raw), callbackDigest(token)) {
		t.Fatal("rotation status exposed credentials")
	}
	if _, err := r.RotateCallbackDraft(old.DraftID, strings.Repeat("c", 43)); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if _, _, err := r.EnqueueSourceCallback(old, []Notification{notify("media/stale")}); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if err := r.DiscardCallbackDraft(old.DraftID); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckCallbackDraft(old.DraftID, syncTestSpec()); !errors.Is(err, ErrCallbackDraft) {
		t.Fatal(err)
	}
	next := CallbackTarget{DraftID: d.Callback.ID, Provider: old.Provider, Token: token, RuleID: old.RuleID}
	if got, _, err := r.EnqueueSourceCallback(next, []Notification{notify("media/x"), notify("media/y"), notify("media/shared.tmp")}); err != nil || got.Pending != 4 || got.Coalesced != 2 {
		t.Fatal(got, err)
	}
	p, ok, err := r.CreateConfigured(syncTestSpec(), "rotate", CreateOptions{CallbackDraftID: next.DraftID})
	if err != nil || !ok || p.Sync.Pending != 2 || p.Sync.Received != 4 || p.Sync.Callback.Accepted != 2 || p.Sync.Callback.Ignored != 1 {
		t.Fatal(p.Sync, err)
	}
	if _, err := r.RotateCallbackDraft(next.DraftID, strings.Repeat("c", 43)); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if err := r.VerifyCallback(next); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CallbackReplacement(old.DraftID); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		return tx.ScanKeys(callbackKeys, "", "", 1, func(string, int64) error { return errors.New("orphan key") })
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCallbackRotationConcurrentDeliveryAndClaim(t *testing.T) {
	for _, raceClaim := range []bool{false, true} {
		t.Run(fmt.Sprintf("claim=%t", raceClaim), func(t *testing.T) {
			db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
			defer db.Close()
			_, old := newTestDraft(t, r, objectevent.AWS, strings.Repeat("x", 43))
			_, _, err := r.EnqueueSourceCallback(old, []Notification{notify("media/before")})
			if err != nil {
				t.Fatal(err)
			}
			var accepted atomic.Int32
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 32 {
				wg.Go(func() {
					<-start
					_, _, err := r.EnqueueSourceCallback(old, []Notification{notify(fmt.Sprintf("media/%d", i))})
					if err == nil {
						accepted.Add(1)
					} else if !errors.Is(err, ErrCallback) {
						t.Error(err)
					}
				})
			}
			var claimed bool
			if raceClaim {
				wg.Go(func() {
					<-start
					_, ok, err := r.CreateConfigured(syncTestSpec(), "old", CreateOptions{CallbackDraftID: old.DraftID})
					if !ok && !errors.Is(err, ErrCallbackDraft) {
						t.Errorf("claim %t %v", ok, err)
					}
					claimed = ok
				})
			}
			rotations := make(chan CallbackDraft, 2)
			for _, ch := range []string{"a", "b"} {
				wg.Go(func() {
					<-start
					d, err := r.RotateCallbackDraft(old.DraftID, strings.Repeat(ch, 43))
					if err == nil {
						rotations <- d
					} else if !errors.Is(err, ErrCallback) {
						t.Error(err)
					}
				})
			}
			close(start)
			wg.Wait()
			if (claimed && len(rotations) != 0) || (!claimed && len(rotations) != 1) {
				t.Fatal(claimed, len(rotations))
			}
			if !claimed {
				d := <-rotations
				if _, ok, err := r.CreateConfigured(syncTestSpec(), "new", CreateOptions{CallbackDraftID: d.Callback.ID}); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			p, err := r.Get(1)
			if err != nil || p.Sync.Pending != int(accepted.Load())+1 || p.Sync.Received != int64(accepted.Load())+1 {
				t.Fatal(p.Sync, accepted.Load(), err)
			}
		})
	}
}

func TestCallbackRotationFullQueueAndExpiry(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	_, old := newTestDraft(t, r, objectevent.Webhook, strings.Repeat("n", 43))
	for off := 0; off < maxDraftKeys; off += 128 {
		var events []Notification
		for i := off; i < min(off+128, maxDraftKeys); i++ {
			events = append(events, notify(fmt.Sprintf("media/文/%d", i)))
		}
		if _, _, err := r.EnqueueSourceCallback(old, events); err != nil {
			t.Fatal(err)
		}
	}
	for _, ch := range []string{"1", "2"} {
		token := strings.Repeat(ch, 43)
		d, err := r.RotateCallbackDraft(old.DraftID, token)
		if err != nil || d.Pending != maxDraftKeys {
			t.Fatal(d.Pending, err)
		}
		old.DraftID, old.Token = d.Callback.ID, token
		if _, _, err := r.EnqueueSourceCallback(old, []Notification{notify("media/new")}); !errors.Is(err, ErrEventCapacity) {
			t.Fatal(err)
		}
	}
	now = now.Add(draftLifetime)
	if _, err := r.RotateCallbackDraft(old.DraftID, strings.Repeat("a", 43)); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
}
