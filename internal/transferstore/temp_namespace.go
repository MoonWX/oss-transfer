package transferstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/mountguard"
)

const namespacePrefix = ".oss-transfer-staging-"
const namespaceMarker = ".oss-transfer-namespace"

// A namespace is registered durably before it may contain temporary files.
// This closes the file-create -> file-identity registration crash window.
type LocalTempNamespace struct {
	Owner             string `json:"owner"`
	ID                string `json:"id"`
	ParentPath        string `json:"parentPath"`
	ParentIdentity    string `json:"parentIdentity"`
	Name              string `json:"name"`
	DirectoryIdentity string `json:"directoryIdentity"`
}

type LocalTempNamespaceRegistry interface {
	PrepareNamespace(context.Context, *os.Root, string) (LocalTempNamespace, error)
}

func namespaceName(owner, id string) string { return namespacePrefix + owner + "-" + id }
func namespaceContents(owner, id string) string {
	return "oss-transfer temporary namespace v1\n" + owner + "\n" + id + "\n"
}

func ValidateLocalTempNamespace(record LocalTempNamespace) error {
	if !validHex(record.Owner, 32) || !validHex(record.ID, 16) || record.Name != namespaceName(record.Owner, record.ID) ||
		!filepath.IsAbs(record.ParentPath) || strings.ContainsRune(record.ParentPath, '\x00') || record.ParentIdentity == "" || record.DirectoryIdentity == "" {
		return ErrTempIdentity
	}
	return nil
}

func CreateLocalTempNamespace(ctx context.Context, parent *os.Root, parentPath, owner string) (LocalTempNamespace, error) {
	var record LocalTempNamespace
	if !validHex(owner, 32) || !filepath.IsAbs(parentPath) {
		return record, ErrTempIdentity
	}
	if err := ctx.Err(); err != nil {
		return record, err
	}
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return parent.Stat(".") })
	if err != nil {
		return record, err
	}
	identity, err := identityValue(ctx, func() (string, error) { return storageIdentity(parent, ".", info) })
	if err != nil {
		return record, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return record, err
	}
	id := hex.EncodeToString(nonce[:])
	name := namespaceName(owner, id)
	if err := fileCall(ctx, func() error { return createTempNamespace(parent, name) }); err != nil {
		return record, err
	}
	// A crash here can leave an empty unregistered directory. Never adopt or
	// remove such a directory just because its name resembles ours.
	directory, err := fileValue(ctx, func() (*os.Root, error) { return parent.OpenRoot(name) })
	if err != nil {
		return record, err
	}
	defer directory.Close()
	if err := fileCall(ctx, func() error { return secureTempNamespace(directory) }); err != nil {
		return record, err
	}
	info, err = fileValue(ctx, func() (fs.FileInfo, error) { return directory.Stat(".") })
	if err != nil {
		return record, err
	}
	directoryIdentity, err := identityValue(ctx, func() (string, error) { return storageIdentity(directory, ".", info) })
	if err != nil {
		return record, err
	}
	if err := writeNamespaceMarker(ctx, directory, owner, id); err != nil {
		return record, err
	}
	if err := syncPublishedIn(ctx, directory, namespaceMarker); err != nil {
		return record, err
	}
	if err := syncTempNamespaceIn(ctx, parent); err != nil {
		return record, err
	}
	record = LocalTempNamespace{Owner: owner, ID: id, ParentPath: parentPath, ParentIdentity: identity, Name: name, DirectoryIdentity: directoryIdentity}
	check, err := openLocalTempNamespace(ctx, parent, record)
	if err != nil {
		return record, err
	}
	check.Close()
	return record, nil
}

