package comparison

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// comparisonListPageSize is the number of keys each LIST asks for.
const comparisonListPageSize = 1000

// Listing limits. Package variables so tests can shorten them.
var (
	// listAttemptTimeout bounds one LIST request, including the SDK's own
	// retries of it.
	listAttemptTimeout = 3 * time.Minute
	// listRetryDelays are the waits before each further LIST attempt after a
	// retryable failure; its length is the number of retries.
	listRetryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
)

// comparisonPage is one LIST page passed from a lister to the merge. final
// marks the last page; a closed channel without a final page means the lister
// stopped because the comparison was canceled.
type comparisonPage struct {
	objects []transferstore.Object
	final   bool
	err     error
}

// comparisonListing lists one side ahead of the merge and checks that the
// keys it hands out are inside the prefix and strictly ascending.
type comparisonListing struct {
	manifest   string
	assigned   []string
	side       string // "source" or "target"
	store      transferstore.Store
	prefix     string
	startAfter string // full key sent to the store; "" lists from the start
	// skipThrough is the exact resume key: keys up to it were already compared
	// and are skipped, also when the store ignores or shortens startAfter.
	skipThrough string
	pages       chan comparisonPage

	// Merge goroutine state.
	page     []transferstore.Object
	head     *transferstore.Object
	last     string
	ordered  bool // last holds a key every later key must exceed
	finished bool
}

func newComparisonListing(side string, store transferstore.Store, prefix, relativeStartAfter string) *comparisonListing {
	l := &comparisonListing{side: side, store: store, prefix: prefix, pages: make(chan comparisonPage)}
	if relativeStartAfter != "" {
		full := prefix + relativeStartAfter
		l.skipThrough = full
		l.startAfter = comparisonListStartAfter(full)
	}
	return l
}

// comparisonListStartAfter is the longest prefix of key the store accepts as a
// start key (at most 1024 bytes on a UTF-8 boundary). Keys listed after it up
// to key itself are skipped by peek.
func comparisonListStartAfter(key string) string {
	if len(key) <= 1024 {
		return key
	}
	cut := 1024
	for cut > 0 && !utf8.RuneStart(key[cut]) {
		cut--
	}
	return key[:cut]
}

// run fetches pages in order. The channel is unbuffered, so the lister holds
// at most the one page after the page being merged.
func (l *comparisonListing) run(ctx context.Context) {
	defer close(l.pages)
	if l.assigned != nil {
		page := comparisonPage{}
		for _, key := range l.assigned {
			if key <= l.skipThrough {
				continue
			}
			page.objects = append(page.objects, transferstore.Object{Key: key})
			if len(page.objects) == comparisonListPageSize {
				if l.send(ctx, page) != nil {
					return
				}
				page = comparisonPage{}
			}
		}
		page.final = true
		l.send(ctx, page)
		return
	}
	if l.manifest != "" {
		items, err := transferstore.ParseURLManifest(l.manifest)
		result := comparisonPage{final: true, err: err}
		for _, item := range items {
			if strings.HasPrefix(item.Key, l.prefix) && item.Key > l.skipThrough {
				result.objects = append(result.objects, transferstore.Object{Key: item.Key})
			}
		}
		l.send(ctx, result)
		return
	}
	if local, ok := l.store.(interface {
		WalkComparison(context.Context, transferstore.ListOptions, func([]transferstore.Object) error) error
	}); ok {
		options := transferstore.ListOptions{Prefix: l.prefix, StartAfter: l.skipThrough, Limit: comparisonListPageSize}
		err := local.WalkComparison(ctx, options, func(objects []transferstore.Object) error {
			return l.send(ctx, comparisonPage{objects: objects})
		})
		if err != nil {
			err = &comparisonSideError{side: l.side, operation: "LIST", err: err}
		}
		l.send(ctx, comparisonPage{final: true, err: err})
		return
	}
	cursor := ""
	for {
		page, err := listComparisonPage(ctx, l.store, transferstore.ListOptions{Prefix: l.prefix, StartAfter: l.startAfter, Cursor: cursor, Limit: comparisonListPageSize})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			err = &comparisonSideError{side: l.side, operation: "LIST", err: err}
		} else if page.NextCursor != "" && page.NextCursor == cursor {
			err = &comparisonListingError{message: l.side + " listing did not advance", unusable: true}
		}
		result := comparisonPage{objects: page.Objects, final: err == nil && page.NextCursor == "", err: err}
		if err != nil {
			result.objects = nil
		}
		if l.send(ctx, result) != nil || err != nil || result.final {
			return
		}
		cursor = page.NextCursor
	}
}

func (l *comparisonListing) send(ctx context.Context, p comparisonPage) error {
	select {
	case l.pages <- p:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// peek returns the next listed object without consuming it, or nil when the
// listing is complete.
func (l *comparisonListing) peek(ctx context.Context) (*transferstore.Object, error) {
	if l.head != nil {
		return l.head, nil
	}
	var object transferstore.Object
	for {
		for len(l.page) == 0 {
			if l.finished {
				return nil, nil
			}
			select {
			case page, ok := <-l.pages:
				if !ok {
					// Only cancellation stops a lister before its final page.
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					return nil, &comparisonListingError{message: l.side + " listing stopped unexpectedly"}
				}
				if page.err != nil {
					return nil, page.err
				}
				l.page, l.finished = page.objects, page.final
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		object = l.page[0]
		l.page = l.page[1:]
		if !strings.HasPrefix(object.Key, l.prefix) {
			return nil, &comparisonListingError{message: l.side + " listing returned a key outside the prefix", unusable: true}
		}
		// Keys through the resume key were compared before; skip them until
		// the first later key, also when the store ignored start-after.
		if l.ordered || l.skipThrough == "" || object.Key > l.skipThrough {
			break
		}
	}
	if l.ordered && object.Key <= l.last {
		return nil, &comparisonListingError{message: fmt.Sprintf("%s listing is not in ascending byte order after key %q", l.side, clipDetail(strings.TrimPrefix(l.last, l.prefix), maxDetailKeyBytes)), unusable: true}
	}
	l.last, l.ordered = object.Key, true
	l.head = &object
	return l.head, nil
}

// pop consumes the object peek returned.
func (l *comparisonListing) pop() { l.head = nil }

// listComparisonPage lists one page, retrying retryable failures while ctx is
// live. Each attempt has its own time limit.
func listComparisonPage(ctx context.Context, store transferstore.Store, options transferstore.ListOptions) (transferstore.Page, error) {
	delays := listRetryDelays
	for attempt := 0; ; attempt++ {
		limit := listAttemptTimeout
		attemptCtx, cancel := context.WithTimeout(ctx, limit)
		page, err := store.List(attemptCtx, options)
		expired := attemptCtx.Err() != nil
		cancel()
		if err == nil {
			return page, nil
		}
		if ctx.Err() != nil {
			return transferstore.Page{}, ctx.Err()
		}
		if expired {
			// Only this attempt's deadline can end attemptCtx while ctx is live.
			err = &comparisonTimeoutError{operation: "LIST", limit: limit}
		}
		if attempt >= len(delays) || !retryableStorageError(err) {
			return transferstore.Page{}, err
		}
		if !sleepComparison(ctx, delays[attempt]) {
			return transferstore.Page{}, ctx.Err()
		}
	}
}

// sleepComparison waits for d unless ctx ends first.
func sleepComparison(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
