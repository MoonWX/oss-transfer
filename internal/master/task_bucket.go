package master

import (
	"errors"
	"net/url"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

var (
	errSyncSameBucket = errors.New("Continuous sync cannot use the same bucket at both ends")
	errTaskKeyOverlap = errors.New("Source and destination key ranges overlap in the same bucket")
)

func sameBucketName(spec task.Spec) bool {
	return spec.Direction == "OSS_TO_OSS" && spec.Source.Bucket == spec.Destination.Bucket
}

// An alias identifies credentials, not an independent storage service. A
// paged listing can include keys written by an earlier page of the same task.
func checkTaskBucketScope(spec task.Spec, snapshot storageconfig.Snapshot) error {
	if !sameBucketName(spec) {
		return nil
	}
	var source, target *url.URL
	for _, c := range snapshot.Connections {
		if c.Alias != spec.Source.Ref && c.Alias != spec.Destination.Ref {
			continue
		}
		u, err := url.Parse(c.Endpoint)
		if err != nil {
			return err
		}
		if c.Alias == spec.Source.Ref {
			source = u
		}
		if c.Alias == spec.Destination.Ref {
			target = u
		}
	}
	// Connection presence and validity are checked when resolving each end.
	if source == nil || target == nil || !sameSyncOrigin(source, target) {
		return nil
	}
	return checkSameBucketKeys(spec)
}

func checkSameBucketKeys(spec task.Spec) error {
	if spec.Sync != nil {
		return errSyncSameBucket
	}
	mapping := spec.KeyMapping()
	if spec.ObjectKey != "" {
		key, err := mapping.Target(spec.ObjectKey)
		if err != nil {
			return err
		}
		if key == spec.ObjectKey {
			return errTaskKeyOverlap
		}
		return nil
	}
	// Mapping a prefix yields the exact prefix of every mapped key, including
	// ADD_PREFIX's separator. S3 keys are byte strings, not cleaned paths.
	src := spec.Prefix
	dst, err := mapping.Target(src)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(src, dst) && !strings.HasPrefix(dst, src) {
		return nil
	}
	// A bounded import selects (startKey, endKey]. If either the input or
	// mapped prefix lies entirely outside that range, no write can feed back.
	for _, prefix := range []string{src, dst} {
		before := spec.EndKey != "" && spec.EndKey < prefix
		after := spec.StartKey > prefix && !strings.HasPrefix(spec.StartKey, prefix)
		if before || after {
			return nil
		}
	}
	// Within a prefix, replacing the prefix preserves byte order.
	if spec.EndKey != "" {
		if start, ok := strings.CutPrefix(spec.StartKey, src); ok && dst+start >= spec.EndKey {
			return nil
		}
		if end, ok := strings.CutPrefix(spec.EndKey, src); ok && dst+end <= spec.StartKey {
			return nil
		}
	}
	return errTaskKeyOverlap
}

// A connection can change while tasks are running. Check the proposed
// address before publishing a snapshot that Agents could use immediately.
// The caller holds topologyMu across this check and the configuration write,
// the same lock used by task creation, recovery and resume.
func (s *Server) checkActiveBucketScopes(snapshot storageconfig.Snapshot, config storageconfig.Config) error {
	if s.tasks == nil {
		return nil
	}
	proposed, err := url.Parse(config.Endpoint)
	if err != nil {
		return err
	}
	aliases := map[string]bool{}
	for _, c := range snapshot.Connections {
		if c.Alias == config.Alias {
			if c.Endpoint == config.Endpoint {
				return nil
			}
			continue
		}
		other, err := url.Parse(c.Endpoint)
		if err != nil {
			return err
		}
		if sameSyncOrigin(proposed, other) {
			aliases[c.Alias] = true
		}
	}
	if len(aliases) == 0 {
		return nil
	}
	var after int64
	for {
		parents, err := s.tasks.repo.List(after, 128, true)
		if err != nil {
			return err
		}
		for _, p := range parents {
			if !sameBucketName(p.Spec) {
				continue
			}
			from, to := p.Spec.Source.Ref, p.Spec.Destination.Ref
			if !(config.Alias == from && aliases[to] || config.Alias == to && aliases[from]) {
				continue
			}
			if err := checkSameBucketKeys(p.Spec); err != nil {
				return err
			}
		}
		if len(parents) < 128 {
			return nil
		}
		after = parents[len(parents)-1].ID
	}
}
