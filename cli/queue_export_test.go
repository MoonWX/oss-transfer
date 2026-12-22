package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func TestQueueExportSkipsMasterDiscovery(t *testing.T) {
	_, executable := discoveryTestPaths(t)
	if err := os.WriteFile(executable+".cluster.json", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := parseGlobals([]string{"task", "list"}); err == nil {
		t.Fatal("broken connection file should block online commands")
	}
	for _, origin := range []string{"", "invalid-origin"} {
		t.Setenv("OSS_TRANSFER_MASTER_SERVER", origin)
		if _, err := parseGlobals([]string{"queue", "export", "offline"}); err != nil {
			t.Fatal("offline export consulted Master settings:", err)
		}
	}
}

func TestQueueExportOffline(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "queue files")
	t.Setenv("OSS_TRANSFER_AUTH_TOKEN", "never-send")
	t.Setenv("OSS_TRANSFER_MASTER_SERVER", "http://127.0.0.1:1")
	fake := fstest.MapFS{
		"queue/oss-transfer-queue":    {Data: []byte("test program")},
		"queue/receiver/example.json": {Data: []byte("{}")},
		"queue/SHA256SUMS":            {Data: []byte("checksum fixture")},
	}
	var out, stderr bytes.Buffer
	opts := globalOptions{args: []string{"queue", "export", dst}, json: true}
	if code := runQueueExport(opts, &out, &stderr, fake); code != 0 || !strings.Contains(out.String(), `"success":true`) {
		t.Fatal(code, out.String(), stderr.String())
	}
	for name, entry := range fake {
		path := filepath.Join(dst, strings.TrimPrefix(name, "queue/"))
		content, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(content, entry.Data) {
			t.Fatalf("unexpected %s: %v", name, err)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm()&0077 != 0 || (info.Mode().Perm()&0100 != 0) != (name == "queue/oss-transfer-queue") {
				t.Fatalf("bad mode %v: %v", info, err)
			}
		}
	}
	// Never replace an existing file or an operator's directory.
	path := filepath.Join(dst, "receiver", "example.json")
	if err := os.WriteFile(path, []byte("operator settings"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := runQueueExport(opts, &out, &stderr, fake); code != 1 {
		t.Fatal(code)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "operator settings" {
		t.Fatal("existing content changed")
	}
}

func TestQueueExportRejectsBadSourceAndCleansUp(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")
	m := fstest.MapFS{"queue/a": {Data: []byte("test")}, "queue/b": {Mode: fs.ModeSymlink}}
	if err := exportQueue(m, dst); err == nil {
		t.Fatal("accepted a symlink")
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatalf("partial directory retained: %v", err)
	}
	for _, lang := range []string{"zh", "en", "ja"} {
		var out, stderr bytes.Buffer
		if code := runCLI([]string{"--lang", lang, "queue", "--help"}, nil, &out, &stderr); code != 0 || !strings.Contains(out.String(), "queue export") {
			t.Fatal(code, out.String(), stderr.String())
		}
		if code := runCLI([]string{"--lang", lang, "queue", "export"}, nil, &out, &stderr); code != 2 || !strings.Contains(stderr.String(), "queue export") {
			t.Fatal(code, stderr.String())
		}
		if queueFiles == nil {
			if code := runCLI([]string{"--lang", lang, "queue", "export", dst}, nil, &out, &stderr); code != 1 || !strings.Contains(stderr.String(), "amd64") {
				t.Fatal(code, stderr.String())
			}
		}
	}
}
