package transferstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const (
	minPartSize   int64 = 5 * 1024 * 1024
	maxPartSize   int64 = 5 * 1024 * 1024 * 1024
	maxMemoryPart int64 = 64 * 1024 * 1024
)

type S3Config struct {
	Endpoint, Region, Bucket           string
	AccessKey, SecretKey, SessionToken string
	PathStyle                          bool
	// Empty selects V4; v2 enables the compatible S3 HMAC-SHA1 signature.
	SignatureVersion string
	PartSize         int64
	// PartConcurrency bounds concurrent upload requests; default 4, maximum 16.
	PartConcurrency int
	// MaxBufferedBytes bounds part payload buffers per Write; default 32 MiB.
	// Larger streamed parts use disk spooling; ranged parts never do.
	MaxBufferedBytes int64
	// UploadMemory is shared by all S3 clients on one Agent. A full budget waits
	// before reading payloads; it never changes a memory part into a disk part.
	UploadMemory *UploadMemoryBudget
	// RangedReadMinSize is the smallest multipart object whose parts are read
	// as independent source ranges when the caller offers them. Ranged parts
	// are always resident in UploadMemory, so a nil budget disables them.
	// Zero selects 128 MiB; a negative value disables ranged reads.
	RangedReadMinSize int64
	// PartLender lets ranged uploads borrow part slots while the node is idle.
	PartLender *PartLender
	// A streamed part too large for the write buffer or 64 MiB is spooled here for retries.
	SpoolDirectory string
	// RetryMaxAttempts bounds attempts for ordinary retryable errors (default 3).
	RetryMaxAttempts int
	// Throttled requests (HTTP 429/503 or a throttling error code) have their
	// own limit: ThrottleRetryMaxAttempts attempts in total (default 10, at
	// least RetryMaxAttempts), waiting before retry n a random time below
	// ThrottleRetryBaseDelay·2^(n-1) (default 1 s), at most
	// ThrottleRetryMaxDelay (default 20 s). Transient failures (refused,
	// reset or timed-out connections, temporary DNS failures and HTTP 5xx)
	// share this limit and these ceilings, waiting at least half the ceiling.
	ThrottleRetryMaxAttempts                      int
	ThrottleRetryBaseDelay, ThrottleRetryMaxDelay time.Duration
	HTTPClient                                    *http.Client
}

type S3 struct {
	client                        *s3.Client
	retryer                       *s3Retryer
	bucket, scope, spoolDirectory string
	partSize                      int64
	partConcurrency               int
	maxBufferedBytes              int64
	uploadMemory                  *UploadMemoryBudget
	rangedMinSize                 int64
	partLender                    *PartLender
	connection                    S3ConnectionIdentity
	alias                         string
	uploadRegistry                S3UploadRegistry
	tempRegistry                  LocalTempRegistry
}

