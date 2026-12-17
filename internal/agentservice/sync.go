package agentservice

import (
	"context"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
)

// SyncCopyProtocol supports same-side ETag checks for continuous sync,
// including a final destination check just before copying.
const SyncCopyProtocol = 2

// Probes run on the Agent, under the same ownership fence, connection snapshot
// and QPS limits as the copy. The Master never opens either endpoint.
func (s *Service) probeChanges(ctx context.Context, c agenttransport.Command) (agenttransport.Response, error) {
	var req changes.Request
	if err := decode(c.Payload, &req); err != nil {
		return badRequest(err)
	}
	if err := req.Validate(); err != nil {
		return badRequest(err)
	}
	job := execution.Job{ParentID: req.ParentID, Generation: req.Generation, OwnerEpoch: req.OwnerEpoch, Source: req.Source, Destination: req.Destination}
	lease, err := s.Leases.JobContext(job)
	if err != nil {
		return response(nil, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(lease, cancel)
	defer stop()
	source, target, err := s.Factory.Open(ctx, job)
	if err != nil {
		return response(nil, err)
	}
	defer source.Close()
	defer target.Close()
	result, err := changes.Probe(ctx, req, source, target)
	return response(result, err)
}
