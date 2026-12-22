package agentservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSharedVerifierRequiresProofAndFreshBoot(t *testing.T) {
	ctx := context.Background()
	root, other := t.TempDir(), t.TempDir()
	probe, err := transferstore.CreateSharedProbe(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	verifier := NewSharedVerifier()
	if verifier.Verified(123, 1, root) {
		t.Fatal("unverified root allowed")
	}
	if err := verifier.Verify(ctx, 123, 1, other, probe); err == nil || verifier.Verified(123, 1, other) {
		t.Fatal("unshared root accepted")
	}
	if err := verifier.Verify(ctx, 123, 1, root, probe); err != nil || !verifier.Verified(123, 1, root) {
		t.Fatalf("valid proof rejected: %v", err)
	}
	if verifier.Verified(124, 1, root) || verifier.Verified(123, 2, root) || verifier.Verified(123, 1, other) {
		t.Fatal("proof leaked across parent, generation or root")
	}
	if NewSharedVerifier().Verified(123, 1, root) {
		t.Fatal("new Agent process inherited proof")
	}
	if err := verifier.Verify(ctx, 123, 2, root, probe); err != nil {
		t.Fatal(err)
	}
	if verifier.Verified(123, 1, root) || !verifier.Verified(123, 2, root) {
		t.Fatal("generation transition retained stale proof")
	}
	if err := verifier.Verify(ctx, 123, 1, root, probe); !errors.Is(err, ErrSharedVerificationStale) || !verifier.Verified(123, 2, root) {
		t.Fatalf("stale proof displaced current proof: %v", err)
	}
	if err := transferstore.CleanupSharedProbe(ctx, root, probe); err != nil {
		t.Fatal(err)
	}
	if err := verifier.Verify(ctx, 123, 2, root, probe); err == nil || verifier.Verified(123, 2, root) {
		t.Fatal("failed revalidation retained old proof")
	}
	if err := transferstore.EnsureSharedProbe(ctx, root, probe); err != nil {
		t.Fatal(err)
	}
	if err := verifier.Verify(ctx, 123, 2, root, probe); err != nil {
		t.Fatal(err)
	}
	verifier.Forget(123, 2)
	if verifier.Verified(123, 2, root) {
		t.Fatal("forgotten proof retained")
	}
}

func TestSharedVerifierFactoryBlocksUnverifiedIO(t *testing.T) {
	v := NewSharedVerifier()
	called := false
	base := execution.StoreFactoryFunc(func(context.Context, execution.Job) (transferstore.Store, transferstore.Store, error) {
		called = true
		return nil, nil, nil
	})
	job := execution.Job{ParentID: 123, Generation: 1, SharedLocalSource: true, Source: execution.Endpoint{Kind: "LOCAL", Root: t.TempDir()}}
	if _, _, err := v.Factory(base).Open(context.Background(), job); !errors.Is(err, ErrSharedVerificationRequired) || called {
		t.Fatalf("unverified factory invoked I/O: %t %v", called, err)
	}
	job.SharedLocalSource = false
	if _, _, err := v.Factory(base).Open(context.Background(), job); err != nil || !called {
		t.Fatalf("ordinary task blocked: %v", err)
	}
}

func TestSharedVerifierChecksOpenedRoot(t *testing.T) {
	for _, mode := range []string{"probe destination", "fingerprint source", "skipped"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root := filepath.Join(t.TempDir(), "shared")
			makeRoot := func() {
				t.Helper()
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "sample"), []byte("same contents"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			makeRoot()
			v := NewSharedVerifier()
			job := execution.Job{ParentID: 9, Generation: 3,
				Source:                 execution.Endpoint{Kind: "LOCAL", Root: t.TempDir()},
				Destination:            execution.Endpoint{Kind: "LOCAL", Root: root},
				SharedLocalDestination: true,
			}
			if mode == "fingerprint source" {
				job.Source, job.Destination = job.Destination, job.Source
				job.SharedLocalSource, job.SharedLocalDestination = true, false
			}
			verify := func() {
				t.Helper()
				switch mode {
				case "probe destination":
					probe, err := transferstore.CreateSharedProbe(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					if err := v.Verify(ctx, 9, 3, root, probe); err != nil {
						t.Fatal(err)
					}
					if err := transferstore.CleanupSharedProbe(ctx, root, probe); err != nil {
						t.Fatal(err)
					}
				case "fingerprint source":
					sample, err := transferstore.SampleSharedFingerprints(ctx, root, 1, false)
					if err != nil || len(sample) != 1 {
						t.Fatal(sample, err)
					}
					if err := v.VerifyFingerprints(ctx, 9, 3, root, sample); err != nil {
						t.Fatal(err)
					}
				case "skipped":
					if _, err := v.Skip(9, 3, root); err != nil {
						t.Fatal(err)
					}
				}
			}
			verify()
			base := &storageconfig.Factory{}
			check := func(factory execution.StoreFactory, allow bool) {
				t.Helper()
				src, dst, err := v.Factory(factory).Open(ctx, job)
				if src != nil {
					defer src.Close()
				}
				if dst != nil {
					defer dst.Close()
				}
				if allow {
					if err != nil || src == nil || dst == nil {
						t.Fatal("valid proof blocked", err)
					}
				} else if !errors.Is(err, ErrSharedVerificationRequired) || src != nil || dst != nil {
					t.Fatal("unverified handle returned", err)
				}
			}
			check(base, true)
			// A mount can change between scheduler admission and the store
			// opening its handle. The replacement even has the same sample.
			check(execution.StoreFactoryFunc(func(ctx context.Context, job execution.Job) (transferstore.Store, transferstore.Store, error) {
				if err := os.Rename(root, root+"-original"); err != nil {
					t.Fatal(err)
				}
				makeRoot()
				return base.Open(ctx, job)
			}), mode == "skipped")
			verify()
			check(base, true)
			check(execution.StoreFactoryFunc(func(ctx context.Context, job execution.Job) (transferstore.Store, transferstore.Store, error) {
				v.Forget(9, 3)
				return base.Open(ctx, job)
			}), false)
		})
	}
}
