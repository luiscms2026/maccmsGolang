// Package topicrecommend implements the D03 topic recommendation slot
// (GET /api/topics/recommend, trace V22902): the public, read-only recommended
// topics list. It mirrors v11 TopicPublicService::recommend
// (app/common/service/TopicPublicService.php:170) and the v10 legacy
// Topic::get_recommend behavior it reproduces.
//
// Two mutually exclusive shapes, rules kept one-for-one from v11:
//
//   - With `ids` (comma separated, kept in the submitted order): the result is
//     a fixed length equal to `num` — extra ids are truncated, missing slots
//     are padded with a placeholder (empty=true, all display fields cleared),
//     and invisible (status != 1 or recycled) or non-existent ids also produce
//     a placeholder. This backs the homepage fixed grid ("the editor pins
//     specific topics to specific cells; a missing cell shows a placeholder
//     rather than shifting the grid").
//   - Without `ids`: a popular ranking ordered by `by` (time = updated_at,
//     hits = hits; default time) with a `start` offset and `num` rows. The
//     result length follows the actually visible topic count — no placeholder
//     padding.
//
// The query whitelist is exactly num/ids/start/by (the `lang` dimension is the
// request language, passed as a parameter, not a query key). `num` is clamped
// to [1,20] (default 5), `ids` longer than 2000 characters fails with
// validation_failed (422), and an unknown `by` value silently degrades to
// "time" (never 422), matching v11 TopicRecommendValidate +
// TopicPublicService::recommend.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface and the response cache through the injected
// Cache interface, so the integrator can plug the `topic`/`topic_i18n` tables
// and a Valkey cache without editing this package; until then tests run against
// the in-memory store and cache. No database, network or real content is
// touched.
//
// Out of scope here and left to the integrator / HTTP adapter (the "组件不等
// 于整站" boundary): the HTTP handler and route registration, the
// Content-Language header, the cache-key domain version bump (bumpDomain
// 'topic') that v11 fires after a topic write so the recommend cache never
// serves stale data, and the GORM/Valkey production adapters.
package topicrecommend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Query-shape constants mirroring v11 TopicPublicService::recommend.
const (
	// DefaultNum is the v11 RECOMMEND_NUM_DEFAULT.
	DefaultNum = 5
	// MinNum / MaxNum are the v11 RECOMMEND_NUM_MIN / RECOMMEND_NUM_MAX clamp
	// bounds (num is clamped, never rejected).
	MinNum = 1
	MaxNum = 20

	// IDsMaxLength is the v11 RECOMMEND_IDS_MAX_LENGTH: the raw ids query
	// string length cap, measured in characters (PHP mb_strlen), after which
	// the request fails with validation_failed.
	IDsMaxLength = 2000

	// ByTime / ByHits are the two allowed `by` orderings (v11
	// RECOMMEND_BY_COLUMNS). Any other value silently degrades to ByTime.
	ByTime = "time"
	ByHits = "hits"
)

// defaultTTL is the recommend response cache TTL when the caller does not
// override it (the v11 topic cache domain default order of magnitude).
const defaultTTL = 300 * time.Second

