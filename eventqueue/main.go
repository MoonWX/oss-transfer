// Command oss-transfer-queue accepts notifications, delivers an existing
// queue, or handles a single subscription under Master supervision.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/MoonWX/oss-transfer/internal/eventoutbox"
)

var (
	version = "dev"
	commit  = "unknown"
	builtAt = "unknown"
)

type counters struct {
	published, failed, delivered, retries, rejected, ignored atomic.Uint64
}
type service struct {
	journal              *eventoutbox.Journal
	outbox               *eventoutbox.Pump
	console              *receiverConsole
	managed              *managedQueue
	receiver             *receiverHealth
	cfg                  config
	driver               driver
	producer, quarantine *publisher
	http                 *http.Client
	stats                counters
	slots                chan struct{}
	commits              chan pendingWrite
}

func (s *service) report() {
	c := &s.stats
	if s.journal != nil {
		if st, err := s.journal.Stats(); err != nil {
			slog.Error("cannot read notification backlog")
		} else if st.Pending != 0 {
			slog.Warn("pending broker confirmations", "pending", st.Pending, "bytes", st.Bytes)
		}
	}
	slog.Info("event totals", "published", c.published.Load(), "publishFailures", c.failed.Load(),
		"delivered", c.delivered.Load(), "retries", c.retries.Load(), "quarantined", c.rejected.Load(), "ignored", c.ignored.Load())
}

func (s *service) run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
		s.producer.close()
		s.quarantine.close()
		s.http.CloseIdleConnections()
		s.report()
	}()
	failed := make(chan error, 1)
	if i := s.cfg.Ingress; i != nil {
		// Keep the commit worker alive through HTTP drain, including batched
		// publishes already waiting for a broker acknowledgement.
		commitCtx, stopCommits := context.WithCancel(context.WithoutCancel(ctx))
		defer stopCommits()
		listener, err := net.Listen("tcp", i.Listen)
		if err != nil {
			return errors.New("cannot bind ingress listener")
		}
		defer listener.Close()
		if s.outbox != nil {
			workers.Go(func() { s.outbox.Run(commitCtx) })
		} else if s.driver.groupCommits {
			s.commits = make(chan pendingWrite, cap(s.slots))
			workers.Go(func() { s.commitLoop(commitCtx) })
		}
		if s.receiver != nil {
			workers.Go(func() { s.receiver.watch(ctx) })
			if s.console != nil {
				workers.Go(func() { s.console.run(ctx, s) })
				if s.driver.observe != nil {
					workers.Go(func() { s.console.sample(ctx, s.driver.observe) })
				}
			}
		}
		srv := &http.Server{Handler: http.HandlerFunc(s.receive), ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
			TLSConfig:   i.tlsConfig,
			BaseContext: func(net.Listener) context.Context { return commitCtx }}
		workers.Go(func() {
			var err error
			if i.CertFile != "" {
				err = srv.ServeTLS(listener, "", "")
			} else {
				err = srv.Serve(listener)
			}
			if !errors.Is(err, http.ErrServerClosed) {
				failed <- errors.New("ingress stopped")
			}
		})
		defer func() {
			if s.receiver != nil {
				s.receiver.drain()
			}
			stop, done := context.WithTimeout(context.Background(), 25*time.Second)
			defer done()
			if srv.Shutdown(stop) != nil {
				_ = srv.Close()
			}
		}()
	}
	if s.cfg.Delivery != nil {
		workers.Go(func() { s.relay(ctx) })
	}
	slog.Info("queue service started", "queue", s.driver.name, "ingress", s.cfg.Ingress != nil, "delivery", s.cfg.Delivery != nil, "quarantine", s.quarantine != nil)
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-failed:
			return err
		case <-tick.C:
			s.report()
		}
	}
}

func execute() error {
	if len(os.Args) > 1 && os.Args[1] == "receiver" {
		return runReceiver(os.Args[2:])
	}
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: oss-transfer-queue [-config FILE [-check] | receiver -config FILE [-check|-probe] | -version]")
		flag.PrintDefaults()
	}
	managed := flag.Bool("managed", false, "Use private control pipes from OSS Transfer Master")
	path := flag.String("config", "", "Queue service JSON file")
	check := flag.Bool("check", false, "Validate local settings and required environment references offline")
	showVersion := flag.Bool("version", false, "Print build information")
	flag.Parse()
	if *showVersion {
		fmt.Printf("oss-transfer-queue %s (%s) %s\n", version, commit, builtAt)
		return nil
	}
	if *managed && flag.NArg() == 0 && *path == "" && !*check {
		return runManaged()
	}
	if *managed || flag.NArg() != 0 || *path == "" {
		return errors.New("usage: oss-transfer-queue -config FILE [-check]")
	}
	raw, err := readLimited(*path)
	if err != nil {
		return errors.New("cannot read configuration (maximum 64 KiB)")
	}
	svc, err := configure(raw)
	if err != nil {
		return err
	}
	if *check {
		fmt.Println("Local queue configuration OK")
		return nil
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return svc.runWithJournal(ctx, *path)
}

func main() {
	if err := execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