func NewS3(config S3Config) (*S3, error) {
	if config.SignatureVersion != "" && !strings.EqualFold(config.SignatureVersion, "v4") && !strings.EqualFold(config.SignatureVersion, "v2") {
		return nil, fmt.Errorf("%w: S3 signature version (use v2 or v4)", ErrUnsupported)
	}
	if config.PartConcurrency == 0 {
		config.PartConcurrency = 4
	}
	if config.PartConcurrency < 1 || config.PartConcurrency > 16 {
		return nil, errors.New("S3 part concurrency must be between 1 and 16")
	}
	if config.MaxBufferedBytes == 0 {
		config.MaxBufferedBytes = 32 * 1024 * 1024
	}
	if config.MaxBufferedBytes < 1024*1024 || config.MaxBufferedBytes > 1024*1024*1024 {
		return nil, errors.New("S3 buffered part budget must be between 1 MiB and 1 GiB")
	}
	if config.Bucket == "" || strings.ContainsAny(config.Bucket, "/\\\x00") || config.AccessKey == "" || config.SecretKey == "" {
		return nil, errors.New("S3 bucket and static credentials are required")
	}
	if config.Endpoint != "" {
		endpoint, err := url.Parse(config.Endpoint)
		if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") {
			return nil, errors.New("S3 endpoint must be an http or https origin")
		}
	}
	if config.Region == "" {
		config.Region = "us-east-1"
	}
	if config.PartSize == 0 {
		config.PartSize = 8 * 1024 * 1024
	}
	if config.PartSize < minPartSize || config.PartSize > maxPartSize {
		return nil, errors.New("S3 part size must be between 5 MiB and 5 GiB")
	}
	if config.RangedReadMinSize == 0 {
		config.RangedReadMinSize = defaultRangedMinSize
	}
	if config.RetryMaxAttempts == 0 {
		config.RetryMaxAttempts = 3
	}
	if config.RetryMaxAttempts < 1 || config.RetryMaxAttempts > 20 {
		return nil, errors.New("S3 retry attempts must be between 1 and 20")
	}
	if config.ThrottleRetryMaxAttempts == 0 {
		config.ThrottleRetryMaxAttempts = defaultThrottleRetryAttempts
	}
	if config.ThrottleRetryBaseDelay == 0 {
		config.ThrottleRetryBaseDelay = defaultThrottleRetryBase
	}
	if config.ThrottleRetryMaxDelay == 0 {
		config.ThrottleRetryMaxDelay = defaultThrottleRetryMax
	}
	if config.ThrottleRetryMaxAttempts < 1 || config.ThrottleRetryMaxAttempts > 100 || config.ThrottleRetryBaseDelay < 0 || config.ThrottleRetryMaxDelay < config.ThrottleRetryBaseDelay || config.ThrottleRetryMaxDelay > 10*time.Minute {
		return nil, errors.New("S3 throttling retries need 1–100 attempts and delays from 0 to 10 minutes")
	}
	retryer := newS3Retryer(config.RetryMaxAttempts, config.ThrottleRetryMaxAttempts, config.ThrottleRetryBaseDelay, config.ThrottleRetryMaxDelay)
	retryer.bucket = config.Bucket
	sdkConfig := aws.Config{
		Region:      config.Region,
		Credentials: credentials.NewStaticCredentialsProvider(config.AccessKey, config.SecretKey, config.SessionToken),
		Retryer:     func() aws.Retryer { return retryer },
	}
	if config.HTTPClient != nil {
		httpClient := *config.HTTPClient
		httpClient.Transport = S3CompatibleTransport(httpClient.Transport)
		sdkConfig.HTTPClient = &httpClient
	}
	client := s3.NewFromConfig(sdkConfig, func(o *s3.Options) {
		if config.HTTPClient == nil {
			endpoint, _ := url.Parse(config.Endpoint)
			if jdOSSHTTPS(endpoint) {
				if sdkClient, ok := o.HTTPClient.(*awshttp.BuildableClient); ok {
					o.HTTPClient = sdkClient.WithTransportOptions(configureS3HTTP1)
				}
			}
		}
		o.HTTPClient = &s3DiagnosticClient{next: o.HTTPClient, credentials: []string{config.AccessKey, config.SecretKey, config.SessionToken}}
		o.APIOptions = append(o.APIOptions, addS3RequestReplay, addS3RetryCount, addS3PublicationGuard)
		if config.Endpoint != "" {
			o.BaseEndpoint = aws.String(config.Endpoint)
		}
		o.UsePathStyle = config.PathStyle
		if strings.EqualFold(config.SignatureVersion, "v2") {
			endpointHost := ""
			if config.Endpoint != "" {
				endpoint, _ := url.Parse(config.Endpoint)
				endpointHost = endpoint.Hostname()
			}
			o.HTTPSignerV4 = signatureV2{bucket: config.Bucket, forcePathStyle: config.PathStyle, endpointHost: endpointHost}
		}
		// Do not introduce optional AWS checksum trailers into compatible S3 APIs.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	return &S3{client: client, retryer: retryer, bucket: config.Bucket, scope: config.Endpoint + "/" + config.Region + "/" + config.Bucket, partSize: config.PartSize, partConcurrency: config.PartConcurrency, maxBufferedBytes: config.MaxBufferedBytes, uploadMemory: config.UploadMemory, rangedMinSize: config.RangedReadMinSize, partLender: config.PartLender, spoolDirectory: config.SpoolDirectory, connection: s3ConnectionIdentity(config)}, nil
}

func (s *S3) Close() error { return nil }

// ReportsProgress: Write counts the bodies of its PutObject and UploadPart
// requests per HTTP attempt (requestMeter) into WriteOptions.Progress.
func (s *S3) ReportsProgress() bool { return true }

var _ ProgressReporter = (*S3)(nil)

func (s *S3) Scan(ctx context.Context, options ListOptions, emit func(Object) error) error {
	if emit == nil {
		return errors.New("scan callback is required")
	}
	return s.ScanPages(ctx, options, func(page Page) error {
		for _, object := range page.Objects {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := emit(object); err != nil {
				return err
			}
		}
		return nil
	})
}

// ScanPages exposes the continuation token at the same boundary as the objects
// it covers. The caller can persist both atomically before accepting the page.
// Empty pages are significant: a provider can advance its token without
// returning objects, and an empty final page must still mark the scan complete.
func (s *S3) ScanPages(ctx context.Context, options ListOptions, emit func(Page) error) error {
	if emit == nil {
		return errors.New("scan page callback is required")
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := s.List(ctx, options)
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = emit(page); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if page.NextCursor == "" {
			return nil
		}
		options.Cursor = page.NextCursor
	}
}

func s3Key(key string, allowEmpty bool) error {
	if (!allowEmpty && key == "") || len(key) > 1024 || strings.ContainsRune(key, '\x00') || !utf8.ValidString(key) {
		return ErrInvalidKey
	}
	return nil
}

func s3Error(err error) error {
	if err == nil {
		return nil
	}
	err = withS3ResponseDiagnostics(err)
	var apiError smithy.APIError
	if errors.As(err, &apiError) {
		switch apiError.ErrorCode() {
		case "NoSuchKey", "NotFound", "NoSuchVersion":
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		case "PreconditionFailed":
			return fmt.Errorf("%w: %w", ErrSourceChanged, err)
		}
	}
	return err
}

func isPrecondition(err error) bool {
	var apiError smithy.APIError
	return errors.As(err, &apiError) && apiError.ErrorCode() == "PreconditionFailed"
}

func (s *S3) List(ctx context.Context, options ListOptions) (Page, error) {
	limit, err := pageLimit(options.Limit)
	if err != nil {
		return Page{}, err
	}
	if err = s3Key(options.Prefix, true); err != nil {
		return Page{}, err
	}
	if err = s3Key(options.StartAfter, true); err != nil {
		return Page{}, err
	}
	token, err := readCursor(options.Cursor, "s3", s.scope, options.Prefix, options.StartAfter)
	if err != nil {
		return Page{}, err
	}
	input := &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Prefix: aws.String(options.Prefix), MaxKeys: aws.Int32(int32(limit))}
	if token != "" {
		input.ContinuationToken = aws.String(token)
	} else if options.StartAfter != "" {
		input.StartAfter = aws.String(options.StartAfter)
	}
	output, err := s.client.ListObjectsV2(ctx, input)
	if err != nil {
		// A saved token cannot be replaced with a last-key guess: some S3
		// listings are unordered. Report rejection without skipping ahead or
		// silently replaying the whole source.
		var apiError smithy.APIError
		if token != "" && errors.As(err, &apiError) &&
			(apiError.ErrorCode() == "InvalidToken" ||
				apiError.ErrorCode() == "InvalidArgument" && strings.Contains(strings.ToLower(apiError.ErrorMessage()), "continuation")) {
			return Page{}, fmt.Errorf("%w: saved S3 listing cursor was rejected: %w", ErrInvalidCursor, s3Error(err))
		}
		return Page{}, s3Error(err)
	}
	page := Page{Objects: make([]Object, 0, len(output.Contents))}
	for _, entry := range output.Contents {
		page.Objects = append(page.Objects, Object{Key: aws.ToString(entry.Key), Size: aws.ToInt64(entry.Size), ETag: aws.ToString(entry.ETag), ModifiedAt: aws.ToTime(entry.LastModified)})
	}
	if aws.ToBool(output.IsTruncated) {
		next := aws.ToString(output.NextContinuationToken)
		if next == "" || next == token {
			return Page{}, errors.New("S3 returned a truncated listing without an advancing continuation token")
		}
		page.NextCursor = makeCursor("s3", s.scope, options.Prefix, options.StartAfter, next)
	}
	return page, nil
}