// CodeValidationFailed is the v11 machine code carried by this package's
// validation error, mapped to a 422 by the HTTP adapter.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed maps to v11 validation_failed (422): an unknown query
// key, an over-length ids value, or a non-integer/negative num or start value.
var ErrValidationFailed = errors.New("topicrecommend: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. Store/cache errors are returned unwrapped and map to
// "" (the HTTP adapter treats them as 500).
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// Query is the normalized recommend query, produced by ParseQuery.
type Query struct {
	// Num is the requested (and clamped) result length, always in [1,20].
	Num int
	// IDs is the trimmed ids query value. Empty means the popular branch.
	IDs string
	// Start is the popular-branch offset, always >= 0.
	Start int
	// By is ByTime or ByHits.
	By string
}

// ParseQuery validates and normalizes the raw query parameters of
// GET /api/topics/recommend (a single-valued map, e.g. the adapter's
// url.Values → last-value projection). It is the 422 boundary of this slice,
// mirroring v11 TopicRecommendValidate plus the service-side normalization:
//
//   - an unknown query key fails with validation_failed;
//   - num must be an integer (else validation_failed), then clamped to [1,20];
//   - ids is trimmed and length-checked (> 2000 characters → validation_failed);
//   - start must be a non-negative integer (else validation_failed);
//   - by is ByHits when exactly "hits", otherwise ByTime (never rejected).
func ParseQuery(raw map[string]string) (Query, error) {
	q := Query{Num: DefaultNum, By: ByTime}

	for key, val := range raw {
		switch key {
		case "num":
			n, ok := parseQueryInt(val)
			if !ok {
				return q, fmt.Errorf("%w: num must be an integer", ErrValidationFailed)
			}
			q.Num = clampInt(n, MinNum, MaxNum)
		case "ids":
			s := strings.TrimSpace(val)
			if utf8.RuneCountInString(s) > IDsMaxLength {
				return q, fmt.Errorf("%w: ids exceeds %d characters", ErrValidationFailed, IDsMaxLength)
			}
			q.IDs = s
		case "start":
			n, ok := parseQueryInt(val)
			if !ok || n < 0 {
				return q, fmt.Errorf("%w: start must be a non-negative integer", ErrValidationFailed)
			}
			q.Start = n
		case "by":
			if val == ByHits {
				q.By = ByHits
			} else {
				q.By = ByTime
			}
		default:
			return q, fmt.Errorf("%w: unknown query key %q", ErrValidationFailed, key)
		}
	}

	return q, nil
}

// parseQueryInt mirrors think-validate's `integer` rule (PHP
// FILTER_VALIDATE_INT): an optional sign followed by digits with no leading
// zero (except "0" itself), no fraction, exponent, whitespace or suffix.
func parseQueryInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i = 1
	}
	if i == len(s) {
		return 0, false
	}
	if s[i] == '0' && len(s)-i > 1 {
		return 0, false // leading zero ("05")
	}
	for j := i; j < len(s); j++ {
		if s[j] < '0' || s[j] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, strconv.IntSize)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

// clampInt bounds n to [lo, hi].
func clampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// Topic is the minimal `topic` row needed by the recommend list, mirroring
// v11 TopicPublicService::RECOMMEND_FIELDS plus the two visibility columns
// the store consults. Status (1 = visible) and RecycledAt (nil = not recycled)
// drive visibility and are never part of the public item shape.
type Topic struct {
	ID         int32
	Name       string
	En         string
	Sub        string
	Letter     string
	Color      string
	Blurb      string
	Remarks    string
	Pic        string
	PicThumb   string
	Score      float64
	Hits       int64
	HitsDay    int64
	HitsWeek   int64
	HitsMonth  int64
	UpdatedAt  time.Time
	Status     int8
	RecycledAt *time.Time
}

// visible reports whether the topic is shown on the front end (status=1 and
// not in the recycle bin), mirroring v11 visibleQuery
// (`where('status', 1)->whereNull('recycled_at')`).
func (t Topic) visible() bool {
	return t.Status == 1 && t.RecycledAt == nil
}

// Translation is the topic_i18n subset the recommend list reads (name/sub/
// blurb), mirroring the three pick() calls in v11 formatListItem.
type Translation struct {
	Name  string
	Sub   string
	Blurb string
}

