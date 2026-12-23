package transferstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/mountguard"
)

type Local struct {
	root         *os.Root
	scope        string
	rootPath     string
	rootIdentity string
	tempRegistry LocalTempRegistry
	ranged       LocalRangedOptions
	localIO      LocalIOLimiter
	scanTuning   *localScanTuning // nil outside tests
}

// NewLocal opens an existing directory. It never creates the storage root.
// os.Root confines filesystem operations even if a path component is replaced
// with a symlink concurrently. Directory bind mounts remain an operator concern.
func NewLocal(root string) (*Local, error) {
	r, err := mountguard.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	info, err := r.Stat(".")
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	// Listing cursors survive reopening and directory mtime changes.
	identity, err := storageIdentity(r, ".", info)
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	return &Local{root: r, scope: absolute + identity, rootPath: absolute, rootIdentity: identity, ranged: LocalRangedOptions{MinSize: defaultRangedMinSize, ChunkSize: defaultLocalChunkSize, PartConcurrency: defaultLocalPartConcurrency}}, nil
}

// RootIdentity identifies the open directory on this Agent, even if a
// different directory later appears at the configured path.
func (s *Local) RootIdentity() string { return s.rootIdentity }

func (s *Local) Close() error { return s.root.Close() }

func localKey(key string, allowDirectory bool) (string, error) {
	if allowDirectory {
		key = strings.TrimSuffix(key, "/")
	}
	if key == "" || key == "." || strings.ContainsAny(key, "\\\x00") ||
		strings.HasPrefix(key, "/") || path.Clean(key) != key {
		return "", ErrInvalidKey
	}
	for _, component := range strings.Split(key, "/") {
		if component == ".." || component == "." || component == "" {
			return "", ErrInvalidKey
		}
	}
	if err := platformKey(key); err != nil {
		return "", err
	}
	return key, nil
}

// fingerprint uses only stable stat fields. Access time is deliberately excluded.
func fileIdentity(info fs.FileInfo) string {
	identity := ""
	value := reflect.ValueOf(info.Sys())
	if value.IsValid() && value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.IsValid() && value.Kind() == reflect.Struct {
		for _, field := range []string{"Dev", "Ino"} {
			v := value.FieldByName(field)
			if v.IsValid() && v.CanUint() {
				identity += fmt.Sprintf("/%d", v.Uint())
			} else if v.IsValid() && v.CanInt() {
				identity += fmt.Sprintf("/%d", v.Int())
			}
		}
	}
	return identity
}

func fingerprint(info fs.FileInfo) string {
	return identityFingerprint(info, fileIdentity(info))
}

func identityFingerprint(info fs.FileInfo, identity string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d/%d", identity, info.Size(), info.ModTime().UnixNano(), info.Mode())))
	return "local:" + hex.EncodeToString(sum[:])
}

func localObject(key string, info fs.FileInfo) Object {
	return Object{Key: key, Size: info.Size(), ModifiedAt: info.ModTime(), ETag: fingerprint(info)}
}

func localError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

func (s *Local) Stat(ctx context.Context, key string) (Object, error) {
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	name, err := localKey(key, true)
	if err != nil {
		return Object{}, err
	}
	if err := s.localOperation(ctx); err != nil {
		return Object{}, err
	}
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return s.root.Lstat(name) })
	if err != nil {
		return Object{}, localError(err)
	}
	if strings.HasSuffix(key, "/") && info.IsDir() {
		object, err := identityValue(ctx, func() (Object, error) { return storageObject(s.root, name, info) })
		object.Key, object.Size = key, 0
		return object, err
	}
	if !info.Mode().IsRegular() {
		return Object{}, fmt.Errorf("%w: source is not a regular file", ErrInvalidKey)
	}
	return identityValue(ctx, func() (Object, error) { return storageObject(s.root, key, info) })
}

// walkCompare matches WalkDir's sorted, depth-first ordering. Raw string
// comparison would incorrectly order a/child after a.txt and lose resume items.
func walkCompare(left, right string) int {
	a, b := strings.Split(left, "/"), strings.Split(right, "/")
	for i := 0; i < len(a) && i < len(b); i++ {
		if difference := strings.Compare(a[i], b[i]); difference != 0 {
			return difference
		}
	}
	return len(a) - len(b)
}

