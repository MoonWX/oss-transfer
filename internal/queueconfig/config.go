// Package queueconfig contains the public binding and private credentials used
// by the Master and its optional queue companion. It has no broker SDK imports.
package queueconfig

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
)

const (
	Callback = "callback"
	Direct   = "direct"
	Receiver = "receiver"
)

var (
	ErrConnection  = errors.New("Check queue type, address and credentials")
	ErrName        = errors.New("Enter a unique queue connection name")
	ErrMissing     = errors.New("Queue connection not found")
	ErrBinding     = errors.New("Check the queue, subscription and event format")
	ErrInUse       = errors.New("Queue or consumer group is already used by another task")
	ErrUnavailable = errors.New("Queue service is not available")
	ErrProbe       = errors.New("Cannot connect to the queue. Check the address and credentials")
	ErrFull        = errors.New("Too many active queue connections")
	idPattern      = regexp.MustCompile("^[0-9a-f]{32}$")
	partPattern    = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$")
	regionPattern  = regexp.MustCompile("^[a-z]{2,4}(-[a-z0-9]+)+-[0-9]+$")
	smqOrigin      = regexp.MustCompile(`^https://[0-9]+\.mns\.[a-z0-9-]+\.aliyuncs\.com$`)
	smqName        = regexp.MustCompile("^[A-Za-z][a-zA-Z0-9-]{0,255}$")
	kafkaName      = regexp.MustCompile("^[a-zA-Z0-9._-]{1,249}$")
)

func ID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func ValidID(s string) bool { return idPattern.MatchString(s) }

