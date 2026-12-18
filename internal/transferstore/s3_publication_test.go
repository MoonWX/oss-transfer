package transferstore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Stop in the gap between the transport handing off a final request and
// storage confirming it. Interrupting the transport in that gap used to
// let an Agent ACK a stop while the target could still publish the object.
func TestS3StopWaitsForPublication(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		size                   int
		op                     string
		cause                  error
		unsent, reject, silent bool
		deadline               time.Duration
	}{
		{name: "put", size: 17, op: "PutObject", cause: ErrStopRequested},
		{name: "empty", op: "PutObject", cause: ErrStopRequested},
		{name: "complete", size: int(minPartSize) + 1, op: "CompleteMultipartUpload", cause: ErrStopRequested},
		{name: "throttle", size: 17, op: "PutObject", cause: ErrStopRequested, reject: true},
		{name: "unresponsive", size: 17, op: "PutObject", cause: ErrStopRequested, silent: true},
		{name: "original deadline", size: 17, op: "PutObject", cause: ErrStopRequested, silent: true, deadline: time.Second},
		{name: "waiting for admission", size: 17, op: "PutObject", cause: ErrStopRequested, unsent: true},
		{name: "part", size: int(minPartSize) + 1, op: "UploadPart", cause: ErrStopRequested},
		{name: "ordinary cancel", size: 17, op: "PutObject", cause: context.Canceled},
		{name: "lease", size: 17, op: "PutObject", cause: ErrInterrupted},
		{name: "move", size: 17, op: "PutObject", cause: ErrMoved},
		{name: "delete", size: 17, op: "PutObject", cause: ErrTaskDeleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				parent := t.Context()
				if tc.deadline > 0 {
					var end context.CancelFunc
					parent, end = context.WithTimeout(parent, tc.deadline)
					defer end()
				}
				ctx, cancel := context.WithCancelCause(parent)
				defer cancel(nil)
				reached, reply := make(chan struct{}), make(chan struct{})
				var requests atomic.Int32
				transport := replayRoundTripper(func(r *http.Request) (*http.Response, error) {
					op, _ := meterOperation(r)
					if r.Body != nil {
						defer r.Body.Close()
						if !tc.unsent {
							if _, err := io.Copy(io.Discard, r.Body); err != nil {
								return nil, err
							}
						}
					}
					if op == tc.op {
						if requests.Add(1) != 1 {
							return nil, errors.New("unexpected retry after stop")
						}
						if trace := httptrace.ContextClientTrace(r.Context()); !tc.unsent && trace != nil && trace.WroteRequest != nil {
							trace.WroteRequest(httptrace.WroteRequestInfo{})
						}
						close(reached)
						select {
						case <-r.Context().Done():
							return nil, r.Context().Err()
						case <-reply:
						}
						if op == "PutObject" && tc.size > 0 {
							if r.GetBody == nil {
								t.Error("missing replay hook")
							} else if replay, err := r.GetBody(); !errors.Is(err, context.Canceled) {
								if replay != nil {
									replay.Close()
								}
								t.Errorf("transport replay after stop: %v", err)
							}
						}
						if tc.reject {
							return s3Reply(r, 503, slowDown), nil
						}
					}
					switch op {
					case "CreateMultipartUpload":
						return s3Reply(r, 200, "<InitiateMultipartUploadResult><UploadId>upload-1</UploadId></InitiateMultipartUploadResult>"), nil
					case "CompleteMultipartUpload":
						return s3Reply(r, 200, "<CompleteMultipartUploadResult><ETag>done</ETag></CompleteMultipartUploadResult>"), nil
					case "AbortMultipartUpload":
						return s3Reply(r, 204, ""), nil
					default:
						return s3Reply(r, 200, "", "ETag", "data"), nil
					}
				})
				s := meterStore(t, transport, func(c *S3Config) { c.PartConcurrency = 1 })
				type outcome struct {
					result WriteResult
					err    error
				}
				done := make(chan outcome, 1)
				go func() {
					result, err := s.Write(ctx, "object", bytes.NewReader(make([]byte, tc.size)), WriteOptions{Size: int64(tc.size), Overwrite: true})
					done <- outcome{result, err}
				}()
				select {
				case early := <-done:
					t.Fatalf("did not reach %s: %v", tc.op, early.err)
				case <-reached:
				}
				cancel(tc.cause)
				synctest.Wait()
				drain := tc.cause == ErrStopRequested && !tc.unsent && tc.op != "UploadPart"
				if drain {
					select {
					case early := <-done:
						t.Fatalf("returned before the destination reply: %+v", early)
					default:
					}
					if tc.silent {
						// Move only the synctest clock.
						if tc.deadline > 0 {
							time.Sleep(tc.deadline)
						} else {
							time.Sleep(publicationReplyGrace)
						}
					} else {
						close(reply)
					}
					synctest.Wait()
				}
				select {
				case got := <-done:
					success := drain && !tc.silent && !tc.reject
					if got.result.Committed != success || (got.err == nil) != success || requests.Load() != 1 {
						t.Fatalf("got %+v, error %v after %d attempts, want committed=%v", got.result, got.err, requests.Load(), success)
					}
				default:
					t.Fatal("request did not terminate")
				}
			})
		})
	}
}

// The request and its caller both have a deadline. The outcome must not
// depend on which timer fires first while the PUT is waiting for admission.
func TestS3PublicationPreservesDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		waiting := make(chan struct{})
		transport := replayRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.Body != nil {
				defer r.Body.Close()
			}
			close(waiting)
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		store := meterStore(t, transport, func(c *S3Config) { c.RetryMaxAttempts = 1 })
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := store.Write(ctx, "object", bytes.NewReader([]byte("x")), WriteOptions{Size: 1, Overwrite: true})
			done <- err
		}()
		select {
		case <-waiting:
		case err := <-done:
			t.Fatalf("request ended before admission: %v", err)
		}
		time.Sleep(time.Second) // Only the synctest clock advances.
		if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("PUT lost the caller deadline: %v", err)
		}
	})
}
