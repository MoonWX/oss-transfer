package agentservice

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

var ErrSharedVerificationStale = errors.New("shared storage verification generation is stale")
var ErrSharedVerificationRequired = errors.New("shared storage verification is required for this Agent boot and task generation")

type sharedVerificationKey struct {
	parentID   int64
	generation uint64
	root       string
}

// A proof identifies a directory on this Agent only. Two Agents mounting
// the same share can legitimately report different identities.
type sharedProof struct {
	identity string
	skipped  bool
}

// SharedVerifier holds proofs for this Agent process only. Construct a fresh
// verifier on boot; recovered shared-local jobs must wait for Master revalidation.
// Paths must first pass the same Agent root authorization as execution endpoints.
type SharedVerifier struct {
	mu       sync.RWMutex
	verified map[sharedVerificationKey]sharedProof
	highest  map[int64]uint64
	// fingerprints spares rereading unchanged files: the Master re-checks a
	// shared source that no node can write on every task pass.
	fingerprints transferstore.SharedFingerprintMemo
}

func NewSharedVerifier() *SharedVerifier {
	return &SharedVerifier{verified: map[sharedVerificationKey]sharedProof{}, highest: map[int64]uint64{}}
}

func (s *SharedVerifier) Verify(ctx context.Context, parentID int64, generation uint64, root string, probe transferstore.SharedProbe) error {
	_, err := s.prove(ctx, parentID, generation, root, func(opened *transferstore.SharedProbeRoot) error {
		return opened.Verify(ctx, probe)
	})
	return err
}

// VerifyFingerprints records a proof from sampled file fingerprints, used
// when no Agent can write the probe file into a shared upload source.
func (s *SharedVerifier) VerifyFingerprints(ctx context.Context, parentID int64, generation uint64, root string, fingerprints []transferstore.SharedFingerprint) error {
	_, err := s.prove(ctx, parentID, generation, root, func(opened *transferstore.SharedProbeRoot) error {
		return opened.VerifyFingerprints(ctx, fingerprints, &s.fingerprints)
	})
	return err
}

// Skip records a proof without any check. The Master sends it only for a task
// whose operator explicitly acknowledged skipping the shared-directory check;
// the generation fence still applies, so a stopped task cannot reuse it.
// Granted reports that this process held no such proof before.
func (s *SharedVerifier) Skip(parentID int64, generation uint64, root string) (granted bool, err error) {
	held, err := s.prove(context.Background(), parentID, generation, root, nil)
	return err == nil && !held, err
}

// prove replaces the proof for one task generation and root with the result
// of check. held reports whether the proof existed before.
func (s *SharedVerifier) prove(ctx context.Context, parentID int64, generation uint64, root string, check func(*transferstore.SharedProbeRoot) error) (held bool, err error) {
	if parentID < 1 || generation == 0 || !filepath.IsAbs(root) {
		return false, errors.New("shared storage verification requires parent, generation and absolute root")
	}
	key := sharedVerificationKey{parentID, generation, filepath.Clean(root)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.verified == nil {
		s.verified = map[sharedVerificationKey]sharedProof{}
		s.highest = map[int64]uint64{}
	}
	if generation < s.highest[parentID] {
		return false, ErrSharedVerificationStale
	}
	if generation > s.highest[parentID] {
		for prior := range s.verified {
			if prior.parentID == parentID {
				delete(s.verified, prior)
			}
		}
		s.highest[parentID] = generation
	}
	_, held = s.verified[key]
	delete(s.verified, key)
	if check == nil {
		s.verified[key] = sharedProof{skipped: true}
		return held, nil
	}
	opened, err := transferstore.OpenSharedProbeRootContext(ctx, key.root)
	if err != nil {
		return held, err
	}
	defer opened.Close()
	if err := check(opened); err != nil {
		return held, err
	}
	if opened.Identity() == "" {
		return held, ErrSharedVerificationRequired
	}
	s.verified[key] = sharedProof{identity: opened.Identity()}
	return held, nil
}

func (s *SharedVerifier) Verified(parentID int64, generation uint64, root string) bool {
	_, ok := s.proof(parentID, generation, root)
	return ok
}

func (s *SharedVerifier) proof(parentID int64, generation uint64, root string) (sharedProof, bool) {
	if s == nil || parentID < 1 || generation == 0 || !filepath.IsAbs(root) {
		return sharedProof{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	proof, ok := s.verified[sharedVerificationKey{parentID, generation, filepath.Clean(root)}]
	return proof, ok
}

// Forget revokes matching proofs after stop/delete; generation zero revokes all
// generations. Retain the generation fence so old verification cannot supersede it.
func (s *SharedVerifier) Forget(parentID int64, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.verified {
		if key.parentID == parentID && (generation == 0 || key.generation == generation) {
			delete(s.verified, key)
		}
	}
}

func (s *SharedVerifier) Allows(job execution.Job) bool {
	if job.SharedLocalSource && (job.Source.Kind != "LOCAL" || !s.Verified(job.ParentID, job.Generation, job.Source.Root)) {
		return false
	}
	if job.SharedLocalDestination && (job.Destination.Kind != "LOCAL" || !s.Verified(job.ParentID, job.Generation, job.Destination.Root)) {
		return false
	}
	return true
}

// Check the pinned handle once per child. A fresh lookup by path here
// could see a different mount from the one the store will actually use.
func (s *SharedVerifier) allowsOpened(job execution.Job, root string, store transferstore.Store) bool {
	proof, ok := s.proof(job.ParentID, job.Generation, root)
	if !ok || proof.skipped {
		return ok
	}
	local, ok := store.(*transferstore.Local)
	return ok && local != nil && local.RootIdentity() == proof.identity
}

// Factory adds a second guard at actual I/O startup, after scheduler admission.
// A proof revoked while a job waited for a slot must not open source objects.
func (s *SharedVerifier) Factory(base execution.StoreFactory) execution.StoreFactory {
	return execution.StoreFactoryFunc(func(ctx context.Context, job execution.Job) (transferstore.Store, transferstore.Store, error) {
		if !s.Allows(job) {
			return nil, nil, ErrSharedVerificationRequired
		}
		if base == nil {
			return nil, nil, errors.New("storage factory is required")
		}
		source, target, err := base.Open(ctx, job)
		if err != nil {
			return source, target, err
		}
		if job.SharedLocalSource && !s.allowsOpened(job, job.Source.Root, source) ||
			job.SharedLocalDestination && !s.allowsOpened(job, job.Destination.Root, target) {
			if source != nil {
				source.Close()
			}
			if target != nil {
				target.Close()
			}
			return nil, nil, ErrSharedVerificationRequired
		}
		return source, target, nil
	})
}
