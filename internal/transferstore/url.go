package transferstore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// URL sources are public, read-only manifests. They are persisted in the task
// definition and delivered to Agents, so credentials and queries are rejected.
const (
	MaxURLs          = 128
	MaxManifestBytes = 64 << 10
)

type URLItem struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// The endpoint remains comparable. The manifest is a canonical, bounded,
// tab-separated string with no control characters inside either field.
func URLManifest(items []URLItem) (string, error) {
	if len(items) < 1 || len(items) > MaxURLs {
		return "", fmt.Errorf("a URL list requires 1–%d entries", MaxURLs)
	}
	entries := slices.Clone(items)
	seen := make(map[string]bool, len(items))
	for i, entry := range entries {
		if !validPublicURL(entry.URL) {
			return "", fmt.Errorf("URL %d: use a public HTTP(S) URL without credentials, query or fragment", i+1)
		}
		if entry.Key == "" || len(entry.Key) > 1024 || !utf8.ValidString(entry.Key) || strings.ContainsAny(entry.Key, "\x00\t\r\n") || seen[entry.Key] {
			return "", fmt.Errorf("URL %d: invalid or duplicate object key", i+1)
		}
		seen[entry.Key] = true
	}
	slices.SortFunc(entries, func(a, b URLItem) int { return strings.Compare(a.Key, b.Key) })
	var b strings.Builder
	for i, item := range entries {
		if i != 0 {
			b.WriteByte('\n')
		}
		b.WriteString(item.URL)
		b.WriteByte('\t')
		b.WriteString(item.Key)
		if b.Len() > MaxManifestBytes {
			return "", errors.New("URL list exceeds 64 KiB")
		}
	}
	return b.String(), nil
}

func ParseURLManifest(manifest string) ([]URLItem, error) {
	if len(manifest) > MaxManifestBytes || strings.Count(manifest, "\n") >= MaxURLs {
		return nil, errors.New("URL list too large")
	}
	var items []URLItem
	for line := range strings.SplitSeq(manifest, "\n") {
		raw, key, _ := strings.Cut(line, "\t")
		items = append(items, URLItem{URL: raw, Key: key})
	}
	canonical, err := URLManifest(items)
	if err != nil {
		return nil, err
	}
	if manifest != canonical {
		return nil, errors.New("invalid URL list order")
	}
	return items, nil
}

func validPublicURL(raw string) bool {
	if len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\\ \r\n\t?#") {
		return false
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.Hostname() == "" || u.Opaque != "" || u.User != nil || strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	switch u.Scheme {
	case "http":
		if u.Port() != "" && u.Port() != "80" {
			return false
		}
	case "https":
		if u.Port() != "" && u.Port() != "443" {
			return false
		}
	default:
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if addr, err := netip.ParseAddr(host); err == nil {
		return publicAddress(addr)
	}
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// Restrict the connector to public unicast space. Include documentation,
// translation and transition ranges and shared carrier space in the exclusions.
// See the IANA IPv4 and IPv6 Special-Purpose Address Registries.
var excludedURLNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func publicAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Zone() != "" || addr.Is6() && !globalIPv6.Contains(addr) {
		return false
	}
	for _, network := range excludedURLNetworks {
		if network.Contains(addr) {
			return false
		}
	}
	return true
}

// Resolve afresh at dial time and pass only a checked numerical address to the
// dialer. HTTP host and TLS verification still use the original name.
func dialPublicURL(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || (port != "80" && port != "443") {
		return nil, errors.New("invalid URL destination")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("URL host lookup failed")
	}
	for _, ip := range ips {
		if !publicAddress(ip) {
			return nil, errors.New("URL host is outside public address space")
		}
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return urlConn{conn}, nil
		}
	}
	return nil, errors.New("URL connection failed")
}

// URLCheck travels only with an unresolved entry. Time filtering cannot
// treat a missing Last-Modified header as a timestamp in year one.
type URLCheck struct {
	From  time.Time `json:"from,omitzero"`
	Until time.Time `json:"until,omitzero"`
}

func (f URLCheck) Includes(stamp time.Time) (bool, error) {
	if stamp.IsZero() && (!f.From.IsZero() || !f.Until.IsZero()) {
		return false, errors.New("Last-Modified is required for a URL time filter")
	}
	return (f.From.IsZero() || !stamp.Before(f.From)) && (f.Until.IsZero() || stamp.Before(f.Until)), nil
}

// A stalled response body should not hold a worker indefinitely. Renew
// the deadline for each socket read so a large, rate-limited copy is fine.
type urlConn struct{ net.Conn }

func (c urlConn) Read(b []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(time.Minute)); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

type URLSource struct {
	items     []URLItem
	scope     string
	client    *http.Client
	transport *http.Transport
}

func NewURLSource(manifest string, wrap func(http.RoundTripper) http.RoundTripper) (*URLSource, error) {
	items, err := ParseURLManifest(manifest)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		DialContext: dialPublicURL, DisableCompression: true, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 30 * time.Second,
		MaxIdleConns: 16, MaxIdleConnsPerHost: 8, MaxResponseHeaderBytes: 64 << 10,
	}
	var base http.RoundTripper = transport
	if wrap != nil {
		base = wrap(base)
	}
	client := &http.Client{Transport: base, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &URLSource{items: items, scope: fmt.Sprintf("%x", sha256.Sum256([]byte(manifest))), client: client, transport: transport}, nil
}

func (s *URLSource) Close() error { s.transport.CloseIdleConnections(); return nil }
func (s *URLSource) Write(context.Context, string, io.Reader, WriteOptions) (WriteResult, error) {
	return WriteResult{}, ErrUnsupported
}

