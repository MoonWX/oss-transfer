package master

import (
	"errors"
	"testing"
)

func TestQueueWorkerIndependentRecovery(t *testing.T) {
	w := &queueWorker{status: "waiting"}
	check := func(want string) {
		t.Helper()
		if _, got := w.snapshot(); got != want {
			t.Fatalf("queue status %q, want %q", got, want)
		}
	}
	w.consumerStatus(false)
	w.brokerStatus(true)
	check("retrying")
	w.consumerStatus(true)
	check("waiting")
	w.brokerStatus(false)
	w.problem("waiting") // a previously buffered notification was accepted
	w.consumerStatus(true)
	check("retrying")
	w.publicationResult(errors.New("refused"))
	w.brokerStatus(true)
	w.consumerStatus(true)
	check("retrying")
	w.consumerStatus(false)
	w.publicationResult(nil)
	check("retrying")
	w.consumerStatus(true)
	check("waiting")
	w.problem("blocked")
	w.brokerStatus(true)
	w.consumerStatus(true)
	w.publicationResult(nil)
	check("blocked")
	w.problem("waiting")
	check("waiting")
	// Unnegotiated companions retain their original recovery behavior.
	w.problem("retrying")
	w.brokerStatus(true)
	check("waiting")
}