func (s *S3) Stat(ctx context.Context, key string) (Object, error) {
	if err := s3Key(key, false); err != nil {
		return Object{}, err
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return Object{}, s3Error(err)
	}
	return Object{Key: key, Size: aws.ToInt64(out.ContentLength), ETag: aws.ToString(out.ETag), VersionID: aws.ToString(out.VersionId), ModifiedAt: aws.ToTime(out.LastModified), ContentType: aws.ToString(out.ContentType), ContentEncoding: aws.ToString(out.ContentEncoding), ContentDisposition: aws.ToString(out.ContentDisposition), CacheControl: aws.ToString(out.CacheControl), StorageClass: string(out.StorageClass), ExpiresAt: aws.ToTime(out.Expires), LifecycleExpiresAt: lifecycleExpiry(aws.ToString(out.Expiration)), Metadata: copyMetadata(out.Metadata)}, nil
}

func (s *S3) Open(ctx context.Context, key string, options OpenOptions) (io.ReadCloser, Object, error) {
	if err := s3Key(key, false); err != nil {
		return nil, Object{}, err
	}
	input := &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)}
	if expected := options.Expected; expected != nil {
		if expected.Key != key {
			return nil, Object{}, ErrSourceChanged
		}
		if expected.ETag != "" {
			input.IfMatch = aws.String("\"" + unquoteETag(expected.ETag) + "\"")
		} else if !expected.ModifiedAt.IsZero() {
			input.IfUnmodifiedSince = aws.Time(expected.ModifiedAt)
		}
		if expected.VersionID != "" {
			input.VersionId = aws.String(expected.VersionID)
		}
	}
	out, err := s.client.GetObject(ctx, input)
	if err != nil {
		return nil, Object{}, s3Error(err)
	}
	object := Object{Key: key, Size: aws.ToInt64(out.ContentLength), ETag: aws.ToString(out.ETag), VersionID: aws.ToString(out.VersionId), ModifiedAt: aws.ToTime(out.LastModified), ContentType: aws.ToString(out.ContentType), ContentEncoding: aws.ToString(out.ContentEncoding), ContentDisposition: aws.ToString(out.ContentDisposition), CacheControl: aws.ToString(out.CacheControl), StorageClass: string(out.StorageClass), ExpiresAt: aws.ToTime(out.Expires), LifecycleExpiresAt: lifecycleExpiry(aws.ToString(out.Expiration)), Metadata: copyMetadata(out.Metadata)}
	if err = checkExpected(object, options.Expected); err != nil {
		_ = out.Body.Close()
		return nil, Object{}, err
	}
	body := out.Body
	if size := aws.ToInt64(out.ContentLength); size > 0 && object.ETag != "" && out.ContentRange == nil {
		body = &resumingBody{ctx: ctx, ranges: &s3Ranges{s: s, key: key, etag: object.ETag, version: object.VersionID, size: size}, body: out.Body, size: size}
	}
	return cancellable(ctx, body, nil), object, nil
}