// LocalTempNamespaceGone reports whether a registered namespace no longer
// exists under parent: the directory was deleted, or the parent itself was
// removed and recreated. Its temporary files went with it, so the record can
// be replaced by a fresh namespace. An existing entry with the recorded name
// is never treated as gone; OpenLocalTempNamespace still verifies it.
func LocalTempNamespaceGone(ctx context.Context, parent *os.Root, record LocalTempNamespace) (bool, error) {
	if err := ValidateLocalTempNamespace(record); err != nil {
		return false, err
	}
	if _, err := fileValue(ctx, func() (fs.FileInfo, error) { return parent.Lstat(record.Name) }); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// OpenLocalTempNamespace pins the original parent and rejects replacements,
// symlinks, changed permissions and missing/modified ownership markers.
func OpenLocalTempNamespace(parent *os.Root, record LocalTempNamespace) (*os.Root, error) {
	return openLocalTempNamespace(context.Background(), parent, record)
}

func openLocalTempNamespace(ctx context.Context, parent *os.Root, record LocalTempNamespace) (*os.Root, error) {
	directory, err := openNamespaceIfPresent(ctx, parent, record)
	if err == nil && directory == nil {
		return nil, fs.ErrNotExist
	}
	return directory, err
}

// A crash after removal but before journal cleanup leaves a stale record.
// Only an absent namespace under the verified parent returns (nil, nil).
// A missing mount, replacement parent or invalid marker must retain the entry.
func openNamespaceIfPresent(ctx context.Context, parent *os.Root, record LocalTempNamespace) (*os.Root, error) {
	directory, err := openOwnedNamespace(ctx, parent, record)
	if err == nil && directory != nil && !validNamespaceMarker(ctx, directory, record.Owner, record.ID) {
		directory.Close()
		return nil, ErrTempIdentity
	}
	return directory, err
}

// Restoration has to verify both directories before recreating the marker.
func openOwnedNamespace(ctx context.Context, parent *os.Root, record LocalTempNamespace) (*os.Root, error) {
	if err := ValidateLocalTempNamespace(record); err != nil {
		return nil, err
	}
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return parent.Stat(".") })
	if err != nil {
		return nil, err
	}
	identity, err := identityValue(ctx, func() (string, error) { return storageIdentity(parent, ".", info) })
	if err != nil {
		return nil, err
	}
	if identity != record.ParentIdentity {
		return nil, ErrTempIdentity
	}
	info, err = fileValue(ctx, func() (fs.FileInfo, error) { return parent.Lstat(record.Name) })
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return nil, ErrTempIdentity
	}
	directory, err := fileValue(ctx, func() (*os.Root, error) { return parent.OpenRoot(record.Name) })
	if err != nil {
		return nil, err
	}
	valid := false
	defer func() {
		if !valid {
			directory.Close()
		}
	}()
	info, err = fileValue(ctx, func() (fs.FileInfo, error) { return directory.Stat(".") })
	if err != nil {
		return nil, err
	}
	identity, err = identityValue(ctx, func() (string, error) { return storageIdentity(directory, ".", info) })
	if err != nil {
		return nil, err
	}
	if identity != record.DirectoryIdentity {
		return nil, ErrTempIdentity
	}
	if err := fileCall(ctx, func() error { return verifyTempNamespace(directory) }); err != nil {
		return nil, err
	}
	valid = true
	return directory, nil
}

func validNamespaceMarker(ctx context.Context, directory *os.Root, owner, id string) bool {
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return directory.Lstat(namespaceMarker) })
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	expected := namespaceContents(owner, id)
	if info.Size() != int64(len(expected)) {
		return false
	}
	file, err := fileValue(ctx, func() (*os.File, error) { return directory.Open(namespaceMarker) })
	if err != nil {
		return false
	}
	defer closeLocal(ctx, file)
	data, err := io.ReadAll(io.LimitReader(gatedReader{ctx, file}, int64(len(expected)+1)))
	return err == nil && string(data) == expected
}

func isLocalTempNamespace(ctx context.Context, root *os.Root, key string) bool {
	owner, id, ok := localTempNamespaceName(filepath.Base(filepath.FromSlash(key)))
	if !ok {
		return false
	}
	directory, err := fileValue(ctx, func() (*os.Root, error) { return root.OpenRoot(key) })
	if err != nil {
		return false
	}
	defer directory.Close()
	return validNamespaceMarker(ctx, directory, owner, id)
}

