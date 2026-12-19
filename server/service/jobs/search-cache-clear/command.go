// Package searchcacheclear implements the D04 `search:cache-clear` command
// body: it physically deletes the expired `vod_search` second-level cache rows
// (updated_at <= now - cache_minutes minutes) and leaves fresh rows untouched,
// mirroring v11 SearchCacheClear (app/common/command/SearchCacheClear.php:23)
// and SearchService::clearExpiredCache
// (app/common/service/SearchService.php:1542-1552).
//
// Core facts reproduced from v11:
//
//   - The expiry boundary is `updated_at <= now - cache_minutes*60s` — the
//     exact complement of the freshness check (`updated_at + cache_minutes*60s
//     > now`), so every row is either fresh or deletable with no gap or
//     overlap.
//   - `cache_minutes` is `config.search.cache_minutes`, factory default 20160
//     (14 days) with a config floor of 1. A value <= 0 here falls back to
//     DefaultCacheMinutes, matching the search service's normalizeConfig.
//   - The command is stateless: it reads no node-local disk, recomputes the
//     cutoff on every run, and only deletes rows whose updated_at is on or
//     before the cutoff. NULL updated_at rows are never matched by `<=`.
//   - On success the command reports the number of rows deleted and exits 0
//     ("已清理 N 行过期搜索缓存"); a missing database is a visible failure
//     (ErrNotConfigured), never a silent no-op or a fake success.
//
// The actual delete is delegated to the already-delivered
// search/l2cache.Service.ClearExpired (the same handler the search read path
// uses for the freshness/expiry boundary), so the command is a thin
// orchestration layer that adds no duplicate expiry logic. The package is
// self-contained: the l2cache GORM adapter binds the real `vod_search` table,
// and tests run against a temp-file SQLite schema with synthetic values only —
// no MySQL, Valkey, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): resolving
// config.search.cache_minutes into the integer passed to New, the scheduler
// registration (a `search_cache_clear` ScheduleRegistry entry + the
// scheduleCommandRunner dispatch case, both owned by the 16-jobs schedule
// wiring), and any CLI option parsing / exit-code mapping. A component is not
// the whole site.
package searchcacheclear

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
	"gorm.io/gorm"
)

// DefaultCacheMinutes is config.search.cache_minutes' factory default (20160
// minutes = 14 days), mirroring v11 ConfigService.php and the search service's
// DefaultCacheMinutes. New falls back to it for a cacheMinutes value <= 0.
const DefaultCacheMinutes = 20160

// ErrNotConfigured is returned by Clear when the command was constructed
// without a database (New(nil, ...)). It maps to a visible failure (non-zero
// exit / failed run), never a silent no-op — the v11 command's only real
// dependency is the database, so a missing database must fail closed.
var ErrNotConfigured = errors.New("search-cache-clear: database not wired")

// Result summarizes one clear pass.
type Result struct {
	// Deleted is the number of vod_search rows physically removed because
	// their updated_at was on or before the expiry cutoff.
	Deleted int64
}

// Output renders the v11 command output line ("已清理 N 行过期搜索缓存"), the
// text the scheduler run records into run.output.
func (r Result) Output() string {
	return fmt.Sprintf("已清理 %d 行过期搜索缓存", r.Deleted)
}

// Command implements the `search:cache-clear` command body. It holds the
// already-delivered l2cache.Service (the real delete handler) plus the resolved
// cache_minutes window and the wall clock.
type Command struct {
	svc          *l2cache.Service
	cacheMinutes int
	now          func() time.Time
}

// Option configures a Command.
type Option func(*Command)

// WithClock overrides the wall clock driving the expiry cutoff (tests use it
// for deterministic expiry; the production default is time.Now).
func WithClock(now func() time.Time) Option {
	return func(c *Command) { c.now = now }
}

// New returns a Command over db with the given cache_minutes window. A nil db
// is accepted at construction but makes Clear fail closed with ErrNotConfigured
// (a mis-wired command must never report success). cacheMinutes <= 0 falls back
// to DefaultCacheMinutes.
func New(db *gorm.DB, cacheMinutes int, opts ...Option) *Command {
	var svc *l2cache.Service
	if db != nil {
		svc = l2cache.New(l2cache.NewGormStore(db))
	}
	return newCommand(svc, cacheMinutes, opts...)
}

// newCommand is the shared constructor over an already-built l2cache.Service
// (tests inject a synthetic store through it; production goes through New).
func newCommand(svc *l2cache.Service, cacheMinutes int, opts ...Option) *Command {
	if cacheMinutes < 1 {
		cacheMinutes = DefaultCacheMinutes
	}
	c := &Command{svc: svc, cacheMinutes: cacheMinutes, now: time.Now}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// clock returns the current time for the cutoff; a nil now (never produced by
// New/newCommand) falls back to time.Now defensively.
func (c *Command) clock() time.Time {
	if c.now == nil {
		return time.Now()
	}
	return c.now()
}

// Clear deletes the expired vod_search rows and returns the count, mirroring
// v11 clearExpiredCache. It fails closed (ErrNotConfigured) when the command
// has no database, and propagates a real store error verbatim — a failure is
// always visible, never rewritten into a successful zero-count.
func (c *Command) Clear(ctx context.Context) (Result, error) {
	if c.svc == nil {
		return Result{}, ErrNotConfigured
	}
	n, err := c.svc.ClearExpired(ctx, c.cacheMinutes, c.clock())
	if err != nil {
		return Result{}, err
	}
	return Result{Deleted: n}, nil
}
