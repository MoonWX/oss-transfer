package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	bolt "go.etcd.io/bbolt"
)

// OpenReceiverJournal uses the same durable transactions as the Master without
// creating a storage credential key. Only a new file or this specific database
// role may be opened. Never repurpose an Agent, Master or unrelated database.
func OpenReceiverJournal(path string) (*Store, error) {
	parent := filepath.Dir(path)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, os.ErrInvalid
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	dir, err := os.Lstat(parent)
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() || runtime.GOOS != "windows" && checkPrivateCredentialKey(parent, dir) != nil {
		return nil, os.ErrPermission
	}
	var newFile bool
	open := func(name string, flags int, mode os.FileMode) (*os.File, error) {
		info, err := os.Lstat(name)
		create := errors.Is(err, os.ErrNotExist)
		if create {
			flags |= os.O_EXCL | os.O_CREATE
		} else if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || checkPrivateCredentialKey(name, info) != nil {
			return nil, os.ErrPermission
		}
		f, err := os.OpenFile(name, flags, mode)
		if err != nil {
			return nil, err
		}
		if create {
			err = protectCredentialKey(f)
		}
		if err == nil {
			cur, e := f.Stat()
			actual, a := os.Lstat(name)
			if e != nil || a != nil || !actual.Mode().IsRegular() || !os.SameFile(cur, actual) || !create && !os.SameFile(cur, info) {
				err = os.ErrPermission
			}
		}
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		newFile = create
		return f, nil
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, OpenFile: open})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	err = s.Update(func(tx *Tx) error {
		expected := databaseFormat{Role: "receiver-outbox", SchemaVersion: 1}
		if k, _ := tx.tx.Cursor().First(); k == nil && newFile {
			return tx.Put("metadata", "format", expected)
		}
		var role databaseFormat
		found, e := tx.Get("metadata", "format", &role)
		if e != nil || !found || role != expected {
			return errors.New("unexpected receiver journal format")
		}
		return nil
	})
	if err == nil && runtime.GOOS != "windows" {
		var d *os.File
		d, err = os.Open(parent)
		if err == nil {
			err = d.Sync()
			_ = d.Close()
		}
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
