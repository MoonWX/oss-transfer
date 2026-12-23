// Package transferstore implements object I/O. It does not own task scheduling,
// durable completion records, or retrying an object after process termination.
package transferstore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"
)

var (
	ErrNotFound           = errors.New("object not found")
	ErrInvalidKey         = errors.New("invalid object key")
	ErrInvalidCursor      = errors.New("invalid listing cursor")
	ErrSourceChanged      = errors.New("source changed")
	ErrDestinationChanged = errors.New("destination changed before publication")
	ErrSizeMismatch       = errors.New("object size mismatch")
	ErrUnsupported        = errors.New("unsupported storage option")
)

// ETag is an opaque version fingerprint, not a content hash. For a local file it
// includes identity, size, and modification time; it is not a filesystem snapshot.
type Object struct {
	// PendingURL means discovery could not establish an HTTP source identity.
	// It is never a zero-length file. Resolve it before any destination I/O.
	PendingURL         *URLCheck         `json:"pendingUrl,omitempty"`
	Key                string            `json:"key"`
	Size               int64             `json:"size"`
	ModifiedAt         time.Time         `json:"modifiedAt"`
	ETag               string            `json:"etag,omitempty"`
	VersionID          string            `json:"versionId,omitempty"`
	ContentType        string            `json:"contentType,omitempty"`
	ContentEncoding    string            `json:"contentEncoding,omitempty"`
	ContentDisposition string            `json:"contentDisposition,omitempty"`
	CacheControl       string            `json:"cacheControl,omitempty"`
	StorageClass       string            `json:"storageClass,omitempty"`
	ExpiresAt          time.Time         `json:"expiresAt,omitempty"`
	LifecycleExpiresAt time.Time         `json:"lifecycleExpiresAt,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
}

type ListOptions struct {
	// URLCheck lets discovery defer a per-URL HEAD error to the object
	// ledger, preserving the time filter for a later successful retry.
	URLCheck *URLCheck
	// IncludeKey lets a manifest omit an excluded key before fetching its
	// metadata. The scanner always checks the filter again before committing.
	IncludeKey func(string) bool

	Prefix string
	// StartAfter excludes keys less than or equal to this bytewise key. Keep
	// the same value when continuing a cursor; it is part of the cursor scope.
	StartAfter string
	Cursor     string
	Limit      int
	// Done, when set, reports which of keys the caller has already committed
	// in this pass of a scan. A local scan consumes such a key without looking
	// it up again, so a replayed page neither repeats that work nor fails on a
	// file that changed after it was committed. A local scan asks for at most
	// 1,024 keys at a time, in scan order; the answer has one entry per key.
	Done func(keys []string) ([]bool, error)
	// Activity, when set, receives a local scan's live progress.
	Activity *ScanActivity
}

type Page struct {
	Objects    []Object `json:"objects"`
	NextCursor string   `json:"nextCursor,omitempty"`
	// Streamed marks a local cursor naming a directory that was examined in
	// readdir order. Resuming it looks every name after its position up
	// again, unless ListOptions.Done reports the files already committed.
	Streamed bool `json:"streamed,omitempty"`
}

// CheckpointScanner streams bounded source pages with a durable-resume cursor.
// NextCursor is empty only on the final page; empty intermediate pages can
// advance traversal over directories or excluded entries. Callers must save a
// cursor together with all preceding output, never ahead of it. The source
// waits for each callback before reading another page. This is a live traversal,
// not a snapshot or a change feed for objects behind the saved position.
type CheckpointScanner interface {
	ScanPages(context.Context, ListOptions, func(Page) error) error
}

type OpenOptions struct {
	// Expected is the prior LIST/HEAD result. A mismatch fails before returning
	// data. S3 additionally sends If-Match (and VersionId when available).
	Expected *Object
}

type WriteOptions struct {
	// Size must be exact and nonnegative. Unknown-length streams are rejected.
	Size      int64
	Overwrite bool
	// DestinationAbsent avoids a redundant S3 HEAD after the caller checked the
	// destination. It is only a hint: conditional publication still prevents
	// replacing a concurrently created object when Overwrite is false.
	DestinationAbsent bool
	// ReplaceOnly binds an authorized overwrite to the object observed at
	// the destination. Never retry a failed condition as an unconditional write.
	ReplaceOnly        *Object
	ContentType        string
	ContentEncoding    string
	ContentDisposition string
	CacheControl       string
	Metadata           map[string]string
	// Ranges lets a ranged write (S3 multipart, or a large Local file) fetch
	// each part independently. Each
	// reader must yield exactly length bytes of the pinned source, then EOF;
	// a failed read may be repeated with a new reader. Input is still required
	// and is used by any path that streams.
	Ranges RangeFunc
	// RangeBudget, when set, reports the limits every range fetch waits on
	// as they are now. A ranged write holds at most about one second of that
	// budget in fetched chunks and checks it again before each further range,
	// so a lower limit shrinks the window at once; it streams Input when that
	// second covers fewer than two chunks as the write starts. Nil means the
	// fetches wait on no limit.
	RangeBudget func() RangeBudget
	// Progress, when set, receives the write's destination-side progress
	// from a store that implements ProgressReporter. Nil counts nothing.
	Progress WriteProgress
	// BeforeFinalize is an optional blocking admission point, called once
	// outside all file gates after the last byte and EOF/parts checks.
	// An error aborts the unpublished write with normal staging cleanup.
	BeforeFinalize func(context.Context) error
	// FileSynced observes a successful sync before the local publish.
	FileSynced func()
}

// RangeBudget is what the source reads of one object may take on this node:
// bytes per second, the lower of the task's share and the node bandwidth
// limit, and the task's object GETs per second. Zero means unlimited.
type RangeBudget struct {
	BytesPerSecond    int64
	RequestsPerSecond float64
}

// Window is the most bytes of chunk-sized ranges that this budget fetches in
// about one second, or 0 when neither limit bounds the fetches. A chunk held
// while its fetch waits on the limiter therefore pins at most about one
// second of the task's share, however slowly that share drains.
func (b RangeBudget) Window(chunk int64) int64 {
	window := int64(0)
	if b.BytesPerSecond > 0 {
		window = b.BytesPerSecond
	}
	if b.RequestsPerSecond > 0 && chunk > 0 {
		requests := int64(math.Min(b.RequestsPerSecond*float64(chunk), math.MaxInt64/2))
		if window == 0 || requests < window {
			window = max(1, requests)
		}
	}
	return window
}

type RangeFunc func(ctx context.Context, offset, length int64) (io.ReadCloser, error)

// RangeSource reads one pinned source version in independent byte ranges. It
// is safe for concurrent use. A range read after the source changed fails with
// ErrSourceChanged instead of returning bytes from another version.
type RangeSource interface {
	OpenRange(ctx context.Context, offset, length int64) (io.ReadCloser, error)
	Close() error
}

// RangeOpener is implemented by sources that support ranged reads. Expected
// is checked as in Open. ErrUnsupported means this object or provider cannot
// serve ranges, and the caller should stream it with Open instead.
type RangeOpener interface {
	OpenRanges(ctx context.Context, key string, options OpenOptions) (RangeSource, Object, error)
}

// RangeWriter reports whether Write would use WriteOptions.Ranges for an
// object of this size. Callers skip the extra range setup when it would not.
type RangeWriter interface {
	RangedWrite(size int64) bool
}

// BudgetedRangeWriter reports whether Write would still fetch an object of
// this size in ranges with WriteOptions.RangeBudget reporting budget. A
// target without it ignores the budget and streams every throttled object.
type BudgetedRangeWriter interface {
	RangedWriteWithin(size int64, budget RangeBudget) bool
}

type WriteResult struct {
	Object  Object
	Skipped bool
	// Committed can be true with an error if publication succeeded but a later
	// durability check failed. The caller must not treat this as an absent object.
	Committed bool
}

type Store interface {
	List(context.Context, ListOptions) (Page, error)
	// Scan streams discovery with synchronous callback backpressure. Transfer
	// execution must use this instead of repeatedly paging a local filesystem.
	Scan(context.Context, ListOptions, func(Object) error) error
	Stat(context.Context, string) (Object, error)
	Open(context.Context, string, OpenOptions) (io.ReadCloser, Object, error)
	// Write never closes input on success. Cancellation closes input if it
	// implements io.Closer, so an in-flight read can be interrupted. Otherwise
	// input itself must honor cancellation; an arbitrary blocking io.Reader
	// cannot safely be interrupted by this package.
	Write(context.Context, string, io.Reader, WriteOptions) (WriteResult, error)
	Close() error
}

func pageLimit(limit int) (int, error) {
	if limit == 0 {
		return 1000, nil
	}
	if limit < 1 || limit > 1000 {
		return 0, fmt.Errorf("listing limit must be between 1 and 1000")
	}
	return limit, nil
}

type cursor struct {
	Kind, Scope, Prefix, StartAfter, Position string
}

func makeCursor(kind, scope, prefix, startAfter, position string) string {
	data, _ := json.Marshal(cursor{kind, scope, prefix, startAfter, position})
	return base64.RawURLEncoding.EncodeToString(data)
}

func readCursor(value, kind, scope, prefix, startAfter string) (string, error) {
	if value == "" {
		return "", nil
	}
	if len(value) > 32768 {
		return "", ErrInvalidCursor
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return "", ErrInvalidCursor
	}
	var c cursor
	if json.Unmarshal(data, &c) != nil || c.Kind != kind || c.Scope != scope || c.Prefix != prefix || c.StartAfter != startAfter || c.Position == "" {
		return "", ErrInvalidCursor
	}
	return c.Position, nil
}

// EqualETag ignores only the enclosing HTTP quotes. Some S3 providers omit
// them in LIST XML while returning them in HEAD/GET headers. The opaque value
// remains case-sensitive, including multipart suffixes.
func EqualETag(left, right string) bool {
	if left == right {
		return true
	}
	if left == "" || right == "" {
		return false
	}
	return unquoteETag(left) == unquoteETag(right)
}

func unquoteETag(value string) string {
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return value[1 : len(value)-1]
	}
	return value
}

func (options WriteOptions) validateReplacement(key string) error {
	if prior := options.ReplaceOnly; prior != nil {
		if !options.Overwrite || options.DestinationAbsent || prior.Key != key || prior.Size < 0 || unquoteETag(prior.ETag) == "" {
			return fmt.Errorf("%w: invalid destination condition", ErrUnsupported)
		}
	}
	return nil
}

func checkReplacement(actual Object, err error, prior *Object) error {
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrDestinationChanged
		}
		return err
	}
	if checkExpected(actual, prior) != nil || actual.VersionID != prior.VersionID {
		return ErrDestinationChanged
	}
	return nil
}

func checkExpected(actual Object, expected *Object) error {
	if expected == nil {
		return nil
	}
	if actual.Key != expected.Key || actual.Size != expected.Size ||
		(expected.ETag != "" && !EqualETag(actual.ETag, expected.ETag)) ||
		(expected.VersionID != "" && actual.VersionID != expected.VersionID) ||
		(expected.ETag == "" && expected.VersionID == "" && !expected.ModifiedAt.IsZero() && !actual.ModifiedAt.Equal(expected.ModifiedAt)) {
		return ErrSourceChanged
	}
	return nil
}

func copyMetadata(input map[string]string) map[string]string {
	if input == nil {
		return nil
	}
	result := make(map[string]string, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	if cancelled := r.ctx.Err(); cancelled != nil {
		return n, cancelled
	}
	return n, err
}

func interruptInput(ctx context.Context, input io.Reader) func() {
	closer, ok := input.(io.Closer)
	if !ok {
		return func() {}
	}
	stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
	return func() { stop() }
}

// requireEOF rejects both short and oversized sources before destination commit.
func requireEOF(reader io.Reader) error {
	var one [1]byte
	n, err := io.ReadFull(reader, one[:])
	if n != 0 {
		return fmt.Errorf("%w: source exceeds declared length", ErrSizeMismatch)
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

type cancelReadCloser struct {
	ctx    context.Context
	reader io.ReadCloser
	stop   func() bool
	onEOF  func() error
	once   sync.Once
	err    error
}

func cancellable(ctx context.Context, reader io.ReadCloser, onEOF func() error) io.ReadCloser {
	result := &cancelReadCloser{ctx: ctx, reader: reader, onEOF: onEOF}
	result.stop = context.AfterFunc(ctx, result.closeReader)
	return result
}

func (r *cancelReadCloser) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	if cancelled := r.ctx.Err(); cancelled != nil {
		return n, cancelled
	}
	if errors.Is(err, io.EOF) && r.onEOF != nil {
		if changed := r.onEOF(); changed != nil {
			return n, changed
		}
	}
	return n, err
}

func (r *cancelReadCloser) Close() error {
	r.stop()
	r.closeReader()
	return r.err
}

func (r *cancelReadCloser) closeReader() {
	r.once.Do(func() { r.err = r.reader.Close() })
}
