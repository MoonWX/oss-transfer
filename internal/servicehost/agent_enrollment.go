package servicehost

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
)

// AgentEnrollmentHint reads the node ID while a running Agent holds its
// database lock. The installer must recheck against the stopped database
// before changing anything. Neither the grant nor its signature leaves here.
func AgentEnrollmentHint(directory string) (origin, nodeID string) {
	var auth struct {
		MasterURL string `json:"masterUrl"`
		Role      string `json:"role"`
		Token     string `json:"token"`
	}
	if readMaintenanceJSON(filepath.Join(directory, "cli-local-auth.json"), &auth) != nil || auth.Role != "agent" {
		return "", ""
	}
	parts := strings.Split(auth.Token, ".")
	if len(parts) != 3 || parts[0] != "otcli1" {
		return "", ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Role   string `json:"role"`
		NodeID string `json:"nodeId"`
	}
	if err != nil || json.Unmarshal(payload, &claims) != nil || claims.Role != "agent" {
		return "", ""
	}
	return auth.MasterURL, claims.NodeID
}
