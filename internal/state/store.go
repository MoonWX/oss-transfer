// Package state provides durable transactions shared by the Master and Agent.
package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

var ErrLegacyDatabase = errors.New("legacy RocksDB database detected; export and import it before starting the Go service")
var ErrMigrationPending = errors.New("offline migration is incomplete; finish migration before starting this database")

type Store struct {
	deferFreelistSync bool
	db                *bolt.DB
	credentials       *credentialCipher
}
type Tx struct {
	tx          *bolt.Tx
	dirty       bool
	credentials *credentialCipher
}

var errNoChanges = errors.New("state transaction has no changes")

// SchemaResolvedSources prevents older readers from discarding identities pinned
// after a missing inventory object becomes available.
const SchemaResolvedSources = 2

// SchemaInitialPassword keeps older Masters from ignoring or deleting the
// mandatory password-change flag when they rewrite an administrator account.
const SchemaInitialPassword = 3

// SchemaCompressedValues prevents JSON-only readers from silently discarding
// compressed records and the indexes maintained alongside them.
const SchemaCompressedValues = 4

// SchemaTaskLeases fences older binaries which do not understand task ownership.
// Only tasks using automatic takeover require this format.
const SchemaTaskLeases = 5

// SchemaReleasedScanBatches fences readers that expect acknowledged scan batches
// to remain present. It is required atomically with the first batch release.
const SchemaReleasedScanBatches = 6

// SchemaBackgroundCleanup prevents older writers from restoring tasks whose
// records are being removed by a durable background cleanup operation.
const SchemaBackgroundCleanup = 7

// SchemaTaskRejoin fences binaries which could execute a retired node's old queue.
const SchemaTaskRejoin = 8

// SchemaEncryptedCredentials fences readers without credential decryption.
const SchemaEncryptedCredentials = 9

// SchemaTaskHandoff prevents replaying work revoked for queue rebalancing.
const SchemaTaskHandoff = 10

// SchemaTaskMembership prevents older Masters from discarding pending node
// joins, drains and removals when they rewrite a task.
const SchemaTaskMembership = 11

// SchemaSharedCheckSkipped prevents older Masters from silently dropping the
// record that a task's shared directory check was skipped when they rewrite
// the task, and from blocking it on a check its operator chose to skip.
const SchemaSharedCheckSkipped = 12

// SchemaTaskOptions fences readers that would drop object filters, advanced
// source settings or an unsupported conflict policy on recovery.
const SchemaTaskOptions = 13

// Fence older Masters only after an external queue is attached to a task.
// A reader that discards the binding could acknowledge a callback locally.
const SchemaExternalQueue = 14

// A receiver credential must never be reinterpreted as a local callback.
const SchemaReceiver = 15

// Older Masters would silently skip durable callbacks and could purge their
// original route without retiring its journal.
const SchemaEventJournal = 16

const latestSchema = SchemaEventJournal

type databaseFormat struct {
	Role          string `json:"role"`
	SchemaVersion int    `json:"schemaVersion"`
}

func supportedSchema(version int) bool { return version >= 1 && version <= latestSchema }

// RequireSchema raises the minimum reader version in the same transaction as
// the data requiring it. A failed transaction preserves both the old format and
// the old data. The reader requirement never decreases.
func RequireSchema(tx *Tx, role string, minimum int) error {
	if role != "master" && role != "agent" || !supportedSchema(minimum) {
		return errors.New("invalid database format requirement")
	}
	var metadata databaseFormat
	found, err := tx.Get("metadata", "format", &metadata)
	if err != nil {
		return err
	}
	if !found || metadata.Role != role || !supportedSchema(metadata.SchemaVersion) {
		return errors.New("database has no matching role or supported schema")
	}
	if metadata.SchemaVersion >= minimum {
		return nil
	}
	var fields map[string]json.RawMessage
	if _, err := tx.Get("metadata", "format", &fields); err != nil {
		return err
	}
	fields["schemaVersion"] = json.RawMessage(fmt.Sprint(minimum))
	return tx.Put("metadata", "format", fields)
}

