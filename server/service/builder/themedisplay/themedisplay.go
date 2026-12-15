// Package themedisplay implements the D06 builder slice for the theme
// presentation-layer config: the theme_display_config singleton row (id=1) and
// its GetPublic / Update operations. It mirrors v11
// app/common/service/ThemeDisplayConfigService.php.
//
// Scope of this slice: the 34-group config model (25 whole-group JSON columns +
// 8 scalar-wrapped columns + the bare `lazy` column), the default-value merge
// ("defaults ⊕ stored values"), the partial Update whose first write is an
// atomic INSERT ... ON DUPLICATE KEY UPDATE on the fixed primary key id=1 (so
// two concurrent "first PUT" requests cannot collide on a duplicate key, and a
// single-row point operation takes no InnoDB gap locks the way a multi-row
// range scan would), and the Valkey cache with a 300s TTL plus the bumpSeq
// request-scoped memo.
//
// Out of scope (integrator / later slices): the full per-group field validation
// command set (v11 validateGroup), the ThemeDisplayAnnexRefService attachment
// reconcile, the legacy asset-path normalisation, the admin route
// (PUT /admin/config-display/theme), the public route (GET /api/theme-display)
// and the Valkey / GORM adapters wired to the global client / DB. The Store and
// Cache ports are injected so those adapters (see store.go for the GORM
// adapter) can be wired without touching this package.
package themedisplay

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Cache / domain constants mirroring v11 ThemeDisplayConfigService.
const (
	// CacheDomain is the whole-domain invalidation domain (CacheKey
	// 'theme_display').
	CacheDomain = "theme_display"
	// CacheTTL is the data-key TTL (v11 CACHE_TTL = 300 seconds).
	CacheTTL = 300 * time.Second
	// RowID is the fixed primary key of the singleton row (v11 ROW_ID = 1).
	RowID = uint64(1)
	// cacheKey is the data-key suffix (v11 make('theme_display', '_', 'row')).
	cacheKey = "row"
)

// LazyColumn is the one group whose public value is a plain scalar (a string)
// instead of a wrapped object — v11 LAZY_COLUMN = 'lazy'.
const LazyColumn = "lazy"

// Groups is the 34 public group keys in v11 order (the v10 theme.* root keys;
// cover_ratio and the three after it were added by issue #788, live by
// issue #1011). GetPublic returns exactly these keys.
var Groups = []string{
	"logo", "lazy", "head", "foot", "contact", "site_card", "app_dl",
	"type", "vod", "hotvod", "manga", "art", "topic", "actor", "rank",
	"links", "banner", "play", "show", "playlink", "nav", "allmenu",
	"bnav", "list_cover", "color", "gbook", "user", "seos", "ads",
	"cover_ratio", "badge", "ad_slots", "homemenu", "live",
}

// JSONColumns maps a whole-group JSON group to its physical column name
// (v11 JSON_COLUMNS): the group's entire value is stored as one JSON column.
var JSONColumns = map[string]string{
	"logo":        "logo_json",
	"site_card":   "site_card_json",
	"app_dl":      "app_dl_json",
	"type":        "home_types_json",
	"hotvod":      "hotvod_json",
	"manga":       "manga_json",
	"art":         "art_json",
	"topic":       "topic_json",
	"actor":       "actor_json",
	"rank":        "rank_json",
	"links":       "links_json",
	"banner":      "banner_json",
	"play":        "theme_play_json",
	"nav":         "nav_json",
	"allmenu":     "allmenu_json",
	"bnav":        "bnav_json",
	"list_cover":  "list_cover_json",
	"color":       "color_json",
	"seos":        "seos_json",
	"ads":         "ads_json",
	"cover_ratio": "cover_ratio_json",
	"badge":       "badge_json",
	"ad_slots":    "ad_slots_json",
	"homemenu":    "homemenu_json",
	"live":        "live_json",
}

// ScalarWrappers maps a scalar group to [column, innerKey]: the group's public
// value is an object with a single key innerKey, and its physical column holds
// just the inner scalar (v11 SCALAR_WRAPPERS).
var ScalarWrappers = map[string][2]string{
	"head":     {"head_text", "text"},
	"foot":     {"foot_text", "text"},
	"contact":  {"contact_url", "url"},
	"vod":      {"vod_hnum", "hnum"},
	"show":     {"show_filter", "filter"},
	"playlink": {"playlink_btn", "btn"},
	"gbook":    {"gbook_title", "title"},
	"user":     {"user_title", "title"},
}

