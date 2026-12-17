package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func newTestDraft(t *testing.T, r *Repository, provider, token string) (CallbackDraft, CallbackTarget) {
	t.Helper()
	d, err := r.PrepareCallback(CallbackSource{Alias: "source", Bucket: "bucket", Prefix: "media/"}, provider, "", token)
	if err != nil {
		t.Fatal(err)
	}
	return d, CallbackTarget{DraftID: d.Callback.ID, Token: token, Provider: provider, RuleID: d.Callback.RuleID}
}

func TestCallbackDraftClaimIsAtomicAndDurable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, r := openTest(t, path)
	defer func() { db.Close() }()
	token := strings.Repeat("p", 43)
	d, target := newTestDraft(t, r, objectevent.JDCloud, token)
	if !strings.HasPrefix(d.Callback.RuleID, "oss-transfer-") || d.ExpiresAt.Sub(d.Callback.CreatedAt) != 24*time.Hour {
		t.Fatal(d)
	}
	if err := r.ConfirmSourceCallback(target); err != nil {
		t.Fatal(err)
	}
	events := []Notification{notify("media/a +%2F中文"), notify("media/a +%2F中文"), notify("media/ignore.tmp"), notify("other"), {Bucket: "bucket", Key: "media/deleted", Removed: true}}
	receipt, id, err := r.EnqueueSourceCallback(target, events)
	if err != nil || id != 0 || receipt != (EventReceipt{Accepted: 3, Ignored: 2, Coalesced: 1, Pending: 2}) {
		t.Fatal(receipt, id, err)
	}
	for _, bad := range []CallbackTarget{
		{Provider: target.Provider, DraftID: target.DraftID, Token: token},
		{Provider: objectevent.Webhook, DraftID: target.DraftID, Token: token},
		{Provider: target.Provider, DraftID: target.DraftID, Token: strings.Repeat("a", 43), RuleID: target.RuleID},
		{Provider: target.Provider, DraftID: target.DraftID, Token: token, RuleID: "other"},
	} {
		if _, _, err := r.EnqueueSourceCallback(bad, events); !errors.Is(err, ErrCallback) {
			t.Fatal(err)
		}
	}
	if _, _, err := r.EnqueueSourceCallback(target, []Notification{notify("media/rollback"), {Bucket: "wrong", Key: "media/foo"}}); !errors.Is(err, ErrEventBucket) {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	saved, err := r.CallbackDraft(target.DraftID)
	if err != nil || saved.Callback.ConfirmedAt.IsZero() || saved.Pending != 2 || saved.Callback.Accepted != 3 {
		t.Fatal(saved, err)
	}
	spec := syncTestSpec()
	opts := CreateOptions{CallbackDraftID: target.DraftID}
	for _, change := range []func(*Spec){
		func(s *Spec) { s.Source.Ref = "other" }, func(s *Spec) { s.Source.Bucket = "other" }, func(s *Spec) { s.Prefix = "other/" },
		func(s *Spec) { s.Prefix = ""; s.ObjectKey = "media/foo" }, func(s *Spec) { s.Sync = nil },
	} {
		wrong := spec
		change(&wrong)
		if p, ok, err := r.CreateConfigured(wrong, "key", opts); !errors.Is(err, ErrCallbackDraft) || ok || p.ID != 0 {
			t.Fatal(p.ID, ok, err)
		}
	}
	if p, ok, err := r.CreateConfigured(spec, "key", CreateOptions{CallbackDraftID: target.DraftID, Check: func(*state.Tx) error { return ErrState }}); !errors.Is(err, ErrState) || ok || p.ID != 0 {
		t.Fatal(p.ID, ok, err)
	}
	p, created, err := r.CreateConfigured(spec, "key", opts)
	if err != nil || !created || p.ID != 1 || p.Status != "RUNNING" || p.Sync.Callback == nil || p.Sync.Ready || p.Sync.Pending != 1 || p.Sync.Received != 2 || p.Sync.Callback.Accepted != 2 || p.Sync.Callback.Ignored != 3 || p.Sync.Callback.ConfirmedAt.IsZero() {
		t.Fatal(p.ID, p.Sync, err)
	}
	for _, v := range []any{saved, p} {
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), token) || strings.Contains(string(raw), callbackDigest(token)) {
			t.Fatal("credential in public record")
		}
	}
	if status, err := r.CallbackDraft(target.DraftID); err != nil || status.TaskID != p.ID || !status.ExpiresAt.IsZero() {
		t.Fatal(status, err)
	}
	if err := r.DiscardCallbackDraft(target.DraftID); err != nil {
		t.Fatal(err)
	}
	if again, ok, err := r.CreateConfigured(spec, "key", opts); err != nil || ok || again.ID != p.ID {
		t.Fatal(again.ID, ok, err)
	}
	if _, ok, err := r.Create(spec, "key"); !errors.Is(err, ErrConflict) || ok {
		t.Fatal(err)
	}
	if other, ok, err := r.CreateConfigured(spec, "another", opts); !errors.Is(err, ErrCallbackDraft) || ok || other.ID != 0 {
		t.Fatal(other.ID, ok, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = openTest(t, path)
	receipt, id, err = r.EnqueueSourceCallback(target, []Notification{notify("media/b"), notify("media/ignore.tmp")})
	if err != nil || id != p.ID || receipt.Pending != 2 || receipt.Ignored != 1 {
		t.Fatal(receipt, id, err)
	}
	if err := r.ScanProgress(p.ID, 1, 0, 0, 0, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.FinishIfReady(p.ID, 1); err != nil {
		t.Fatal(err)
	}
	plan, err := r.PlanChanges(p.ID, 1, 10)
	if err != nil || len(plan.Request.Keys) != 2 || !slices.Contains(plan.Request.Keys, "media/a +%2F中文") || !slices.Contains(plan.Request.Keys, "media/b") {
		t.Fatal(plan, err)
	}
	if _, err := r.ReplaceProviderCallback(p.ID, target.DraftID, objectevent.Webhook, "", strings.Repeat("v", 43)); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := r.ReplaceCallback(p.ID, target.DraftID, "rule", strings.Repeat("w", 43)); err != nil {
		t.Fatal(err)
	}
	if err := r.VerifyCallback(target); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		var id int64
		if found, err := tx.Get(callbackRoutes, target.DraftID, &id); found || err != nil {
			t.Fatal(found, err)
		}
		return tx.ScanKeys(callbackKeys, "", "", 1, func(string, int64) error { t.Fatal("orphan pending keys"); return nil })
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCallbackDraftConcurrentClaimAndDelivery(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	_, target := newTestDraft(t, r, objectevent.AWS, strings.Repeat("c", 43))
	spec := syncTestSpec()
	start := make(chan struct{})
	var successes atomic.Int32
	var wg sync.WaitGroup
	const n = 48
	for i := range n {
		wg.Go(func() {
			<-start
			receipt, id, err := r.EnqueueSourceCallback(target, []Notification{notify(fmt.Sprintf("media/%02d", i)), notify("media/shared")})
			if err != nil || receipt.Accepted != 2 || id < 0 || id > 1 {
				t.Errorf("delivery failed: %v %d %v", receipt, id, err)
			}
		})
		wg.Go(func() {
			<-start
			p, ok, err := r.CreateConfigured(spec, fmt.Sprintf("create-%d", i), CreateOptions{CallbackDraftID: target.DraftID})
			if err == nil && ok && p.ID == 1 {
				successes.Add(1)
			} else if !errors.Is(err, ErrCallbackDraft) || ok || p.ID != 0 {
				t.Errorf("unexpected claim: %d %t %v", p.ID, ok, err)
			}
		})
	}
	close(start)
	wg.Wait()
	p, err := r.Get(1)
	if err != nil || successes.Load() != 1 || p.Sync.Pending != n+1 || p.Sync.Received != n*2 || p.Sync.Callback.Accepted != n*2 {
		t.Fatal(successes.Load(), p.Sync, err)
	}
}

func TestCallbackDraftCapacityExpiryAndDiscard(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "db"))
	defer db.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	d, target := newTestDraft(t, r, objectevent.Webhook, strings.Repeat("z", 43))
	var events []Notification
	for i := range maxDraftKeys - 1 {
		events = append(events, notify(fmt.Sprintf("media/%d", i)))
	}
	for start := 0; start < len(events); start += 500 {
		if _, _, err := r.EnqueueSourceCallback(target, events[start:min(len(events), start+500)]); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := r.EnqueueSourceCallback(target, []Notification{notify("media/overflow1"), notify("media/overflow2")}); !errors.Is(err, ErrEventCapacity) {
		t.Fatal(err)
	}
	if receipt, _, err := r.EnqueueSourceCallback(target, []Notification{notify("media/0"), notify("media/last")}); err != nil || receipt.Pending != maxDraftKeys || receipt.Coalesced != 1 {
		t.Fatal(receipt, err)
	}
	now = d.ExpiresAt
	if err := r.VerifyCallback(target); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if err := r.ConfirmSourceCallback(target); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if _, _, err := r.EnqueueSourceCallback(target, events[:1]); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if _, ok, err := r.CreateConfigured(syncTestSpec(), "expired", CreateOptions{CallbackDraftID: target.DraftID}); !errors.Is(err, ErrCallbackDraft) || ok {
		t.Fatal(err)
	}
	_, next := newTestDraft(t, r, objectevent.Aliyun, strings.Repeat("x", 43))
	if _, _, err := r.EnqueueSourceCallback(next, events[:1]); err != nil {
		t.Fatal(err)
	}
	if err := r.DiscardCallbackDraft(next.DraftID); err != nil {
		t.Fatal(err)
	}
	if err := r.VerifyCallback(next); !errors.Is(err, ErrCallback) {
		t.Fatal(err)
	}
	if err := db.View(func(tx *state.Tx) error {
		for _, bucket := range []string{callbackKeys, callbackDrafts, callbackRoutes} {
			if err := tx.ScanKeys(bucket, "", "", 1, func(string, int64) error { t.Fatal("expired or discarded callback remained in", bucket); return nil }); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
