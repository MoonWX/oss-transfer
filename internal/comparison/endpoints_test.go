package comparison

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestComparisonLocalErrorOmitsPrivatePaths(t *testing.T) {
	inner := &os.PathError{Op: "stat", Path: "/private/path", Err: os.ErrPermission}
	err := &os.PathError{Op: "open", Path: "/private/root", Err: inner}
	if detail := ErrorDetail(err); strings.Contains(detail, "/private") || !strings.Contains(detail, "stat") {
		t.Fatal(detail)
	}
}

func TestComparisonSizeOnlyOneWay(t *testing.T) {
	a, b := newEngineStore(), newEngineStore()
	for _, x := range []string{"zero", "different", "same-size", "excluded"} {
		a.put("src/"+x, "")
		b.put("backup/"+x, "")
	}
	a.put("src/same-size", "AB")
	b.put("backup/same-size", "CD")
	b.put("backup/different", "longer")
	b.put("backup/extra", "extra")
	r := request()
	r.Mode = SizeOnly
	r.OneWay = true
	r.Selection = &TaskSelection{Scope: changes.Scope{Prefix: r.SourcePrefix, Filters: []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "excluded"}}}}
	r.ProtectScope()
	if r.RequiredProtocol() != EndpointProtocol || r.Scope == "prefix" || r.PublicScope() != "prefix" {
		t.Fatal(r)
	}
	rows := collect(t, r, a, b)
	if len(rows) != 3 || rows[0].Key != "different" || rows[0].Status != StatusDifferent || !slices.Equal(rows[0].Reasons, []string{ReasonSize}) || rows[1].Status != StatusMatch || rows[2].Status != StatusMatch {
		t.Fatal(rows)
	}
	if a.stats.Load()+b.stats.Load()+a.opens.Load()+b.opens.Load() != 0 {
		t.Fatal("unexpected HEAD or GET")
	}
	a.put("src/new", "x")
	rows = collect(t, r, a, b)
	if len(rows) != 4 || rows[1].Status != StatusMissingTarget || a.stats.Load() != 1 || b.stats.Load() != 1 {
		t.Fatal(rows)
	}
	r.OneWay = false
	rows = collect(t, r, a, b)
	if len(rows) != 5 || rows[1].Status != StatusExtraTarget {
		t.Fatal(rows)
	}
	r = request()
	r.Scope = "object"
	r.Mode = SizeOnly
	r.SourcePrefix += "same-size"
	r.DestinationPrefix += "same-size"
	n := a.stats.Load() + b.stats.Load()
	if rows = collect(t, r, a, b); len(rows) != 1 || rows[0].Status != StatusMatch || a.stats.Load()+b.stats.Load() != n+2 {
		t.Fatal(rows)
	}
	r.OneWay = true
	a.remove(r.SourcePrefix)
	if rows = collect(t, r, a, b); len(rows) != 0 {
		t.Fatal(rows)
	}
}

func TestComparisonLocalByteOrderAndResume(t *testing.T) {
	dir := t.TempDir()
	local, err := transferstore.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	b := newEngineStore()
	for _, key := range []string{"a/1", "a.txt", "a-1", "ab", "中文/2", "tail"} {
		p := filepath.Join(dir, "photos", filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(key), 0600); err != nil {
			t.Fatal(err)
		}
		b.put("backup/"+key, key)
	}
	b.put("backup/a.txt", "other")
	r := request()
	r.Mode = "content"
	r.Source = execution.Endpoint{Kind: "LOCAL", Root: dir}
	r.SourcePrefix = "photos/"
	r.ProtectScope()
	rows, err := engineRun(t.Context(), r, local, b, nil, RunOptions{})
	if err != nil || len(rows) != 6 || rows[1].Key != "a.txt" || rows[1].Status != StatusDifferent || rows[2].Key != "a/1" || rows[2].Status != StatusMatch {
		t.Fatal(err, rows)
	}
	r.Source, r.Destination = r.Destination, r.Source
	r.SourcePrefix, r.DestinationPrefix = r.DestinationPrefix, r.SourcePrefix
	rows, err = engineRun(t.Context(), r, b, local, nil, RunOptions{StartAfter: "a.txt"})
	if err != nil || len(rows) != 4 || rows[0].Key != "a/1" {
		t.Fatal(err, rows)
	}
	for _, row := range rows {
		if row.Status != StatusMatch {
			t.Fatal(row)
		}
	}
	r.Source, r.SourcePrefix = r.Destination, r.DestinationPrefix
	if rows = collect(t, r, local, local); len(rows) != 6 {
		t.Fatal(rows)
	}
}

type compareRT func(*http.Request) (*http.Response, error)