// ClaimRole prevents either process from opening the other process's database.
func (s *Store) ClaimRole(role string) error {
	if role != "master" && role != "agent" {
		return errors.New("invalid database role")
	}
	return s.Update(func(tx *Tx) error {
		var migration struct {
			Pending          *bool  `json:"pending"`
			MigrationID      string `json:"migrationId"`
			ExpectedDatabase string `json:"expectedDatabase,omitempty"`
		}
		migrationFound, err := tx.Get("migration", "state", &migration)
		if err != nil {
			return err
		}
		if migrationFound && (migration.Pending == nil || *migration.Pending || migration.MigrationID == "" || migration.ExpectedDatabase != "" && filepath.Clean(migration.ExpectedDatabase) != filepath.Clean(s.db.Path())) {
			return ErrMigrationPending
		}
		var metadata databaseFormat
		found, err := tx.Get("metadata", "format", &metadata)
		if err != nil {
			return err
		}
		if found {
			if metadata.Role != role || !supportedSchema(metadata.SchemaVersion) {
				return errors.New("database belongs to another role or unsupported schema")
			}
			return RequireSchema(tx, role, SchemaCompressedValues)
		}
		metadata.Role = role
		metadata.SchemaVersion = SchemaCompressedValues
		return tx.Put("metadata", "format", metadata)
	})
}

func Open(path string) (*Store, error) {
	return OpenRuntime(path, false)
}

// OpenRuntime can defer writing bbolt's free page index until clean shutdown.
// Data and meta pages still fsync on every commit. After an unclean shutdown
// bbolt must walk the live tree to reconstruct the free page index on open.
func OpenRuntime(path string, deferFreelistSync bool) (*Store, error) {
	dir := filepath.Dir(path)
	// Do not silently create a new database next to an existing V4 database.
	for _, candidate := range []string{dir, filepath.Join(dir, "rocksdb"), filepath.Join(filepath.Dir(dir), "rocksdb")} {
		if _, err := os.Stat(filepath.Join(candidate, "CURRENT")); err == nil {
			return nil, ErrLegacyDatabase
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, NoFreelistSync: deferFreelistSync})
	if err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	// Default bbolt commits fsync; disabling it would invalidate stop/ACK fences.
	store := &Store{db: db, deferFreelistSync: deferFreelistSync}
	if err := store.initializeCredentials(path); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize storage credentials: %w", err)
	}
	return store, nil
}

func (s *Store) Close() error {
	if !s.deferFreelistSync {
		return s.db.Close()
	}
	// Only the transaction holding the writer lock may change this flag.
	// bbolt commits even an empty raw transaction, persisting the free page
	// index once. A later writer, if any, now also persists it.
	err := s.db.Update(func(*bolt.Tx) error {
		s.db.NoFreelistSync = false
		return nil
	})
	if errors.Is(err, bolt.ErrDatabaseNotOpen) {
		err = nil
	}
	return errors.Join(err, s.db.Close())
}

func (s *Store) View(fn func(*Tx) error) error {
	return s.db.View(func(tx *bolt.Tx) error { return fn(&Tx{tx: tx, credentials: s.credentials}) })
}
func (s *Store) Update(fn func(*Tx) error) error {
	err := s.db.Update(func(raw *bolt.Tx) error {
		tx := &Tx{tx: raw, credentials: s.credentials}
		if err := fn(tx); err != nil {
			return err
		}
		// Returning an error rolls back the write transaction without allocating
		// pages or syncing a new meta page. The callback still runs exactly once,
		// under the same writer lock; changed transactions retain durable commits.
		if !tx.dirty {
			return errNoChanges
		}
		return nil
	})
	if err == errNoChanges {
		return nil
	}
	return err
}

func (t *Tx) Get(bucket, key string, into any) (bool, error) {
	b := t.tx.Bucket([]byte(bucket))
	if b == nil {
		return false, nil
	}
	value := b.Get([]byte(key))
	if value == nil {
		return false, nil
	}
	decoded, err := t.decodeStored(bucket, key, value)
	if err != nil {
		return false, fmt.Errorf("decode %s/%s: %w", bucket, key, err)
	}
	if err := json.Unmarshal(decoded, into); err != nil {
		return false, fmt.Errorf("decode %s/%s: %w", bucket, key, err)
	}
	return true, nil
}

