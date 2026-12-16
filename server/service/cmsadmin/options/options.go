// Package options implements the D01 options dictionary slice: the read/write
// of /admin/options/{key}, whose value is a string array (v11
// OptionsService, app/common/service/OptionsService.php). It is self-contained
// — persistence is expressed through the Store interface so a later
// config-table adapter (scope='options', name=key, value=JSON string array)
// can plug in without touching this package. Tests run against the in-memory
// store with synthetic values only; no database, network or real data is
// involved.
//
// The whitelist of recognized keys and their factory defaults are copied
// verbatim from v11 OptionsService::DEFAULTS (itself sourced from v10
// application/extra/maccms.php). An unknown key is rejected before any body is
// read, mirroring v11's assertKnownKey-first ordering (404), and every
// validation failure is reported as a single validation_failed (422) machine
// code, matching v11's use of ErrorCode::ValidationFailed.
package options

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// MaxItems is the maximum number of elements an option array may hold. It
// mirrors v11 OptionsService::MAX_ITEMS (independent review P2-6): the cap
// keeps a single PUT from bloating the downstream dictionary reads.
const MaxItems = 500

// MaxItemLength is the maximum rune count of a single element. It mirrors v11
// OptionsService::MAX_ITEM_LENGTH, compared via mb_strlen in PHP (i.e. Unicode
// code points, not bytes).
const MaxItemLength = 60

// Machine codes carried by this package's errors. They are the strings an HTTP
// adapter maps 1:1 to responses (v11 ErrorCode::NotFound and
// ErrorCode::ValidationFailed).
const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

// Sentinel errors. Detail (key) is wrapped via fmt.Errorf with %w so callers
// can use errors.Is.
var (
	// ErrUnknownKey is returned by Get/Update for a key outside the
	// recognized whitelist. It maps to 404 not_found.
	ErrUnknownKey = errors.New("options: unknown key")
	// ErrValidationFailed is returned by Update when the submitted array
	// violates any rule (non-array, too many items, empty/too-long element,
	// disallowed format character, or duplicate element). It maps to 422
	// validation_failed.
	ErrValidationFailed = errors.New("options: validation failed")
)

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnknownKey):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// defaults maps each recognized option key to its factory default values. The
// order is preserved (v11 keeps the original comma-string split order). This
// map is read-only: callers receive copies, never the backing slice.
var defaults = map[string][]string{
	"vod_area":    {"大陆", "香港", "台湾", "美国", "韩国", "日本", "泰国", "新加坡", "马来西亚", "印度", "英国", "法国", "加拿大", "西班牙", "俄罗斯", "其它"},
	"vod_lang":    {"国语", "英语", "粤语", "闽南语", "韩语", "日语", "法语", "德语", "其它"},
	"vod_year":    {"2021", "2020", "2019", "2018", "2017", "2016", "2015", "2014", "2013", "2012", "2011", "2010", "2009", "2008", "2007", "2006", "2005", "2004", "2003", "2002", "2001", "2000"},
	"vod_class":   {"爱情", "动作", "喜剧", "战争", "科幻", "剧情", "武侠", "冒险", "枪战", "恐怖", "微电影", "其它"},
	"vod_state":   {"正片", "预告片", "花絮"},
	"vod_version": {"高清版", "剧场版", "抢先版", "OVA", "TV", "影院版"},
	"art_class":   {"段子手", "私房话", "八卦精", "爱生活", "汽车迷", "科技咖", "美食家", "辣妈帮"},
	"actor_area":  {"大陆", "香港", "台湾", "美国", "韩国", "日本", "泰国", "新加坡", "马来西亚", "印度", "英国", "法国", "加拿大", "西班牙", "俄罗斯", "其它"},
	"vod_weekday": {"一", "二", "三", "四", "五", "六", "日"},
}

// IsKnownKey reports whether key is a recognized option key. It is the
// authoritative whitelist check the HTTP adapter performs before binding the
// body, so an unknown key yields 404 even when the request body is malformed
// (matching v11's assertKnownKey-first ordering).
func IsKnownKey(key string) bool {
	_, ok := defaults[key]
	return ok
}

// defaultValues returns a defensive copy of the factory defaults for a known
// key, or nil when the key is unknown.
func defaultValues(key string) []string {
	return cloneStrings(defaults[key])
}

