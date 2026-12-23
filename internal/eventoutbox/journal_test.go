package eventoutbox

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func testJournal(t *testing.T, path string) Journal {
	t.Helper()
	db, err := state.OpenReceiverJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return Journal{DB: db, Owner: "test", Prefix: "rx/"}
}

func put(j Journal, b string) (n uint64, err error) {
	err = j.DB.Update(func(tx *state.Tx) error {
		var e error
		n, e = j.Append(tx, []byte(b))
		return e
	})
	return
}

func TestJournalSurvivesRestartAndOnlyAdvancesConfirmedPrefix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "journal.db")
	j := testJournal(t, path)
	for _, s := range []string{"a", "中&+", "a"} {
		if _, err := put(j, s); err != nil {
			t.Fatal(err)
		}
	}
	b, err := j.read(2)
	if err != nil || b.after != 0 || string(bytes.Join(b.bodies, nil)) != "a中&+" {
		t.Fatal(b, err)
	}
	err = j.DB.Close()
	if err != nil {
		t.Fatal(err)
	}
	j = testJournal(t, path)
	other := j
	other.Owner = "other"
	if _, err := other.Stats(); !errors.Is(err, ErrOwner) {
		t.Fatal("switched target", err)
	}
	if _, err := put(other, "bad"); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	if _, err := other.read(1); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	if err := other.settle(b); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	if err := j.settle(b); err != nil {
		t.Fatal(err)
	}
	if err := j.settle(b); !errors.Is(err, ErrInvalid) {
		t.Fatal("stale receipt accepted")
	}
	if st, err := j.Stats(); err != nil || st.Pending != 1 || st.Bytes != 1 {
		t.Fatal(st, err)
	}
	last, err := j.read(8)
	if err != nil || last.after != 2 || len(last.bodies) != 1 || string(last.bodies[0]) != "a" {
		t.Fatal(err)
	}
	if err := j.settle(last); err != nil {
		t.Fatal(err)
	}
	if n, err := put(other, "ok"); n != 4 || err != nil {
		t.Fatal(n, err)
	}
	if err := j.settle(last); !errors.Is(err, ErrOwner) {
		t.Fatal("stale cross-target settlement", err)
	}
}

func TestJournalCapacityAtomicityAndMissingHead(t *testing.T) {
	j := testJournal(t, filepath.Join(t.TempDir(), "private", "journal.db"))
	if _, err := put(j, ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := put(j, string(make([]byte, MaxMessage+1))); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	for _, limit := range []cursor{{Owner: j.Owner, Last: maxMessages, Bytes: maxMessages}, {Owner: j.Owner, Last: 1, Bytes: maxBytes}} {
		if err := j.DB.Update(func(tx *state.Tx) error { return tx.Put(Bucket, j.Prefix+"cursor", limit) }); err != nil {
			t.Fatal(err)
		}
		if _, err := put(j, "key"); !errors.Is(err, ErrFull) || j.CanAccept() {
			t.Fatal(err)
		}
		if _, err := j.read(8); !errors.Is(err, ErrInvalid) {
			t.Fatal("skipped missing head")
		}
	}
}

func TestJournalPumpRetriesWithoutOvertakingOrFalseReceipts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := testJournal(t, filepath.Join(t.TempDir(), "private", "journal.db"))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls := make(chan string, 8)
		reply := make(chan error, 8)
		p := New(j, 2, func(ctx context.Context, b [][]byte) error {
			calls <- string(bytes.Join(b, nil))
			select {
			case err := <-reply:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		a, err := put(j, "a")
		if err != nil {
			t.Fatal(err)
		}
		go p.Run(ctx)
		if got := <-calls; got != "a" {
			t.Fatal(got)
		}
		result := make(chan error, 1)
		go func() { result <- p.Wait(ctx, a) }()
		synctest.Wait()
		if len(result) != 0 {
			t.Fatal("acknowledged before broker")
		}
		reply <- errors.New("queue down")
		if !errors.Is(<-result, ErrPending) {
			t.Fatal("error became success")
		}
		var ticket uint64
		for _, v := range []string{"b", "c"} {
			ticket, err = put(j, v)
			if err != nil {
				t.Fatal(err)
			}
			if !errors.Is(p.Wait(ctx, ticket), ErrPending) {
				t.Fatal("waiter succeeded during outage")
			}
		}
		synctest.Wait()
		if len(calls) != 0 {
			t.Fatal("new events bypassed reconnect backoff")
		}
		time.Sleep(time.Second)
		if got := <-calls; got != "ab" {
			t.Fatal(got)
		}
		reply <- nil
		if got := <-calls; got != "c" {
			t.Fatal(got)
		}
		if err := p.Wait(ctx, a); err != nil {
			t.Fatal("late waiter", err)
		}
		reply <- nil
		if err := p.Wait(ctx, ticket); err != nil {
			t.Fatal(err)
		}
		cancel()
		<-p.stopped
		if st, err := j.Stats(); err != nil || st.Pending != 0 || st.Bytes != 0 {
			t.Fatal(st, err)
		}
	})
}

func TestJournalPumpConcurrentWaitersAndInterruptedSettle(t *testing.T) {
	j := testJournal(t, filepath.Join(t.TempDir(), "private", "journal.db"))
	var disallow atomic.Bool
	j.Fence = func(*state.Tx) error {
		if disallow.Load() {
			return ErrOwner
		}
		return nil
	}
	n, err := put(j, "old")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := New(j, 4, func(context.Context, [][]byte) error { disallow.Store(true); return nil })
	go p.Run(ctx)
	if err = p.Wait(ctx, n); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	cancel()
	<-p.stopped
	disallow.Store(false)
	const total = 48
	var sent []string
	p = New(j, 8, func(_ context.Context, b [][]byte) error {
		for _, v := range b {
			sent = append(sent, string(v))
		}
		return nil
	})
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	go p.Run(ctx)
	var wg sync.WaitGroup
	type entry struct {
		n uint64
		v string
	}
	entries := make([]entry, total)
	for i := range total {
		wg.Go(func() {
			body := string(rune(0x400 + i))
			n, err := put(j, body)
			if err != nil {
				t.Error(err)
				return
			}
			entries[i] = entry{n, body}
			if err := p.Wait(ctx, n); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	cancel()
	<-p.stopped
	sort.Slice(entries, func(i, k int) bool { return entries[i].n < entries[k].n })
	if len(sent) != total+1 || sent[0] != "old" {
		t.Fatal(sent)
	}
	for i, e := range entries {
		if sent[i+1] != e.v {
			t.Fatalf("incorrect order at %d", i)
		}
	}
}