// resumingBody continues an object stream that a storage restart or network
// interruption cut off: it reads the rest with a conditional range GET pinned
// to the ETag (and version) first served, so a changed object fails as
// changed instead of mixing versions. That GET has the SDK's retries, which
// ride out an outage of a minute or two (see s3Retryer); a body cut off again
// before any further byte arrived is resumed at most rangeReadAttempts-1
// times, as a ranged read is. A provider that ignores Range ends the stream
// with the original error.
type resumingBody struct {
	ctx    context.Context
	ranges *s3Ranges
	mu     sync.Mutex // body and closed; Close can run during Read
	body   io.ReadCloser
	closed bool
	// Read only.
	read, size int64
	stalled    int
}

func (b *resumingBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	body := b.body
	b.mu.Unlock()
	n, err := body.Read(p)
	b.read += int64(n)
	if n > 0 {
		b.stalled = 0
	}
	var interrupted rangeBodyError
	if err == nil || errors.Is(err, io.EOF) || b.read >= b.size || b.stalled >= rangeReadAttempts-1 || !errors.As(rangeReadError(b.ctx, err), &interrupted) {
		return n, err
	}
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return n, err
	}
	b.stalled++
	next, openErr := b.ranges.OpenRange(b.ctx, b.read, b.size-b.read)
	if openErr != nil {
		if errors.Is(openErr, ErrSourceChanged) || errors.Is(openErr, ErrNotFound) {
			return n, openErr
		}
		return n, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = next.Close()
		return n, err
	}
	b.body = next
	b.mu.Unlock()
	_ = body.Close()
	logRetry(fmt.Sprintf("storage object %q on bucket %s: resumed reading at byte %d of %d after: %s", b.ranges.key, b.ranges.s.bucket, b.read, b.size, LogText(err.Error())))
	if n > 0 {
		return n, nil
	}
	return b.Read(p)
}

