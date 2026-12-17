package queueconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Only hashes, scope and routing data cross the control connection. The
// receiver can keep validating grants during a Master outage. Draft expiry
// remains authoritative even while the control connection is unavailable.
const ReceiverLease = 24 * time.Hour
const ReceiverFresh = 15 * time.Second
const MaxSamples = 90
const SampleInterval = 5 * time.Second

type Grant struct {
	// MonitorOnly preserves lag sampling after a callback is disabled. It
	// has a route and a consumer group, but never a verifier or scope.
	MonitorOnly bool   `json:"monitorOnly,omitempty"`
	ID          string `json:"id"`
	Route       string `json:"route"`
	Hash        string `json:"hash"`
	Rule        string `json:"ruleId,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	ObjectKey   string `json:"objectKey,omitempty"`
	Expires     int64  `json:"expires,omitempty"`
	Group       string `json:"group,omitempty"`
	Active      bool   `json:"active,omitempty"`
	Confirmed   bool   `json:"confirmed,omitempty"`
}
type ReceiverSnapshot struct {
	Refill     bool    `json:"refill,omitempty"`
	ReceiverID string  `json:"receiverId"`
	Until      int64   `json:"until"`
	Grants     []Grant `json:"grants"`
	Quarantine string  `json:"quarantine,omitempty"`
}
type QueueSample struct {
	At         int64  `json:"at"`
	Lag        int64  `json:"lag"`
	End        *int64 `json:"end,omitempty"`
	Committed  *int64 `json:"committed,omitempty"`
	Quarantine *int64 `json:"quarantine,omitempty"`
}

// The receiver and consumer must refer to the same resource, even when
// several clusters have identically named topics. Credentials may differ.
func (c Connection) BrokerKey() string {
	address := c.Address
	switch c.Type {
	case "servicebus":
		var ok bool
		if address, _, ok = c.ServiceBus(); !ok {
			return ""
		}
	case "kafka":
		hosts := c.BrokerList()
		for i, h := range hosts {
			hosts[i] = strings.ToLower(h)
		}
		slices.Sort(hosts)
		address = strings.Join(slices.Compact(hosts), ",")
	}
	if address == "" {
		return ""
	}
	raw, _ := json.Marshal([]any{c.Type, address, c.Namespace, c.Plaintext})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type ReplicaReport struct {
	BrokerKey    string                   `json:"brokerKey"`
	QueueType    string                   `json:"queueType,omitempty"`
	MessageGroup string                   `json:"messageGroup,omitempty"`
	Type         string                   `json:"type"`
	Provider     string                   `json:"provider"`
	Bucket       string                   `json:"bucket"`
	Prefix       string                   `json:"prefix,omitempty"`
	Channel      string                   `json:"channel"`
	Subject      string                   `json:"subject,omitempty"`
	Field        string                   `json:"field,omitempty"`
	Ready        bool                     `json:"ready"`
	Applied      []string                 `json:"applied,omitempty"`
	Confirmed    []string                 `json:"confirmed,omitempty"`
	History      map[string][]QueueSample `json:"history,omitempty"`
}
