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
	"strings"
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
func LocalTempNamespaceGone(parent *os.Root, record LocalTempNamespace) (bool, error) {
	return localTempNamespaceGone(context.Background(), parent, record)
}

func localTempNamespaceGone(ctx context.Context, parent *os.Root, record LocalTempNamespace) (bool, error) {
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
	if !validNamespaceMarker(ctx, directory, record.Owner, record.ID) {
		return nil, ErrTempIdentity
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
	parent, err := fileValue(ctx, func() (*os.Root, error) { return os.OpenRoot(record.ParentPath) })
	if err != nil {
		return 0, err
	}
	defer parent.Close()
	directory, err := openLocalTempNamespace(ctx, parent, record)
	if err != nil {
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
	parent, err := fileValue(ctx, func() (*os.Root, error) { return os.OpenRoot(record.ParentPath) })
	if err != nil {
		return false, err // A missing mount may return; keep the record.
	}
	defer parent.Close()
	if gone, err := localTempNamespaceGone(ctx, parent, record); err != nil || gone {
		return gone, err
	}
	directory, err := openLocalTempNamespace(ctx, parent, record)
	if err != nil {
		return false, err
	}
	stream, err := fileValue(ctx, func() (*os.File, error) { return directory.Open(".") })
	if err != nil {
		directory.Close()
		return false, err
	}
	entries, readErr := fileValue(ctx, func() ([]fs.DirEntry, error) { return stream.ReadDir(2) })
	stream.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		directory.Close()
		return false, readErr
	}
	if len(entries) != 1 || entries[0].Name() != namespaceMarker {
		directory.Close()
		return false, nil
	}
	err = fileCall(ctx, func() error { return directory.Remove(namespaceMarker) })
	directory.Close()
	if err != nil {
		return false, err
	}
	if err := fileCall(ctx, func() error { return parent.Remove(record.Name) }); err != nil {
		// Put the marker back so the namespace stays usable.
		return false, errors.Join(err, restoreNamespaceMarker(context.WithoutCancel(ctx), parent, record))
	}
	return true, syncTempNamespaceIn(context.WithoutCancel(ctx), parent)
}

func restoreNamespaceMarker(ctx context.Context, parent *os.Root, record LocalTempNamespace) error {
	directory, err := fileValue(ctx, func() (*os.Root, error) { return parent.OpenRoot(record.Name) })
	if err != nil {
		return err
	}
	defer directory.Close()
	return writeNamespaceMarker(ctx, directory, record.Owner, record.ID)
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
