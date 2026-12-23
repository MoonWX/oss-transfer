package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReceiverJournalProtectsExistingFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(dir, "events.db")
	db, err := OpenReceiverJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(CredentialKeyPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected key", err)
	}
	if other, err := Open(path); err == nil {
		other.Close()
		t.Fatal("opened journal as a task database")
	}
	otherPath := filepath.Join(dir, "master.db")
	master, err := Open(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := master.ClaimRole("master"); err != nil {
		t.Fatal(err)
	}
	if err := master.Close(); err != nil {
		t.Fatal(err)
	}
	reject := func(p string) {
		t.Helper()
		if db, err := OpenReceiverJournal(p); err == nil {
			db.Close()
			t.Fatalf("accepted %s", p)
		}
	}
	empty := filepath.Join(dir, "do-not-repurpose")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	reject(empty)
	if info, err := os.Stat(empty); err != nil || info.Size() != 0 {
		t.Fatal("existing file was changed", err)
	}
	reject(otherPath)
	reject("relative.db")
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	reject(link)
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	reject(path)
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	reject(filepath.Join(dir, "second.db"))
}
