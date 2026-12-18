package agentservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/discovery"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/nodecontrol"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// configureNodeFactory installs a transport below the S3 SDK so retries and
// multipart requests all spend the same Agent-wide request budget. The SDK
// remains responsible for V2/V4 signing. idle sizes the shared idle pool
// (nodecontrol.IdleConnections); a transport cannot change it once used.
func configureNodeFactory(factory *storageconfig.Factory, nodes *nodecontrol.Controller, idle int) {
	if factory.HTTPClient == nil {
		base := http.DefaultTransport
		if transport, ok := base.(*http.Transport); ok {
			pool := transport.Clone()
			// The standard two idle connections per host cause small-object
			// batches to reconnect repeatedly. Keep a bounded Agent-wide pool,
			// within the node's open-file budget; request and byte admission
			// still happen above this transport.
			pool.MaxIdleConns = max(pool.MaxIdleConns, idle)
			pool.MaxIdleConnsPerHost = max(pool.MaxIdleConnsPerHost, idle)
			base = pool
		}
		factory.HTTPClient = &http.Client{Transport: base}
	}
	// Share both protocol pools across children; keep request admission above
	// protocol selection so the JDCloud compatibility path spends its budget.
	factory.LocalIO = nodes
	factory.URLTransport = func(ctx context.Context, base http.RoundTripper) http.RoundTripper {
		return nodes.Transport(base, nodecontrol.RequestContextFrom(ctx))
	}

	storageTransport := transferstore.S3CompatibleTransport(factory.HTTPClient.Transport)
	factory.HTTPClientForEndpoint = func(ctx context.Context, endpoint execution.Endpoint, config storageconfig.Config) *http.Client {
		info := nodecontrol.RequestContextFrom(ctx)
		info.ConnectionAlias, info.Bucket = endpoint.Ref, endpoint.Bucket
		info.PathStyle = config.EffectivePathStyle()
		var client http.Client
		if factory.HTTPClient != nil {
			client = *factory.HTTPClient
		}
		client.Transport = nodes.Transport(storageTransport, info)
		return &client
	}
}

func nodeResponse(value any, err error) (agenttransport.Response, error) {
	if errors.Is(err, nodecontrol.ErrInvalid) {
		return badRequest(err)
	}
	if errors.Is(err, nodecontrol.ErrNotFound) {
		data, _ := json.Marshal(map[string]string{"code": "not_found", "message": err.Error()})
		return agenttransport.Response{Status: 404, Payload: data}, nil
	}
	return response(value, err)
}

