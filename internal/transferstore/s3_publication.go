package transferstore

import (
	"context"
	"errors"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/aws/smithy-go/middleware"
)

// A stopped Agent has to report the outcome of a final write if S3 has
// already received it. Closing the connection cannot recall such a request.
// Leave room in the Master's five-second stop RPC for saving that outcome.
const publicationReplyGrace = 4 * time.Second

type s3PublicationGuard struct{}

func addS3PublicationGuard(stack *middleware.Stack) error {
	// Inside the SDK retry loop: a delayed reply never enables another attempt.
	return stack.Finalize.Add(s3PublicationGuard{}, middleware.After)
}

func (s3PublicationGuard) ID() string { return "S3PublicationGuard" }

func (s3PublicationGuard) HandleFinalize(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
	switch middleware.GetOperationName(ctx) {
	case "PutObject", "CompleteMultipartUpload":
	default:
		return next.HandleFinalize(ctx, in)
	}
	if ctx.Done() == nil {
		return next.HandleFinalize(ctx, in)
	}
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		sent.Store(info.Err == nil)
	}}
	base := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		var release context.CancelFunc
		base, release = context.WithDeadline(base, deadline)
		defer release()
	}
	attempt, cancel := context.WithCancelCause(base)
	defer cancel(nil)
	stop := context.AfterFunc(ctx, func() {
		cause := context.Cause(ctx)
		if sent.Load() && errors.Is(cause, ErrStopRequested) {
			// Only an explicit stop drains an already transmitted request.
			// Waiting for a connection, admission or payload still cancels.
			select {
			case <-attempt.Done():
				return
			case <-time.After(publicationReplyGrace):
			}
		}
		cancel(cause)
	})
	defer stop()
	if err := ctx.Err(); err != nil {
		return middleware.FinalizeOutput{}, middleware.Metadata{}, err
	}
	return next.HandleFinalize(httptrace.WithClientTrace(attempt, trace), in)
}
