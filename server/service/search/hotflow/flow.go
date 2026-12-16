// Package hotflow implements the D04 `GET /api/search/hot` orchestration:
// the search.enabled 403 gate, the hotCacheSeconds (>= 3600) aggregate cache
// with a single-flight lock against cache stampede, and the merge of the
// aggregated log items with the admin manual config words (config_items,
// count always 0, not subject to the search.enabled switch).
//
// It mirrors v11 SearchService::hotWords() / configHotWords()
// (app/common/service/SearchService.php:649-749) and the Search/hot controller
// composition (app/api/controller/Search.php:81-98):
//
//   - search.enabled=false -> ErrSearchDisabled (403 search_disabled) before
//     anything else;
//   - limit / days are clamped to >= 1 (the 1..50 / 1..365 upper bounds are
//     the HTTP validation layer's concern, not this slice);
//   - the aggregate is cached for hotCacheSeconds() =
//     max(3600, search.hot_cache_sec) seconds under the search_hot cache
//     domain; a miss is computed by the winner of a
//     search_hot:lock:{limit}:{days} single-flight lock (SET NX EX 10s) while
//     concurrent waiters poll the cache and reuse the winner's result, falling
//     back to self-compute on winner failure / wait timeout / Valkey outage;
//   - configHotWords() (config_items) is read fresh per call, count always 0,
//     and is NOT gated by search.enabled.
//
// Persistence and Valkey are expressed through three narrow boundaries:
// Repository (hot.Repository: the search_query_log rows + legacy.search_hot
// config), Cache (get/put/invalidate of the aggregate under the search_hot
// domain) and the single-flight Store (singleflight.Store). The integrator
// wires the real search_query_log table, the ConfigService snapshot, the
// domain-versioned CacheKey and the Valkey client without editing this
// package; tests run against synthetic in-memory stubs. No database, cache or
// network is touched here.
//
// Out of scope here and left to the integrator: the HTTP parameter validation
// (limit 1..50, days 1..365, the 422 responses), the XSS cleaner wiring (the
// clean hook is injectable) and the route mounting.
package hotflow

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
)

// CodeSearchDisabled is the v11 ErrorCode::SearchDisabled machine string,
// mapped by the HTTP adapter to 403.
const CodeSearchDisabled = "search_disabled"

// Factory defaults and fixed timings mirroring v11 SearchService
// (app/common/service/SearchService.php:217-220,226):
//
//   - HOT_CACHE_MIN_SECONDS = 3600: the aggregate cache lower bound
//     (search.hot_cache_sec can only make it longer);
//   - HOT_LOCK_TTL_SECONDS = 10: the hot single-flight lock fallback TTL;
//   - the waiter polls for up to 5s and every 20ms (v11 SingleFlight await).
const (
	// MinCacheSeconds is the hot aggregate cache lower bound (seconds). A
	// configured hot_cache_sec below this is clamped up.
	MinCacheSeconds = 3600

	// HotLockTTL is the hot single-flight lock fallback TTL.
	HotLockTTL = 10 * time.Second

	// DefaultWait is the waiter's window for the winner to write the cache.
	DefaultWait = 5 * time.Second
	// DefaultPoll is the await poll interval.
	DefaultPoll = 20 * time.Millisecond

	// CacheKeyPrefix is the aggregate cache key prefix, the search_hot cache
	// domain (v11 cacheKey->make('search_hot', '', "<limit>:<days>")). The
	// domain version is applied by the Cache adapter, not here.
	CacheKeyPrefix = "search_hot:"
	// LockKeyPrefix is the hot single-flight lock key prefix (fixed string,
	// not routed through the domain CacheKey, v11 HOT_LOCK_PREFIX).
	LockKeyPrefix = "search_hot:lock:"
)

