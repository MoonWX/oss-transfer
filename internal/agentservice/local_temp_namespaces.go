package agentservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"

	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

const localTempNamespacesBucket = "agent-local-temp-namespaces"

// A key has either active writers (only creation is serialized) or one
// sweeper. A writer can wait for its own sweep without holding useMu.
type namespaceUse struct {
	create   chan struct{}
	writers  int
	sweeping chan struct{}
}

func namespaceKey(parent string) string {
	digest := sha256.Sum256([]byte(filepath.Clean(parent)))
	return hex.EncodeToString(digest[:])
}

// PrepareNamespace commits the directory identity before Local creates any
// payload file. Existing namespaces are never replaced or adopted by pathname.
// The namespace stays in use until ReleaseNamespace.
func (r *LocalTempRegistry) PrepareNamespace(ctx context.Context, parent *os.Root, parentPath string) (transferstore.LocalTempNamespace, error) {
	key := namespaceKey(parentPath)
	use, err := r.acquireNamespace(ctx, key)
	if err != nil {
		return transferstore.LocalTempNamespace{}, err
	}
	record, err := r.prepareNamespace(ctx, parent, parentPath, key, use)
	if err != nil {
		r.release(key)
	}
	return record, err
}

func (r *LocalTempRegistry) acquireNamespace(ctx context.Context, key string) (*namespaceUse, error) {
	for {
		r.useMu.Lock()
		use := r.inUse[key]
		if use == nil {
			use = &namespaceUse{create: make(chan struct{}, 1)}
			r.inUse[key] = use
		}
		if use.sweeping == nil {
			use.writers++
			r.used[key] = true
			r.useMu.Unlock()
			return use, nil
		}
		r.useMu.Unlock()
		select {
		case <-use.sweeping:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// ReleaseNamespace ends one use of a namespace PrepareNamespace returned.
func (r *LocalTempRegistry) ReleaseNamespace(record transferstore.LocalTempNamespace) {
	r.release(namespaceKey(record.ParentPath))
}

func (r *LocalTempRegistry) release(key string) {
	r.useMu.Lock()
	defer r.useMu.Unlock()
	if use := r.inUse[key]; use != nil && use.writers > 0 {
		use.writers--
		if use.writers == 0 {
			delete(r.inUse, key)
		}
	}
}

// SweepNamespaces removes the staging namespaces used since the last sweep
// that no writer uses now and that hold nothing but their marker, so a
// finished download leaves no staging directory beside its files. A
// namespace still in use, or holding a retained temporary file, is kept and
// considered again by a later sweep.
func (r *LocalTempRegistry) SweepNamespaces(ctx context.Context) (int, error) {
	r.useMu.Lock()
	pending := r.used
	r.used = map[string]bool{}
	r.useMu.Unlock()
	// Keep busy, nonempty and failed namespaces, as well as any work not
	// reached before cancellation. Writers may already have added new keys.
	defer func() {
		r.useMu.Lock()
		maps.Copy(r.used, pending)
		r.useMu.Unlock()
	}()
	const batchSize = 64
	var batch []transferstore.LocalTempNamespace
	removed := 0
	var errs error
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := r.forgetNamespaces(batch); err != nil {
			errs = errors.Join(errs, err)
		} else {
			for _, record := range batch {
				delete(pending, namespaceKey(record.ParentPath))
			}
		}
		batch = batch[:0]
	}
	for key := range pending {
		if err := ctx.Err(); err != nil {
			errs = errors.Join(errs, err)
			break
		}
		record, done, err := r.sweepNamespace(ctx, key)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if !done {
			continue
		}
		if record.ID == "" {
			delete(pending, key)
		} else {
			removed++
			batch = append(batch, record)
			if len(batch) == batchSize {
				flush()
			}
		}
	}
	flush()
	return removed, errs
}

// A new writer may already have registered a replacement directory after
// removal. Only retire the exact records whose directory sync succeeded.
func (r *LocalTempRegistry) forgetNamespaces(batch []transferstore.LocalTempNamespace) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed || !r.ready {
		return errors.New("temporary-file registry is not ready")
	}
	return r.forgetNamespacesLocked(batch)
}

// Startup recovery holds mu exclusively; a running sweep holds a read lock.
func (r *LocalTempRegistry) forgetNamespacesLocked(batch []transferstore.LocalTempNamespace) error {
	return r.store.Update(func(tx *state.Tx) error {
		for _, record := range batch {
			key := namespaceKey(record.ParentPath)
			var current transferstore.LocalTempNamespace
			found, err := tx.Get(localTempNamespacesBucket, key, &current)
			if err != nil {
				return err
			}
			if found && current == record {
				if err := tx.Delete(localTempNamespacesBucket, key); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (r *LocalTempRegistry) sweepNamespace(ctx context.Context, key string) (transferstore.LocalTempNamespace, bool, error) {
	var record transferstore.LocalTempNamespace
	r.useMu.Lock()
	if r.inUse[key] != nil {
		r.useMu.Unlock()
		return record, false, nil
	}
	done := make(chan struct{})
	r.inUse[key] = &namespaceUse{sweeping: done}
	r.useMu.Unlock()
	defer func() {
		r.useMu.Lock()
		delete(r.inUse, key)
		close(done)
		r.useMu.Unlock()
	}()
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed || !r.ready {
		return record, false, nil
	}
	var found bool
	if err := r.store.View(func(tx *state.Tx) error {
		var err error
		found, err = tx.Get(localTempNamespacesBucket, key, &record)
		return err
	}); err != nil || !found {
		return record, err == nil, err
	}
	if record.Owner != r.owner || namespaceKey(record.ParentPath) != key {
		return record, false, transferstore.ErrTempIdentity
	}
	gone, err := transferstore.RemoveEmptyLocalTempNamespace(ctx, record)
	return record, gone && err == nil, err
}

func (r *LocalTempRegistry) prepareNamespace(ctx context.Context, parent *os.Root, parentPath, key string, use *namespaceUse) (transferstore.LocalTempNamespace, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var record transferstore.LocalTempNamespace
	if r.closed || !r.ready {
		return record, errors.New("temporary-file registry is not ready")
	}
	if err := ctx.Err(); err != nil {
		return record, err
	}
	read := func() (bool, error) {
		var found bool
		err := r.store.View(func(tx *state.Tx) error {
			var err error
			found, err = tx.Get(localTempNamespacesBucket, key, &record)
			return err
		})
		if err == nil && found {
			if record.Owner != r.owner || filepath.Clean(record.ParentPath) != filepath.Clean(parentPath) {
				return false, transferstore.ErrTempIdentity
			}
			err = transferstore.ValidateLocalTempNamespace(record)
		}
		return found, err
	}
	found, err := read()
	if err != nil {
		return record, err
	}
	if found {
		gone, goneErr := transferstore.LocalTempNamespaceGone(ctx, parent, record)
		if goneErr != nil || !gone {
			return record, goneErr
		}
	}
	// First use, or replacing a namespace whose directory was deleted (for
	// example when the target directory was removed and recreated), is
	// serialized; subsequent writes only read the committed record.
	select {
	case use.create <- struct{}{}:
		defer func() { <-use.create }()
	case <-ctx.Done():
		return record, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return record, err
	}
	if found, err = read(); err != nil {
		return record, err
	}
	if found {
		gone, goneErr := transferstore.LocalTempNamespaceGone(ctx, parent, record)
		if goneErr != nil || !gone {
			return record, goneErr
		}
	}
	record, err = transferstore.CreateLocalTempNamespace(ctx, parent, parentPath, r.owner)
	if err != nil {
		return record, err
	}
	// The directory is durable. Finish registering it even if the caller is
	// cancelled now. The read lock held above keeps the commit queue open.
	mutation := recoveryMutation{
		apply:     func(tx *state.Tx) error { return tx.Put(localTempNamespacesBucket, key, record) },
		done:      make(chan error, 1),
		immediate: true,
	}
	r.queue <- mutation
	if err = <-mutation.done; err != nil {
		// No writer can have used this identity yet. Only remove it if the
		// owner, both directory identities and the empty marker still match.
		_, cleanupErr := transferstore.RemoveEmptyLocalTempNamespace(context.WithoutCancel(ctx), record)
		return record, errors.Join(err, cleanupErr)
	}
	return record, err
}

func (r *LocalTempRegistry) recoverNamespaces(ctx context.Context, registered map[string]bool, report *TempRecoveryReport) error {
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var records []transferstore.LocalTempNamespace
		if err := r.store.View(func(tx *state.Tx) error {
			return tx.Scan(localTempNamespacesBucket, "", after, 128, func(key string, raw json.RawMessage) error {
				var record transferstore.LocalTempNamespace
				if err := json.Unmarshal(raw, &record); err != nil {
					return err
				}
				if key != namespaceKey(record.ParentPath) {
					return errors.New("temporary namespace record key mismatch")
				}
				records = append(records, record)
				after = key
				return nil
			})
		}); err != nil {
			return err
		}
		var cleared []transferstore.LocalTempNamespace
		for _, record := range records {
			var count int
			var err error
			if record.Owner != r.owner {
				err = errors.New("temporary namespace belongs to another database owner")
			} else {
				// Finish an interrupted sweep before looking for unregistered
				// files. Scanning contents always requires a valid marker.
				var gone bool
				gone, err = transferstore.RemoveEmptyLocalTempNamespace(ctx, record)
				if err == nil && !gone {
					count, err = transferstore.RemoveUnregisteredNamespaceTemps(ctx, record, registered)
					if err == nil && count != 0 {
						gone, err = transferstore.RemoveEmptyLocalTempNamespace(ctx, record)
					}
				}
				if err == nil && gone {
					cleared = append(cleared, record)
				}
			}
			report.Removed += count
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				report.Retained = append(report.Retained, TempRecoveryIssue{Namespace: &record, Error: err.Error()})
			}
		}
		if len(cleared) != 0 {
			if err := r.forgetNamespacesLocked(cleared); err != nil {
				for _, record := range cleared {
					report.Retained = append(report.Retained, TempRecoveryIssue{Namespace: &record, Error: err.Error()})
				}
			}
		}
		if len(records) < 128 {
			return nil
		}
	}
}
