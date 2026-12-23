package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MoonWX/oss-transfer/internal/jdnotify"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
)

// Keep all broker credentials out of arguments, callback URLs and task state.
// One configuration binds one dedicated queue to a single source bucket.
type config struct {
	Console    *consoleConfig  `json:"console,omitempty"`
	Bucket     string          `json:"bucket"`
	Queue      json.RawMessage `json:"queue"`
	Ingress    *ingressConfig  `json:"ingress"`
	Delivery   *deliveryConfig `json:"delivery"`
	Quarantine json.RawMessage `json:"quarantine,omitempty"`
}
type ingressConfig struct {
	OutboxFile         string `json:"outboxFile,omitempty"`
	Listen             string `json:"listen"`
	Provider           string `json:"provider"`
	Prefix             string `json:"prefix,omitempty"`
	QueueFormat        string `json:"queueFormat,omitempty"`
	TokenEnv           string `json:"tokenEnv"`
	RuleID             string `json:"ruleId,omitempty"`
	SigningCertificate string `json:"signingCertificate,omitempty"`
	CertFile           string `json:"certFile,omitempty"`
	KeyFile            string `json:"keyFile,omitempty"`
	ClientCAFile       string `json:"clientCAFile,omitempty"`
	token              string
	verifier           *jdnotify.Verifier
	tlsConfig          *tls.Config
	console            bool
}
type deliveryConfig struct {
	URL      string `json:"url"`
	TokenEnv string `json:"tokenEnv"`
	Format   string `json:"format,omitempty"`
	RuleID   string `json:"ruleId,omitempty"`
	token    string
}

var (
	envName      = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	tokenPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)
	rulePattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	hookPath     = regexp.MustCompile(`^/api/hooks/webhook/([1-9][0-9]{0,18}|r[0-9a-f]{32})$`)
	errSettings  = errors.New("invalid queue settings or missing credentials")
)

// encoding/json accepts repeated and case-insensitive field names. Reject
// ambiguous configuration rather than silently replacing a queue or destination.
func uniqueFields(dec *json.Decoder, depth int) bool {
	if depth > 16 {
		return false
	}
	token, err := dec.Token()
	if err != nil {
		return false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return true
	}
	seen := make(map[string]bool)
	for dec.More() {
		if delim == '{' {
			key, err := dec.Token()
			name, valid := key.(string)
			name = strings.ToLower(name)
			if err != nil || !valid || seen[name] {
				return false
			}
			seen[name] = true
		}
		if !uniqueFields(dec, depth+1) {
			return false
		}
	}
	_, err = dec.Token()
	return err == nil
}

// Never echo malformed input. It may include a pasted secret.
func strict(raw []byte, dst any) bool {
	if !utf8.Valid(raw) || !uniqueFields(json.NewDecoder(bytes.NewReader(raw)), 0) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(new(any)) == io.EOF
}

func secret(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if envName.MatchString(name) {
		if v := os.Getenv(name); v != "" && !strings.ContainsAny(v, "\r\n") {
			return v, nil
		}
	}
	return "", errSettings
}

func validPort(value string) bool {
	n, err := strconv.ParseUint(value, 10, 16)
	return err == nil && n > 0
}
func loopback(host string) bool { return net.ParseIP(host).IsLoopback() }
func localDial(ctx context.Context, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !loopback(host) {
		return nil, errSettings
	}
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
}

func endpoint(s, secure, local string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.Port() != "" && !validPort(u.Port()) || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.EscapedPath() != u.Path || strings.ContainsAny(s, "?#\\ \n\t") ||
		(u.Scheme != secure && !(local != "" && u.Scheme == local && loopback(u.Hostname()))) {
		return nil, errSettings
	}
	return u, nil
}

func validateFormat(provider, rule string) bool {
	if provider == objectevent.JDCloud {
		return rulePattern.MatchString(rule)
	}
	return objectevent.Auth(provider) != "" && rule == ""
}

