// Package queuebridge supervises an optional, isolated queue driver. Each
// child has one immutable connection and subscription. A lost child or pipe
// can cause redelivery, never an implicit successful acknowledgement.
package queuebridge

import (
	"context"
	"errors"
	"io"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func Companion() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, e := filepath.EvalSymlinks(exe); e == nil {
		exe = real
	}
	name := "oss-transfer-queue"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name)
}

func Available(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0022 == 0 && info.Mode().Perm()&0111 != 0)
}

type pipes struct {
	io.ReadCloser
	io.WriteCloser
}

func (p pipes) Close() error { return errors.Join(p.WriteCloser.Close(), p.ReadCloser.Close()) }

// Notify the managed Kafka consumer through its private input pipe. A hard
// kill leaves its partition assignments in place until the session expires.
// WaitDelay still kills an unresponsive child, including one stuck in a write.
func allowKafkaLeave(cmd *exec.Cmd, input io.WriteCloser) {
	cmd.Cancel = func() error {
		// Closing a pipe can itself block behind an outstanding write. Let
		// os/exec start the kill timer without waiting for that write.
		go func() { _ = input.Close() }()
		return nil
	}
}

type Client struct {
	ConsumerHealth bool
	cmd            *exec.Cmd
	rpc            *rpc.Client
	cancel         context.CancelFunc
	once           sync.Once
}

func (c *Client) Close() {
	c.once.Do(func() { c.cancel(); _ = c.rpc.Close(); _ = c.cmd.Wait() })
}

// Only SDKs using a host credential chain need the associated environment.
// In particular, keep Master authentication, enrollment and other providers'
// secrets out of an unrelated consumer (including a connection test).
func companionEnv(kind string, environment []string) []string {
	out := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		key := strings.ToUpper(name)
		switch key {
		case "PATH", "HOME", "USER", "TMP", "TEMP", "TMPDIR", "USERPROFILE", "SYSTEMROOT", "WINDIR", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE", "HOMEPATH", "LANG", "TZ", "GOMAXPROCS", "GOMEMLIMIT", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY":
		default:
			switch kind {
			case "sqs":
				if !strings.HasPrefix(key, "AWS_") {
					continue
				}
			case "pubsub":
				if !strings.HasPrefix(key, "GOOGLE_") && !strings.HasPrefix(key, "GCLOUD_") && key != "CLOUDSDK_CONFIG" && key != "GCE_METADATA_HOST" {
					continue
				}
			default:
				continue
			}
		}
		out = append(out, entry)
	}
	return out
}

func launch(ctx context.Context, program string, s q.Launch) (*Client, q.Result, error) {
	var ready q.Result
	if !Available(program) {
		return nil, ready, q.ErrUnavailable
	}
	child, stop := context.WithCancel(ctx)
	cmd := exec.CommandContext(child, program, "-managed")
	// The companion inherits the service's SDK credential search paths. Broker
	// secrets themselves are sent only in the initial RPC. Never forward driver
	// logs: SDK errors may contain credentials or object names.
	cmd.Env = companionEnv(s.Connection.Type, os.Environ())
	cmd.WaitDelay = 3 * time.Second
	writer, err := cmd.StdinPipe()
	if err != nil {
		stop()
		return nil, ready, q.ErrUnavailable
	}
	reader, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		_ = writer.Close()
		return nil, ready, q.ErrUnavailable
	}
	graceful := !s.Probe && s.Connection.Type == "kafka"
	if graceful {
		allowKafkaLeave(cmd, writer)
	}
	if err = cmd.Start(); err != nil {
		stop()
		_ = reader.Close()
		_ = writer.Close()
		return nil, ready, q.ErrUnavailable
	}
	if graceful {
		// Keep stdout readable for the last RPC reply. Otherwise SIGPIPE can
		// terminate the consumer before it leaves. Cmd.Wait owns the real fd.
		reader = io.NopCloser(reader)
	}
	c := &Client{cmd: cmd, rpc: rpc.NewClient(pipes{reader, writer}), cancel: stop}
	start, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s.Version = q.Protocol
	interrupt := context.AfterFunc(start, stop)
	err = c.rpc.Call("Queue.Open", s, &ready)
	interrupt()
	if err != nil || ready.Version != q.Protocol || !ready.OK || child.Err() != nil {
		c.Close()
		if s.Probe && ready.Version == q.Protocol {
			return nil, ready, q.ErrProbe
		}
		return nil, ready, q.ErrUnavailable
	}
	c.ConsumerHealth = s.ReportConsumerHealth && ready.ConsumerHealth
	return c, ready, nil
}
func Probe(ctx context.Context, program string, c q.Connection) (bool, error) {
	client, reply, err := launch(ctx, program, q.Launch{Connection: c, Probe: true})
	if err != nil {
		return false, err
	}
	client.Close()
	return reply.TransportOnly, nil
}
func Open(ctx context.Context, program string, c q.Connection, route q.Route) (*Client, error) {
	client, _, err := launch(ctx, program, q.Launch{Connection: c, Route: route, ReportGaps: true, ReportAvailability: true, ReportConsumerHealth: true})
	return client, err
}
func (c *Client) Publish(ctx context.Context, event q.Envelope) error {
	// A wedged SDK must not tie up all inbound HTTP slots indefinitely.
	deadline, done := context.WithTimeout(ctx, 16*time.Second)
	defer done()
	var accepted bool
	interrupt := context.AfterFunc(deadline, c.cancel)
	defer interrupt()
	if err := c.rpc.Call("Queue.Publish", event, &accepted); err != nil || !accepted {
		return q.ErrUnavailable
	}
	return nil
}
func (c *Client) Next() (q.Message, error) {
	var v q.Message
	err := c.rpc.Call("Queue.Next", struct{}{}, &v)
	if err != nil || !validMessage(v) || v.Consumer != nil && !c.ConsumerHealth {
		return q.Message{}, q.ErrUnavailable
	}
	return v, nil
}

func validMessage(v q.Message) bool {
	if v.Consumer != nil || v.Broker != nil {
		return (v.Consumer == nil) != (v.Broker == nil) &&
			v.Sequence == 0 && v.Problem == "" && v.Gap == nil && len(v.Body) == 0 && v.CallbackID == ""
	}
	if v.Problem != "" {
		return v.Sequence == 0 && v.Gap == nil && len(v.Body) == 0 && v.CallbackID == ""
	}
	return v.Sequence != 0
}
func (c *Client) Settle(seq uint64, success bool) error {
	var handled bool
	if err := c.rpc.Call("Queue.Settle", q.Receipt{Sequence: seq, Success: success}, &handled); err != nil || !handled {
		return q.ErrUnavailable
	}
	return nil
}
