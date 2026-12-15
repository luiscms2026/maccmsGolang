// Package hot implements the D04 hot-word slice for GET /api/search/hot:
// aggregating search_query_log keywords into occurrence counts, filtering by
// the rolling days window and the result limit, and merging the
// admin-maintained legacy.search_hot manual words (count always 0) into the
// response.
//
// It mirrors v11 SearchService::hotWords() / configHotWords() and the
// Search/hot controller composition:
//
//   - the window lower bound is created_at >= now - days*86400 (day granularity,
//     second precision), empty keywords are dropped;
//   - keywords are counted and ordered by count DESC then keyword ASC (the
//     lexicographic tiebreak keeps the result deterministic and reproducible,
//     independent of the physical row order MySQL would return for equal
//     COUNT(*));
//   - limit is clamped to >= 1 and days to >= 1 (the 1..50 / 1..365 upper
//     bounds are the HTTP validation layer's concern, not this slice);
//   - config words: full-width comma folded to half-width, split on comma,
//     cleaned then trimmed, empty dropped, order preserved, no dedup.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface so the integrator can plug the
// search_query_log table and the legacy.search_hot config without editing this
// package; until then tests run against a synthetic in-memory repository. No
// database, network or real data is touched.
//
// Out of scope here and left to the integrator: the search.enabled 403 gate
// (assertEnabled), the 3600s aggregate cache with single-flight lock
// (hotCacheSeconds), and the XSS cleaning of config words — clean is injectable
// (default identity) so the adapter can wire RequestXssSanitizer::cleanString.
package hot

import (
	"context"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultLimit is the result size when the caller does not pass limit.
	DefaultLimit = 15
	// DefaultDays is the rolling window when the caller does not pass days.
	DefaultDays = 30

	// MinLimit / MinDays are the lower bounds this slice clamps to, mirroring
	// v11 hotWords()'s max(1, $limit) / max(1, $days).
	MinLimit = 1
	MinDays  = 1
)

// HotWord is one hot-search entry, mirroring v11's `{keyword: string, count:
// int}` row shape.
type HotWord struct {
	Keyword string
	Count   int
}

// LogRow is one search_query_log row within the aggregation window.
type LogRow struct {
	Keyword   string
	CreatedAt time.Time
}

// Result is the /api/search/hot response body: the aggregated log items plus
// the admin manual words (their count is always 0).
type Result struct {
	Items       []HotWord
	ConfigItems []HotWord
}

// Repository is the persistence boundary for the hot-word slice. The
// integrator implements it against the search_query_log table and the
// legacy.search_hot config; tests use an in-memory implementation.
type Repository interface {
	// LogRows returns the search_query_log rows with created_at >= since. The
	// adapter may also push down the keyword <> '' predicate, but Aggregate
	// drops empty keywords itself so results are correct either way.
	LogRows(ctx context.Context, since time.Time) ([]LogRow, error)
	// ConfigHotWords returns the raw legacy.search_hot items, before the
	// comma splitting / cleaning / trimming in ParseConfigWords.
	ConfigHotWords(ctx context.Context) ([]string, error)
}

// Service implements the D04 hot-word slice: aggregation + filtering of log
// keywords and merging of the manual config words.
type Service struct {
	repo Repository
	now  func() time.Time
	// clean sanitizes one config word (mirrors RequestXssSanitizer::cleanString
	// before trimming). nil means identity.
	clean func(string) string
}

// New returns a Service backed by repo with the wall clock. The clean hook is
// nil (identity) by default; set Service.clean for XSS cleaning.
func New(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

// NewWithClean returns a Service backed by repo with clean wired as the config
// word sanitizer (for example the Go equivalent of v11
// RequestXssSanitizer::cleanString). A nil clean behaves like New.
func NewWithClean(repo Repository, clean func(string) string) *Service {
	svc := New(repo)
	svc.clean = clean
	return svc
}

// Since returns the inclusive lower bound of the rolling days window:
// now minus days full days. days must be >= 1 (HotWords clamps it).
func Since(now time.Time, days int) time.Time {
	return now.Add(-time.Duration(days) * 24 * time.Hour)
}

// Aggregate merges the window rows into keyword occurrence counts, ordered by
// count DESC with keyword ASC as the deterministic tiebreak, and truncated to
// limit. Rows are already expected to satisfy created_at >= since (the
// repository applies that predicate); empty keywords are dropped here as a
// defensive mirror of v11's non-empty-keyword filter. limit < 1 yields no items.
func Aggregate(rows []LogRow, limit int) []HotWord {
	if limit < 1 {
		return []HotWord{}
	}

	counts := make(map[string]int)
	for _, r := range rows {
		if r.Keyword == "" {
			continue
		}
		counts[r.Keyword]++
	}

	words := make([]HotWord, 0, len(counts))
	for kw, cnt := range counts {
		words = append(words, HotWord{Keyword: kw, Count: cnt})
	}
	sort.Slice(words, func(i, j int) bool {
		if words[i].Count != words[j].Count {
			return words[i].Count > words[j].Count
		}
		return words[i].Keyword < words[j].Keyword
	})

	if limit < len(words) {
		words = words[:limit]
	}
	return words
}

// ParseConfigWords converts raw legacy.search_hot items into words, mirroring
// v11 configHotWords(): fold full-width commas to half-width, split on comma,
// clean (cleanString, injectable) then trim, drop empty results, preserve
// order and keep duplicates.
func ParseConfigWords(items []string, clean func(string) string) []string {
	words := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.ReplaceAll(item, "，", ",")
		for _, w := range strings.Split(item, ",") {
			if clean != nil {
				w = clean(w)
			}
			w = strings.TrimSpace(w)
			if w != "" {
				words = append(words, w)
			}
		}
	}
	return words
}

// HotWords returns the aggregated log hot words: clamped window (days) and
// result limit, filtered and ordered as in Aggregate.
func (s *Service) HotWords(ctx context.Context, limit, days int) ([]HotWord, error) {
	if limit < MinLimit {
		limit = MinLimit
	}
	if days < MinDays {
		days = MinDays
	}

	rows, err := s.repo.LogRows(ctx, Since(s.now(), days))
	if err != nil {
		return nil, err
	}
	return Aggregate(rows, limit), nil
}

// ConfigWords returns the parsed admin manual words (legacy.search_hot), in
// order, un-deduplicated, as raw strings with count 0 semantics left to the
// caller.
func (s *Service) ConfigWords(ctx context.Context) ([]string, error) {
	items, err := s.repo.ConfigHotWords(ctx)
	if err != nil {
		return nil, err
	}
	return ParseConfigWords(items, s.clean), nil
}

// Hot merges the two response halves of /api/search/hot: the aggregated log
// items and the admin manual words (count always 0).
func (s *Service) Hot(ctx context.Context, limit, days int) (Result, error) {
	items, err := s.HotWords(ctx, limit, days)
	if err != nil {
		return Result{}, err
	}
	words, err := s.ConfigWords(ctx)
	if err != nil {
		return Result{}, err
	}

	configItems := make([]HotWord, len(words))
	for i, w := range words {
		configItems[i] = HotWord{Keyword: w, Count: 0}
	}
	return Result{Items: items, ConfigItems: configItems}, nil
}