func (i *ingressConfig) validate() error {
	if p := i.OutboxFile; p != "" && (!filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ContainsRune(p, 0)) {
		return errors.New("ingress.outboxFile must be an absolute, clean file path")
	}
	host, port, e := net.SplitHostPort(i.Listen)
	if e != nil || !validPort(port) || (i.KeyFile == "") != (i.CertFile == "") || i.KeyFile == "" && !loopback(host) {
		return errors.New("ingress requires a loopback address or a TLS certificate and key")
	}
	if i.console {
		if objectevent.Auth(i.Provider) == "" || i.RuleID != "" || i.TokenEnv != "" || i.QueueFormat != "" {
			return errors.New("console receivers use per-task rules and credentials")
		}
	} else if !validateFormat(i.Provider, i.RuleID) {
		return errors.New("invalid ingress provider or ruleId")
	}
	if len(i.Prefix) > 1024 || strings.ContainsRune(i.Prefix, 0) {
		return errors.New("invalid ingress prefix")
	}
	if i.QueueFormat != "" && i.QueueFormat != objectevent.Webhook && !(i.Provider == objectevent.JDCloud && i.QueueFormat == objectevent.JDCloud) {
		return errors.New("use webhook format or preserve jdcloud for a signed JD Cloud source")
	}
	if i.ClientCAFile != "" && i.CertFile == "" {
		return errors.New("clientCAFile requires TLS")
	}
	i.token, e = secret(i.TokenEnv)
	if e != nil || !i.console && !tokenPattern.MatchString(i.token) {
		return errors.New("ingress needs a 43-character base64url secret in tokenEnv")
	}
	if i.Provider == objectevent.JDCloud {
		var pem []byte
		if i.SigningCertificate != "" {
			pem, e = readLimited(i.SigningCertificate)
			if e != nil {
				return errors.New("cannot load JD Cloud signing certificate")
			}
		}
		i.verifier, e = jdnotify.NewVerifier(pem)
		if e != nil {
			return errors.New("invalid JD Cloud signing certificate")
		}
	} else if i.SigningCertificate != "" {
		return errors.New("signingCertificate is only valid with jdcloud")
	}
	return i.loadTLS()
}
func (d *deliveryConfig) validate() error {
	u, e := endpoint(d.URL, "https", "http")
	if e != nil || !hookPath.MatchString(u.Path) {
		return errors.New("delivery requires the task's generic Webhook URL over HTTPS or loopback HTTP")
	}
	d.token, e = secret(d.TokenEnv)
	if e != nil || !tokenPattern.MatchString(d.token) {
		return errors.New("invalid task webhook tokenEnv")
	}
	if d.Format == "" {
		d.Format = objectevent.Webhook
	}
	if !validateFormat(d.Format, d.RuleID) {
		return errors.New("invalid queue message format or ruleId")
	}
	return nil
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errSettings
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 || len(data) == 0 {
		return nil, errSettings
	}
	return data, nil
}
func configure(raw []byte) (*service, error) {
	return configureMode(raw, false)
}

func configureMode(raw []byte, receiver bool) (*service, error) {
	var c config
	if len(raw) > 65536 || !strict(raw, &c) || c.Bucket == "" || strings.TrimSpace(c.Bucket) != c.Bucket || len(c.Bucket) > 255 || strings.ContainsRune(c.Bucket, 0) || c.Ingress == nil && c.Delivery == nil {
		return nil, errors.New("supply a source bucket, queue and at least one of ingress and delivery")
	}
	if c.Console != nil {
		if !receiver || c.Ingress == nil || c.Delivery != nil || c.Quarantine != nil {
			return nil, errSettings
		}
		c.Ingress.console = true
	}
	if c.Ingress != nil {
		if err := c.Ingress.validate(); err != nil {
			return nil, err
		}
	}
	if c.Delivery != nil {
		if err := c.Delivery.validate(); err != nil {
			return nil, err
		}
		if c.Ingress != nil && (c.Delivery.Format != objectevent.Webhook || c.Ingress.QueueFormat == objectevent.JDCloud || c.Ingress.token == c.Delivery.token) {
			return nil, errors.New("use webhook format and independent ingress and delivery credentials")
		}
	}
	driver, err := openDriver(c.Queue, c.Delivery != nil, c.Ingress != nil)
	if err != nil {
		return nil, err
	}
	svc := &service{cfg: c, driver: driver, http: deliveryClient(), slots: make(chan struct{}, 16)}
	if c.Ingress != nil {
		svc.producer = newPublisher(driver)
	}
	if c.Quarantine != nil {
		if c.Delivery == nil {
			return nil, errors.New("quarantine requires delivery")
		}
		dlq, err := openDriver(c.Quarantine, false, true)
		if err != nil {
			return nil, fmt.Errorf("quarantine: %w", err)
		}
		if dlq.identity == driver.identity {
			return nil, errors.New("use a separate quarantine queue")
		}
		svc.quarantine = newPublisher(dlq)
	}
	return svc, nil
}