// Store is the persistence boundary for the recommend slice. A GORM adapter
// implements it against the `topic`/`topic_i18n` tables in production;
// MemoryStore backs tests and local dev.
type Store interface {
	// VisibleByIDs returns the visible topics (status=1 and recycled_at IS
	// NULL) for the given ids. A missing or invisible id is simply absent from
	// the result; ordering is not required (the service keeps the submitted
	// ids order).
	VisibleByIDs(ctx context.Context, ids []int32) ([]Topic, error)
	// Popular returns up to num visible topics ordered by the given by value
	// (ByTime → updated_at, ByHits → hits) DESC with id DESC as the final
	// tiebreak, skipping the first start rows. It is the LIMIT(start, num)
	// half of v11 buildRecommendPopular.
	Popular(ctx context.Context, by string, start, num int) ([]Topic, error)
	// Translations returns the topic_i18n name/sub/blurb for each id in lang.
	// A missing id or an empty field means "no translation" for that field, so
	// the service falls back to the default-language value with the matching
	// fallback flag.
	Translations(ctx context.Context, ids []int32, lang string) (map[int32]Translation, error)
}

// Cache is the injected read-through response cache. The service stores the
// marshalled {items,total} result keyed by (lang, branch, params), mirroring
// v11's topic-domain caching in recommend(). A Get miss with a non-nil error
// degrades to a rebuild (the v11 read path degrades to a direct query when the
// cache is unavailable); Put failures are swallowed (fire-and-forget).
type Cache interface {
	Get(ctx context.Context, key string) (value []byte, hit bool, err error)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
}

// Item is one recommended topic, mirroring v11 formatListItem plus the `empty`
// placeholder flag (v10 topic_empty semantics). UpdatedAt is nil for a
// placeholder (v11 placeholder emits updated_at: null).
type Item struct {
	ID            int32      `json:"id"`
	Name          string     `json:"name"`
	NameFallback  bool       `json:"name_fallback"`
	En            string     `json:"en"`
	Sub           string     `json:"sub"`
	SubFallback   bool       `json:"sub_fallback"`
	Letter        string     `json:"letter"`
	Color         string     `json:"color"`
	Blurb         string     `json:"blurb"`
	BlurbFallback bool       `json:"blurb_fallback"`
	Remarks       string     `json:"remarks"`
	Pic           string     `json:"pic"`
	PicThumb      string     `json:"pic_thumb"`
	Score         float64    `json:"score"`
	Hits          int64      `json:"hits"`
	HitsDay       int64      `json:"hits_day"`
	HitsWeek      int64      `json:"hits_week"`
	HitsMonth     int64      `json:"hits_month"`
	UpdatedAt     *time.Time `json:"updated_at"`
	Empty         bool       `json:"empty"`
}

// Result is the recommend response body, {items,total}.
type Result struct {
	Items []Item `json:"items"`
	Total int    `json:"total"`
}

// Service implements the D03 topic recommendation slot.
type Service struct {
	store Store
	cache Cache
	ttl   time.Duration
}

// Option configures a Service.
type Option func(*Service)

// WithCache injects the read-through response cache. A nil cache disables
// caching (every request reads the store). A non-positive ttl keeps the
// service default.
func WithCache(c Cache, ttl time.Duration) Option {
	return func(s *Service) {
		s.cache = c
		if ttl > 0 {
			s.ttl = ttl
		}
	}
}

// New returns a Service backed by the given store, applying any options.
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store, ttl: defaultTTL}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Recommend resolves the topic recommendation for the given query and request
// language. q should come from ParseQuery (already validated); Recommend
// defensively re-clamps Num and By so a directly constructed Query stays
// well-formed. lang is the request language and defaultLang the site default
// language (the default language's content is the main-table fields; a
// non-default language with a missing/empty translation falls back to the
// default-language value with name_fallback/sub_fallback/blurb_fallback=true).
//
// The result is cached under (lang, branch, params). A repeated identical
// request is served from the cache without touching the store (缓存一致); the
// integrator invalidates the cache on topic writes (bumpDomain 'topic').
func (s *Service) Recommend(ctx context.Context, q Query, lang, defaultLang string) (*Result, error) {
	q.Num = clampInt(q.Num, MinNum, MaxNum)
	if q.By != ByHits {
		q.By = ByTime
	}

	key := s.cacheKey(q, lang)

	if s.cache != nil {
		if b, hit, err := s.cache.Get(ctx, key); err != nil {
			// Degraded miss: rebuild (v11 dataCache->get returns null on failure).
		} else if hit {
			var r Result
			if err := json.Unmarshal(b, &r); err == nil {
				if r.Items == nil {
					r.Items = []Item{}
				}
				return &r, nil
			}
			// Corrupted entry: rebuild.
		}
	}

	result, err := s.build(ctx, q, lang, defaultLang)
	if err != nil {
		return nil, err
	}

	if s.cache != nil {
		if b, err := json.Marshal(result); err == nil {
			_ = s.cache.Put(ctx, key, b, s.ttl) // fire-and-forget
		}
	}
	return result, nil
}

