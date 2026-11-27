package transferstore

import (
	"context"
	"io"
	"sync/atomic"
)

// Go does not poll regular files: a goroutine blocked in open, read, write,
// fsync, stat, link, rename or a directory read holds an operating system
// thread for as long as the call blocks. Without a bound, a disk slower than
// the network, an fsync queue or a stalled mount would pile up one thread per
// concurrent object, until the process cannot create another thread and
// exits. The file gate bounds the goroutines inside such calls for the whole
// process, so the threads stay bounded however many objects move at once.
//
// A token is held for one call (or one short sequence of calls on the same
// file or directory, such as an MkdirAll), never while waiting for the local
// I/O limiter, the network, an object slot or another token: callers take
// the limiter first, then the token, make the call and give the token back.

// Bounds of the file gate (see FileCallsFor).
const (
	MinFileCalls = 64
	MaxFileCalls = 512
)

// unknownThreadLimit stands for a process thread limit that cannot be read or
// is unlimited: the Go runtime's own default limit.
const unknownThreadLimit = 10000

// FileCallsFor is the file gate's size for a process that may have at most
// threads operating system threads (0 when unknown or unlimited): a third of
// them, from MinFileCalls to MaxFileCalls.
func FileCallsFor(threads int) int {
	if threads <= 0 {
		threads = unknownThreadLimit
	}
	return min(MaxFileCalls, max(MinFileCalls, threads/3))
}

type fileGate struct {
	tokens  chan struct{}
	waiting atomic.Int64
	// held, in tests, runs inside the gate before each call.
	held func()
}

var files atomic.Pointer[fileGate]

func init() { SetFileCalls(MaxFileCalls) }

// SetFileCalls sets how many goroutines of this process may be inside local
// file calls at once. Calls already inside keep their tokens.
func SetFileCalls(n int) { files.Store(&fileGate{tokens: make(chan struct{}, max(1, n))}) }

// FileCalls reports the file gate's size, the calls inside it and the calls
// waiting to enter.
func FileCalls() (size, inside, waiting int) {
	g := files.Load()
	return cap(g.tokens), len(g.tokens), int(g.waiting.Load())
}

// enterFiles takes a token of the file gate, waiting while every token is
// held, unless ctx ends first. The caller gives it back with leave.
func enterFiles(ctx context.Context) (*fileGate, error) {
	g := files.Load()
	select {
	case g.tokens <- struct{}{}:
	default:
		g.waiting.Add(1)
		select {
		case g.tokens <- struct{}{}:
			g.waiting.Add(-1)
		case <-ctx.Done():
			g.waiting.Add(-1)
			return nil, context.Cause(ctx)
		}
	}
	if g.held != nil {
		g.held()
	}
	return g, nil
}

func (g *fileGate) leave() { <-g.tokens }

// fileValue makes one local file call inside the file gate.
func fileValue[T any](ctx context.Context, call func() (T, error)) (T, error) {
	g, err := enterFiles(ctx)
	if err != nil {
		var zero T
		return zero, err
	}
	defer g.leave()
	return call()
}

// fileCall makes one local file call inside the file gate.
func fileCall(ctx context.Context, call func() error) error {
	_, err := fileValue(ctx, func() (struct{}, error) { return struct{}{}, call() })
	return err
}

// identityValue makes a call that reads a file's identity: a local file call
// only where the identity needs an open handle (see localIdentityOpens).
func identityValue[T any](ctx context.Context, call func() (T, error)) (T, error) {
	if !localIdentityOpens {
		return call()
	}
	return fileValue(ctx, call)
}

// gatedReader reads a local file one call at a time inside the file gate.
type gatedReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r gatedReader) Read(p []byte) (int, error) {
	g, err := enterFiles(r.ctx)
	if err != nil {
		return 0, err
	}
	defer g.leave()
	return r.reader.Read(p)
}

// gatedReadCloser is a gatedReader whose Close is a local file call too; it
// waits for the gate even after ctx ends, so the file is always closed.
type gatedReadCloser struct {
	gatedReader
	closer io.Closer
}

func gateReadCloser(ctx context.Context, file io.ReadCloser) io.ReadCloser {
	return gatedReadCloser{gatedReader{ctx, file}, file}
}

func (r gatedReadCloser) Close() error {
	return fileCall(context.WithoutCancel(r.ctx), r.closer.Close)
}

// gatedReaderAt reads ranges of a local file inside the file gate.
type gatedReaderAt struct {
	ctx    context.Context
	reader io.ReaderAt
}

func (r gatedReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	g, err := enterFiles(r.ctx)
	if err != nil {
		return 0, err
	}
	defer g.leave()
	return r.reader.ReadAt(p, offset)
}

// gatedWriter writes a local file one call at a time inside the file gate.
type gatedWriter struct {
	ctx    context.Context
	writer io.Writer
}

func (w gatedWriter) Write(p []byte) (int, error) {
	g, err := enterFiles(w.ctx)
	if err != nil {
		return 0, err
	}
	defer g.leave()
	return w.writer.Write(p)
}

// closeLocal closes a local file inside the file gate, waiting for it even
// after ctx ends.
func closeLocal(ctx context.Context, closer io.Closer) error {
	return fileCall(context.WithoutCancel(ctx), closer.Close)
}
