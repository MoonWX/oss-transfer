package transferstore

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestURLManifestBoundsAndPublicDestination(t *testing.T) {
	for _, raw := range []string{"file:///abc", "http://localhost/a", "http://127.0.0.1/", "http://10.1.0.43/", "https://169.254.1.1/a", "https://[::1]/", "https://[::ffff:192.168.1.1]/", "https://user:x@example.org/a", "https://example.org/a?q=1", "https://example.org/a?", "http://example.org/a#", "https://example.org:8443/a", "http://example.org/a b", "https://example.org/a\nb"} {
		if _, err := URLManifest([]URLItem{{raw, "a"}}); err == nil || strings.Contains(err.Error(), raw) {
			t.Errorf("accepted/revealed %q: %v", raw, err)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "0.0.0.0", "192.0.2.12", "100.64.0.1", "::ffff:127.0.0.1", "fe80::1", "fc00::1", "::", "2002::1", "2001:db8::1", "64:ff9b::1", "203.0.113.5"} {
		if publicAddress(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !publicAddress(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	item := URLItem{"https://example.org/1", "a"}
	for _, items := range [][]URLItem{nil, {item, item}, {{item.URL, "\n"}}, make([]URLItem, MaxURLs+1)} {
		if _, err := URLManifest(items); err == nil {
			t.Fatal("bad URL list")
		}
	}
	list, err := URLManifest([]URLItem{{"http://example.org:80/b", "空 格"}, item})
	if err != nil {
		t.Fatal(err)
	}
	items, err := ParseURLManifest(list)
	if err != nil || len(items) != 2 || items[0] != item || items[1].Key != "空 格" {
		t.Fatal(items, err)
	}
}

func TestURLSourcePinsHeadAndStreamsGet(t *testing.T) {
	ctx := context.Background()
	list, err := URLManifest([]URLItem{{"https://example.org/b", "b"}, {"https://example.org/a", "a"}})
	if err != nil {
		t.Fatal(err)
	}
	status := 200
	etag := `"abc"`
	length := int64(3)
	requests := 0
	source, err := NewURLSource(list, func(base http.RoundTripper) http.RoundTripper {
		transport := base.(*http.Transport)
		if transport.Proxy != nil || transport.DialContext == nil || !transport.DisableCompression {
			t.Fatal("expected direct, checked transport")
		}
		return replayRoundTripper(func(req *http.Request) (*http.Response, error) {
			requests++
			body := ""
			if req.Method == "GET" {
				body = "abc"
				if req.Header.Get("If-Match") != `"abc"` {
					t.Fatal(req.Header)
				}
			}
			return &http.Response{Request: req, StatusCode: status, ContentLength: length, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Etag": {etag}, "Content-Type": {"text/plain"}, "Last-Modified": {time.Unix(100000, 0).UTC().Format(http.TimeFormat)}, "Location": {"https://example.org/redirect"}}}, nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	p, err := source.List(ctx, ListOptions{Limit: 1})
	if err != nil || p.NextCursor == "" || len(p.Objects) != 1 {
		t.Fatal(p, err)
	}
	obj := p.Objects[0]
	if obj.Key != "a" || obj.ETag != etag || obj.Size != 3 || obj.ModifiedAt.Unix() != 100000 {
		t.Fatal(obj)
	}
	if _, err := source.List(ctx, ListOptions{Prefix: "b", Cursor: p.NextCursor}); !errors.Is(err, ErrInvalidCursor) {
		t.Fatal(err)
	}
	p, err = source.List(ctx, ListOptions{Cursor: p.NextCursor})
	if err != nil || len(p.Objects) != 1 || p.Objects[0].Key != "b" || p.NextCursor != "" {
		t.Fatal(p, err)
	}
	body, _, err := source.Open(ctx, "a", OpenOptions{Expected: &obj})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(body)
	body.Close()
	if err != nil || string(data) != "abc" {
		t.Fatal(err)
	}
	etag = `"new"`
	if _, _, err := source.Open(ctx, "a", OpenOptions{Expected: &obj}); !errors.Is(err, ErrSourceChanged) {
		t.Fatal(err)
	}
	length = -1
	if _, err := source.Stat(ctx, "a"); err == nil {
		t.Fatal("missing length")
	}
	status = 302
	before := requests
	if _, err := source.Stat(ctx, "b"); err == nil || requests != before+1 {
		t.Fatal("redirect followed", err, requests)
	}
	status = 404
	if _, err := source.Stat(ctx, "b"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	before = requests
	if _, err := source.Stat(ctx, "c"); !errors.Is(err, ErrNotFound) || requests != before {
		t.Fatal(err)
	}
	if _, err := source.Write(ctx, "a", strings.NewReader(""), WriteOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
}

func TestURLDeferredMetadataIsScopedAndCancellable(t *testing.T) {
	items := []URLItem{{"https://example.org/a", "a"}, {"https://example.org/b", "b"}, {"https://example.org/c", "c"}, {"https://example.org/d", "d"}}
	manifest, err := URLManifest(items)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewURLSource(manifest, func(_ http.RoundTripper) http.RoundTripper {
		return replayRoundTripper(func(req *http.Request) (*http.Response, error) {
			resp := &http.Response{Request: req, StatusCode: 200, ContentLength: 0, Body: http.NoBody, Header: http.Header{}}
			switch req.URL.Path {
			case "/a":
				resp.StatusCode = 404
			case "/b":
				resp.Header.Set("Last-Modified", time.Unix(100, 0).UTC().Format(http.TimeFormat))
			case "/c": // valid empty URL with no timestamp when there is no time rule
			default:
				t.Errorf("unexpected HEAD %s", req.URL.Path)
			}
			return resp, nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := &URLCheck{From: time.Unix(100, 0), Until: time.Unix(101, 0)}
	opts := ListOptions{URLCheck: check, Done: func(keys []string) ([]bool, error) { return []bool{false, false, false, true}, nil }}
	p, err := s.List(t.Context(), opts)
	if err != nil || len(p.Objects) != 3 || p.Objects[0].PendingURL != check || p.Objects[1].PendingURL != nil || p.Objects[2].PendingURL != check {
		t.Fatal(p, err)
	}
	allowed, err := check.Includes(p.Objects[1].ModifiedAt)
	if err != nil || !allowed {
		t.Fatal(allowed, err)
	}
	if allowed, err := check.Includes(check.Until); err != nil || allowed {
		t.Fatal(allowed, err)
	}
	opts.URLCheck = &URLCheck{}
	p, err = s.List(t.Context(), opts)
	if err != nil || p.Objects[2].PendingURL != nil {
		t.Fatal(p, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.List(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
