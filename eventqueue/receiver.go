package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/MoonWX/oss-transfer/internal/eventoutbox"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
)

func (i *ingressConfig) loadTLS() error {
	if i.CertFile == "" {
		return nil
	}
	pair, err := tls.LoadX509KeyPair(i.CertFile, i.KeyFile)
	if err != nil {
		return errors.New("invalid ingress TLS key pair")
	}
	if pair.Leaf == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return errors.New("invalid ingress TLS certificate")
		}
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	if i.ClientCAFile != "" {
		ca, err := readLimited(i.ClientCAFile)
		pool := x509.NewCertPool()
		if err != nil || !pool.AppendCertsFromPEM(ca) {
			return errors.New("invalid ingress client CA")
		}
		cfg.ClientCAs, cfg.ClientAuth = pool, tls.RequireAndVerifyClientCert
	}
	i.tlsConfig = cfg
	return nil
}

func (i *ingressConfig) validAt(now time.Time) bool {
	if i.Provider == objectevent.JDCloud && !i.verifier.ValidAt(now) {
		return false
	}
	if i.tlsConfig != nil {
		cert := i.tlsConfig.Certificates[0].Leaf
		return cert != nil && !now.Before(cert.NotBefore) && !now.After(cert.NotAfter)
	}
	return true
}

// A receiver never receives the task's credentials or starts a consumer.
// Only validated key hints and scoped verifiers are stored locally.
func configureReceiver(raw []byte) (*service, error) {
	s, err := configureMode(raw, true)
	if err != nil {
		return nil, err
	}
	if s.cfg.Ingress == nil || s.cfg.Delivery != nil || s.quarantine != nil {
		return nil, errors.New("receiver requires ingress only; remove delivery and quarantine")
	}
	if !s.cfg.Ingress.validAt(time.Now()) {
		return nil, errors.New("ingress or signing certificate is outside its validity period")
	}
	probe := s.driver.ready
	if probe == nil {
		probe = s.driver.probe
	}
	if probe == nil {
		return nil, errors.New("no receiver health check for this queue")
	}
	s.receiver = &receiverHealth{ingress: s.cfg.Ingress, probe: probe}
	if s.cfg.Console != nil {
		s.console, err = newReceiverConsole(s.cfg)
		if err != nil {
			return nil, err
		}
		s.receiver.console = s.console
	}
	if s.driver.name == "kafka" {
		s.driver.groupCommits = true
	}
	return s, nil
}

func runReceiver(args []string) error {
	if len(args) > 0 && args[0] == "register" {
		return registerReceiver(args[1:])
	}
	flags := flag.NewFlagSet("receiver", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Flag errors can contain pasted credentials.
	configFile := flags.String("config", "", "Receiver JSON file")
	check := flags.Bool("check", false, "Validate locally without contacting the queue")
	probe := flags.Bool("probe", false, "Check queue readiness without writing or consuming")
	generate := flags.Bool("generate-token", false, "Print a fresh 256-bit base64url secret")
	const usage = "usage: oss-transfer-queue receiver -config FILE [-check|-probe] | -generate-token | register -help"
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(os.Stdout)
			fmt.Println(usage)
			flags.PrintDefaults()
			return nil
		}
		return errors.New(usage)
	}
	if flags.NArg() > 0 || *check && *probe || *generate && flags.NFlag() != 1 {
		return errors.New(usage)
	}
	if *generate {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return errors.New("cannot generate receiver secret")
		}
		fmt.Println(base64.RawURLEncoding.EncodeToString(secret[:]))
		return nil
	}
	if *configFile == "" {
		return errors.New(usage)
	}
	raw, err := readLimited(*configFile)
	if err != nil {
		return errors.New("cannot read receiver configuration (maximum 64 KiB)")
	}
	s, err := configureReceiver(raw)
	if err != nil {
		return err
	}
	format := s.cfg.Ingress.QueueFormat
	if s.console != nil {
		format = "receiver"
	}
	if format == "" {
		format = objectevent.Webhook
	}
	if *check {
		if s.console != nil {
			fmt.Println("Receiver configuration OK. Console managed.")
			return nil
		}
		fmt.Printf("Receiver configuration OK. Use direct consumption, format %s.\n", format)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *probe {
		if !s.receiver.refresh(ctx) {
			return errors.New("receiver queue probe failed")
		}
		if s.console != nil {
			fmt.Println("Receiver queue probe OK. Console managed.")
			return nil
		}
		fmt.Printf("Receiver probe OK. Use direct consumption, format %s.\n", format)
		return nil
	}
	slog.Info("independent event receiver", "provider", s.cfg.Ingress.Provider, "queueFormat", format)
	return s.runWithJournal(ctx, *configFile)
}