func (b *resumingBody) Close() error {
	b.mu.Lock()
	b.closed = true
	body := b.body
	b.mu.Unlock()
	return body.Close()
}

func writtenObject(key string, options WriteOptions, etag, version string) Object {
	return Object{Key: key, Size: options.Size, ETag: etag, VersionID: version, ContentType: options.ContentType, ContentEncoding: options.ContentEncoding, ContentDisposition: options.ContentDisposition, CacheControl: options.CacheControl, Metadata: copyMetadata(options.Metadata)}
}

func (s *S3) existing(ctx context.Context, key string, overwrite bool) (WriteResult, bool, error) {
	if overwrite {
		return WriteResult{}, false, nil
	}
	object, err := s.Stat(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return WriteResult{}, false, nil
	}
	if err != nil {
		return WriteResult{}, false, err
	}
	return WriteResult{Object: object, Skipped: true}, true, nil
}

func (s *S3) concurrentTarget(ctx context.Context, key string) (WriteResult, error) {
	result, found, err := s.existing(ctx, key, false)
	if err == nil && !found {
		err = fmt.Errorf("%w: concurrent destination disappeared", ErrSourceChanged)
	}
	return result, err
}

// Recheck the version after reading the source, then bind the actual
// publication to the ETag. This extra HEAD only applies to receipt-based
// updates. An endpoint rejecting the condition must not get a plain retry.
func (s *S3) replacementMatch(ctx context.Context, key string, prior *Object) (*string, error) {
	tag := unquoteETag(prior.ETag)
	if strings.ContainsAny(tag, "\"\r\n") {
		return nil, fmt.Errorf("%w: invalid destination ETag", ErrUnsupported)
	}
	current, err := s.Stat(ctx, key)
	if err := checkReplacement(current, err, prior); err != nil {
		return nil, err
	}
	return aws.String("\"" + tag + "\""), nil
}

func publicationError(err error, options WriteOptions) error {
	if options.ReplaceOnly != nil && isPrecondition(err) {
		return fmt.Errorf("%w: %w", ErrDestinationChanged, withS3ResponseDiagnostics(err))
	}
	return s3Error(err)
}

func (s *S3) Write(ctx context.Context, key string, input io.Reader, options WriteOptions) (WriteResult, error) {
	if err := ctx.Err(); err != nil {
		return WriteResult{}, err
	}
	if err := s3Key(key, false); err != nil {
		return WriteResult{}, err
	}
	if options.Size < 0 || input == nil {
		return WriteResult{}, errors.New("nonnegative size and input are required")
	}
	if err := options.validateReplacement(key); err != nil {
		return WriteResult{}, err
	}
	if !options.DestinationAbsent {
		if result, found, err := s.existing(ctx, key, options.Overwrite); err != nil || found {
			return result, err
		}
	}
	stop := interruptInput(ctx, input)
	defer stop()
	reader := contextReader{ctx, input}
	// Even an unusually large configured part must not cause a whole-file buffer.
	if options.Size <= s.partSize && options.Size <= min(maxMemoryPart, s.maxBufferedBytes) {
		body, err := s.readPart(ctx, reader, options.Size, min(maxMemoryPart, s.maxBufferedBytes), options.Progress)
		if err != nil {
			return WriteResult{}, err
		}
		defer body.close()
		if err = requireEOF(reader); err != nil {
			return WriteResult{}, err
		}
		request := &s3.PutObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key), Body: body.reader, ContentLength: aws.Int64(options.Size), Metadata: copyMetadata(options.Metadata)}
		setPutMetadata(request, options)
		// A throttled attempt (HTTP 429/503) stored nothing, so the SDK can
		// retry this conditional PUT as is. A retry that finds an object, for
		// example one stored by an attempt whose response was lost, gets 412
		// and is resolved below like any concurrent writer.
		if !options.Overwrite {
			request.IfNoneMatch = aws.String("*")
		} else if options.ReplaceOnly != nil {
			request.IfMatch, err = s.replacementMatch(ctx, key, options.ReplaceOnly)
			if err != nil {
				return WriteResult{}, err
			}
		}
		callContext, meter := meterRequest(ctx, options.Progress)
		out, err := s.client.PutObject(callContext, request)
		meter.finish(err == nil, options.Size)
		if isPrecondition(err) && !options.Overwrite {
			return s.concurrentTarget(ctx, key)
		}
		if err != nil {
			return WriteResult{}, publicationError(err, options)
		}
		return WriteResult{Object: writtenObject(key, options, aws.ToString(out.ETag), aws.ToString(out.VersionId)), Committed: true}, nil
	}
	return s.multipart(ctx, key, input, options)
}

