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
	"sync"
)

func (s *S3) readPart(ctx context.Context, reader io.Reader, size, memoryLimit int64, progress WriteProgress) (*partBody, error) {
	resident := size
	if size > memoryLimit {
		resident = 256 * 1024
	}
	release, err := acquireUploadMemory(ctx, s.uploadMemory, resident, progress)
	if err != nil {
		return nil, err
	}
	retained := false
	defer func() {
		if !retained {
			release()
		}
	}()
	body, err := s.readPartPayload(ctx, reader, size, memoryLimit)
	if err != nil {
		return nil, err
	}
	if size <= memoryLimit {
		body.release = release
		retained = true
	}
	// Disk parts retain no payload buffer after the copy has finished.
	return body, nil
}

func (s *S3) readPartPayload(ctx context.Context, reader io.Reader, size, memoryLimit int64) (*partBody, error) {
	if size <= memoryLimit || s.tempRegistry == nil {
		return readPartWithLimit(reader, size, s.spoolDirectory, memoryLimit)
	}
	body, err := newTrackedSpool(ctx, s.spoolDirectory, s.tempRegistry)
	if err != nil {
		return nil, err
	}
	count, err := io.CopyBuffer(gatedWriter{ctx, body.file}, io.LimitReader(reader, size), make([]byte, 256*1024))
	if err == nil && count != size {
		err = fmt.Errorf("%w: source shorter than declared length", ErrSizeMismatch)
	}
	if err == nil {
		_, err = body.file.Seek(0, io.SeekStart)
	}
	if err != nil {
		return nil, errors.Join(err, body.close())
	}
	return body, nil
}

func newTrackedSpool(ctx context.Context, spool string, registry LocalTempRegistry) (*partBody, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validHex(registry.OwnerID(), 32) {
		return nil, ErrTempIdentity
	}
	if spool == "" {
		spool = os.TempDir()
	}
	absolute, err := filepath.Abs(spool)
	if err != nil {
		return nil, err
	}
	if err := fileCall(ctx, func() error { return os.MkdirAll(absolute, 0700) }); err != nil {
		return nil, err
	}
	directory, err := fileValue(ctx, func() (*os.Root, error) { return os.OpenRoot(absolute) })
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		directory.Close()
		return nil, err
	}
	id := hex.EncodeToString(nonce[:])
	name := trackedTempName(registry.OwnerID(), id)
	file, err := fileValue(ctx, func() (*os.File, error) { return directory.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600) })
	if err != nil {
		directory.Close()
		return nil, err
	}
	registered := false
	var once sync.Once
	var cleanupError error
	body := &partBody{reader: gatedFileBody{ctx, file}, file: file, name: filepath.Join(absolute, name)}
	body.cleanup = func() error {
		once.Do(func() {
			closeErr := closeLocal(ctx, file)
			removeErr := fileCall(context.WithoutCancel(ctx), func() error { return directory.Remove(name) })
			if errors.Is(removeErr, fs.ErrNotExist) {
				removeErr = nil
			}
			var forgetErr error
			if removeErr == nil && registered {
				forgetErr = registry.Forget(context.WithoutCancel(ctx), id)
			}
			cleanupError = errors.Join(closeErr, removeErr, forgetErr, directory.Close())
		})
		return cleanupError
	}
	parentInfo, err := fileValue(ctx, func() (fs.FileInfo, error) { return directory.Stat(".") })
	if err != nil {
		return nil, errors.Join(err, body.close())
	}
	parentIdentity, err := identityValue(ctx, func() (string, error) { return storageIdentity(directory, ".", parentInfo) })
	if err != nil {
		return nil, errors.Join(err, body.close())
	}
	info, err := fileValue(ctx, file.Stat)
	if err != nil {
		return nil, errors.Join(err, body.close())
	}
	identity, err := identityValue(ctx, func() (string, error) { return openedIdentity(file, info) })
	if err != nil {
		return nil, errors.Join(err, body.close())
	}
	record := LocalTempRecord{Owner: registry.OwnerID(), ID: id, ParentPath: absolute, ParentIdentity: parentIdentity, Name: name, FileIdentity: identity}
	if err := registry.Register(ctx, record); err != nil {
		return nil, errors.Join(err, body.close())
	}
	registered = true
	return body, nil
}

// gatedFileBody is a spool file an upload reads inside the file gate. It
// keeps the random access the request replay needs (see s3RequestReplay).
type gatedFileBody struct {
	ctx  context.Context
	file *os.File
}

func (b gatedFileBody) Read(p []byte) (int, error) { return gatedReader{b.ctx, b.file}.Read(p) }
func (b gatedFileBody) ReadAt(p []byte, offset int64) (int, error) {
	return gatedReaderAt{b.ctx, b.file}.ReadAt(p, offset)
}
func (b gatedFileBody) Seek(offset int64, whence int) (int64, error) {
	return b.file.Seek(offset, whence)
}