// localTempNamespaceName parses a directory name that can be a staging
// namespace. Only its marker proves that it is one.
func localTempNamespaceName(name string) (owner, id string, ok bool) {
	if !strings.HasPrefix(name, namespacePrefix) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(name, namespacePrefix), "-")
	if len(parts) != 2 || !validHex(parts[0], 32) || !validHex(parts[1], 16) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// RemoveUnregisteredNamespaceTemps visits only one database-owned namespace.
// It removes only empty, regular, owner-matching files that have no durable file
// record. Registered/replaced files and nonempty or foreign files are retained.
func RemoveUnregisteredNamespaceTemps(ctx context.Context, record LocalTempNamespace, registered map[string]bool) (int, error) {
	parent, err := fileValue(ctx, func() (*os.Root, error) { return mountguard.OpenRoot(record.ParentPath) })
	if err != nil {
		return 0, err
	}
	defer parent.Close()
	directory, err := openNamespaceIfPresent(ctx, parent, record)
	if err != nil || directory == nil {
		return 0, err
	}
	defer directory.Close()
	stream, err := fileValue(ctx, func() (*os.File, error) { return directory.Open(".") })
	if err != nil {
		return 0, err
	}
	defer stream.Close()
	removed := 0
	for {
		entries, readErr := fileValue(ctx, func() ([]fs.DirEntry, error) { return stream.ReadDir(128) })
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return removed, err
			}
			name := entry.Name()
			prefix := ".oss-transfer-" + record.Owner + "-"
			if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".tmp") {
				continue
			}
			id := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".tmp")
			if !validHex(id, 16) || registered[filepath.Join(record.ParentPath, record.Name, name)] {
				continue
			}
			info, err := fileValue(ctx, func() (fs.FileInfo, error) { return directory.Lstat(name) })
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return removed, err
			}
			if !info.Mode().IsRegular() || info.Size() != 0 {
				return removed, fmt.Errorf("unregistered nonempty or unsafe temporary file retained: %s", name)
			}
			identity, err := identityValue(ctx, func() (string, error) { return storageIdentity(directory, name, info) })
			if err != nil {
				return removed, err
			}
			temp := LocalTempRecord{Owner: record.Owner, ID: id, ParentPath: filepath.Join(record.ParentPath, record.Name), ParentIdentity: record.DirectoryIdentity, Name: name, FileIdentity: identity}
			ok, err := removeLocalTemp(ctx, temp, true)
			if err != nil {
				return removed, err
			}
			if ok {
				removed++
			}
		}
		if errors.Is(readErr, io.EOF) {
			return removed, nil
		}
		if readErr != nil {
			return removed, readErr
		}
	}
}

// LocalTempNamespaceReleaser is implemented by a namespace registry that
// tracks which namespaces are in use, so it can remove idle ones. A writer
// releases each namespace it prepared once it no longer uses the namespace.
type LocalTempNamespaceReleaser interface {
	ReleaseNamespace(LocalTempNamespace)
}

