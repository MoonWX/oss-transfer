package changes

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptrace"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type delayedHeadFunc struct {
	transferstore.Store
	query func(context.Context, string) (transferstore.Object, error)
}

func (s delayedHeadFunc) Stat(ctx context.Context, k string) (transferstore.Object, error) {
	return s.query(ctx, k)
}

func wroteRequest(ctx context.Context) {
	if t := httptrace.ContextClientTrace(ctx); t != nil && t.WroteRequest != nil {
		t.WroteRequest(httptrace.WroteRequestInfo{})
	}
}

func TestSyncProbeDelayedHeadKeepsOrder(t *testing.T) {
	for _, source := range []bool{false, true} {
		t.Run(fmt.Sprint(source), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				req := testRequest()
				for i := range 10 {
					req.Keys = append(req.Keys, fmt.Sprintf("in/%d", i))
				}
				var counts, errCount atomic.Int32
				reader := func(src bool) delayedHeadFunc {
					return delayedHeadFunc{query: func(ctx context.Context, k string) (transferstore.Object, error) {
						wroteRequest(ctx)
						if src == source && (k == "in/9" || k == "out/9") && counts.Add(1) == 1 {
							select {
							case <-ctx.Done():
								errCount.Add(1)
								return transferstore.Object{}, ctx.Err()
							case <-time.After(4 * time.Second):
							}
						}
						if !src {
							return transferstore.Object{}, transferstore.ErrNotFound
						}
						return transferstore.Object{Key: k, Size: 1}, nil
					}}
				}
				now := time.Now()
				r, err := Probe(context.Background(), req, reader(true), reader(false))
				t.Log("simulated elapsed", time.Since(now), "calls", counts.Load(), "canceled", errCount.Load())
				if err != nil || counts.Load() != 2 || errCount.Load() != 1 || !r.ExtraHead || !r.ExtraHeadWon || len(r.Objects) != len(req.Keys) || len(r.Failed) > 0 {
					t.Fatal(r, err)
				}
				for i, k := range req.Keys {
					if r.Objects[i].Key != k {
						t.Fatal("order")
					}
				}
			})
		})
	}
}

func TestSyncProbeHedgeRequiresHealthyPeerAndSentRead(t *testing.T) {
	for _, tc := range []string{"single", "reconcile", "unsent", "rate", "answered", "wrong-side", "local", "retried"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				req := testRequest()
				req.Keys = []string{"in/a", "in/b"}
				if tc == "single" {
					req.Keys = req.Keys[:1]
				}
				if tc == "reconcile" {
					req.Keys = nil
					req.Reconcile = true
					req.Scope.ObjectKey = "in/a"
				}
				if tc == "local" {
					req.Destination.Kind = "LOCAL"
				}
				var slow atomic.Int32
				src := delayedHeadFunc{query: func(ctx context.Context, k string) (transferstore.Object, error) {
					if k == "in/a" {
						slow.Add(1)
						if tc == "rate" {
							time.Sleep(2 * fastHead)
						}
						if tc != "unsent" {
							wroteRequest(ctx)
						}
						if tc == "retried" {
							wroteRequest(ctx)
						}
						if tc == "answered" {
							if trace := httptrace.ContextClientTrace(ctx); trace != nil && trace.GotFirstResponseByte != nil {
								trace.GotFirstResponseByte()
							}
						}
						time.Sleep(2 * slowHead)
					} else if tc == "wrong-side" {
						time.Sleep(2 * fastHead)
					}
					return transferstore.Object{Key: k, Size: 8}, nil
				}}
				dst := testStore{stat: func(k string) (transferstore.Object, error) { return transferstore.Object{}, transferstore.ErrNotFound }}
				got, err := Probe(context.Background(), req, src, dst)
				if err != nil || len(got.Failed) != 0 || slow.Load() != 1 || got.ExtraHead || got.ExtraHeadWon {
					t.Fatal(got, err, slow.Load())
				}
			})
		})
	}
}

func TestSyncProbeHedgeOneExtraReadAcrossSides(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		req := testRequest()
		req.Keys = []string{"in/fast", "in/slow1", "in/slow2", "in/slow3"}
		var calls atomic.Int32
		reader := func(src bool) delayedHeadFunc {
			return delayedHeadFunc{query: func(ctx context.Context, k string) (transferstore.Object, error) {
				calls.Add(1)
				wroteRequest(ctx)
				if k == "in/slow1" || k == "out/slow2" || k == "out/slow3" {
					select {
					case <-ctx.Done():
						return transferstore.Object{}, ctx.Err()
					case <-time.After(2 * slowHead):
					}
				}
				if !src {
					return transferstore.Object{}, transferstore.ErrNotFound
				}
				return transferstore.Object{Key: k, Size: 1}, nil
			}}
		}
		got, err := Probe(context.Background(), req, reader(true), reader(false))
		if err != nil || len(got.Objects) != 4 || len(got.Failed) != 0 || calls.Load() != 9 || !got.ExtraHead {
			t.Fatal(got, err, calls.Load())
		}
	})
}

func TestSyncProbeHedgePreservesFailuresAndCancellation(t *testing.T) {
	for _, mode := range []string{"secondary-failed", "primary-denied", "cancel", "primary-wins"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				req := testRequest()
				req.Keys = []string{"in/fast", "in/slow"}
				var calls, exits atomic.Int32
				primary := make(chan struct{})
				src := testStore{stat: func(k string) (transferstore.Object, error) { return transferstore.Object{Key: k, Size: 5}, nil }}
				dst := delayedHeadFunc{query: func(ctx context.Context, k string) (transferstore.Object, error) {
					if k != "out/slow" {
						return transferstore.Object{Key: k, Size: 5}, nil
					}
					wroteRequest(ctx)
					defer exits.Add(1)
					if calls.Add(1) == 1 {
						select {
						case <-ctx.Done():
							if mode == "primary-denied" {
								return transferstore.Object{}, errors.New("denied")
							}
							return transferstore.Object{}, ctx.Err()
						case <-primary:
							return transferstore.Object{Key: k, Size: 5}, nil
						}
					}
					switch mode {
					case "primary-denied":
						return transferstore.Object{}, transferstore.ErrNotFound
					case "cancel":
						cancel()
					case "secondary-failed":
						close(primary)
						return transferstore.Object{}, errors.New("denied")
					default:
						close(primary)
					}
					<-ctx.Done()
					return transferstore.Object{}, ctx.Err()
				}}
				got, err := Probe(ctx, req, src, dst)
				if calls.Load() != 2 || exits.Load() != 2 || len(got.Objects) != 0 {
					t.Fatal("published object or leaked request", calls.Load(), exits.Load(), got)
				}
				if mode == "cancel" {
					if !errors.Is(err, context.Canceled) || got.Checked != 0 {
						t.Fatal(got, err)
					}
					return
				}
				if err != nil || got.Checked != 2 || (len(got.Failed) == 1) != (mode == "primary-denied") {
					t.Fatal(got, err)
				}
			})
		})
	}
}