func (s *Local) List(ctx context.Context, options ListOptions) (Page, error) {
	limit, err := pageLimit(options.Limit)
	if err != nil {
		return Page{}, err
	}
	if options.Prefix != "" {
		if _, err := localKey(options.Prefix, true); err != nil {
			return Page{}, err
		}
	}
	after, err := readCursor(options.Cursor, "local", s.scope, options.Prefix, options.StartAfter)
	if err != nil {
		return Page{}, err
	}
	if after != "" {
		if _, err := localKey(after, false); err != nil {
			return Page{}, ErrInvalidCursor
		}
	}
	page := Page{Objects: make([]Object, 0, limit)}
	err = fs.WalkDir(s.root.FS(), ".", func(key string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		// Symlinks and special files are not migration objects, as in the legacy scanner.
		if key != "." && entry.IsDir() && isLocalTempNamespace(ctx, s.root, key) {
			return fs.SkipDir
		}
		if entry.IsDir() {
			// WalkDir reads the directory after this call returns.
			if err := s.localOperation(ctx); err != nil {
				return err
			}
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !strings.HasPrefix(key, options.Prefix) ||
			(options.StartAfter != "" && key <= options.StartAfter) ||
			(after != "" && walkCompare(key, after) <= 0) {
			return nil
		}
		info, err := fileValue(ctx, entry.Info)
		if err != nil {
			return err
		}
		probe, err := isSharedProbeFile(ctx, s.root, key, info)
		if err != nil || probe {
			return err
		}
		if len(page.Objects) == limit {
			page.NextCursor = makeCursor("local", s.scope, options.Prefix, options.StartAfter, page.Objects[limit-1].Key)
			return fs.SkipAll
		}
		object, err := identityValue(ctx, func() (Object, error) { return storageObject(s.root, key, info) })
		if err != nil {
			return err
		}
		page.Objects = append(page.Objects, object)
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	return page, nil
}

// Scan performs one sorted depth-first walk. List is intended for interactive
// browsing, while this method keeps discovery linear for large local trees.
func (s *Local) Scan(ctx context.Context, options ListOptions, emit func(Object) error) error {
	if emit == nil {
		return errors.New("scan callback is required")
	}
	if options.Prefix != "" {
		if _, err := localKey(options.Prefix, true); err != nil {
			return err
		}
	}
	after, err := readCursor(options.Cursor, "local", s.scope, options.Prefix, options.StartAfter)
	if err != nil {
		return err
	}
	return fs.WalkDir(s.root.FS(), ".", func(key string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if key != "." && entry.IsDir() && isLocalTempNamespace(ctx, s.root, key) {
			return fs.SkipDir
		}
		if entry.IsDir() {
			// WalkDir reads the directory after this call returns.
			if err := s.localOperation(ctx); err != nil {
				return err
			}
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !strings.HasPrefix(key, options.Prefix) ||
			(options.StartAfter != "" && key <= options.StartAfter) || (after != "" && walkCompare(key, after) <= 0) {
			return nil
		}
		info, err := fileValue(ctx, entry.Info)
		if err != nil {
			return err
		}
		probe, err := isSharedProbeFile(ctx, s.root, key, info)
		if err != nil || probe {
			return err
		}
		object, err := identityValue(ctx, func() (Object, error) { return storageObject(s.root, key, info) })
		if err != nil {
			return err
		}
		return emit(object)
	})
}

func (s *Local) Open(ctx context.Context, key string, options OpenOptions) (io.ReadCloser, Object, error) {
	file, info, object, err := s.openPinned(ctx, key, options)
	if err != nil {
		return nil, Object{}, err
	}
	reader := cancellable(ctx, s.pacedReader(ctx, gateReadCloser(ctx, file)), func() error { return verifyPinned(ctx, key, file, info, object) })
	return reader, object, nil
}

// OpenRanges serves concurrent ReadAt ranges from one pinned handle. Each range
// repeats Open's EOF identity check when it finishes, so a change during the
// copy fails the range that observes it.
func (s *Local) OpenRanges(ctx context.Context, key string, options OpenOptions) (RangeSource, Object, error) {
	file, info, object, err := s.openPinned(ctx, key, options)
	if err != nil {
		return nil, Object{}, err
	}
	return &localRanges{store: s, ctx: ctx, key: key, file: file, info: info, object: object}, object, nil
}

func (s *Local) openPinned(ctx context.Context, key string, options OpenOptions) (*os.File, os.FileInfo, Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, Object{}, err
	}
	name, err := localKey(key, false)
	if err != nil {
		return nil, nil, Object{}, err
	}
	if err := s.localOperation(ctx); err != nil {
		return nil, nil, Object{}, err
	}
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return s.root.Lstat(name) })
	if err != nil {
		return nil, nil, Object{}, localError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, Object{}, fmt.Errorf("%w: source is not a regular file", ErrInvalidKey)
	}
	file, err := fileValue(ctx, func() (*os.File, error) { return s.root.Open(name) })
	if err != nil {
		return nil, nil, Object{}, localError(err)
	}
	beforeOpen := info
	info, err = fileValue(ctx, file.Stat)
	if err != nil || !info.Mode().IsRegular() {
		_ = closeLocal(ctx, file)
		if err == nil {
			err = ErrInvalidKey
		}
		return nil, nil, Object{}, err
	}
	if !os.SameFile(beforeOpen, info) {
		_ = closeLocal(ctx, file)
		return nil, nil, Object{}, ErrSourceChanged
	}
	object, err := identityValue(ctx, func() (Object, error) { return openedObject(key, file, info) })
	if err != nil {
		_ = closeLocal(ctx, file)
		return nil, nil, Object{}, err
	}
	if err := checkExpected(object, options.Expected); err != nil {
		_ = closeLocal(ctx, file)
		return nil, nil, Object{}, err
	}
	return file, info, object, nil
}

func verifyPinned(ctx context.Context, key string, file *os.File, info os.FileInfo, object Object) error {
	latest, err := fileValue(ctx, file.Stat)
	if err != nil {
		return err
	}
	if !os.SameFile(info, latest) {
		return ErrSourceChanged
	}
	actual, err := identityValue(ctx, func() (Object, error) { return openedObject(key, file, latest) })
	if err != nil {
		return err
	}
	return checkExpected(actual, &object)
}

type localRanges struct {
	store  *Local
	ctx    context.Context
	key    string
	file   *os.File
	info   os.FileInfo
	object Object
}

func (r *localRanges) Close() error { return closeLocal(r.ctx, r.file) }

func (r *localRanges) OpenRange(ctx context.Context, offset, length int64) (io.ReadCloser, error) {
	if offset < 0 || length <= 0 || offset > r.object.Size-length {
		return nil, errors.New("source range is outside the object")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Closing a range must not close the shared handle.
	section := r.store.pacedReader(ctx, io.NopCloser(io.NewSectionReader(gatedReaderAt{ctx, r.file}, offset, length)))
	return cancellable(ctx, section, func() error { return verifyPinned(ctx, r.key, r.file, r.info, r.object) }), nil
}

// Local filesystems have no portable compare-and-rename. Check again under
// the pinned parent after syncing the staged file, right before publication.
// External writers must still serialize changes to the same destination.
func checkLocalReplacement(directory *os.Root, base string, prior *Object) error {
	info, err := directory.Lstat(base)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrDestinationChanged
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrDestinationChanged
	}
	current, err := storageObject(directory, base, info)
	current.Key = prior.Key
	return checkReplacement(current, err, prior)
}

func (s *Local) Write(ctx context.Context, key string, input io.Reader, options WriteOptions) (result WriteResult, err error) {
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if options.Size < 0 || input == nil {
		return result, fmt.Errorf("nonnegative size and input are required")
	}
	name, err := localKey(key, true)
	if err != nil {
		return result, err
	}
	stop := interruptInput(ctx, input)
	defer stop()
	reader := contextReader{ctx, input}
	if err := options.validateReplacement(key); err != nil {
		return result, err
	}
	if strings.HasSuffix(key, "/") {
		if options.Size != 0 {
			return result, fmt.Errorf("%w: directory marker must be empty", ErrSizeMismatch)
		}
		if err := requireEOF(reader); err != nil {
			return result, err
		}
		if err := fileCall(ctx, func() error { return s.root.MkdirAll(name, 0o755) }); err != nil {
			return result, err
		}
		result.Object, err = s.Stat(ctx, key)
		result.Committed = err == nil
		return result, err
	}
	if prior, statErr := s.Stat(ctx, key); options.ReplaceOnly != nil {
		if err := checkReplacement(prior, statErr, options.ReplaceOnly); err != nil {
			return result, err
		}
	} else if statErr == nil {
		if !options.Overwrite {
			return WriteResult{Object: prior, Skipped: true}, nil
		}
	} else if !errors.Is(statErr, ErrNotFound) {
		return result, statErr
	}
	parent, base := path.Dir(name), path.Base(name)
	if err := fileCall(ctx, func() error { return s.root.MkdirAll(parent, 0o755) }); err != nil {
		return result, err
	}
	directory, err := fileValue(ctx, func() (*os.Root, error) { return s.root.OpenRoot(parent) })
	if err != nil {
		return result, err
	}
	defer directory.Close()
	temporaryDirectory := directory
	var verified LocalTempNamespace
	temporaryParentPath := filepath.Join(s.rootPath, filepath.FromSlash(parent))
	if registry, ok := s.tempRegistry.(LocalTempNamespaceRegistry); ok {
		namespace, namespaceErr := registry.PrepareNamespace(ctx, directory, temporaryParentPath)
		if namespaceErr != nil {
			return result, namespaceErr
		}
		if releaser, ok := registry.(LocalTempNamespaceReleaser); ok {
			// Deferred first, so it runs after the temporary file is gone.
			defer releaser.ReleaseNamespace(namespace)
		}
		temporaryDirectory, err = openLocalTempNamespace(ctx, directory, namespace)
		if err != nil {
			return result, err
		}
		defer temporaryDirectory.Close()
		verified = namespace
		temporaryParentPath = filepath.Join(temporaryParentPath, namespace.Name)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return result, err
	}
	temporary := ".oss-transfer-" + hex.EncodeToString(nonce[:]) + ".tmp"
	if s.tempRegistry != nil {
		if !validHex(s.tempRegistry.OwnerID(), 32) {
			return result, ErrTempIdentity
		}
		temporary = trackedTempName(s.tempRegistry.OwnerID(), hex.EncodeToString(nonce[:]))
	}
	if err := s.localOperation(ctx); err != nil {
		return result, err
	}
	file, err := fileValue(ctx, func() (*os.File, error) {
		return temporaryDirectory.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	})
	if err != nil {
		return result, err
	}
	createdInfo, statErr := fileValue(ctx, file.Stat)
	if statErr != nil {
		_ = closeLocal(ctx, file)
		return result, statErr
	}
	createdIdentity, identityErr := identityValue(ctx, func() (string, error) { return openedIdentity(file, createdInfo) })
	if identityErr != nil {
		_ = closeLocal(ctx, file)
		return result, identityErr
	}
	registered := false
	defer func() {
		_ = closeLocal(ctx, file)
		if _, removeErr := removeLocalTempEntry(context.WithoutCancel(ctx), temporaryDirectory, temporary, createdIdentity, false); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary file: %w", removeErr))
			return // Keep its durable entry if cleanup did not succeed.
		}
		if registered {
			if syncErr := temporaryDirectories.run(verified, func() error {
				return syncTempNamespaceIn(context.WithoutCancel(ctx), temporaryDirectory)
			}); syncErr != nil {
				err = errors.Join(err, fmt.Errorf("sync temporary cleanup: %w", syncErr))
				return // Keep the journal until removal is durable.
			}
			if forgetErr := s.tempRegistry.Forget(context.WithoutCancel(ctx), hex.EncodeToString(nonce[:])); forgetErr != nil {
				err = errors.Join(err, fmt.Errorf("clear temporary file record: %w", forgetErr))
			}
		}
	}()
	if s.tempRegistry != nil {
		parentInfo, statErr := fileValue(ctx, func() (fs.FileInfo, error) { return temporaryDirectory.Stat(".") })
		if statErr != nil {
			return result, statErr
		}
		parentIdentity, identityErr := identityValue(ctx, func() (string, error) { return storageIdentity(temporaryDirectory, ".", parentInfo) })
		if identityErr != nil {
			return result, identityErr
		}
		record := LocalTempRecord{Owner: s.tempRegistry.OwnerID(), ID: hex.EncodeToString(nonce[:]), ParentPath: temporaryParentPath, ParentIdentity: parentIdentity, Name: temporary, FileIdentity: createdIdentity}
		// Registration must commit before any input byte is written. A crash
		// before this barrier leaves an empty file inside the durably registered
		// private namespace, which startup recovery can safely remove.
		if err := s.tempRegistry.Register(ctx, record); err != nil {
			return result, err
		}
		registered = true
	}
	var sink io.Writer = gatedWriter{ctx, file}
	if options.Progress != nil {
		sink = &progressFile{file: sink, progress: options.Progress}
	}
	if options.Ranges != nil && s.RangedWrite(options.Size) && s.windowSlots(options.RangeBudget) >= 2 {
		// Ranges are fetched concurrently but appended in order, exactly as a
		// stream would be; the file is published only after every byte.
		if err := s.writeRanges(ctx, s.pacedWriter(ctx, sink), options.Ranges, options.Size, options.RangeBudget); err != nil {
			return result, err
		}
	} else {
		written, err := io.CopyBuffer(s.pacedWriter(ctx, sink), io.LimitReader(reader, options.Size), make([]byte, localCopyBufferFor(options.Size)))
		if err != nil {
			return result, err
		}
		if written != options.Size {
			return result, fmt.Errorf("%w: expected %d, read %d", ErrSizeMismatch, options.Size, written)
		}
		if err := requireEOF(reader); err != nil {
			return result, err
		}
	}
	if options.BeforeFinalize != nil {
		if err := options.BeforeFinalize(ctx); err != nil {
			return result, err
		}
	}
	if err := fileCall(ctx, file.Sync); err != nil {
		return result, err
	}
	if options.FileSynced != nil {
		options.FileSynced()
	}
	info, err := fileValue(ctx, file.Stat)
	if err != nil {
		return result, err
	}
	if info.Size() != options.Size {
		return result, fmt.Errorf("%w: expected %d, wrote %d", ErrSizeMismatch, options.Size, info.Size())
	}
	object, err := identityValue(ctx, func() (Object, error) { return openedObject(key, file, info) })
	if err != nil {
		return result, err
	}
	publicationIdentity, err := identityValue(ctx, func() (string, error) { return openedIdentity(file, info) })
	if err != nil {
		return result, err
	}
	if err := closeLocal(ctx, file); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// One token covers the publication's lookup, directory opens and rename
	// or link.
	if options.Overwrite {
		err = fileCall(ctx, func() error {
			if options.ReplaceOnly != nil {
				if err := checkLocalReplacement(directory, base, options.ReplaceOnly); err != nil {
					return err
				}
			}
			return publishTempAcrossRoots(temporaryDirectory, directory, temporary, base, true, publicationIdentity)
		})
	} else {
		// A hard link publishes a complete file without replacing a target created
		// concurrently. Rename alone would race SKIP on Unix.
		err = fileCall(ctx, func() error {
			return publishTempAcrossRoots(temporaryDirectory, directory, temporary, base, false, publicationIdentity)
		})
		if errors.Is(err, fs.ErrExist) {
			prior, statErr := s.Stat(ctx, key)
			return WriteResult{Object: prior, Skipped: statErr == nil}, statErr
		}
	}
	if err != nil {
		return result, err
	}
	result = WriteResult{Object: object, Committed: true}
	if !options.Overwrite {
		if _, err := removeLocalTempEntry(context.WithoutCancel(ctx), temporaryDirectory, temporary, createdIdentity, false); err != nil {
			return result, fmt.Errorf("object committed but temporary link removal failed: %w", err)
		}
	}
	if err := publishedDirectories.run(verified, func() error {
		return syncPublishedIn(context.WithoutCancel(ctx), directory, base)
	}); err != nil {
		return result, fmt.Errorf("object committed but publication sync failed: %w", err)
	}
	return result, nil
}

// syncPublishedIn makes a publication durable inside the file gate: one
// token for the directory's open, fsync and close.
func syncPublishedIn(ctx context.Context, directory *os.Root, name string) error {
	return fileCall(ctx, func() error { return syncPublished(directory, name) })
}

// syncTempNamespaceIn makes a staging directory's change durable inside the
// file gate.
func syncTempNamespaceIn(ctx context.Context, directory *os.Root) error {
	return fileCall(ctx, func() error { return syncTempNamespace(directory) })
}