// cacheKey mirrors v11's cache key assembly:
//
//	ids branch:     topic:{lang}:recommend:ids:{idsRaw}:{num}
//	popular branch: topic:{lang}:recommend:popular:{by}:{start}:{num}
func (s *Service) cacheKey(q Query, lang string) string {
	if q.IDs != "" {
		return fmt.Sprintf("topic:%s:recommend:ids:%s:%d", lang, q.IDs, q.Num)
	}
	return fmt.Sprintf("topic:%s:recommend:popular:%s:%d:%d", lang, q.By, q.Start, q.Num)
}

func (s *Service) build(ctx context.Context, q Query, lang, defaultLang string) (*Result, error) {
	if q.IDs != "" {
		return s.buildByIDs(ctx, q, lang, defaultLang)
	}
	return s.buildPopular(ctx, q, lang, defaultLang)
}

// buildByIDs mirrors v11 buildRecommendByIds: parse the ids into an ordered,
// num-length id list (truncate extra, pad with 0), resolve the visible rows,
// and emit a placeholder for every 0 / missing / invisible slot. total is
// always len(items) == num.
func (s *Service) buildByIDs(ctx context.Context, q Query, lang, defaultLang string) (*Result, error) {
	ordered := parseIDs(q.IDs, q.Num)

	var rows []Topic
	want := uniquePositive(ordered)
	if len(want) > 0 {
		var err error
		rows, err = s.store.VisibleByIDs(ctx, want)
		if err != nil {
			return nil, err
		}
	}

	byID := make(map[int32]Topic, len(rows))
	for _, t := range rows {
		byID[t.ID] = t
	}

	tr, err := s.translations(ctx, byID, lang, defaultLang)
	if err != nil {
		return nil, err
	}

	items := make([]Item, 0, len(ordered))
	for _, id := range ordered {
		if id <= 0 {
			items = append(items, placeholder())
			continue
		}
		t, ok := byID[id]
		if !ok {
			items = append(items, placeholder())
			continue
		}
		items = append(items, formatItem(t, lang, defaultLang, tr[id]))
	}
	return &Result{Items: items, Total: len(items)}, nil
}

// buildPopular mirrors v11 buildRecommendPopular: visible rows ordered by `by`
// DESC with id DESC tiebreak, offset start, limited to num, no placeholder
// padding. total is the actual returned count.
func (s *Service) buildPopular(ctx context.Context, q Query, lang, defaultLang string) (*Result, error) {
	rows, err := s.store.Popular(ctx, q.By, q.Start, q.Num)
	if err != nil {
		return nil, err
	}

	byID := make(map[int32]Topic, len(rows))
	for _, t := range rows {
		byID[t.ID] = t
	}
	tr, err := s.translations(ctx, byID, lang, defaultLang)
	if err != nil {
		return nil, err
	}

	items := make([]Item, 0, len(rows))
	for _, t := range rows {
		items = append(items, formatItem(t, lang, defaultLang, tr[t.ID]))
	}
	return &Result{Items: items, Total: len(items)}, nil
}