// Store is the persistence boundary for option values. A config-table adapter
// (scope='options', name=key, value=JSON-encoded string array) implements it in
// production; MemoryStore backs tests and local dev.
type Store interface {
	// Load returns the stored values for key, or nil when no row exists (so
	// the service can fall back to factory defaults).
	Load(ctx context.Context, key string) ([]string, error)
	// Save atomically replaces the stored values for key (upsert semantics:
	// replaying the same write yields the same stored value).
	Save(ctx context.Context, key string, values []string) error
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real configuration.
type MemoryStore struct {
	mu     sync.RWMutex
	values map[string][]string
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{values: make(map[string][]string)}
}

// Load implements Store.
func (m *MemoryStore) Load(_ context.Context, key string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.values[key]
	if !ok {
		return nil, nil
	}
	return cloneStrings(v), nil
}

// Save implements Store.
func (m *MemoryStore) Save(_ context.Context, key string, values []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = cloneStrings(values)
	return nil
}

// Service implements the D01 options dictionary slice: whitelist, validation
// and read/write of a string-array option.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Get returns the stored values for key, falling back to the factory defaults
// when no row has been written yet. Unknown keys return ErrUnknownKey.
func (s *Service) Get(ctx context.Context, key string) ([]string, error) {
	if !IsKnownKey(key) {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKey, key)
	}
	stored, err := s.store.Load(ctx, key)
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return defaultValues(key), nil
	}
	return cloneStrings(stored), nil
}

// Update validates and replaces the stored values for key. Every element is
// trimmed of the ASCII whitespace set v11's trim() uses; the normalized (trimmed,
// de-duplicated-checked) slice is what gets persisted. Unknown keys return
// ErrUnknownKey; any rule violation returns ErrValidationFailed without
// touching the store. The returned slice is the normalized persisted value.
func (s *Service) Update(ctx context.Context, key string, values []string) ([]string, error) {
	if !IsKnownKey(key) {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKey, key)
	}
	normalized, err := normalizeValues(values)
	if err != nil {
		return nil, err
	}
	if err := s.store.Save(ctx, key, normalized); err != nil {
		return nil, err
	}
	return cloneStrings(normalized), nil
}

// normalizeValues validates and canonicalizes a submitted option array. The
// rules mirror v11 OptionsService::update():
//
//   - values must be an array (nil, i.e. a JSON null, is rejected);
//   - at most MaxItems elements;
//   - each element is a string trimmed with the ASCII whitespace set PHP's
//     trim() removes (space, tab, LF, CR, NUL, vertical tab);
//   - a trimmed element must be non-empty and at most MaxItemLength runes;
//   - a trimmed element must not contain a disallowed format/control character
//     (FormatCharGuard::hasDisallowedChar);
//   - duplicates (after trimming) are rejected, not silently de-duplicated.
func normalizeValues(values []string) ([]string, error) {
	if values == nil {
		return nil, fmt.Errorf("%w: expected an array", ErrValidationFailed)
	}
	if len(values) > MaxItems {
		return nil, fmt.Errorf("%w: %d elements exceeds max %d", ErrValidationFailed, len(values), MaxItems)
	}
	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		trimmed := strings.Trim(v, " \t\n\r\x00\x0B")
		if trimmed == "" || utf8.RuneCountInString(trimmed) > MaxItemLength {
			return nil, fmt.Errorf("%w: element is empty or longer than %d characters", ErrValidationFailed, MaxItemLength)
		}
		if hasDisallowedChar(trimmed) {
			return nil, fmt.Errorf("%w: element contains a disallowed format or control character", ErrValidationFailed)
		}
		if _, dup := seen[trimmed]; dup {
			return nil, fmt.Errorf("%w: duplicate element %q", ErrValidationFailed, trimmed)
		}
		seen[trimmed] = struct{}{}
		normalized = append(normalized, trimmed)
	}
	return normalized, nil
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (0x00-0x1F) and DEL (0x7F), Unicode line/paragraph separators
// U+2028/U+2029, and the Unicode Cf (Format) category — except the three
// explicitly allowed code points U+200C (ZWNJ), U+200D (ZWJ) and U+00AD (soft
// hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == '\u2028' || r == '\u2029' {
			return true
		}
		if unicode.Is(unicode.Cf, r) {
			switch r {
			case '\u200C', '\u200D', '\u00AD':
				// explicitly allowed format chars
			default:
				return true
			}
		}
	}
	return false
}

// cloneStrings returns a defensive copy of s so stored data is never shared
// with callers. nil in, nil out (so the absent-row signal survives round-trips).
func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s))
	copy(out, s)
	return out
}
