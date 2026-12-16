package querylog

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
)

// errNilFlush is returned when RefreshHotWords runs with a nil FlushService
// (a mis-wired Refresher fails closed instead of pretending it flushed).
var errNilFlush = errors.New("querylog: refresher: nil flush service")

// errNilHot is returned when RefreshHotWords runs with a nil HotCache (a
// mis-wired Refresher fails closed instead of draining the buffer while the
// hot-words cache stays stale).
var errNilHot = errors.New("querylog: refresher: nil hot cache")

// FlushService is the narrow flush boundary for RefreshHotWords (v11
// BufferFlushService::flush('search_query_log')). The integrator adapts the D16
// bufferflush.Service, which returns FlushResult{Locked, Batches, Rows,
// Aborted}; tests use an in-memory fake.
type FlushService interface {
	Flush(ctx context.Context, name string) (bufferflush.FlushResult, error)
}

// HotCache is the narrow hot-words cache invalidation boundary (v11
// CacheKey::bumpDomain('search_hot')). After a refresh the admin must see fresh
// hot words immediately, so the cached hotWords() aggregation is invalidated.
type HotCache interface {
	// Invalidate bumps the search_hot cache domain so the next hotWords()
	// re-aggregates from the now-flushed table.
	Invalidate(ctx context.Context) error
}

// Refresher orchestrates RefreshHotWords: it drains the search_query_log buffer
// into the table (through the D16 flush service) and then invalidates the hot
// cache. It owns no business rule beyond the v11 refreshHotWords ordering.
type Refresher struct {
	flush FlushService
	hot   HotCache
}

// NewRefresher returns a Refresher over flush and hot. Both may be nil at
// construction time, but RefreshHotWords fails closed (errNilFlush / errNilHot)
// when either is missing, so a mis-wired refresher never silently drains the
// buffer or leaves the hot-words cache stale.
func NewRefresher(flush FlushService, hot HotCache) *Refresher {
	return &Refresher{flush: flush, hot: hot}
}

// RefreshHotWords mirrors v11 SearchService::refreshHotWords
// (app/common/service/SearchService.php:624-632):
//
//   - Flush the search_query_log buffer; a real flush failure propagates (the
//     buffer keeps its data for the next flush). Locked=false is a normal
//     result (another flusher holds the lock), not an error.
//   - Invalidate the hot cache unconditionally — even when Locked=false, so a
//     refresh during a concurrent flush still makes the next hotWords() read
//     fresh data. A cache-invalidation failure is swallowed (v11 try/catch):
//     the flush already committed and the admin sees fresh data on the next
//     natural TTL expiry.
//
// It returns the flush result for the caller to render (the v11
// search:hot-refresh command output).
func (r *Refresher) RefreshHotWords(ctx context.Context) (bufferflush.FlushResult, error) {
	if r.flush == nil {
		return bufferflush.FlushResult{}, errNilFlush
	}
	if r.hot == nil {
		// Fail closed before draining: a refresher without a hot cache is a
		// wiring error, and draining here would commit the flush while leaving
		// the cached hot words stale until the next natural TTL expiry.
		return bufferflush.FlushResult{}, errNilHot
	}
	res, err := r.flush.Flush(ctx, BufferName)
	if err != nil {
		return res, err
	}
	_ = r.hot.Invalidate(ctx)
	return res, nil
}
