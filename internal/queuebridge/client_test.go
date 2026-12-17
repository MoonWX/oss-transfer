package queuebridge

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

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
