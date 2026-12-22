//go:build !windows

package transferstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTempNamespaceInterruptedCleanupRequiresOriginalPermissions(t *testing.T) {
	path, _, record := makeTestNamespace(t)
	dir := filepath.Join(path, record.Name)
	if err := os.Remove(filepath.Join(dir, namespaceMarker)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if gone, err := RemoveEmptyLocalTempNamespace(context.Background(), record); gone || !errors.Is(err, ErrTempIdentity) {
		t.Fatal("unmarked directory with changed permissions was accepted", err)
	}
}

func TestTempNamespaceUnixRejectsSharedPermissions(t *testing.T) {
	path, parent, record := makeTestNamespace(t)
	if err := os.Chmod(filepath.Join(path, record.Name), 0770); err != nil {
		t.Fatal(err)
	}
	if root, err := OpenLocalTempNamespace(parent, record); err == nil {
		root.Close()
		t.Fatal("namespace writable by other users was accepted")
	}
}