// scalarColumnTypes classifies each scalar column for structural validation:
// "string", "int" or "bool".
var scalarColumnTypes = map[string]string{
	"head_text":    "string",
	"foot_text":    "string",
	"contact_url":  "string",
	"vod_hnum":     "int",
	"show_filter":  "string",
	"playlink_btn": "bool",
	"gbook_title":  "string",
	"user_title":   "string",
}

// groupSet is the O(1) membership set of the 34 valid group names.
var groupSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(Groups))
	for _, g := range Groups {
		m[g] = struct{}{}
	}
	return m
}()

// Machine code carried by this package's validation error.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed is the validation error: an unknown group name or a value
// whose shape does not match the group's storage contract (JSON object/array,
// wrapped scalar object, or a plain string for lazy).
var ErrValidationFailed = errors.New("themedisplay: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// Row is the persisted theme_display_config row keyed by physical column name.
// An absent key means "never written" (column NULL). JSON columns hold
// json.RawMessage, scalar columns hold string/int/bool, lazy holds string, and
// the id / created_at / updated_at bookkeeping columns hold their native types.
type Row map[string]any

// Repository is the persistence boundary. A GORM adapter implements it in
// production (see store.go); MemoryStore backs tests.
type Repository interface {
	// GetRow returns the singleton row (id=RowID). When the row has never been
	// written it returns a nil/empty Row with a nil error.
	GetRow(ctx context.Context) (Row, error)
	// Upsert atomically writes the given columns onto the singleton row
	// (id=RowID) using INSERT ... ON DUPLICATE KEY UPDATE: insert the row if it
	// does not exist, update the listed columns if it does. Concurrent first
	// writes must all succeed (no duplicate-key error) and leave exactly one
	// row.
	Upsert(ctx context.Context, row Row) error
}

// Cache is the Valkey boundary. The sequence counter (BumpSeq / BumpDomain)
// must be shared across requests/nodes so that an update invalidates every
// reader's request memo and cached payload.
type Cache interface {
	// BumpSeq returns the current sequence number for domain.
	BumpSeq(ctx context.Context, domain string) (int64, error)
	// BumpDomain invalidates domain: it increments the domain's sequence and
	// drops its cached payload so the next read re-populates.
	BumpDomain(ctx context.Context, domain string) error
	// Get returns the cached payload for key in domain (ok=false on a miss).
	Get(ctx context.Context, domain, key string) ([]byte, bool, error)
	// Set caches payload for key in domain for ttl.
	Set(ctx context.Context, domain, key string, payload []byte, ttl time.Duration) error
}

// memoEntry is the request-scoped memo: [seq, 34-group config].
type memoEntry struct {
	seq int64
	val map[string]any
}

// Service implements GetPublic / Update. It is request-scoped: the memo
// (mirroring v11's per-request $memo) lives on the Service, so the wiring layer
// must construct one Service per request and must not share a Service across
// concurrent requests.
type Service struct {
	store Repository
	cache Cache
	memo  *memoEntry
}

// New returns a Service backed by the given store and cache. A nil store fails
// every read/write; a nil cache fails every operation that needs the sequence
// or payload (the cache is not optional for the invalidation contract).
func New(store Repository, cache Cache) *Service {
	return &Service{store: store, cache: cache}
}

// GetPublic returns the 34-group config. It is 100% public (v10 get_mctheme
// publishes the whole theme.* tree), so it is identical to get().
func (s *Service) GetPublic(ctx context.Context) (map[string]any, error) {
	return s.get(ctx)
}

// get implements the v11 get(): read the domain sequence, return the request
// memo when the sequence is unchanged, otherwise read the cached payload (or
// build from the row and cache it for CacheTTL), then memo the result.
func (s *Service) get(ctx context.Context) (map[string]any, error) {
	seq, err := s.cache.BumpSeq(ctx, CacheDomain)
	if err != nil {
		return nil, err
	}
	if s.memo != nil && s.memo.seq == seq {
		return s.memo.val, nil
	}

	var result map[string]any
	payload, ok, err := s.cache.Get(ctx, CacheDomain, cacheKey)
	if err != nil {
		return nil, err
	}
	if ok {
		var cached map[string]any
		if err := json.Unmarshal(payload, &cached); err != nil {
			return nil, err
		}
		result = reconcile(cached)
	} else {
		row, err := s.store.GetRow(ctx)
		if err != nil {
			return nil, err
		}
		result = buildFromRow(row)
		// Best-effort cache write: the value is already correct from the store.
		if data, err := json.Marshal(result); err == nil {
			_ = s.cache.Set(ctx, CacheDomain, cacheKey, data, CacheTTL)
		}
	}

	s.memo = &memoEntry{seq: seq, val: result}
	return result, nil
}

// Update writes only the groups present in patch (v11 update()'s partial-update
// semantics): absent groups keep their stored value or default. It bumps the
// cache domain and returns the full 34-group config (same shape as GetPublic),
// mirroring v11 update()'s return value.
func (s *Service) Update(ctx context.Context, patch map[string]any) (map[string]any, error) {
	normalized := make(map[string]any, len(patch))
	var current map[string]any
	for group, value := range patch {
		if _, ok := groupSet[group]; !ok {
			return nil, ErrValidationFailed
		}
		// issue #788 / #2176: play.chatroom / list_cover.live_default / ads.hero
		// are later-added keys; a partial group patch that omits them must keep
		// the current value instead of wiping it back to the default.
		if (group == "play" || group == "list_cover" || group == "ads") && isObject(value) {
			if current == nil {
				var err error
				current, err = s.get(ctx)
				if err != nil {
					return nil, err
				}
			}
			value = withPreservedKeys(group, value, current[group])
		}
		if err := validateGroup(group, value); err != nil {
			return nil, err
		}
		normalized[group] = value
	}

	if len(normalized) == 0 {
		return s.get(ctx)
	}

	now := time.Now()
	row := Row{
		"id":         RowID,
		"created_at": now,
		"updated_at": now,
	}
	for group, value := range normalized {
		switch {
		case JSONColumns[group] != "":
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			row[JSONColumns[group]] = json.RawMessage(raw)
		case ScalarWrappers[group][0] != "":
			w := ScalarWrappers[group]
			inner := value.(map[string]any)[w[1]]
			row[w[0]] = scalarColumnStored(w[0], inner)
		default:
			// group == LazyColumn
			row[LazyColumn] = value
		}
	}

	if err := s.store.Upsert(ctx, row); err != nil {
		return nil, err
	}
	if err := s.cache.BumpDomain(ctx, CacheDomain); err != nil {
		return nil, err
	}
	// bumpDomain advanced the domain sequence; the next get() re-reads instead
	// of returning the pre-update memo (issue #1808).
	return s.get(ctx)
}

// validateGroup checks the minimal structural contract for one group's patch
// value. The full per-group field validation command set (v11 validateGroup)
// is out of scope for this slice.
func validateGroup(group string, value any) error {
	if JSONColumns[group] != "" {
		switch value.(type) {
		case map[string]any, []any:
			return nil
		default:
			return ErrValidationFailed
		}
	}
	if w := ScalarWrappers[group]; w[0] != "" {
		m, ok := value.(map[string]any)
		if !ok {
			return ErrValidationFailed
		}
		inner, ok := m[w[1]]
		if !ok || !scalarColumnValid(w[0], inner) {
			return ErrValidationFailed
		}
		return nil
	}
	if group == LazyColumn {
		if _, ok := value.(string); !ok {
			return ErrValidationFailed
		}
		return nil
	}
	return ErrValidationFailed
}

// scalarColumnValid reports whether inner is a valid value for the given scalar
// column.
func scalarColumnValid(column string, inner any) bool {
	switch scalarColumnTypes[column] {
	case "int":
		switch inner.(type) {
		case float64, int, int64, json.Number:
			return true
		}
		return false
	case "bool":
		_, ok := inner.(bool)
		return ok
	default:
		_, ok := inner.(string)
		return ok
	}
}

// scalarColumnStored converts a wrapped inner value to the column's storage
// type (int for vod_hnum, bool for playlink_btn, string otherwise).
func scalarColumnStored(column string, inner any) any {
	switch scalarColumnTypes[column] {
	case "int":
		return int(asFloat(inner))
	case "bool":
		if b, ok := inner.(bool); ok {
			return b
		}
		return false
	default:
		if s, ok := inner.(string); ok {
			return s
		}
		return ""
	}
}

// scalarPublicValue converts a stored scalar column value to its public form:
// numbers become float64 (uniform with JSON-decoded values), playlink_btn
// becomes bool.
func scalarPublicValue(column string, v any) any {
	switch scalarColumnTypes[column] {
	case "int":
		return asFloat(v)
	case "bool":
		if b, ok := v.(bool); ok {
			return b
		}
		return false
	default:
		if s, ok := v.(string); ok {
			return s
		}
		return ""
	}
}

// asFloat converts a numeric stored value to float64.
func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

// withPreservedKeys re-fills the later-added keys a partial group patch may
// omit (v11 withPreservedKeys): play.chatroom and list_cover.live_default use
// the current merged value. ads.hero is re-filled from the current merged value
// too; the v11 raw-row distinction (storedAdsHero, so an old client that never
// stored hero does not persist the default hero shape) is deferred to the full
// validation slice.
func withPreservedKeys(group string, value, current any) any {
	m, ok := value.(map[string]any)
	if !ok {
		return value
	}
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	cur, _ := current.(map[string]any)

	switch group {
	case "play":
		if _, ok := out["chatroom"]; !ok {
			out["chatroom"] = true
			if c, ok := cur["chatroom"].(bool); ok {
				out["chatroom"] = c
			}
		}
	case "list_cover":
		if _, ok := out["live_default"]; !ok {
			if _, hasLive := out["live"]; !hasLive {
				out["live_default"] = "v"
				if c, ok := cur["live_default"].(string); ok {
					out["live_default"] = c
				}
			}
		}
	case "ads":
		if _, ok := out["hero"]; !ok {
			if h, ok := cur["hero"].(map[string]any); ok {
				out["hero"] = h
			}
		}
	}
	return out
}

// reconcile merges a cached payload with the current defaults, dropping any key
// outside Groups and filling missing groups with defaults (v11 reconcile).
func reconcile(cached map[string]any) map[string]any {
	result := defaults()
	for _, group := range Groups {
		if v, ok := cached[group]; ok {
			result[group] = v
		}
	}
	return result
}

// buildFromRow merges defaults with the stored group values (v11 buildFromRow).
func buildFromRow(row Row) map[string]any {
	result := defaults()
	for group, v := range storedGroups(row) {
		result[group] = v
	}
	return result
}

// storedGroups returns the group values that have actually been written (absent
// / NULL columns are treated as "never written" and omitted), keyed by group
// name.
func storedGroups(row Row) map[string]any {
	result := make(map[string]any)
	if row == nil {
		return result
	}

	for group, column := range JSONColumns {
		raw, ok := row[column]
		if !ok || raw == nil {
			continue
		}
		b, ok := raw.(json.RawMessage)
		if !ok {
			continue
		}
		var decoded any
		if err := json.Unmarshal(b, &decoded); err != nil {
			continue
		}
		if decoded != nil {
			result[group] = decoded
		}
	}

	for group, w := range ScalarWrappers {
		column, innerKey := w[0], w[1]
		v, ok := row[column]
		if !ok || v == nil {
			continue
		}
		result[group] = map[string]any{innerKey: scalarPublicValue(column, v)}
	}

	if v, ok := row[LazyColumn]; ok && v != nil {
		if s, ok := v.(string); ok {
			result[LazyColumn] = s
		}
	}

	return result
}

// seoPages mirrors v11 SEO_PAGE_KEYS.
var seoPages = []string{"index", "detail", "play", "down", "arti", "artd", "topic", "topicd", "website"}

// playNotice mirrors v11 ThemeDisplayConfigService::defaults()['play']['notice']
// (v10 mctheme.php:203-205; LF line endings, issue #521).
const playNotice = "<li><span class='mytip'>提醒</span>不要轻易相信视频中的广告，谨防上当受骗!</li>\n" +
	"<li>如果无法播放请重新刷新页面，或者切换线路。</li>\n" +
	"<li>视频载入速度跟网速有关，请耐心等待几秒钟。</li>"

// num wraps an int as a float64 so the public config's numbers are uniformly
// float64 (matching encoding/json's decode of map[string]any), regardless of
// whether the value came from defaults or a stored JSON column.
func num(v int) float64 { return float64(v) }

// defaults returns the 34 group default values (v11 defaults()).
func defaults() map[string]any {
	seos := make(map[string]any, len(seoPages)*3)
	for _, page := range seoPages {
		seos[page+"_name"] = ""
		seos[page+"_key"] = ""
		seos[page+"_des"] = ""
	}

	return map[string]any{
		"logo": map[string]any{
			"bpic": "", "wpic": "", "foot_bpic": "", "foot_wpic": "", "icon": "", "webapp": "",
		},
		"lazy":    "",
		"head":    map[string]any{"text": ""},
		"foot":    map[string]any{"text": ""},
		"contact": map[string]any{"url": ""},
		"site_card": map[string]any{
			"apk_android_url": "", "apk_ios_url": "",
		},
		"app_dl": map[string]any{
			"applogo_light": "", "applogo_dark": "", "applogo": "", "title": "", "subtitle": "", "btn": "",
		},
		"type":   map[string]any{"hom": []any{}},
		"vod":    map[string]any{"hnum": num(6)},
		"hotvod": map[string]any{"btn": true, "title": "热门推荐", "tabs": []any{}},
		"manga":  map[string]any{"hbtn": true, "htitle": "漫画", "hnum": num(6)},
		"art":    map[string]any{"hbtn": true, "htitle": "小说", "hnum": num(6)},
		"topic":  map[string]any{"hbtn": true, "cells": []any{}},
		"actor":  map[string]any{"hbtn": true, "id": "", "htitle": "荧幕热星"},
		"rank": map[string]any{
			"hbtn": true, "hby": "all", "hid": "", "htitle": "排行模块",
			"btn": true, "title": "排行榜", "num": num(6), "id": "",
		},
		"links": map[string]any{"btn": true, "title": "友情链接", "num": num(30)},
		"banner": map[string]any{
			"btn": true, "ms": "small", "style_pc": "2", "style_h5": "2", "smbg": true, "bgstyle": "",
		},
		"play": map[string]any{
			"chatroom": true,
			"height":   "56.25",
			"notice":   playNotice,
		},
		"show":     map[string]any{"filter": "a|b|c|d|e"},
		"playlink": map[string]any{"btn": false},
		"nav": map[string]any{
			"id": "",
			"customs": []any{
				map[string]any{"enabled": false, "name": "", "link": ""},
				map[string]any{"enabled": false, "name": "", "link": ""},
				map[string]any{"enabled": false, "name": "", "link": ""},
				map[string]any{"enabled": false, "name": "", "link": ""},
			},
		},
		"allmenu":    []any{},
		"bnav":       []any{},
		"list_cover": map[string]any{"manga": "h", "art": "h", "vod": []any{}, "live_default": "v"},
		"color":      map[string]any{"select": "0", "sbtn": true, "ms": "white", "mbtn": true},
		"gbook":      map[string]any{"title": "留言"},
		"user":       map[string]any{"title": "会员"},
		"seos":       seos,
		"ads": map[string]any{
			"btn":    num(0),
			"all":    map[string]any{"btn": false, "content": ""},
			"double": map[string]any{"btn": false, "w": "52px", "h": "52px", "content": ""},
			"hero":   map[string]any{"btn": false, "w": "160px", "h": "160px", "content": ""},
			"vod_w":  map[string]any{"btn": false, "content": ""},
			"vod_r":  map[string]any{"btn": false, "content": ""},
			"play":   map[string]any{"btn": false, "tbtn": false, "title": "", "link": "", "pic": ""},
			"search_v": map[string]any{
				"btn": false, "tbtn": false, "title": "", "sub": "", "link": "", "pic": "",
			},
			"art_w":   map[string]any{"btn": false, "content": ""},
			"art_r":   map[string]any{"btn": false, "content": ""},
			"artlist": map[string]any{"btn": false, "tbtn": false, "title": "", "link": "", "pic": ""},
		},
		"cover_ratio": map[string]any{"h_w": num(69), "h_h": num(40), "v_w": num(20), "v_h": num(29)},
		"badge":       map[string]any{"serial_btn": true, "cover_sub_btn": true},
		"ad_slots": map[string]any{
			"banner1":       map[string]any{"ad_type_id": num(1), "ad_data": []any{}},
			"banner_swiper": map[string]any{"ad_type_id": num(4), "ad_data": []any{}},
			"icon1":         map[string]any{"ad_type_id": num(2), "ad_data": []any{}},
			"bottom":        map[string]any{"ad_type_id": num(3), "ad_data": []any{}},
			"sitejs":        map[string]any{"ad_type_id": nil, "ad_data": []any{}},
		},
		"homemenu": []any{},
		"live":     map[string]any{"hbtn": true, "htitle": "", "hnum": num(6)},
	}
}