func (s *Service) nodeCommand(ctx context.Context, command agenttransport.Command) (agenttransport.Response, bool, error) {
	switch command.Operation {
	case "node_status", "node_details", "node_config", "node_config_set", "node_rate_set", "node_rate_history", "node_rate_detail":
	default:
		return agenttransport.Response{}, false, nil
	}
	respond := func(value any, err error) (agenttransport.Response, bool, error) {
		out, e := nodeResponse(value, err)
		return out, true, e
	}
	if s.Nodes == nil {
		return respond(nil, errors.New("node controller is unavailable"))
	}
	if (command.Operation == "node_config_set" || command.Operation == "node_rate_set") && !command.Mutating {
		return respond(nil, nodecontrol.ErrInvalid)
	}
	switch command.Operation {
	case "node_details":
		details := hostDetails()
		if s.Updater != nil {
			details["software"] = s.Updater.Info()
		}
		details["advertisedLocalRoots"] = s.Nodes.Config().AdvertisedLocalRoots
		return respond(details, nil)
	case "node_status":
		var request struct{}
		if err := decode(command.Payload, &request); err != nil {
			return respond(nil, nodecontrol.ErrInvalid)
		}
		rates, err := s.Nodes.Snapshot()
		if err != nil {
			return respond(nil, err)
		}
		history, err := s.Nodes.History(50)
		if err != nil {
			return respond(nil, err)
		}
		unfinished, maxUnfinished, err := s.Jobs.Unfinished()
		if err != nil {
			return respond(nil, err)
		}
		children, maxChildren := s.Engine.Concurrency()
		scans, maxScans := s.Scanner.Concurrency()
		execution := map[string]any{"activeScans": scans, "maxConcurrentScans": maxScans, "activeChildren": children, "maxConcurrentChildren": maxChildren, "unfinishedChildren": unfinished, "maxUnfinishedChildren": maxUnfinished}
		execution["objectsPerChild"] = s.Engine.ObjectConcurrency()
		transfers := s.Engine.Transfers()
		execution["adaptiveConcurrencyProtocol"] = AdaptiveConcurrencyProtocol
		execution["adaptiveConcurrency"] = transfers.Adaptive
		execution["activeTransfers"] = transfers.Active
		execution["transferLimit"] = transfers.Limit
		if transfers.Adaptive {
			execution["adaptiveSample"] = transfers.Sample
		}
		status := s.Engine.Finalizations()
		execution["finalizationConcurrencyProtocol"] = FinalizationConcurrencyProtocol
		execution["finalizationConcurrency"] = status.Configured
		execution["maxConcurrentFinalizations"] = status.Limit
		execution["activeFinalizations"] = status.Active
		execution["waitingFinalizations"] = status.Waiting
		// The console offers the scan concurrency setting by this field.
		execution["scanConcurrencyProtocol"] = ScanConcurrencyProtocol
		identity := hostIdentity()
		result := map[string]any{"success": true, "hostname": identity["hostname"], "localIps": identity["localIps"], "rateLimit": rates, "rateLimitHistory": history, "localStorage": s.Nodes.Config(), "executionStatus": execution,
			"scanProtocol": discovery.ScanProtocol}
		if s.Updater != nil {
			result["software"] = s.Updater.Info()
		}
		return respond(result, nil)
	case "node_config":
		var request struct{}
		if err := decode(command.Payload, &request); err != nil {
			return respond(nil, nodecontrol.ErrInvalid)
		}
		config := s.Nodes.Config()
		identity := hostIdentity()
		return respond(struct {
			nodecontrol.Config
			Hostname any `json:"hostname"`
			LocalIPs any `json:"localIps"`
		}{config, identity["hostname"], identity["localIps"]}, nil)
	case "node_config_set":
		s.nodeConfigMu.Lock()
		defer s.nodeConfigMu.Unlock()
		var request nodecontrol.ConfigChange
		if err := decode(command.Payload, &request); err != nil {
			return respond(nil, nodecontrol.ErrInvalid)
		}
		config, err := s.Nodes.UpdateConfig(ctx, request)
		if err != nil {
			return respond(nil, err)
		}
		if request.MaxConcurrentChildren != nil || request.ObjectsPerChild != nil || request.AdaptiveConcurrency != nil {
			children, objects := config.MaxConcurrentChildren, config.ObjectsPerChild
			if request.MaxConcurrentChildren == nil && request.ObjectsPerChild == nil {
				// A mode-only edit retains a reduced open-file budget.
				_, children = s.Engine.Concurrency()
				objects = s.Engine.ObjectConcurrency()
			}
			if err := s.Engine.SetConcurrencyPolicy(children, objects, request.MaxConcurrentFinalizations, request.AdaptiveConcurrency); err != nil {
				return respond(nil, err)
			}
			s.signal()
		} else if request.MaxConcurrentFinalizations != nil {
			if err := s.Engine.SetFinalizationConcurrency(config.MaxConcurrentFinalizations); err != nil {
				return respond(nil, err)
			}
		}
		if request.MaxConcurrentScans != nil {
			// Running scans continue; see discovery.Scanner.SetConcurrency.
			if err := s.Scanner.SetConcurrency(config.MaxConcurrentScans); err != nil {
				return respond(nil, err)
			}
		}
		return respond(config, nil)
	case "node_rate_set":
		var request struct {
			Type string   `json:"type"`
			QPS  *float64 `json:"qps"`
		}
		if err := decode(command.Payload, &request); err != nil || request.QPS == nil {
			return respond(nil, nodecontrol.ErrInvalid)
		}
		if err := s.Nodes.SetRate(ctx, request.Type, *request.QPS); err != nil {
			return respond(nil, err)
		}
		rates, err := s.Nodes.Snapshot()
		return respond(rates, err)
	case "node_rate_history":
		var request struct {
			Limit int `json:"limit"`
		}
		if err := decode(command.Payload, &request); err != nil {
			return respond(nil, nodecontrol.ErrInvalid)
		}
		history, err := s.Nodes.History(request.Limit)
		return respond(history, err)
	case "node_rate_detail":
		var request struct {
			EventID string `json:"eventId"`
			Cursor  string `json:"cursor"`
		}
		if err := decode(command.Payload, &request); err != nil {
			return respond(nil, nodecontrol.ErrInvalid)
		}
		detail, err := s.Nodes.Detail(request.EventID, request.Cursor)
		return respond(detail, err)
	}
	panic("unreachable node operation")
}