func setPutMetadata(request *s3.PutObjectInput, options WriteOptions) {
	if options.ContentType != "" {
		request.ContentType = aws.String(options.ContentType)
	}
	if options.ContentEncoding != "" {
		request.ContentEncoding = aws.String(options.ContentEncoding)
	}
	if options.ContentDisposition != "" {
		request.ContentDisposition = aws.String(options.ContentDisposition)
	}
	if options.CacheControl != "" {
		request.CacheControl = aws.String(options.CacheControl)
	}
}

type partBody struct {
	reader    io.ReadSeeker
	file      *os.File
	name      string
	cleanup   func() error
	release   func()
	closeOnce sync.Once
	closeErr  error
}

func (p *partBody) close() error {
	p.closeOnce.Do(func() {
		if p.cleanup != nil {
			p.closeErr = p.cleanup()
		} else if p.file != nil {
			ctx := context.Background()
			p.closeErr = errors.Join(closeLocal(ctx, p.file), fileCall(ctx, func() error { return os.Remove(p.name) }))
		}
		p.reader = nil
		if p.release != nil {
			p.release()
		}
	})
	return p.closeErr
}

func readPart(reader io.Reader, size int64, spool string) (*partBody, error) {
	return readPartWithLimit(reader, size, spool, maxMemoryPart)
}

func readPartWithLimit(reader io.Reader, size int64, spool string, memoryLimit int64) (*partBody, error) {
	if size <= memoryLimit {
		data := make([]byte, int(size))
		_, err := io.ReadFull(reader, data)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = fmt.Errorf("%w: source shorter than declared length", ErrSizeMismatch)
		}
		if err != nil {
			return nil, err
		}
		return &partBody{reader: bytes.NewReader(data)}, nil
	}
	ctx := context.Background()
	file, err := fileValue(ctx, func() (*os.File, error) { return os.CreateTemp(spool, "oss-transfer-part-*") })
	if err != nil {
		return nil, err
	}
	body := &partBody{reader: gatedFileBody{ctx, file}, file: file, name: file.Name()}
	count, err := io.CopyBuffer(gatedWriter{ctx, file}, io.LimitReader(reader, size), make([]byte, 256*1024))
	if err == nil && count != size {
		err = fmt.Errorf("%w: source shorter than declared length", ErrSizeMismatch)
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		return nil, errors.Join(err, body.close())
	}
	return body, nil
}