func (s *URLSource) read(ctx context.Context, method, key string, expected *Object) (io.ReadCloser, Object, error) {
	idx, ok := slices.BinarySearchFunc(s.items, key, func(it URLItem, key string) int { return strings.Compare(it.Key, key) })
	if !ok {
		return nil, Object{}, ErrNotFound
	}
	req, err := http.NewRequestWithContext(ctx, method, s.items[idx].URL, nil)
	if err != nil {
		return nil, Object{}, errors.New("invalid source URL")
	}
	req.Header.Set("Accept-Encoding", "identity")
	if expected != nil {
		if tag := expected.ETag; len(tag) > 1 && tag[0] == '"' && tag[len(tag)-1] == '"' {
			req.Header.Set("If-Match", tag)
		} else if !expected.ModifiedAt.IsZero() {
			req.Header.Set("If-Unmodified-Since", expected.ModifiedAt.UTC().Format(http.TimeFormat))
		}
	}
	response, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, Object{}, ctx.Err()
		}
		// net/url.Error otherwise includes the full request URL.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, Object{}, fmt.Errorf("%s URL: %w", method, err)
	}
	fail := func(err error) (io.ReadCloser, Object, error) { response.Body.Close(); return nil, Object{}, err }
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return fail(ErrNotFound)
	case http.StatusPreconditionFailed:
		return fail(ErrSourceChanged)
	default:
		return fail(fmt.Errorf("%s URL: HTTP %d", method, response.StatusCode))
	}
	if response.ContentLength < 0 {
		return fail(errors.New("URL source requires Content-Length"))
	}
	if enc := response.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return fail(errors.New("URL source requires an unencoded response"))
	}
	modified, _ := http.ParseTime(response.Header.Get("Last-Modified"))
	obj := Object{Key: key, Size: response.ContentLength, ModifiedAt: modified, ETag: response.Header.Get("ETag"), ContentType: response.Header.Get("Content-Type")}
	if err := checkExpected(obj, expected); err != nil {
		return fail(err)
	}
	return response.Body, obj, nil
}
func (s *URLSource) Stat(ctx context.Context, key string) (Object, error) {
	body, obj, err := s.read(ctx, http.MethodHead, key, nil)
	if err == nil {
		err = body.Close()
	}
	return obj, err
}
func (s *URLSource) Open(ctx context.Context, key string, o OpenOptions) (io.ReadCloser, Object, error) {
	return s.read(ctx, http.MethodGet, key, o.Expected)
}

func (s *URLSource) List(ctx context.Context, options ListOptions) (Page, error) {
	limit, err := pageLimit(options.Limit)
	if err != nil {
		return Page{}, err
	}
	token, err := readCursor(options.Cursor, "url", s.scope, options.Prefix, options.StartAfter)
	if err != nil {
		return Page{}, err
	}
	start := 0
	if token != "" {
		start, err = strconv.Atoi(token)
		if err != nil || start < 1 || start >= len(s.items) {
			return Page{}, ErrInvalidCursor
		}
	}
	var page Page
	var keys []string
	if options.URLCheck != nil {
		limit = min(limit, 16)
	}
	for i := start; i < len(s.items); i++ {
		k := s.items[i].Key
		if k <= options.StartAfter || !strings.HasPrefix(k, options.Prefix) || options.IncludeKey != nil && !options.IncludeKey(k) {
			continue
		}
		if len(keys) == limit {
			page.NextCursor = makeCursor("url", s.scope, options.Prefix, options.StartAfter, strconv.Itoa(i))
			break
		}
		keys = append(keys, k)
	}
	if options.Done != nil && len(keys) > 0 {
		done, err := options.Done(keys)
		if err != nil {
			return Page{}, err
		}
		if len(done) != len(keys) {
			return Page{}, ErrInvalidCursor
		}
		remaining := keys[:0]
		for i, k := range keys {
			if !done[i] {
				remaining = append(remaining, k)
			}
		}
		keys = remaining
	}
	if options.URLCheck == nil {
		// Ordinary callers expect an error rather than pending items.
		for _, k := range keys {
			obj, err := s.Stat(ctx, k)
			if err != nil {
				return Page{}, fmt.Errorf("URL key %q: %w", k, err)
			}
			page.Objects = append(page.Objects, obj)
		}
		return page, nil
	}
	// Bound fan-out and return results in manifest order. A bad link is
	// retried as an individual object, without aborting a healthy page.
	page.Objects = make([]Object, len(keys))
	var wg sync.WaitGroup
	workers := min(8, len(keys))
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(keys) && ctx.Err() == nil; j += workers {
				obj, err := s.Stat(ctx, keys[j])
				if err == nil {
					_, err = options.URLCheck.Includes(obj.ModifiedAt)
				}
				if err != nil {
					obj = Object{Key: keys[j], PendingURL: options.URLCheck}
				}
				page.Objects[j] = obj
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}

	return page, nil
}
func (s *URLSource) ScanPages(ctx context.Context, options ListOptions, emit func(Page) error) error {
	for {
		page, err := s.List(ctx, options)
		if err != nil {
			return err
		}
		if err := emit(page); err != nil {
			return err
		}
		if page.NextCursor == "" {
			return nil
		}
		options.Cursor = page.NextCursor
	}
}
func (s *URLSource) Scan(ctx context.Context, options ListOptions, emit func(Object) error) error {
	return s.ScanPages(ctx, options, func(page Page) error {
		for _, obj := range page.Objects {
			if err := emit(obj); err != nil {
				return err
			}
		}
		return nil
	})
}