func (f compareRT) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestComparisonURLSourceFailureIsolation(t *testing.T) {
	r := request()
	keys := []string{"bad", "excluded", "ok", "space + 字", "untimed"}
	entries := make([]transferstore.URLItem, 0, len(keys))
	b := newEngineStore()
	for _, key := range keys {
		entries = append(entries, transferstore.URLItem{URL: "https://example.com/private/" + strings.Split(key, " ")[0], Key: "src/" + key})
		b.put("backup/"+key, "abc")
	}
	manifest, err := transferstore.URLManifest(entries)
	if err != nil {
		t.Fatal(err)
	}
	var calls, gets atomic.Int64
	store, err := transferstore.NewURLSource(manifest, func(http.RoundTripper) http.RoundTripper {
		return compareRT(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			if strings.HasSuffix(req.URL.Path, "/excluded") {
				t.Error("fetched excluded URL")
			}
			h := http.Header{}
			h.Set("ETag", `"v1"`)
			if !strings.HasSuffix(req.URL.Path, "/untimed") {
				h.Set("Last-Modified", "Sun, 01 Feb 2026 12:00:00 GMT")
			}
			resp := &http.Response{StatusCode: 200, ContentLength: 3, Header: h, Body: http.NoBody}
			if strings.HasSuffix(req.URL.Path, "/bad") {
				resp.StatusCode = 404
			}
			if req.Method == "GET" {
				gets.Add(1)
				resp.Body = io.NopCloser(strings.NewReader("abc"))
			}
			return resp, nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r.Mode = SizeOnly
	r.Source = execution.Endpoint{Kind: "URL", URLManifest: manifest}
	r.Checkers = 1
	r.Selection = &TaskSelection{Scope: changes.Scope{Prefix: r.SourcePrefix, Filters: []objectfilter.Rule{{Action: "EXCLUDE", Type: "REGEX", Pattern: "^excluded$"}}}}
	r.ProtectScope()
	rows := collect(t, r, store, b)
	if len(rows) != 4 || rows[0].Status != StatusError || rows[1].Status != StatusMatch || rows[2].Status != StatusMatch || calls.Load() != 4 || gets.Load() != 0 {
		t.Fatalf("%v HEAD=%d", rows, calls.Load())
	}
	r.OneWay = true
	lists := b.lists.Load()
	if selected := collect(t, r, store, b); len(selected) != 4 || b.lists.Load() != lists {
		t.Fatal("one-way URL comparison traversed destination", selected)
	}
	r.OneWay = false
	r.Mode = "content"
	if rows = collect(t, r, store, b); len(rows) != 4 || rows[0].Status != StatusError || rows[1].Status != StatusMatch || gets.Load() != 3 {
		t.Fatal(rows, gets.Load())
	}
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	r.Selection.ModifiedFrom = &from
	r.Selection.TaskID = 2
	r.Scope = TaskPrefix
	r.ProtectScope()
	if rows = collect(t, r, store, b); len(rows) != 2 || rows[1].Status != StatusError {
		t.Fatal(rows)
	}
	raw, _ := json.Marshal(r.Summary())
	if strings.Contains(string(raw), "example.com") || r.Summary().SourceURLCount != len(entries) || r.Source.URLManifest == "" {
		t.Fatal("manifest summary leaked URL or changed request")
	}
}

func TestComparisonCheckersBoundAndValidation(t *testing.T) {
	r := request()
	for _, n := range []int{-1, MaxCheckers + 1} {
		r.Checkers = n
		if Validate(r) == nil {
			t.Fatal("accepted", n)
		}
	}
	r.Checkers = 2
	a, b := newEngineStore(), newEngineStore()
	for i := range 16 {
		k := fmt.Sprintf("k%02d", i)
		a.put("src/"+k, k)
		b.put("backup/"+k, k)
	}
	var active, peak atomic.Int64
	arrived, release := make(chan struct{}, 16), make(chan struct{})
	a.statHook = func(ctx context.Context, key string) error {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); p < n && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		arrived <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	result := make(chan error, 1)
	go func() { _, err := engineRun(t.Context(), r, a, b, nil, RunOptions{Workers: 12}); result <- err }()
	for range 2 {
		select {
		case <-arrived:
		case err := <-result:
			t.Fatal(err)
		case <-time.After(engineHangGuard):
			t.Fatal("workers stuck")
		}
	}
	close(release)
	if err := <-result; err != nil || peak.Load() != 2 {
		t.Fatal(err, peak.Load())
	}
	for _, v := range []execution.Endpoint{{Kind: "LOCAL", Root: "/data", Bucket: "b"}, {Kind: "URL", URLManifest: "https://127.0.0.1/a\ta"}, {Kind: "URL", URLManifest: "https://example.com/a\ta"}} {
		r.Mode = SizeOnly
		r.Destination = v
		if Validate(r) == nil {
			t.Fatal("invalid destination")
		}
	}
	r.Destination = execution.Endpoint{Kind: "LOCAL", Root: "/data"}
	r.DestinationPrefix = "../"
	if Validate(r) == nil {
		t.Fatal("unsafe local prefix")
	}
	if strings.Contains(ErrorDetail(&os.PathError{Op: "read", Path: "/secret/path", Err: errors.New("denied")}), "secret") {
		t.Fatal("path disclosure")
	}
}