func (s *S3) multipart(ctx context.Context, key string, reader io.Reader, options WriteOptions) (result WriteResult, err error) {
	ranged := options.Ranges != nil && s.RangedWrite(options.Size)
	partSize := s.multipartPartSize(options.Size, ranged)
	if partSize > maxPartSize {
		return result, errors.New("object exceeds S3 multipart capacity")
	}
	create := &s3.CreateMultipartUploadInput{Bucket: aws.String(s.bucket), Key: aws.String(key), Metadata: copyMetadata(options.Metadata)}
	if options.ContentType != "" {
		create.ContentType = aws.String(options.ContentType)
	}
	if options.ContentEncoding != "" {
		create.ContentEncoding = aws.String(options.ContentEncoding)
	}
	if options.ContentDisposition != "" {
		create.ContentDisposition = aws.String(options.ContentDisposition)
	}
	if options.CacheControl != "" {
		create.CacheControl = aws.String(options.CacheControl)
	}
	upload, err := s.client.CreateMultipartUpload(ctx, create)
	if err != nil {
		return result, s3Error(err)
	}
	if aws.ToString(upload.UploadId) == "" {
		return result, errors.New("S3 returned an empty multipart upload ID")
	}
	completed := false
	registered := false
	var record S3UploadRecord
	defer func() {
		if completed {
			return
		}
		abortContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		var abortErr error
		if registered {
			abortErr = s.AbortRecordedUpload(abortContext, record)
		} else {
			_, abortErr = s.client.AbortMultipartUpload(abortContext, &s3.AbortMultipartUploadInput{Bucket: aws.String(s.bucket), Key: aws.String(key), UploadId: upload.UploadId})
			if noSuchUpload(abortErr) {
				abortErr = nil
			}
		}
		if abortErr != nil {
			err = errors.Join(err, fmt.Errorf("abort multipart upload: %w", abortErr))
			if abandoner, ok := s.uploadRegistry.(S3UploadAbandoner); ok && registered {
				// The record stays durable either way; this hands it to the
				// registry's later retries instead of the next restart only.
				err = errors.Join(err, abandoner.AbandonUpload(context.WithoutCancel(ctx), record))
			}
		} else if registered {
			err = errors.Join(err, s.uploadRegistry.ForgetUpload(context.WithoutCancel(ctx), record.ID))
		}
	}()
	if s.uploadRegistry != nil {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return result, err
		}
		record = S3UploadRecord{Owner: s.uploadRegistry.OwnerID(), ID: hex.EncodeToString(nonce[:]), Connection: s.ConnectionIdentity(s.alias), Bucket: s.bucket, Key: key, UploadID: aws.ToString(upload.UploadId)}
		// No part payload is sent until this record has been durably committed.
		if err := s.uploadRegistry.RegisterUpload(ctx, record); err != nil {
			return result, err
		}
		registered = true
	}
	var parts []types.CompletedPart
	var uploadErr error
	if ranged {
		parts, uploadErr = s.uploadRangedParts(ctx, key, options.Ranges, options.Size, partSize, upload.UploadId, options.Progress)
	} else {
		parts, uploadErr = s.uploadParts(ctx, key, reader, options.Size, partSize, upload.UploadId, options.Progress)
	}
	if uploadErr != nil {
		return result, uploadErr
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if options.BeforeFinalize != nil {
		if err = options.BeforeFinalize(ctx); err != nil {
			return result, err
		}
	}
	complete := &s3.CompleteMultipartUploadInput{Bucket: aws.String(s.bucket), Key: aws.String(key), UploadId: upload.UploadId, MultipartUpload: &types.CompletedMultipartUpload{Parts: parts}}
	if !options.Overwrite {
		complete.IfNoneMatch = aws.String("*")
	} else if options.ReplaceOnly != nil {
		complete.IfMatch, err = s.replacementMatch(ctx, key, options.ReplaceOnly)
		if err != nil {
			return result, err
		}
	}
	output, err := s.client.CompleteMultipartUpload(ctx, complete)
	if isPrecondition(err) && !options.Overwrite {
		result, err = s.concurrentTarget(ctx, key)
		return result, err
	}
	if err != nil {
		return result, publicationError(err, options)
	}
	completed = true
	result = WriteResult{Object: writtenObject(key, options, aws.ToString(output.ETag), aws.ToString(output.VersionId)), Committed: true}
	if registered {
		err = s.uploadRegistry.ForgetUpload(context.WithoutCancel(ctx), record.ID)
	}
	return result, err
}

// streamBudget reduces concurrency if a complete part fits the write
// budget but an equal share per configured slot would force every part to
// disk. Large parts keep the spool path and a bounded copy buffer. Waiting
// for the node-wide resident budget never spills a part to disk.
func (s *S3) streamBudget(partSize int64) (int, int64) {
	concurrency := min(s.partConcurrency, int(s.maxBufferedBytes/(256*1024)))
	maxPart := min(maxMemoryPart, s.maxBufferedBytes)
	if s.uploadMemory != nil {
		maxPart = min(maxPart, s.uploadMemory.capacity)
	}
	if partSize <= maxPart {
		concurrency = min(concurrency, int(s.maxBufferedBytes/partSize))
	}
	return concurrency, min(maxPart, s.maxBufferedBytes/int64(concurrency))
}

