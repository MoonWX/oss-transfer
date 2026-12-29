package queuebridge

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestConsumerStatusIsNotAReceipt(t *testing.T) {
	for _, online := range []bool{false, true} {
		control := &q.Availability{Online: online}
		if !validMessage(q.Message{Consumer: control}) || !validMessage(q.Message{Broker: control}) {
			t.Fatal("valid status rejected")
		}
		for _, msg := range []q.Message{
			{Consumer: control, Broker: control},
			{Consumer: control, Body: []byte("event")},
			{Consumer: control, Gap: &q.QueueGap{}},
			{Consumer: control, Problem: "delivery failed"},
			{Consumer: control, Sequence: 1},
			{Consumer: control, CallbackID: "other"},
			{Broker: control, Sequence: 1},
			{Problem: "warning", Body: []byte("unexpected")},
			{Problem: "warning", Gap: &q.QueueGap{}},
			{Problem: "warning", Sequence: 1},
			{},
		} {
			if validMessage(msg) {
				t.Fatalf("accepted ambiguous control message: %+v", msg)
			}
		}
	}
}

func TestKafkaCancellationClosesInputBeforeKillingConsumer(t *testing.T) {
	const childFlag = "OSS_TRANSFER_TEST_KAFKA_PIPE"
	if os.Getenv(childFlag) == "1" {
		fmt.Println("ready")
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		fmt.Println("left")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestKafkaCancellationClosesInputBeforeKillingConsumer$")
	cmd.Env = append(os.Environ(), childFlag+"=1", "GORACE=atexit_sleep_ms=0")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	allowKafkaLeave(cmd, input)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scan := bufio.NewScanner(output)
	if !scan.Scan() || scan.Text() != "ready" {
		cancel()
		_ = cmd.Wait()
		t.Fatal("child did not initialize")
	}
	cancel()
	left := false
	for scan.Scan() {
		left = left || scan.Text() == "left"
	}
	if err := cmd.Wait(); !errors.Is(err, context.Canceled) || !cmd.ProcessState.Success() || !left {
		t.Fatalf("child did not finish after EOF: %v, left=%t", err, left)
	}
}

func TestQueueChildEnvironmentAndPath(t *testing.T) {
	all := []string{"HOME=/tmp", "OSS_TRANSFER_ADMIN_PASSWORD=test", "AWS_DEFAULT_REGION=eu-west-1", "GOOGLE_APPLICATION_CREDENTIALS=test", "OSS_QUEUE_PASSWORD=hidden", "SSL_CERT_DIR=/certs", "OSS_TRANSFER_JOIN_TOKEN=test"}
	for _, kind := range []string{"sqs", "pubsub", "redis", "kafka", "servicebus", "smq"} {
		env := companionEnv(kind, all)
		if !slices.Contains(env, all[0]) || !slices.Contains(env, all[5]) || slices.Contains(env, all[1]) || slices.Contains(env, all[4]) || slices.Contains(env, all[6]) || slices.Contains(env, all[2]) != (kind == "sqs") || slices.Contains(env, all[3]) != (kind == "pubsub") {
			t.Fatal("incorrect service environment", kind)
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "oss-transfer-queue")
	if Available(dir) || Available(file) || Available("oss-transfer-queue") {
		t.Fatal("unsafe companion path")
	}
	if _, e := Probe(t.Context(), file, q.Connection{}); !errors.Is(e, q.ErrUnavailable) {
		t.Fatal(e)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.WriteFile(file, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if !Available(file) {
		t.Fatal("missing executable")
	}
	link := file + ".link"
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if Available(link) {
		t.Fatal("unexpected symlink")
	}
	if err := os.Chmod(file, 0777); err != nil {
		t.Fatal(err)
	}
	if Available(file) {
		t.Fatal("insecure permissions")
	}
}
