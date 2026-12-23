package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// Roll back just the transactions containing publication receipts. Recovery
// and every other database operation use the real store on disk.
type syncLedgerFault struct {
	*state.Store
	left atomic.Int32
}

func (f *syncLedgerFault) Update(fn func(*state.Tx) error) error {
	return f.Store.Update(func(tx *state.Tx) error {
		if err := fn(tx); err != nil || f.left.Load() == 0 {
			return err
		}
		return tx.Scan("execution_jobs", "", "", 8, func(_ string, raw json.RawMessage) error {
			var saved execution.Record
			if err := json.Unmarshal(raw, &saved); err != nil {
				return err
			}
			if saved.Counters.Succeeded != 0 {
				f.left.Add(-1)
				return errors.New("injected publication receipt failure")
			}
			return nil
		})
	})
}

type syncStoreObject struct {
	transferstore.Store
	obj  transferstore.Object
	data []byte
}

func (s *syncStoreObject) Close() error { return nil }
func (s *syncStoreObject) Stat(_ context.Context, k string) (transferstore.Object, error) {
	if s.obj.Key != k {
		return transferstore.Object{}, transferstore.ErrNotFound
	}
	return s.obj, nil
}
func (s *syncStoreObject) List(_ context.Context, _ transferstore.ListOptions) (transferstore.Page, error) {
	return transferstore.Page{Objects: []transferstore.Object{s.obj}}, nil
}
func (s *syncStoreObject) Open(ctx context.Context, k string, _ transferstore.OpenOptions) (io.ReadCloser, transferstore.Object, error) {
	obj, err := s.Stat(ctx, k)
	if err != nil {
		return nil, obj, err
	}
	return io.NopCloser(bytes.NewReader(s.data)), obj, nil
}
func (s *syncStoreObject) Write(_ context.Context, k string, body io.Reader, _ transferstore.WriteOptions) (transferstore.WriteResult, error) {
	content, err := io.ReadAll(body)
	if err != nil {
		return transferstore.WriteResult{}, err
	}
	s.data = content
	s.obj.Key = k
	s.obj.Size = int64(len(content))
	s.obj.ETag = "target-" + string(content[:1]) + "-3"
	return transferstore.WriteResult{Object: s.obj, Committed: true}, nil
}