// Error is a structured hotflow rejection. Code is the v11 machine string so
// the HTTP adapter maps it 1:1 (search_disabled -> 403).
type Error struct {
	Code string
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "hotflow: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrSearchDisabled) matches any wrapped Error carrying that
// code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// ErrSearchDisabled is the search.enabled=false rejection (403).
var ErrSearchDisabled = &Error{Code: CodeSearchDisabled}

// Code returns the v11 machine code of err, or "" when err is not a hotflow
// Error (possibly wrapped). It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Config is the resolved `search` scope snapshot the flow needs for one call.
// The zero value is a disabled search (Enabled=false -> 403), so a nil
// provider never lets a request through the switch gate. The provider must
// supply the factory default for hot_cache_sec (MinCacheSeconds) when the key
// is absent; the flow clamps to the >= 3600 lower bound on every call.
type Config struct {
	// Enabled mirrors search.enabled. false -> ErrSearchDisabled.
	Enabled bool
	// HotCacheSec mirrors search.hot_cache_sec (seconds), clamped to
	// MinCacheSeconds (3600) as the lower bound.
	HotCacheSec int
}

// ConfigProvider returns the resolved search config for one call, mirroring
// ConfigService::get('search') read fresh per call.
type ConfigProvider func() Config

// Cache is the hot-words aggregate cache boundary (v11 cacheKey make/getFresh/
// put/bumpDomain over the search_hot domain). The flow passes the logical key
// "search_hot:<limit>:<days>"; the adapter applies the domain version and the
// project/environment/site prefix, so Invalidate (bumpDomain) makes the next
// Get for any search_hot key miss.
type Cache interface {
	// Get returns the cached aggregate for key and whether a live entry
	// existed (v11 getFresh). A cache failure (err != nil) is a miss.
	Get(ctx context.Context, key string) ([]hot.HotWord, bool, error)
	// Put stores items under key for ttl (v11 cacheKey->put with
	// hotCacheSeconds()).
	Put(ctx context.Context, key string, items []hot.HotWord, ttl time.Duration) error
	// Invalidate bumps the search_hot cache domain so the next Get misses
	// (v11 CacheKey::bumpDomain('search_hot')).
	Invalidate(ctx context.Context) error
}

// Flow orchestrates the hot-words endpoint: the enabled gate, the cached
// aggregate with the single-flight lock, and the merge of the un-gated config
// words.
type Flow struct {
	repo   hot.Repository
	config ConfigProvider
	cache  Cache
	lock   *singleflight.Lock
	now    func() time.Time
	clean  func(string) string
	wait   time.Duration
	poll   time.Duration
}

// Option configures a Flow.
type Option func(*Flow)

// WithClock overrides the wall clock (the rolling window lower bound and the
// await deadline). Tests use it for deterministic windows.
func WithClock(now func() time.Time) Option {
	return func(f *Flow) { f.now = now }
}

// WithClean wires the config-word XSS cleaner (the Go equivalent of v11
// RequestXssSanitizer::cleanString), applied before trimming. nil means
// identity.
func WithClean(clean func(string) string) Option {
	return func(f *Flow) { f.clean = clean }
}

// WithWait overrides the waiter's poll window for the winner's cache write.
func WithWait(wait time.Duration) Option {
	return func(f *Flow) { f.wait = wait }
}

// WithPoll overrides the await poll interval.
func WithPoll(poll time.Duration) Option {
	return func(f *Flow) { f.poll = poll }
}

// New returns a Flow backed by repo, config, cache and the single-flight store.
// Nil dependencies degrade safely: a nil config disables the search (403), a
// nil cache never hits and never stores, and a nil store disables the
// single-flight (each call computes directly) — none of them can turn the
// endpoint into a panic or a 500.
func New(repo hot.Repository, config ConfigProvider, cache Cache, store singleflight.Store, opts ...Option) *Flow {
	f := &Flow{
		repo:   repo,
		config: config,
		cache:  cache,
		lock:   singleflight.New(store),
		now:    time.Now,
		wait:   DefaultWait,
		poll:   DefaultPoll,
	}
	for _, o := range opts {
		o(f)
	}
	if f.config == nil {
		f.config = func() Config { return Config{} }
	}
	if f.cache == nil {
		f.cache = noCache{}
	}
	if store == nil {
		f.lock = singleflight.New(noStore{})
	}
	return f
}

// Hot returns the merged /api/search/hot response: the aggregated log items
// (gated by search.enabled, cached with the single-flight lock) plus the
// admin manual config words (count always 0, not gated). When search.enabled
// is false it returns ErrSearchDisabled and no config items, mirroring the v11
// controller which throws 403 before reaching configHotWords().
func (f *Flow) Hot(ctx context.Context, limit, days int) (hot.Result, error) {
	items, err := f.hotWords(ctx, limit, days)
	if err != nil {
		return hot.Result{}, err
	}
	configItems, err := f.ConfigItems(ctx)
	if err != nil {
		return hot.Result{}, err
	}
	return hot.Result{Items: items, ConfigItems: configItems}, nil
}

// ConfigItems returns the admin manual words (legacy.search_hot) as
// count-always-0 entries, in order, un-deduplicated. It is deliberately NOT
// gated by search.enabled — mirroring v11 configHotWords(), which the
// tagwall reads even when search is switched off.
func (f *Flow) ConfigItems(ctx context.Context) ([]hot.HotWord, error) {
	items, err := f.repo.ConfigHotWords(ctx)
	if err != nil {
		return nil, err
	}
	words := hot.ParseConfigWords(items, f.clean)
	out := make([]hot.HotWord, len(words))
	for i, w := range words {
		out[i] = hot.HotWord{Keyword: w, Count: 0}
	}
	return out, nil
}

// hotWords runs the gated, cached, single-flighted aggregation for the log
// items half of the response.
func (f *Flow) hotWords(ctx context.Context, limit, days int) ([]hot.HotWord, error) {
	if !f.config().Enabled {
		return nil, ErrSearchDisabled
	}
	if limit < hot.MinLimit {
		limit = hot.MinLimit
	}
	if days < hot.MinDays {
		days = hot.MinDays
	}

	key := cacheKey(limit, days)
	if items, ok, _ := f.cache.Get(ctx, key); ok {
		return items, nil
	}

	lockKey := lockKey(limit, days)
	state, token, _ := f.lock.Acquire(ctx, lockKey, HotLockTTL)
	if state != singleflight.Acquired {
		// Another request is computing (or Valkey is down): wait for its cache
		// write, then fall back to self-computing on timeout / winner failure.
		if items, found := f.await(ctx, key, lockKey); found {
			return items, nil
		}
	}

	defer func() {
		// Release only when we held the lock (token non-empty); the release is
		// cleanup and must survive a cancelled request ctx, otherwise the lock
		// lingers for the whole fallback TTL.
		if token != "" {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = f.lock.Release(rctx, lockKey, token)
		}
	}()

	items, err := f.aggregate(ctx, limit, days)
	if err != nil {
		return nil, err
	}
	// A cache write failure is non-fatal: the winner already has the answer
	// and the next request re-aggregates on miss (v11 put inside the try).
	_ = f.cache.Put(ctx, key, items, f.hotCacheSeconds())
	return items, nil
}

// aggregate fetches the window rows and runs hot.Aggregate (count DESC then
// keyword ASC, truncated to limit, empty keywords dropped).
func (f *Flow) aggregate(ctx context.Context, limit, days int) ([]hot.HotWord, error) {
	rows, err := f.repo.LogRows(ctx, hot.Since(f.now(), days))
	if err != nil {
		return nil, err
	}
	return hot.Aggregate(rows, limit), nil
}

// hotCacheSeconds returns max(MinCacheSeconds, config.HotCacheSec) as a
// duration, mirroring v11 hotCacheSeconds().
func (f *Flow) hotCacheSeconds() time.Duration {
	sec := f.config().HotCacheSec
	if sec < MinCacheSeconds {
		sec = MinCacheSeconds
	}
	return time.Duration(sec) * time.Second
}

// await polls the cache key until it holds the winner's result, the lock
// disappears (winner finished without writing — e.g. it errored), or the wait
// window elapses. It returns the winner's items and whether one was found.
// The wait window is wall-clock time (like the singleflight package's await),
// independent of the injectable now used for the rolling window lower bound.
func (f *Flow) await(ctx context.Context, key, lockKey string) ([]hot.HotWord, bool) {
	deadline := time.Now().Add(f.wait)
	for {
		sleep(ctx, f.poll)

		if items, ok, _ := f.cache.Get(ctx, key); ok {
			return items, true
		}

		// Lock gone with no cache: the winner errored. A Valkey failure makes
		// IsLocked false, so this also exits quickly instead of spinning.
		if !f.lock.IsLocked(ctx, lockKey) {
			// Close the race where the winner wrote the cache and released the
			// lock between the Get above and this IsLocked check.
			if items, ok, _ := f.cache.Get(ctx, key); ok {
				return items, true
			}
			return nil, false
		}
		if !time.Now().Before(deadline) {
			return nil, false
		}
	}
}

// cacheKey builds the aggregate cache key (v11 cacheKey->make('search_hot',
// ”, "<limit>:<days>")).
func cacheKey(limit, days int) string {
	return CacheKeyPrefix + strconv.Itoa(limit) + ":" + strconv.Itoa(days)
}

// lockKey builds the hot single-flight lock key (v11
// HOT_LOCK_PREFIX . "<limit>:<days>").
func lockKey(limit, days int) string {
	return LockKeyPrefix + strconv.Itoa(limit) + ":" + strconv.Itoa(days)
}

// sleep blocks for d or until ctx is cancelled, whichever comes first. It is
// the await poll interval, made context-aware so a cancelled request does not
// hold a goroutine for the whole window.
func sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// noCache is the nil-cache fallback: never hits and silently drops writes, so
// a mis-wired flow still returns correct results (uncached).
type noCache struct{}

func (noCache) Get(context.Context, string) ([]hot.HotWord, bool, error) {
	return nil, false, nil
}

func (noCache) Put(context.Context, string, []hot.HotWord, time.Duration) error {
	return nil
}

func (noCache) Invalidate(context.Context) error { return nil }

// noStore is the nil-store fallback: every acquire succeeds (each call is the
// winner) and release is a no-op, so the single-flight degrades to "compute
// directly" without touching a store.
type noStore struct{}

func (noStore) SetNX(context.Context, string, string, time.Duration) (bool, error) {
	return true, nil
}

func (noStore) Set(context.Context, string, string, time.Duration) error { return nil }

func (noStore) Get(context.Context, string) (string, bool, error) { return "", false, nil }

func (noStore) Exists(context.Context, string) (bool, error) { return false, nil }

func (noStore) Type(context.Context, string) (string, error) { return "string", nil }

func (noStore) CompareAndDelete(context.Context, string, string) (bool, error) {
	return false, nil
}

func (noStore) Del(context.Context, ...string) (int64, error) { return 0, nil }