// Only Profile can be returned to the browser. Secrets stay in the encrypted
// database and travel to a private child process through an anonymous pipe.
type Profile struct {
	ID             string `json:"id,omitempty"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Address        string `json:"address,omitempty"`
	Auth           string `json:"auth,omitempty"`
	Username       string `json:"username,omitempty"`
	SessionSeconds int    `json:"sessionTimeoutSeconds,omitempty"`
	Namespace      string `json:"namespace,omitempty"`
	Plaintext      bool   `json:"plaintext,omitempty"`
}
type Connection struct {
	Profile
	Password         string `json:"password,omitempty"`
	AccessKey        string `json:"accessKey,omitempty"`
	SecretKey        string `json:"secretKey,omitempty"`
	Token            string `json:"token,omitempty"`
	ConnectionString string `json:"connectionString,omitempty"`
}

// Binding deliberately has no free-form client configuration, environment
// references, endpoint overrides or secrets. It may be included in a task.
type Binding struct {
	ConnectionID string `json:"connectionId"`
	ReceiverID   string `json:"receiverId,omitempty"`
	Mode         string `json:"mode"`
	Channel      string `json:"channel"`
	Group        string `json:"group,omitempty"`
	Consumer     string `json:"consumer,omitempty"`
	Field        string `json:"field,omitempty"`
	Subject      string `json:"subject,omitempty"`
	QueueType    string `json:"queueType,omitempty"`
	MessageGroup string `json:"messageGroup,omitempty"`
	Format       string `json:"format,omitempty"`
	RuleID       string `json:"ruleId,omitempty"`
	Quarantine   string `json:"quarantine,omitempty"`
}

// Route is assigned inside the task creation transaction. Its identity and
// generated consumer names survive a restart, pause or callback rotation.
type Route struct {
	ID      string  `json:"id"`
	TaskID  int64   `json:"taskId"`
	Bucket  string  `json:"bucket"`
	Binding Binding `json:"binding"`
}

func valid(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, '\ufffd') && strings.IndexFunc(s, unicode.IsControl) < 0
}
func clean(s string, max int) bool {
	return valid(s, max) && s == strings.TrimSpace(s)
}
func hostPort(s string, loopOnly bool) bool {
	host, port, err := net.SplitHostPort(s)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || e != nil || n == 0 || strings.ContainsAny(host, "/?@#\\, \t%") {
		return false
	}
	return !loopOnly || net.ParseIP(host).IsLoopback()
}
func endpoint(s, secure, local string, port bool) (*url.URL, bool) {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(s, "?#\\ ,\t\r\n") || u.RawQuery != "" || u.EscapedPath() != u.Path || strings.HasSuffix(u.Host, ":") || ((port || u.Port() != "") && !hostPort(u.Host, false)) {
		return nil, false
	}
	return u, u.Scheme == secure || (local != "" && u.Scheme == local && net.ParseIP(u.Hostname()).IsLoopback())
}

func (c Connection) BrokerList() []string {
	addrs := strings.Split(c.Address, ",")
	for i, v := range addrs {
		addrs[i] = strings.TrimSpace(v)
	}
	return addrs
}
func (c Connection) ServiceBus() (host, entity string, ok bool) {
	items := map[string]string{}
	for part := range strings.SplitSeq(c.ConnectionString, ";") {
		if part == "" {
			continue
		}
		k, v, found := strings.Cut(part, "=")
		k = strings.ToLower(k)
		if !found || v == "" || items[k] != "" || !slices.Contains([]string{"endpoint", "entitypath", "sharedaccesskey", "sharedaccesskeyname", "sharedaccesssignature"}, k) {
			return "", "", false
		}
		items[k] = v
	}
	u, good := endpoint(strings.ToLower(strings.TrimSuffix(items["endpoint"], "/")), "sb", "", false)
	if !good || u.Path != "" || u.Port() != "" || items["sharedaccesssignature"] == "" && (items["sharedaccesskeyname"] == "" || items["sharedaccesskey"] == "") {
		return "", "", false
	}
	return u.Host, items["entitypath"], true
}
func (c Connection) Validate() error {
	if !clean(c.Name, 128) || c.Name == "" {
		return ErrName
	}
	if !clean(c.Address, 2048) || !clean(c.Username, 256) || !clean(c.Namespace, 128) || !clean(c.AccessKey, 512) || !valid(c.Password, 4096) || !valid(c.SecretKey, 4096) || !valid(c.Token, 8192) || !valid(c.ConnectionString, 8192) {
		return ErrConnection
	}
	if c.Type != "kafka" && (c.Plaintext || c.SessionSeconds != 0 || c.Auth != "") || c.Type != "rocketmq" && c.Namespace != "" ||
		c.Type != "servicebus" && c.ConnectionString != "" ||
		c.Type != "rocketmq" && c.Type != "smq" && (c.AccessKey != "" || c.SecretKey != "") ||
		!slices.Contains([]string{"pulsar", "jetstream", "rocketmq", "smq"}, c.Type) && c.Token != "" ||
		!slices.Contains([]string{"kafka", "rabbitmq", "redis", "amqp10"}, c.Type) && (c.Username != "" || c.Password != "") {
		return ErrConnection
	}
	switch c.Type {
	case "kafka":
		if c.SessionSeconds != 0 && (c.SessionSeconds < 9 || c.SessionSeconds > 300) {
			return ErrConnection
		}
		if c.Auth == "" {
			if c.Username != "" || c.Password != "" {
				return ErrConnection
			}
		} else if (c.Auth != "scram-sha-256" && c.Auth != "scram-sha-512") || c.Username == "" || c.Password == "" {
			return ErrConnection
		}
		brokers := c.BrokerList()
		if len(brokers) > 32 {
			return ErrConnection
		}
		for _, a := range brokers {
			if !hostPort(a, c.Plaintext) {
				return ErrConnection
			}
		}
	case "redis", "rabbitmq", "amqp10", "jetstream", "pulsar":
		pair := map[string][2]string{"redis": {"rediss", "redis"}, "rabbitmq": {"amqps", "amqp"}, "amqp10": {"amqps", "amqp"}, "jetstream": {"tls", "nats"}, "pulsar": {"pulsar+ssl", "pulsar"}}[c.Type]
		u, ok := endpoint(c.Address, pair[0], pair[1], c.Type == "redis" || c.Type == "pulsar")
		if !ok || u.Path != "" && c.Type != "rabbitmq" {
			return ErrConnection
		}
		if (c.Type == "rabbitmq" || c.Type == "amqp10") && (c.Username == "" || c.Password == "") || c.Type == "redis" && c.Username != "" && c.Password == "" {
			return ErrConnection
		}
	case "rocketmq":
		if !hostPort(c.Address, false) || (c.AccessKey == "") != (c.SecretKey == "") || c.AccessKey == "" && c.Token != "" {
			return ErrConnection
		}
	case "sqs":
		if !regionPattern.MatchString(c.Address) {
			return ErrConnection
		}
	case "smq":
		if !smqOrigin.MatchString(c.Address) || c.AccessKey == "" || c.SecretKey == "" {
			return ErrConnection
		}
	case "pubsub":
		if !partPattern.MatchString(c.Address) {
			return ErrConnection
		}
	case "servicebus":
		if _, _, ok := c.ServiceBus(); !ok || c.Address != "" {
			return ErrConnection
		}
	default:
		return ErrConnection
	}
	return nil
}
func (b Binding) Validate() error {
	if b.Mode == Receiver && !ValidID(b.ReceiverID) || b.Mode != Receiver && b.ReceiverID != "" {
		return ErrBinding
	}
	if !ValidID(b.ConnectionID) || b.Channel == "" || !clean(b.Channel, 1024) || !clean(b.Quarantine, 1024) || b.Quarantine == b.Channel {
		return ErrBinding
	}
	// Public task records and their exports are not secret storage.
	for _, s := range []string{b.Channel, b.Quarantine, b.Group, b.Consumer, b.Subject, b.Field, b.MessageGroup} {
		if strings.ContainsAny(s, "?#@") {
			return ErrBinding
		}
	}
	for _, s := range []string{b.Group, b.Consumer, b.Subject, b.Field, b.MessageGroup, b.QueueType, b.RuleID} {
		if !clean(s, 255) {
			return ErrBinding
		}
	}
	switch b.Mode {
	case Callback, Receiver:
		if b.Format != "" || b.RuleID != "" {
			return ErrBinding
		}
	case Direct:
		if objectevent.Auth(b.Format) == "" || b.Format == objectevent.JDCloud && !partPattern.MatchString(b.RuleID) || b.Format != objectevent.JDCloud && b.RuleID != "" {
			return ErrBinding
		}
	default:
		return ErrBinding
	}
	return nil
}

func (b Binding) Resolve(c Connection, routeID string) (Binding, error) {
	if err := b.Validate(); err != nil || b.ConnectionID != c.ID || !ValidID(routeID) {
		return b, ErrBinding
	}
	if c.Validate() != nil {
		return b, ErrConnection
	}
	if c.Type != "redis" && (b.Field != "" || b.Consumer != "") || c.Type != "jetstream" && b.Subject != "" || c.Type != "sqs" && b.MessageGroup != "" || c.Type != "rabbitmq" && b.QueueType != "" {
		return b, ErrBinding
	}
	identity := "oss-transfer-" + routeID
	switch c.Type {
	case "kafka", "redis", "pulsar":
		if b.Group == "" {
			b.Group = identity
		}
		if c.Type == "redis" && b.Consumer == "" {
			b.Consumer = identity
		}
	case "jetstream", "rocketmq", "pubsub":
		if b.Group == "" {
			return b, ErrBinding
		}
	default:
		if b.Group != "" {
			return b, ErrBinding
		}
	}
	if b.Quarantine != "" && strings.EqualFold(b.Channel, b.Quarantine) {
		return b, ErrBinding
	}
	for _, channel := range []string{b.Channel, b.Quarantine} {
		if channel == "" {
			continue
		}
		switch c.Type {
		case "kafka":
			if !kafkaName.MatchString(channel) || channel == "." || channel == ".." {
				return b, ErrBinding
			}
		case "rabbitmq":
			if b.QueueType != "" && b.QueueType != "classic" && b.QueueType != "quorum" || len(channel) > 255 || strings.HasPrefix(channel, "amq.") {
				return b, ErrBinding
			}
		case "jetstream":
			if !partPattern.MatchString(b.Channel) || !partPattern.MatchString(b.Group) || !validSubject(b.Subject) || b.Quarantine != "" && (!validSubject(b.Quarantine) || b.Subject == b.Quarantine) {
				return b, ErrBinding
			}
		case "rocketmq":
			if !partPattern.MatchString(channel) || !partPattern.MatchString(b.Group) {
				return b, ErrBinding
			}
		case "pulsar":
			p, found := strings.CutPrefix(channel, "persistent://")
			if !found || strings.Count(p, "/") != 2 || strings.Contains(p, "//") || strings.ContainsAny(p, "?# \t") || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
				return b, ErrBinding
			}
		case "sqs":
			u, ok := endpoint(channel, "https", "", false)
			if !ok || u.Port() != "" || len(strings.Split(strings.Trim(u.Path, "/"), "/")) != 2 || !(strings.HasSuffix(u.Hostname(), ".amazonaws.com") || strings.HasSuffix(u.Hostname(), ".amazonaws.com.cn")) {
				return b, ErrBinding
			}
			if (b.Mode == Callback || b.Mode == Receiver || channel != b.Channel) && strings.HasSuffix(channel, ".fifo") != (b.MessageGroup != "") {
				return b, ErrBinding
			}
		case "pubsub":
			if strings.ContainsAny(channel+b.Group, "/ \t") {
				return b, ErrBinding
			}
		case "smq":
			if !smqName.MatchString(channel) {
				return b, ErrBinding
			}
		case "servicebus":
			_, entity, ok := c.ServiceBus()
			if !ok || entity != "" && entity != channel || strings.ContainsAny(channel, "?#\\ ") {
				return b, ErrBinding
			}
		}
	}
	return b, nil
}
func validSubject(s string) bool {
	return s != "" && !strings.ContainsAny(s, "* >\t") && !strings.Contains(s, "..") && !strings.HasPrefix(s, ".") && !strings.HasSuffix(s, ".")
}