// uploadParts reads the source once in order. A slot is acquired before allocating
// or spooling a part, so a slow server cannot accumulate unbounded queued bodies.
func (s *S3) uploadParts(ctx context.Context, key string, input io.Reader, size, partSize int64, uploadID *string, progress WriteProgress) ([]types.CompletedPart, error) {
	uploadContext, cancel := context.WithCancel(ctx)
	stop := interruptInput(uploadContext, input)
	defer func() { stop(); cancel() }()
	reader := contextReader{uploadContext, input}
	concurrency, memoryLimit := s.streamBudget(partSize)
	slots := make(chan struct{}, concurrency)
	count := int((size + partSize - 1) / partSize)
	parts := make([]types.CompletedPart, count)
	var group sync.WaitGroup
	var failure sync.Once
	var firstError error
	fail := func(err error) {
		if err != nil {
			failure.Do(func() { firstError = err; cancel() })
		}
	}
	for remaining, number := size, int32(1); remaining > 0; number++ {
		acquired := false
		select {
		case slots <- struct{}{}:
			acquired = true
		case <-uploadContext.Done():
			fail(uploadContext.Err())
		}
		if uploadContext.Err() != nil {
			// A slot may have been acquired concurrently with cancellation.
			if acquired {
				<-slots
			}
			fail(uploadContext.Err())
			break
		}
		partLength := min(remaining, partSize)
		body, err := s.readPart(uploadContext, reader, partLength, memoryLimit, progress)
		if err != nil {
			<-slots
			fail(err)
			break
		}
		group.Add(1)
		go func(number int32, body *partBody, length int64) {
			defer group.Done()
			defer func() { <-slots }()
			callContext, meter := meterRequest(uploadContext, progress)
			output, err := s.client.UploadPart(callContext, &s3.UploadPartInput{Bucket: aws.String(s.bucket), Key: aws.String(key), UploadId: uploadID, PartNumber: aws.Int32(number), Body: body.reader, ContentLength: aws.Int64(length)})
			meter.finish(err == nil && aws.ToString(output.ETag) != "", length)
			cleanupErr := body.close()
			if err != nil || cleanupErr != nil {
				fail(errors.Join(s3Error(err), cleanupErr))
				return
			}
			if aws.ToString(output.ETag) == "" {
				fail(errors.New("S3 returned an empty ETag for part " + strconv.Itoa(int(number))))
				return
			}
			parts[int(number)-1] = types.CompletedPart{ETag: output.ETag, PartNumber: aws.Int32(number)}
		}(number, body, partLength)
		remaining -= partLength
	}
	if uploadContext.Err() == nil {
		fail(requireEOF(reader))
	}
	group.Wait()
	if firstError != nil {
		return nil, firstError
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return parts, nil
}

// ListBuckets validates the connection using the same authentication and endpoint
// settings as object transfers. Permission and service failures propagate.
func ListBuckets(ctx context.Context, config S3Config) ([]string, error) {
	config.Bucket = "oss-transfer-connection-check"
	// A connection check answers while the operator waits: an unreachable
	// endpoint fails after the ordinary attempts, not the transfer budget
	// that rides out an outage.
	if config.ThrottleRetryMaxAttempts == 0 {
		config.ThrottleRetryMaxAttempts = max(config.RetryMaxAttempts, 3)
	}
	store, err := NewS3(config)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	names := []string{}
	input := &s3.ListBucketsInput{}
	for {
		output, err := store.client.ListBuckets(ctx, input)
		if err != nil {
			return nil, s3Error(err)
		}
		for _, bucket := range output.Buckets {
			if name := aws.ToString(bucket.Name); name != "" {
				names = append(names, name)
			}
		}
		next := aws.ToString(output.ContinuationToken)
		if next == "" {
			return names, nil
		}
		if next == aws.ToString(input.ContinuationToken) {
			return nil, errors.New("S3 returned a non-advancing bucket continuation token")
		}
		input.ContinuationToken = aws.String(next)
	}
}

func lifecycleExpiry(value string) time.Time {
	const prefix = `expiry-date="`
	_, rest, ok := strings.Cut(value, prefix)
	if !ok {
		return time.Time{}
	}
	raw, _, ok := strings.Cut(rest, `"`)
	if !ok {
		return time.Time{}
	}
	parsed, _ := http.ParseTime(raw)
	return parsed
}
