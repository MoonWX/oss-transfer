package transferstore

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// A writer can race the last HEAD, even after all upload parts have landed.
func TestS3ReceiptPublication(t *testing.T) {
	for _, multi := range []bool{false, true} {
		for _, scenario := range []string{"unchanged", "raced", "unsupported", "other_version"} {
			t.Run(map[bool]string{false: "put", true: "complete"}[multi]+"/"+scenario, func(t *testing.T) {
				p := newProtocolS3(t)
				old := []byte("old")
				p.objects["key"] = protocolObject{data: old, etag: objectETag(old)}
				var attempts atomic.Int64
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					q := r.URL.Query()
					if r.Method == "PUT" && !q.Has("partNumber") || r.Method == "POST" && q.Has("uploadId") {
						attempts.Add(1)
						if r.Header.Get("If-Match") != objectETag(old) || r.Header.Get("If-None-Match") != "" {
							t.Error("publication did not require the verified ETag")
						}
						switch scenario {
						case "raced":
							p.mu.Lock()
							p.objects["key"] = protocolObject{data: []byte("ext"), etag: objectETag([]byte("ext"))}
							p.mu.Unlock()
							protocolError(w, http.StatusPreconditionFailed, "PreconditionFailed")
							return
						case "unsupported":
							protocolError(w, http.StatusNotImplemented, "NotImplemented")
							return
						}
					}
					p.serve(w, r)
				}))
				defer server.Close()
				s, err := NewS3(S3Config{Endpoint: server.URL, Bucket: "test-bucket", AccessKey: "test-access", SecretKey: "fake-test-secret", PathStyle: true, PartSize: minPartSize, RetryMaxAttempts: 1, HTTPClient: server.Client()})
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				prior := Object{Key: "key", Size: int64(len(old)), ETag: unquoteETag(objectETag(old)), VersionID: "v1"}
				if scenario == "other_version" {
					prior.VersionID = "v0"
				}
				size := int64(3)
				if multi {
					size = minPartSize + 1
				}
				body := bytes.Repeat([]byte("x"), int(size))
				out, err := s.Write(t.Context(), "key", bytes.NewReader(body), WriteOptions{Size: size, Overwrite: true, ReplaceOnly: &prior})
				want := int64(1)
				if scenario == "other_version" {
					want = 0
				}
				if attempts.Load() != want || out.Skipped {
					t.Fatal("did not enforce publication guard", attempts.Load(), out, err)
				}
				p.mu.Lock()
				defer p.mu.Unlock()
				stored := p.objects["key"].data
				if scenario == "unchanged" {
					if err != nil || !out.Committed || !bytes.Equal(stored, body) || p.aborted != 0 {
						t.Fatal(out, err)
					}
					return
				}
				if err == nil || out.Committed || errors.Is(err, ErrSourceChanged) || (scenario != "unsupported" && !errors.Is(err, ErrDestinationChanged)) {
					t.Fatal("misclassified rejection", out, err)
				}
				if scenario == "raced" {
					old = []byte("ext")
				}
				if !bytes.Equal(stored, old) || (multi && p.aborted != 1) || len(p.parts) != 0 {
					t.Fatal("changed destination or leaked parts")
				}
			})
		}
	}
}

func TestLocalReceiptPublication(t *testing.T) {
	for _, scenario := range []string{"unchanged", "before_open", "during_sync", "removed"} {
		t.Run(scenario, func(t *testing.T) {
			s, dir := localFixture(t)
			path := filepath.Join(dir, "target")
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			prior, err := s.Stat(t.Context(), "target")
			if err != nil {
				t.Fatal(err)
			}
			replace := func() error {
				if err := os.Rename(path, filepath.Join(dir, "previous")); err != nil {
					return err
				}
				if scenario == "removed" {
					return nil
				}
				return os.WriteFile(path, []byte("ext"), 0600)
			}
			opts := WriteOptions{Size: 3, Overwrite: true, ReplaceOnly: &prior}
			switch scenario {
			case "before_open":
				if err := replace(); err != nil {
					t.Fatal(err)
				}
			case "during_sync", "removed":
				opts.BeforeFinalize = func(context.Context) error { return replace() }
			}
			out, err := s.Write(t.Context(), "target", strings.NewReader("new"), opts)
			got, readErr := os.ReadFile(path)
			if scenario == "unchanged" {
				if err != nil || !out.Committed || readErr != nil || string(got) != "new" {
					t.Fatal(out, err, readErr)
				}
				return
			}
			if !errors.Is(err, ErrDestinationChanged) || out.Committed || out.Skipped {
				t.Fatal("unexpected publication", out, err)
			}
			if scenario == "removed" {
				if !os.IsNotExist(readErr) {
					t.Fatal("object was recreated", readErr)
				}
			} else if readErr != nil || string(got) != "ext" {
				t.Fatal("external write was overwritten", readErr)
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				if f.Name() != "previous" && f.Name() != "target" {
					t.Error("left staging file", f.Name())
				}
			}
		})
	}
}

func TestReplacementConditionRejectsContradictions(t *testing.T) {
	prior := Object{Key: "a", ETag: "tag"}
	for _, opts := range []WriteOptions{
		{ReplaceOnly: &prior}, {ReplaceOnly: &prior, Overwrite: true, DestinationAbsent: true},
		{ReplaceOnly: &Object{Key: "b", ETag: "tag"}, Overwrite: true},
		{ReplaceOnly: &Object{Key: "a"}, Overwrite: true},
	} {
		if !errors.Is(opts.validateReplacement("a"), ErrUnsupported) {
			t.Fatal(opts)
		}
	}
}