// Probe on one background worker. Health requests must never create broker
// traffic, leak a bucket name, join a consumer group or publish a canary.
type receiverHealth struct {
	journal *eventoutbox.Journal
	console *receiverConsole
	ingress *ingressConfig
	probe   func(context.Context) error

	mu          sync.Mutex
	until       time.Time
	failures    uint64
	draining    bool
	writeFailed bool
	awaitingAck bool
}

const (
	probeInterval = 5 * time.Second
	probeTimeout  = 5 * time.Second
	probeMaxAge   = 3 * probeInterval
)

func (h *receiverHealth) refresh(parent context.Context) bool {
	h.mu.Lock()
	generation, retryDisk := h.failures, h.writeFailed
	h.mu.Unlock()
	if retryDisk && h.journal != nil && h.journal.ProbeWrite() == nil {
		h.mu.Lock()
		if generation == h.failures {
			h.writeFailed = false
		}
		h.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(parent, probeTimeout)
	defer cancel()
	err := h.probe(ctx)
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	// A slow positive probe must not undo a more recent failed write.
	if err != nil || ctx.Err() != nil || h.draining || h.writeFailed || h.awaitingAck || generation != h.failures || !h.ingress.validAt(now) {
		h.until = time.Time{}
		return false
	}
	h.until = now.Add(probeMaxAge)
	return true
}

func (h *receiverHealth) journalFailure() {
	h.mu.Lock()
	h.failures++
	h.writeFailed = true
	h.mu.Unlock()
}

func (h *receiverHealth) publishFailure() {
	h.mu.Lock()
	h.failures++
	// A durable pump retries even when the broker-ready pool is closed.
	// A legacy sender without a journal needs a probe to admit its next POST.
	h.awaitingAck = h.journal != nil
	h.until = time.Time{}
	h.mu.Unlock()
}

func (h *receiverHealth) publishConfirmed() {
	h.mu.Lock()
	h.awaitingAck = false
	h.mu.Unlock()
}

func (h *receiverHealth) drain() {
	h.mu.Lock()
	h.draining = true
	h.mu.Unlock()
}

func (h *receiverHealth) watch(ctx context.Context) {
	tick := time.NewTicker(probeInterval)
	defer tick.Stop()
	var last bool
	for first := true; ctx.Err() == nil; first = false {
		ok := h.refresh(ctx)
		if ctx.Err() != nil {
			return
		}
		if first || last != ok {
			slog.Info("receiver queue readiness", "ready", ok)
		}
		last = ok
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (h *receiverHealth) brokerReady() bool {
	h.mu.Lock()
	draining, until := h.draining || h.writeFailed, h.until
	h.mu.Unlock()
	now := time.Now()
	return !draining && now.Before(until) && h.ingress.validAt(now) && (h.journal == nil || h.journal.CanAccept())
}

func (h *receiverHealth) ready() bool {
	return h.brokerReady() && (h.console == nil || h.console.valid(time.Now()))
}

func (h *receiverHealth) handle(w http.ResponseWriter, r *http.Request) bool {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.RawQuery == "" && !r.URL.ForceQuery {
		switch r.URL.EscapedPath() {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			return true
		case "/acceptz":
			// Used only by a backup pool when no broker-ready replica
			// remains. The normal readiness contract stays unchanged.
			now := time.Now()
			h.mu.Lock()
			draining := h.draining || h.writeFailed
			h.mu.Unlock()
			if !draining && h.journal != nil && h.ingress.validAt(now) && (h.console == nil || h.console.valid(now)) && h.journal.CanAccept() {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return true
		case "/readyz":
			if h.ready() {
				w.WriteHeader(http.StatusOK)
			} else {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return true
		}
	}
	h.mu.Lock()
	draining := h.draining
	h.mu.Unlock()
	if draining {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	return false
}
