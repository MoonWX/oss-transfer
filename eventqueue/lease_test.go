package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestLeaseMaintainedUntilSettlement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		renewals := 0
		err := underLease(t.Context(), func(ctx context.Context, b []byte) error {
			time.Sleep(95 * time.Second)
			return ctx.Err()
		}, nil, 20*time.Second, func(ctx context.Context) error {
			renewals++
			return ctx.Err()
		})
		if err != nil || renewals != 4 {
			t.Fatal(err, renewals)
		}
		time.Sleep(45 * time.Second)
		if renewals != 4 {
			t.Fatal("renewed after handoff")
		}
	})
}

func TestLeaseFailureCancelsDeliveryAndJoinsRenewer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		called := make(chan struct{})
		err := underLease(t.Context(), func(ctx context.Context, b []byte) error {
			close(called)
			<-ctx.Done()
			return nil // An ambiguous HTTP success cannot settle a lost lease.
		}, nil, time.Second, func(ctx context.Context) error {
			<-called
			return errors.New("connection lost")
		})
		if !errors.Is(err, errUnconfirmed) {
			t.Fatal(err)
		}
	})
}
func TestLeaseSettlesWithLatestReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		token := "old"
		started := make(chan struct{})
		err := underLease(t.Context(), func(ctx context.Context, b []byte) error {
			<-started
			return nil
		}, nil, 30*time.Second, func(ctx context.Context) error {
			close(started)
			time.Sleep(time.Second)
			token = "renewed"
			return ctx.Err()
		})
		if err != nil || token != "renewed" {
			t.Fatal(err, token)
		}
	})
}

type receiptStub struct {
	ack bool
	err error
}

func (s receiptStub) WaitContext(context.Context) (bool, error) { return s.ack, s.err }
func TestReturnedRabbitPublicationIsNotConfirmed(t *testing.T) {
	ret := make(chan amqp.Return, 1)
	ok := receiptStub{true, nil}
	if err := rabbitConfirmation(t.Context(), ok, ret); err != nil {
		t.Fatal(err)
	}
	for _, r := range []receiptStub{{false, nil}, {true, context.Canceled}} {
		if rabbitConfirmation(t.Context(), r, ret) == nil {
			t.Fatal("ambiguous confirmation")
		}
	}
	ret <- amqp.Return{ReplyCode: 312}
	if rabbitConfirmation(t.Context(), ok, ret) == nil {
		t.Fatal("acknowledged an unroutable publish")
	}
	close(ret)
	if rabbitConfirmation(t.Context(), ok, ret) == nil {
		t.Fatal("acknowledged after disconnect")
	}
}
func TestNestedQuarantineIsNotRequeued(t *testing.T) {
	svc := testService(nil)
	svc.quarantine = testService(func(context.Context, []byte) error { t.Fatal("published an existing quarantine"); return nil }).producer
	err := svc.forward(t.Context(), []byte(`{"format":"webhook","bodyBase64":"AA=="}`))
	if !errors.Is(err, errMalformed) {
		t.Fatal(err)
	}
}