// translations loads the topic_i18n rows for the resolved topics when the
// request language differs from the default language (the default language is
// never translated and never "falls back"). It returns nil when unused.
func (s *Service) translations(ctx context.Context, byID map[int32]Topic, lang, defaultLang string) (map[int32]Translation, error) {
	if lang == defaultLang || len(byID) == 0 {
		return nil, nil
	}
	ids := make([]int32, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	return s.store.Translations(ctx, ids, lang)
}

// parseIDs turns the raw ids string into an ordered id list of exactly num
// entries, mirroring v11 buildRecommendByIds: split on commas, take at most num
// parts, cast each to a non-negative id (invalid/negative/overflow → 0), then
// pad with 0 to length num.
func parseIDs(raw string, num int) []int32 {
	out := make([]int32, 0, num)
	for _, part := range strings.Split(raw, ",") {
		if len(out) >= num {
			break
		}
		out = append(out, parseIDToken(part))
	}
	for len(out) < num {
		out = append(out, 0)
	}
	if len(out) > num {
		out = out[:num]
	}
	return out
}

// parseIDToken mirrors PHP's `(int)` cast on a comma-separated ids token:
// trim, parse the leading (optionally signed) integer prefix, and clamp to a
// non-negative int32. Anything non-numeric, negative, or overflowing becomes 0
// (the placeholder id), matching v11's max(0, (int) trim($part)).
func parseIDToken(part string) int32 {
	part = strings.TrimSpace(part)
	if part == "" {
		return 0
	}
	i := 0
	neg := false
	switch part[0] {
	case '-':
		neg = true
		i = 1
	case '+':
		i = 1
	}
	start := i
	for i < len(part) && part[i] >= '0' && part[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n, err := strconv.ParseInt(part[start:i], 10, 32)
	if err != nil || neg || n <= 0 {
		return 0
	}
	return int32(n)
}

// uniquePositive returns the deduplicated positive ids of ids, preserving
// first-seen order (v11 array_unique + array_filter(id > 0)).
func uniquePositive(ids []int32) []int32 {
	seen := make(map[int32]struct{}, len(ids))
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// formatItem projects a visible Topic into a public Item, resolving the three
// translatable fields (name/sub/blurb) with their fallback flags.
func formatItem(t Topic, lang, defaultLang string, tr Translation) Item {
	useDefault := lang == defaultLang
	name, nameFallback := pick(useDefault, t.Name, tr.Name)
	sub, subFallback := pick(useDefault, t.Sub, tr.Sub)
	blurb, blurbFallback := pick(useDefault, t.Blurb, tr.Blurb)

	var updatedAt *time.Time
	if !t.UpdatedAt.IsZero() {
		u := t.UpdatedAt
		updatedAt = &u
	}

	return Item{
		ID:            t.ID,
		Name:          name,
		NameFallback:  nameFallback,
		En:            t.En,
		Sub:           sub,
		SubFallback:   subFallback,
		Letter:        t.Letter,
		Color:         t.Color,
		Blurb:         blurb,
		BlurbFallback: blurbFallback,
		Remarks:       t.Remarks,
		Pic:           t.Pic,
		PicThumb:      t.PicThumb,
		Score:         t.Score,
		Hits:          t.Hits,
		HitsDay:       t.HitsDay,
		HitsWeek:      t.HitsWeek,
		HitsMonth:     t.HitsMonth,
		UpdatedAt:     updatedAt,
		Empty:         false,
	}
}

// pick mirrors v11 formatListItem's pick(): use the default value when the
// language is the default language or when there is no (or an empty)
// translation; otherwise use the translation. The fallback flag is true only
// when a non-default language falls back to the default-language value.
func pick(useDefault bool, defaultValue, translated string) (string, bool) {
	if useDefault || translated == "" {
		return defaultValue, !useDefault
	}
	return translated, false
}

// placeholder returns the v11 recommendPlaceholder shape: empty=true, all
// display fields cleared, updated_at null.
func placeholder() Item {
	return Item{Empty: true}
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	topics map[int32]*Topic
	names  map[string]map[int32]Translation
}

// NewMemoryStore returns an in-memory store seeded with the given topics.
func NewMemoryStore(seed ...Topic) *MemoryStore {
	m := &MemoryStore{
		topics: make(map[int32]*Topic, len(seed)),
		names:  make(map[string]map[int32]Translation),
	}
	for _, t := range seed {
		cp := t
		if cp.RecycledAt != nil {
			v := *cp.RecycledAt
			cp.RecycledAt = &v
		}
		m.topics[cp.ID] = &cp
	}
	return m
}

// SetTranslation records the topic_i18n translation for (id, lang). It is a
// test/dev helper.
func (m *MemoryStore) SetTranslation(id int32, lang string, tr Translation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.names[lang] == nil {
		m.names[lang] = make(map[int32]Translation)
	}
	m.names[lang][id] = tr
}

// VisibleByIDs implements Store.
func (m *MemoryStore) VisibleByIDs(_ context.Context, ids []int32) ([]Topic, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Topic, 0, len(ids))
	for _, id := range ids {
		t, ok := m.topics[id]
		if !ok || !t.visible() {
			continue
		}
		out = append(out, *t)
	}
	return out, nil
}

// Popular implements Store: visible topics ordered by the given by value DESC
// with id DESC tiebreak, then offset/limited.
func (m *MemoryStore) Popular(_ context.Context, by string, start, num int) ([]Topic, error) {
	m.mu.RLock()
	rows := make([]Topic, 0, len(m.topics))
	for _, t := range m.topics {
		if t.visible() {
			rows = append(rows, *t)
		}
	}
	m.mu.RUnlock()

	sort.SliceStable(rows, func(i, j int) bool {
		if cmp := compareTopics(rows[i], rows[j], by); cmp != 0 {
			return cmp > 0
		}
		return rows[i].ID > rows[j].ID
	})

	if start > len(rows) {
		start = len(rows)
	}
	end := start + num
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end], nil
}

// compareTopics returns the ordering comparison for the popular branch: >0 when
// a sorts before b (descending), 0 on a tie (id then breaks the tie).
func compareTopics(a, b Topic, by string) int {
	if by == ByHits {
		switch {
		case a.Hits > b.Hits:
			return 1
		case a.Hits < b.Hits:
			return -1
		default:
			return 0
		}
	}
	switch {
	case a.UpdatedAt.After(b.UpdatedAt):
		return 1
	case a.UpdatedAt.Before(b.UpdatedAt):
		return -1
	default:
		return 0
	}
}

// Translations implements Store.
func (m *MemoryStore) Translations(_ context.Context, ids []int32, lang string) (map[int32]Translation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.names[lang]
	out := make(map[int32]Translation, len(ids))
	for _, id := range ids {
		if src == nil {
			continue
		}
		if tr, ok := src[id]; ok {
			out[id] = tr
		}
	}
	return out, nil
}

// MemoryCache is an in-memory Cache with TTL expiry. It is intended for tests
// and local development only.
type MemoryCache struct {
	mu    sync.Mutex
	store map[string]memoryEntry
}

type memoryEntry struct {
	value    []byte
	deadline time.Time // zero = no expiry
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{store: make(map[string]memoryEntry)}
}

// Get implements Cache, expiring entries past their TTL.
func (c *MemoryCache) Get(_ context.Context, key string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.store[key]
	if !ok {
		return nil, false, nil
	}
	if !e.deadline.IsZero() && !time.Now().Before(e.deadline) {
		delete(c.store, key)
		return nil, false, nil
	}
	return e.value, true, nil
}

// Put implements Cache.
func (c *MemoryCache) Put(_ context.Context, key string, value []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := memoryEntry{value: append([]byte(nil), value...)}
	if ttl > 0 {
		e.deadline = time.Now().Add(ttl)
	}
	c.store[key] = e
	return nil
}
