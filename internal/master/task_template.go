package master

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// A template is a new creation request, never an export of the runtime DTO.
// Explicitly select the fields safe to reuse. No task ID, upload state, cursor,
// skipped-check acknowledgement, user credentials or event queue carries over.
func taskTemplate(p task.Parent) (string, map[string]any, error) {
	s := p.Spec
	if p.Legacy != nil || s.InventoryID != "" {
		return "", nil, errors.New("This task requires its original manifest")
	}
	kind := "buckets"
	row := map[string]any{"direction": s.Direction, "distributionMode": strings.ToLower(s.DistributionMode), "conflictPolicy": s.ConflictPolicy}
	if len(s.Filters) > 0 {
		row["filters"] = s.Filters
	}
	if s.Sync != nil {
		row["sync"] = &task.SyncOptions{ReconcileMinutes: s.Sync.ReconcileMinutes}
	}
	if s.ModifiedFrom != nil {
		row["dateAfter"] = s.ModifiedFrom.Format(time.RFC3339Nano)
	}
	if s.ModifiedUntil != nil {
		row["dateBefore"] = s.ModifiedUntil.Format(time.RFC3339Nano)
	}
	if s.BandwidthMbps > 0 {
		row["taskBandwidthLimitMbps"] = s.BandwidthMbps
	}
	if s.RequestLimits != nil {
		row["requestLimits"] = s.RequestLimits
	}
	nodes := p.CurrentNodes()
	if len(nodes) == 0 {
		return "", nil, errors.New("No execution nodes to copy")
	}
	if task.LocalDirection(s.Direction) {
		kind = "local"
		local := taskEndpoint{Type: "LOCAL"}
		for _, n := range nodes {
			path := n.LocalRoot
			if s.Direction == "LOCAL_TO_OSS" && s.ObjectKey != "" {
				path = joinAgentPath(path, s.ObjectKey)
			}
			local.NodeBindings = append(local.NodeBindings, taskBinding{ExecutionNodeIP: n.Address, LocalPath: path})
		}
		if s.Direction == "OSS_TO_LOCAL" {
			row["sourceEndpoint"] = taskEndpoint{Type: "OSS", S3Alias: s.Source.Ref, Bucket: s.Source.Bucket, Prefix: s.Prefix, ObjectKey: s.ObjectKey}
			row["destinationEndpoint"] = local
			if s.TargetKey != "" {
				row["targetRelativePath"] = s.TargetKey
			} else if s.MappingMode == "ADD_PREFIX" || s.MappingMode == "REPLACE_PREFIX" {
				row["keyMapping"] = taskMapping{Mode: s.MappingMode, SourcePrefix: s.ReplaceSourcePrefix, TargetPrefix: s.TargetPrefix}
			}
			if s.RangedDownload != "" {
				row["rangedDownload"] = s.RangedDownload
			}
		} else {
			row["sourceEndpoint"] = local
			row["destinationEndpoint"] = taskEndpoint{Type: "OSS", S3Alias: s.Destination.Ref, Bucket: s.Destination.Bucket, Prefix: s.TargetPrefix, ObjectKey: s.TargetKey}
		}
		return kind, row, nil
	}
	addresses := make([]string, 0, len(nodes))
	for _, node := range nodes {
		addresses = append(addresses, node.Address)
	}
	row["eligibleWorkerNodes"] = addresses
	row["destS3Alias"], row["destBucket"] = s.Destination.Ref, s.Destination.Bucket
	if s.Source.Kind == "URL" {
		items, err := transferstore.ParseURLManifest(s.Source.URLManifest)
		if err != nil {
			return "", nil, err
		}
		row["sourceEndpoint"] = taskEndpoint{Type: "URL", URLs: items}
	} else {
		row["sourceS3Alias"], row["sourceBucket"] = s.Source.Ref, s.Source.Bucket
		if s.Prefix != "" {
			row["prefix"] = s.Prefix
		}
		if s.ObjectKey != "" {
			row["objectKey"] = s.ObjectKey
		}
		if s.StartKey != "" || s.EndKey != "" {
			kind = "tasks"
			row["startKey"], row["endKey"] = s.StartKey, s.EndKey
		}
	}
	if s.MappingMode != "" {
		row["keyMapping"] = taskMapping{Mode: s.MappingMode, SourcePrefix: s.ReplaceSourcePrefix, TargetPrefix: s.TargetPrefix, TargetKey: s.TargetKey}
	}
	return kind, row, nil
}
func (s *Server) taskTemplateHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	p, err := s.tasks.repo.Get(id)
	if err != nil && !errors.Is(err, task.ErrNotFound) {
		fail(w, 500, "Cannot read task")
		return
	}
	if err != nil || p.Deleted || p.Purged {
		fail(w, 404, "Task not found")
		return
	}
	kind, row, err := taskTemplate(p)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{"kind": kind, "request": row}})
}