// RemoveEmptyLocalTempNamespace removes a namespace that holds nothing but
// its marker, so no staging directory is left beside downloaded files. It
// reports true when the namespace is gone, including when it was already
// removed; a namespace holding anything else is kept. The caller must ensure
// no writer uses the namespace meanwhile.
func RemoveEmptyLocalTempNamespace(ctx context.Context, record LocalTempNamespace) (bool, error) {
	if err := ValidateLocalTempNamespace(record); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	parent, err := fileValue(ctx, func() (*os.Root, error) { return mountguard.OpenRoot(record.ParentPath) })
	if err != nil {
		return false, err // A missing mount may return; keep the record.
	}
	defer parent.Close()
	directory, err := openOwnedNamespace(ctx, parent, record)
	if err != nil {
		return false, err
	}
	if directory == nil {
		// A prior attempt may have removed the directory but failed its
		// parent sync. Confirm that removal before retiring the journal entry.
		return true, syncTempNamespaceIn(ctx, parent)
	}
	entries, err := inspectNamespaceForRemoval(ctx, directory)
	if err != nil {
		directory.Close()
		return false, err
	}
	// A crash can interrupt cleanup after unlinking the marker. Only finish
	// removing an empty, identity-verified directory. Never recreate a
	// missing marker or let a writer adopt that directory.
	interrupted := len(entries) == 0
	if !interrupted {
		if !validNamespaceMarker(ctx, directory, record.Owner, record.ID) {
			directory.Close()
			return false, ErrTempIdentity
		}
		if len(entries) != 1 || entries[0].Name() != namespaceMarker {
			directory.Close()
			return false, nil
		}
		err = fileCall(ctx, func() error { return directory.Remove(namespaceMarker) })
	}
	directory.Close()
	if err != nil {
		return false, err
	}
	if err := fileCall(ctx, func() error {
		// Closing the directory is required on Windows. Recheck the name
		// before removing it in case a mount or directory was replaced.
		info, err := parent.Lstat(record.Name)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return ErrTempIdentity
		}
		id, err := storageIdentity(parent, record.Name, info)
		if err != nil {
			return err
		}
		if id != record.DirectoryIdentity {
			return ErrTempIdentity
		}
		return parent.Remove(record.Name)
	}); err != nil {
		if interrupted {
			return false, err
		}
		// Put the marker back so the namespace stays usable.
		return false, errors.Join(err, restoreNamespaceMarker(context.WithoutCancel(ctx), parent, record))
	}
	return true, syncTempNamespaceIn(context.WithoutCancel(ctx), parent)
}

// Read at most two entries from an identity-verified directory. An empty
// result is safe only when a direct lookup also confirms the marker is gone
// and the permissions still match creation, including after a failed remove.
func inspectNamespaceForRemoval(ctx context.Context, directory *os.Root) ([]fs.DirEntry, error) {
	stream, err := fileValue(ctx, func() (*os.File, error) { return directory.Open(".") })
	if err != nil {
		return nil, err
	}
	entries, readErr := fileValue(ctx, func() ([]fs.DirEntry, error) { return stream.ReadDir(2) })
	closeErr := closeLocal(ctx, stream)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, errors.Join(readErr, closeErr)
	}
	if closeErr != nil || len(entries) > 0 {
		return entries, closeErr
	}
	if !errors.Is(readErr, io.EOF) {
		return nil, ErrTempIdentity
	}
	if _, err := fileValue(ctx, func() (fs.FileInfo, error) { return directory.Lstat(namespaceMarker) }); !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.Join(ErrTempIdentity, err)
	}
	// openOwnedNamespace checks the exact private ACL on Windows. On
	// Unix it checks ownership and privacy; require the exact mode here.
	if runtime.GOOS != "windows" {
		info, err := fileValue(ctx, func() (fs.FileInfo, error) { return directory.Stat(".") })
		if err != nil {
			return nil, err
		}
		if info.Mode()&^fs.ModeDir != 0700 {
			return nil, ErrTempIdentity
		}
	}
	return nil, nil
}

func restoreNamespaceMarker(ctx context.Context, parent *os.Root, record LocalTempNamespace) error {
	directory, err := openOwnedNamespace(ctx, parent, record)
	if err != nil {
		return err
	}
	if directory == nil {
		return fs.ErrNotExist
	}
	defer directory.Close()
	entries, err := inspectNamespaceForRemoval(ctx, directory)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return ErrTempIdentity
	}
	if err := writeNamespaceMarker(ctx, directory, record.Owner, record.ID); err != nil {
		return err
	}
	return syncPublishedIn(ctx, directory, namespaceMarker)
}

// writeNamespaceMarker creates a namespace's marker and makes its contents
// durable, each call inside the file gate.
func writeNamespaceMarker(ctx context.Context, directory *os.Root, owner, id string) error {
	marker, err := fileValue(ctx, func() (*os.File, error) {
		return directory.OpenFile(namespaceMarker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	})
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(gatedWriter{ctx, marker}, namespaceContents(owner, id))
	syncErr := fileCall(ctx, marker.Sync)
	return errors.Join(writeErr, syncErr, closeLocal(ctx, marker))
}