func TestSyncPostPublicationRecovery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int32
		replace  bool
	}{
		{"receipt retry", 1, false}, {"no durable receipt", 2, false}, {"other writer before recovery", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Unix(1700000000, 0).UTC()
			db, r := openTest(t, filepath.Join(dir, "master"))
			defer func() { db.Close() }()
			r.now = func() time.Time { return now }
			spec := syncTestSpec()
			spec.ConflictPolicy = execution.ConflictOverwriteChanged
			p, _, err := r.Create(spec, "sync")
			if err != nil {
				t.Fatal(err)
			}
			p = beginListening(t, r, p)
			const key = "media/object"
			src := &syncStoreObject{obj: transferstore.Object{Key: key, Size: 1024, ETag: "source-v1-2", ModifiedAt: now}, data: bytes.Repeat([]byte("a"), 1024)}
			dst := &syncStoreObject{obj: transferstore.Object{ModifiedAt: now}}
			ctx := t.Context()
			probe := func() []Child {
				plan := syncPlan(t, r, p, 1)
				got, err := changes.Probe(ctx, plan.Request, src, dst)
				if err != nil {
					t.Fatal(err)
				}
				children, err := r.CommitChanges(plan, got, map[string]bool{"a": true}, nil)
				if err != nil {
					t.Fatal(err)
				}
				return children
			}
			run := func(c Child, failures int32, resume bool) execution.Record {
				agentDB, err := state.Open(filepath.Join(dir, "agent"))
				if err != nil {
					t.Fatal(err)
				}
				defer agentDB.Close()
				if err := agentDB.ClaimRole("agent"); err != nil {
					t.Fatal(err)
				}
				fault := &syncLedgerFault{Store: agentDB}
				fault.left.Store(failures)
				repo, err := execution.NewRepository(fault, execution.RepositoryOptions{})
				if err != nil {
					t.Fatal(err)
				}
				engine, err := execution.NewEngine(repo, execution.StoreFactoryFunc(func(context.Context, execution.Job) (transferstore.Store, transferstore.Store, error) {
					return src, dst, nil
				}), execution.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer engine.Close(context.Background())
				if resume {
					err = engine.Resume(ctx, c.Job.ChildID, c.Job.Generation, false)
				} else if _, err = engine.Accept(ctx, c.Job); err == nil {
					err = engine.Start(ctx, c.Job.ChildID, c.Job.Generation)
				}
				if err != nil {
					t.Fatal(err)
				}
				rec, err := engine.Wait(ctx, c.Job.ChildID)
				if err != nil || fault.left.Load() != 0 {
					t.Fatal("fault not exercised", err, fault.left.Load())
				}
				return rec
			}
			syncNotify(t, r, p, key)
			c := probe()[0]
			rec := run(c, tc.failures, false)
			if rec.Status != execution.Recoverable || !bytes.Equal(dst.data, src.data) {
				t.Fatal(rec)
			}
			src.obj.ETag = "source-v2-2"
			src.data = bytes.Repeat([]byte("b"), 1024)
			syncNotify(t, r, p, key)
			if tc.replace {
				dst.obj.ETag = "external-8"
				dst.data = bytes.Repeat([]byte("z"), 1024)
			}
			before := bytes.Clone(dst.data)
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, r = openTest(t, filepath.Join(dir, "master"))
			r.now = func() time.Time { return now }
			rec = run(c, 0, true)
			if rec.Status != execution.Completed {
				t.Fatal(rec)
			}
			if err := r.Observe(p.ID, p.Generation, c.Job.Number, rec); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, dst.data) {
				t.Fatal("recovery overwrote an unverified object")
			}
			next := probe()
			if tc.failures == 1 && !tc.replace {
				if len(next) != 1 || next[0].Job.Items[0].PreviousCopy == nil {
					t.Fatal("missing receipt-based V2 dispatch", next)
				}
				rec = run(next[0], 0, false)
				if rec.Status != execution.Completed || !bytes.Equal(dst.data, src.data) {
					t.Fatal("V2 was not transferred", rec)
				}
				if err := r.Observe(p.ID, p.Generation, next[0].Job.Number, rec); err != nil {
					t.Fatal(err)
				}
				saved, err := r.Get(p.ID)
				if err != nil || saved.Sync.Unresolved != 0 || saved.Sync.Pending != 0 || saved.Sync.Scheduled != 2 {
					t.Fatal(saved.Sync, err)
				}
				return
			}
			if len(next) != 0 {
				t.Fatal("missing proof authorized a write")
			}
			for range 2 {
				now = now.Add(16 * time.Minute)
				if len(probe()) != 0 {
					t.Fatal("repair authorized an unverified write")
				}
			}
			saved, err := r.Get(p.ID)
			if err != nil || saved.Sync.Rounds != 2 || saved.Sync.Unresolved != 1 || saved.Sync.LastProblem != uncertainWrite || !bytes.Equal(before, dst.data) {
				t.Fatal("ambiguous recovery was hidden", err, saved.Sync)
			}
			// Once the destination no longer exists, retry the latest source.
			dst.obj.Key = ""
			n, _, err := r.RetrySyncFailures(p.ID, p.Generation, 1)
			if err != nil || n != 1 {
				t.Fatal(n, err)
			}
			child := probe()[0]
			rec = run(child, 0, false)
			if err := r.Observe(p.ID, p.Generation, child.Job.Number, rec); err != nil {
				t.Fatal(err)
			}
			saved, err = r.Get(p.ID)
			if err != nil || saved.Sync.Unresolved != 0 || !bytes.Equal(src.data, dst.data) {
				t.Fatal("manual retry failed", saved.Sync, err)
			}
		})
	}
}
