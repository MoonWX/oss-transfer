package master

import (
	"errors"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// Buckets retain the original shorthand. Local roots and URL manifests are
// typed, never inferred from a slash, a hostname or a drive letter.
type comparisonInput struct {
	TaskID            *int64                   `json:"taskId"`
	SourceBucket      string                   `json:"sourceBucket"`
	DestinationBucket string                   `json:"destBucket"`
	Source            *comparisonEndpointInput `json:"sourceEndpoint"`
	Destination       *comparisonEndpointInput `json:"destinationEndpoint"`
	SourcePrefix      string                   `json:"sourcePrefix"`
	DestinationPrefix string                   `json:"destPrefix"`
	Mode              string                   `json:"mode"`
	Scope             string                   `json:"scope"`
	Node              string                   `json:"node"`
	OneWay            bool                     `json:"oneWay"`
	Checkers          int                      `json:"checkers"`
	DateAfter         string                   `json:"dateAfter"`
	DateBefore        string                   `json:"dateBefore"`
	Filters           []objectfilter.Rule      `json:"filters"`
}

type comparisonEndpointInput struct {
	Type      string                  `json:"type"`
	LocalPath string                  `json:"localPath"`
	URLs      []transferstore.URLItem `json:"urls"`
}

func (i comparisonInput) overridesTask() bool {
	return i.SourceBucket != "" || i.DestinationBucket != "" || i.Source != nil || i.Destination != nil || i.Scope != "" || i.SourcePrefix != "" || i.DestinationPrefix != "" || i.Filters != nil || i.DateAfter != "" || i.DateBefore != ""
}

func comparisonSide(bucket string, input *comparisonEndpointInput, source bool, snapshot storageconfig.Snapshot) (execution.Endpoint, error) {
	if input == nil {
		return comparisonEndpoint(bucket, snapshot)
	}
	if bucket == "" {
		switch input.Type {
		case "LOCAL":
			if input.URLs == nil && absoluteAgentPath(input.LocalPath) {
				return execution.Endpoint{Kind: "LOCAL", Root: input.LocalPath}, nil
			}
		case "URL":
			if source && input.LocalPath == "" {
				manifest, err := transferstore.URLManifest(input.URLs)
				if err != nil {
					return execution.Endpoint{}, err
				}
				return execution.Endpoint{Kind: "URL", URLManifest: manifest}, nil
			}
		}
	}
	return execution.Endpoint{}, errors.New("invalid comparison endpoint")
}

func (i comparisonInput) manual(snapshot storageconfig.Snapshot) (comparison.Request, error) {
	var r comparison.Request
	if i.Scope != "prefix" && i.Scope != "object" {
		return r, errors.New("invalid comparison request")
	}
	a, err := comparisonSide(i.SourceBucket, i.Source, true, snapshot)
	if err != nil {
		return r, err
	}
	b, err := comparisonSide(i.DestinationBucket, i.Destination, false, snapshot)
	if err != nil {
		return r, err
	}
	r = comparison.Request{Source: a, Destination: b, SourcePrefix: i.SourcePrefix, DestinationPrefix: i.DestinationPrefix, Scope: i.Scope}
	if len(i.Filters) > 0 || i.DateAfter != "" || i.DateBefore != "" {
		s := changes.Scope{Filters: i.Filters}
		s.ModifiedFrom, err = taskDate(i.DateAfter)
		if err != nil {
			return r, err
		}
		s.ModifiedUntil, err = taskDate(i.DateBefore)
		if err != nil {
			return r, err
		}
		if s.ModifiedFrom != nil && s.ModifiedUntil != nil && !s.ModifiedFrom.Before(*s.ModifiedUntil) {
			return r, errors.New("dateAfter must precede dateBefore")
		}
		if i.Scope == "object" {
			s.ObjectKey = i.SourcePrefix
		} else {
			s.Prefix = i.SourcePrefix
		}
		r.Selection = &comparison.TaskSelection{Scope: s}
	}
	return r, nil
}

func comparisonBucket(e execution.Endpoint) string {
	if e.Kind == "S3" {
		return e.Ref + "/" + e.Bucket
	}
	return ""
}

type comparisonBinding struct {
	ID         string `json:"id"`
	Address    string `json:"address"`
	Root       string `json:"root"`
	Unverified bool   `json:"unverified,omitempty"`
	Available  bool   `json:"available"`
	enrollment string
}

func bindingsForComparison(p task.Parent) []comparisonBinding {
	var out []comparisonBinding
	if task.LocalDirection(p.Spec.Direction) {
		for _, n := range p.CurrentNodes() {
			if n.LocalRoot != "" && !p.NodeJoining(n.ID) {
				out = append(out, comparisonBinding{ID: n.ID, Address: n.Address, Root: n.LocalRoot, Unverified: p.SharedCheckSkippedFor(n.ID), enrollment: n.EnrollmentID})
			}
		}
	}
	return out
}

func markComparisonNodes(bindings []comparisonBinding, online []cluster.Member) {
	byID := make(map[string]cluster.Member, len(online))
	for _, m := range online {
		byID[m.ID] = m
	}
	for i, b := range bindings {
		m, ok := byID[b.ID]
		bindings[i].Available = ok && b.Address == m.Address && b.enrollment == m.EnrollmentID
	}
}

// Pin local reads to exactly one enrollment. A multi-node task may mount
// its shared directory at different paths. Never try another node on error.
func (i comparisonInput) candidates(r *comparison.Request, bindings []comparisonBinding, online []cluster.Member) ([]cluster.Member, error) {
	local := r.Source.Kind == "LOCAL" || r.Destination.Kind == "LOCAL"
	selected := i.Node
	if selected == "" && local {
		if len(bindings) != 1 || bindings[0].Unverified || r.Selection != nil && r.Selection.SharedUnchecked {
			return nil, errors.New("Choose an execution node for the local directory")
		}
		selected = bindings[0].ID
	}
	if selected == "" && !local {
		return online, nil
	}
	var found []cluster.Member
	for _, n := range online {
		if selected != "" && (n.ID == selected || n.Address == selected) {
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		return nil, errors.New("Selected comparison node is unavailable")
	}
	if local && i.TaskID != nil {
		n := found[0]
		for _, b := range bindings {
			if b.ID != n.ID || b.enrollment != n.EnrollmentID || b.Address != n.Address {
				continue
			}
			if b.Unverified && r.Selection != nil {
				r.Selection.SharedUnchecked = true
			}
			if r.Source.Kind == "LOCAL" {
				r.Source.Root = b.Root
			} else {
				r.Destination.Root = b.Root
			}
			return found, nil
		}
		return nil, errors.New("Choose a node bound to this task")
	}
	return found, nil
}

func (i comparisonInput) configure(r *comparison.Request) {
	r.Mode = i.Mode
	if r.Mode == "size" {
		r.Mode = comparison.SizeOnly
	}
	r.OneWay, r.Checkers = i.OneWay, i.Checkers
	r.ProtectScope()
}

func comparisonRootSafe(r comparison.Request) bool {
	for _, e := range []execution.Endpoint{r.Source, r.Destination} {
		if e.Kind == "LOCAL" && (!absoluteAgentPath(e.Root) || strings.ContainsAny(e.Root, "\x00\r\n")) {
			return false
		}
	}
	return true
}
