package master

import (
	"context"
	"errors"
	"time"

	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
)

// A node's scan concurrency is how many scans its Agent runs at once
// (PUT /api/master/nodes/{address}, maxConcurrentScans).
const (
	adaptiveUnsupportedMessage        = "Update the Agent before enabling adaptive transfer concurrency"
	finalizationRangeMessage          = "Finalization concurrency must be 0 (automatic) or 1–128"
	finalizationUnsupportedMessage    = "Update the Agent before setting finalization concurrency"
	scanConcurrencyRangeMessage       = "Scan concurrency must be 1–16"
	scanConcurrencyUnsupportedMessage = "This node's Agent is too old to set scan concurrency; update it first"
)

// settingCapabilities is what a node's Agent advertises of the node settings
// it takes. An Agent that predates a protocol advertises nothing for it.
type settingCapabilities struct {
	AdaptiveConcurrencyProtocol     int `json:"adaptiveConcurrencyProtocol"`
	FinalizationConcurrencyProtocol int `json:"finalizationConcurrencyProtocol"`
	ScanConcurrencyProtocol         int `json:"scanConcurrencyProtocol"`
	ObjectConcurrencyProtocol       int `json:"objectConcurrencyProtocol"`
	// MaxConcurrentObjects is how many objects the node's open-file limit
	// lets move at once, when it has such a limit.
	MaxConcurrentObjects int `json:"maxConcurrentObjects"`
}

// nodeSettingCapabilities asks a node's Agent once what it takes. An Agent
// without capabilities takes none of the newer settings.
func (s *Server) nodeSettingCapabilities(ctx context.Context, member cluster.Member) (settingCapabilities, error) {
	var caps settingCapabilities
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := s.agentCall(callCtx, member.Session(), "capabilities", false, nil, &caps)
	var agentErr *AgentError
	if errors.As(err, &agentErr) && agentErr.Message == "unknown_operation" {
		return settingCapabilities{}, nil
	}
	return caps, err
}

// Agents before ObjectConcurrencyProtocol refuse child concurrency × objects
// per child above this.
const (
	legacyObjectConcurrencyLimit        = 1024
	objectConcurrencyUnsupportedMessage = "This node's Agent is too old for more than 1024 concurrent objects; update it first"
	// Localized as a template, then given the number.
	objectConcurrencyOpenFilesMessage = "This node's open-file limit supports at most %d concurrent objects; raise the limit first"
)

// savedConcurrency reads the child concurrency and objects per child a node
// has saved, which a change of one of them keeps for the other. known is
// false for an Agent that predates node_config, which checks the product
// itself.
func (s *Server) savedConcurrency(ctx context.Context, member cluster.Member) (config nodecontrol.ConcurrencyConfig, known bool, err error) {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = s.agentCall(callCtx, member.Session(), "node_config", false, nil, &config)
	var agentErr *AgentError
	if errors.As(err, &agentErr) && agentErr.Message == "unknown_operation" {
		return config, false, nil
	}
	return config, err == nil, err
}