func (t *Tx) Put(bucket, key string, value any) error {
	encoded, err := json.Marshal(ForStorage(value))
	if err != nil {
		return err
	}
	if !t.tx.Writable() {
		return bolt.ErrTxNotWritable
	}
	if len(encoded) >= minimumCompressionSize && len(encoded) <= maximumDecodedSize && !(bucket == "metadata" && key == "format") && t.compressionEnabled() {
		encoded, err = encodeValue(encoded)
		if err != nil {
			return err
		}
	}
	existing := t.tx.Bucket([]byte(bucket))
	if bucket == credentialBucket {
		// Compare plaintext before generating a nonce; exact replays remain write-free.
		if existing != nil && existing.Get([]byte(key)) != nil {
			previous, err := t.decodeStored(bucket, key, existing.Get([]byte(key)))
			if err != nil {
				return err
			}
			plain, err := decodeValue(encoded)
			if err != nil {
				return err
			}
			_, encrypted, err := encryptionInfo(t.tx)
			if err != nil {
				return err
			}
			if encrypted && bytes.Equal(previous, plain) {
				return nil
			}
		}
		if err := t.ensureCredentialEncryption(key); err != nil {
			return err
		}
		encoded, err = t.credentials.seal(bucket, key, encoded)
		if err != nil {
			return err
		}
	}
	if existing != nil && bytes.Equal(existing.Get([]byte(key)), encoded) {
		return nil
	}
	b, err := t.tx.CreateBucketIfNotExists([]byte(bucket))
	if err != nil {
		return err
	}
	if existing == nil {
		t.dirty = true
	}
	if err := b.Put([]byte(key), encoded); err != nil {
		return err
	}
	t.dirty = true
	return nil
}

func (t *Tx) Delete(bucket, key string) error {
	b := t.tx.Bucket([]byte(bucket))
	if b == nil {
		return nil
	}
	if !t.tx.Writable() {
		return bolt.ErrTxNotWritable
	}
	if b.Get([]byte(key)) == nil && b.Bucket([]byte(key)) == nil {
		return nil
	}
	if err := b.Delete([]byte(key)); err != nil {
		return err
	}
	t.dirty = true
	return nil
}

func (t *Tx) NextID(bucket string) (uint64, error) {
	b, err := t.tx.CreateBucketIfNotExists([]byte(bucket))
	if err != nil {
		return 0, err
	}
	next, err := b.NextSequence()
	if err == nil {
		t.dirty = true
	}
	return next, err
}

// ReserveID advances an allocator without allocating every intervening ID.
// Importers call it in the same transaction that saves imported rows and indexes.
// A smaller reservation never moves the allocator backwards.
func (t *Tx) ReserveID(bucket string, minimum uint64) error {
	created := t.tx.Bucket([]byte(bucket)) == nil
	b, err := t.tx.CreateBucketIfNotExists([]byte(bucket))
	if err != nil {
		return err
	}
	if created {
		t.dirty = true
	}
	if b.Sequence() >= minimum {
		return nil
	}
	if err := b.SetSequence(minimum); err != nil {
		return err
	}
	t.dirty = true
	return nil
}

// Scan visits keys in order. after is exclusive and limit bounds memory use.
// Values are copied so callers cannot retain pointers into a closed transaction.
func (t *Tx) Scan(bucket, prefix, after string, limit int, fn func(string, json.RawMessage) error) error {
	if limit <= 0 {
		return errors.New("scan limit must be positive")
	}
	b := t.tx.Bucket([]byte(bucket))
	if b == nil {
		return nil
	}
	c := b.Cursor()
	start := prefix
	if after > start {
		start = after
	}
	k, v := c.Seek([]byte(start))
	if after != "" && string(k) == after {
		k, v = c.Next()
	}
	for count := 0; k != nil && bytes.HasPrefix(k, []byte(prefix)) && count < limit; count++ {
		if v != nil {
			decoded, err := t.copyDecodedStored(bucket, string(k), v)
			if err != nil {
				return fmt.Errorf("decode %s/%s: %w", bucket, k, err)
			}
			if err := fn(string(k), json.RawMessage(decoded)); err != nil {
				return err
			}
		}
		k, v = c.Next()
	}
	return nil
}
