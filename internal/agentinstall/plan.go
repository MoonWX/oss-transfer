// Package agentinstall handles explicit installer operations on an existing
// Agent. Ordinary startup and upgrades never opt into changing its identity.
package agentinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/MoonWX/oss-transfer/internal/agent"
	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/servicehost"
	"github.com/MoonWX/oss-transfer/internal/state"
)

type Installer struct {
	Directory string
	Options   agent.Options
}

type Plan struct {
	Action   string
	Origin   string
	identity agent.Identity
	resume   bool
	retire   bool
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.Path == "" && !strings.ContainsAny(origin, "?#\t\r\n ") && !strings.HasSuffix(origin, ":")
}

func (i Installer) validate() error {
	if !validOrigin(i.Options.MasterURL) || i.Options.JoinToken == "" || !filepath.IsAbs(i.Directory) ||
		filepath.Dir(i.Directory) == i.Directory || strings.ContainsAny(i.Directory, "\t\r\n") {
		return errors.New("use an Agent invitation and an existing Agent data directory")
	}
	if err := checkDir(i.Directory); err != nil {
		return err
	}
	for _, name := range []string{"master.db", "master.db.key", "CURRENT", "rocksdb/CURRENT"} {
		if _, err := os.Lstat(filepath.Join(i.Directory, name)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot replace a shared or legacy data directory")
		}
	}
	return nil
}

var errUnsupported = errors.New("the Master does not support Agent enrollment checks; upgrade the Master first")

func (i Installer) preview(ctx context.Context, identity agent.Identity) (cluster.EnrollmentPreview, error) {
	var result cluster.EnrollmentPreview
	probe := cluster.EnrollmentProbe{Token: i.Options.JoinToken, InstanceID: identity.InstanceID}
	body, err := json.Marshal(probe)
	if err != nil {
		return result, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.Options.MasterURL+"/api/agents/join/preview", bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: i.Options.HTTPTransport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return result, fmt.Errorf("check Agent invitation: %w", err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return result, errUnsupported
	case http.StatusOK:
	default:
		// Never echo untrusted response bodies, redirects or invitation URLs.
		return result, fmt.Errorf("enroll Agent: HTTP %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result); err != nil {
		return result, errors.New("invalid Master enrollment check response")
	}
	switch result.Status {
	case "new":
	case "active", "removed":
		if identity.EnrollmentID != "" && !result.Matches(probe, identity.EnrollmentID, identity.Credential) {
			return result, errors.New("Agent registration does not match this Master; verify the node in the console")
		}
	default:
		return result, errors.New("unknown Master enrollment status")
	}
	return result, nil
}

// Plan first uses a non-authoritative hint from the running service. When
// unavailable, a stopped store can be read without copying or initializing it.
// A second, offline check is mandatory before swapping state or changing URLs.
func (i Installer) Plan(ctx context.Context, online bool) (Plan, error) {
	if err := i.validate(); err != nil {
		return Plan{}, err
	}
	if err := CheckSettled(i.Directory); err != nil {
		return Plan{}, err
	}
	var id agent.Identity
	if online {
		id.MasterURL, id.InstanceID = servicehost.AgentEnrollmentHint(i.Directory)
	}
	if !validOrigin(id.MasterURL) || id.InstanceID == "" {
		id = agent.Identity{}
		err := state.InspectAgentIdentity(filepath.Join(i.Directory, "agent.db"), &id, true)
		if online && errors.Is(err, bolt.ErrTimeout) {
			// No local grant on an older or disconnected Agent. Still reject
			// bad invitations before stopping it and inspect again offline.
			if _, err := i.preview(ctx, agent.Identity{}); err != nil && !errors.Is(err, errUnsupported) {
				return Plan{}, err
			}
			return Plan{Action: "inspect"}, nil
		}
		if err != nil {
			return Plan{}, err
		}
		if id.InstanceID == "" {
			return Plan{}, errors.New("missing saved Agent ID")
		}
		if id.EnrollmentID == "" {
			// Only the original endpoint can finish a pending enrollment.
			// Never silently generate a new identity after a lost response.
			if id.MasterURL != i.Options.MasterURL || (id.PendingToken == "") != (id.Credential == "") ||
				(id.PendingToken != "" && id.PendingToken != i.Options.JoinToken) {
				return Plan{}, errors.New("finish the original Agent enrollment before switching Masters")
			}
			if _, err := i.preview(ctx, id); err != nil && !errors.Is(err, errUnsupported) {
				return Plan{}, err
			}
			return Plan{Action: "pending", Origin: id.MasterURL}, nil
		}
		if id.Credential == "" || id.PendingToken != "" {
			return Plan{}, errors.New("incomplete saved Agent registration")
		}
	}
	if !validOrigin(id.MasterURL) {
		return Plan{}, errors.New("invalid saved Master origin")
	}
	plan := Plan{Origin: id.MasterURL, identity: id}
	staged, found, err := i.stagedIdentity()
	if err != nil {
		return Plan{}, err
	}
	if found {
		// A previous join may have committed even when its response was lost.
		// Only the same staged identity may replay that one-use invitation.
		status, err := i.preview(ctx, staged)
		if err != nil {
			return Plan{}, err
		}
		if i.owns(staged) || status.Status == "active" {
			// A new invitation can resume a registration accepted during a
			// failed startup without creating a second node.
			plan.resume = !i.owns(staged)
			if plan.resume && staged.EnrollmentID == "" && staged.PendingToken == "" {
				return Plan{}, errors.New("staged registration has no credential")
			}
			plan.Action = "switch"
			return plan, nil
		}
		// The destination may have been restored since the failed attempt.
		// Prefer a verified original registration to a new identity.
		plan.retire = true
	}
	preview, err := i.preview(ctx, id)
	if errors.Is(err, errUnsupported) && i.owns(id) {
		// An older Master can retry the exact original invitation. A fresh
		// invitation at the same URL may refer to a completely new cluster.
		plan.Action = "legacy"
		return plan, nil
	}
	if err != nil {
		return Plan{}, err
	}
	if preview.Status == "new" {
		plan.Action = "switch"
		return plan, nil
	}
	if id.MasterURL != i.Options.MasterURL && strings.TrimRight(preview.MasterURL, "/") != i.Options.MasterURL {
		return Plan{}, errors.New("use an invitation issued for this Master address")
	}
	if preview.Status == "removed" {
		plan.Action = "rejoin"
	} else {
		plan.Action = "current"
	}
	return plan, nil
}

// Reconnect is only used for a verified active registration or a revoked
// registration with a fresh invitation. A different Master never reaches it.
func (i Installer) Reconnect(ctx context.Context, expected string) error {
	plan, err := i.Plan(ctx, false)
	if err != nil {
		return err
	}
	if (expected != "current" && expected != "rejoin") || plan.Action != expected {
		return errors.New("the Agent registration changed; run the installation again")
	}
	db, err := state.Open(filepath.Join(i.Directory, "agent.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.Update(func(tx *state.Tx) error {
		var current agent.Identity
		found, err := tx.Get("agent-identity", "self", &current)
		if err != nil {
			return err
		}
		if !found || current != plan.identity {
			return errors.New("the Agent identity changed")
		}
		if current.MasterURL == i.Options.MasterURL {
			return nil
		}
		current.MasterURL = i.Options.MasterURL
		return tx.Put("agent-identity", "self", current)
	}); err != nil {
		return err
	}
	if expected == "current" {
		return nil
	}
	runner, err := agent.New(db, i.Options)
	if err != nil {
		return err
	}
	return runner.Enroll(ctx)
}
