// Package typeextend implements the D03 catalog effective-extend slice: the
// per-category `extend` resolution used by GET /admin/types/{id}/extend
// (V08908). It mirrors v11 TypeService::effectiveExtend / resolveExtendValue /
// extendValueList (app/common/service/TypeService.php:177,225,251) with the
// three-level fallback:
//
//   - A non-default request language that has a non-empty type_i18n[id][lang]
//     .extend returns that translation verbatim with fallback=false.
//   - Otherwise, the key set is chosen by mid (art mid=2 → the single `class`
//     key; every other mid → the six `area/lang/year/class/state/version`
//     keys) and each key resolves through the three-level fallback:
//     own extend → parent extend → options dictionary, in that order.
//
// A non-empty lang outside the 9-language supported ceiling fails with
// validation_failed; a missing type id fails with not_found. The default
// language (and the empty lang, which means "no language prefix") always reads
// the base-language `type.extend` fields and never carries a fallback flag —
// exactly like v11, which only appends `fallback` for a translated request
// (TypeService.php:211).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface so a later GORM adapter can plug the `type` /
// `type_i18n` tables and the options dictionary (`config` scope=options)
// without touching this package; tests run against an in-memory store with
// synthetic values only. No database, network or real data is involved.
//
// Out of scope for this slice (kept for later slices / cross-domain wiring):
// the HTTP envelope (401/403/404/422 mapping, the `lang` query-key boundary
// check in app/admin/controller/Type.php:64, and the `type.read` permission
// point), the GORM adapter, and the cache/Meili/page-cache invalidation. The
// default language (lang.default) is supplied by D01 and passed in as an
// argument; the 9-language ceiling is the i18n slice's SupportedLangs set.
package typeextend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("typeextend: validation_failed")
	ErrNotFound         = errors.New("typeextend: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// midArt is the art module id (v11 TypeService::ART_EXTEND_KEYS branch: mid==2).
const midArt int8 = 2

// artExtendKeys is the key set for art (mid=2) categories — the single `class`
// key (v11 ART_EXTEND_KEYS).
var artExtendKeys = []string{"class"}

// vodLikeExtendKeys is the key set for every mid other than art (v11
// VOD_LIKE_EXTEND_KEYS). v10 applied these six keys to all non-art mids
// (topic/actor/role/website/manga included) without distinction.
var vodLikeExtendKeys = []string{"area", "lang", "year", "class", "state", "version"}

// optionKeyFor maps an extend key to its options-dictionary key (v11
// ART_EXTEND_OPTION_KEY / VOD_LIKE_EXTEND_OPTION_KEY). It returns "" when the
// key has no dictionary fallback (which cannot happen for the fixed key sets,
// but keeps the mapping total and mirrors the PHP `?? null` branch).
func optionKeyFor(isArt bool, key string) string {
	if isArt {
		if key == "class" {
			return "art_class"
		}
		return ""
	}
	switch key {
	case "area":
		return "vod_area"
	case "lang":
		return "vod_lang"
	case "year":
		return "vod_year"
	case "class":
		return "vod_class"
	case "state":
		return "vod_state"
	case "version":
		return "vod_version"
	default:
		return ""
	}
}

// TypeRow is the view of a `type` row the extend slice needs: the module id
// (mid), the parent id (pid, 0 = top-level) and the raw extend JSON object.
// Extend values are the JSON-decoded `type.extend` field — a string (v10
// comma-separated legacy storage) or a list of strings.
type TypeRow struct {
	ID     int32
	Mid    int8
	Pid    int32
	Extend map[string]any
}

// Store is the persistence boundary for the effective-extend slice. A GORM
// adapter implements it in production against the `type` / `type_i18n` tables
// and the options dictionary; MemoryStore backs tests and local dev.
type Store interface {
	// Find returns the type row with the given id, or found=false.
	Find(ctx context.Context, id int32) (*TypeRow, bool, error)

	// TranslationExtend returns the type_i18n.extend JSON object for (id, lang),
	// or found=false when there is no translation row for that language or its
	// extend is null/empty. The default language is never stored in an i18n
	// table, so a call with lang == defaultLang yields found=false (the service
	// never calls it in that case).
	TranslationExtend(ctx context.Context, id int32, lang string) (extend map[string]any, found bool, err error)

	// Option returns the options-dictionary value for key (a list of strings),
	// mirroring v11 OptionsService::get. The service only queries the fixed
	// option keys (vod_*/art_class), so key is always known.
	Option(ctx context.Context, key string) ([]string, error)
}

// Service implements the D03 catalog effective-extend slice.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Result is the effectiveExtend response payload (v11 {mid, extend, fallback?}).
//
// Fallback is nil when the request carries no explicit translation language
// (empty lang or the default language) — v11 omits the fallback key entirely in
// that case. For a non-default language it is non-nil: false on a translation
// hit, true when the three-level fallback was applied.
type Result struct {
	Mid    int8
	Extend map[string]any
	// Fallback is nil for a default-language/empty request, a pointer to false
	// for a translation hit, and a pointer to true when the three-level
	// fallback was applied to a translated request.
	Fallback *bool
}

// EffectiveExtend resolves the effective extend for id in lang, mirroring v11
// TypeService::effectiveExtend(id, lang):
//
//   - a non-empty lang outside the 9-language supported ceiling fails with
//     ErrValidationFailed (validation_failed);
//   - a missing type id fails with ErrNotFound (not_found);
//   - a non-default lang with a non-empty type_i18n[id][lang].extend returns
//     that translation verbatim with fallback=false;
//   - otherwise each key (art: class; other mids: the six vod-like keys)
//     resolves own extend → parent extend → options dictionary, and the
//     fallback flag is set only for a translated request (fallback=true).
//
// defaultLang is the site's configured default language (v11 lang.default).
func (s *Service) EffectiveExtend(ctx context.Context, id int32, lang, defaultLang string) (*Result, error) {
	if lang != "" && !i18n.IsSupported(lang) {
		return nil, ErrValidationFailed
	}

	t, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	mid := t.Mid

	translatedRequest := lang != "" && lang != defaultLang
	if translatedRequest {
		tr, ok, err := s.store.TranslationExtend(ctx, id, lang)
		if err != nil {
			return nil, err
		}
		if ok && len(tr) > 0 {
			return &Result{Mid: mid, Extend: tr, Fallback: boolPtr(false)}, nil
		}
	}

	isArt := mid == midArt
	keys := vodLikeExtendKeys
	if isArt {
		keys = artExtendKeys
	}

	own := t.Extend
	var parent map[string]any
	if t.Pid != 0 {
		p, pok, err := s.store.Find(ctx, t.Pid)
		if err != nil {
			return nil, err
		}
		if pok {
			parent = p.Extend
		}
	}

	result := make(map[string]any, len(keys))
	for _, key := range keys {
		v, err := s.resolveExtendValue(ctx, isArt, key, own, parent)
		if err != nil {
			return nil, err
		}
		result[key] = v
	}

	var fb *bool
	if translatedRequest {
		fb = boolPtr(true)
	}
	return &Result{Mid: mid, Extend: result, Fallback: fb}, nil
}

// resolveExtendValue resolves one extend key through the three-level fallback
// (v11 TypeService::resolveExtendValue): the own extend value, then the parent
// extend value, then the options dictionary. Each non-empty level short-circuits.
func (s *Service) resolveExtendValue(ctx context.Context, isArt bool, key string, own, parent map[string]any) ([]string, error) {
	if v := extendValueList(own[key]); len(v) > 0 {
		return v, nil
	}
	if v := extendValueList(parent[key]); len(v) > 0 {
		return v, nil
	}

	optionKey := optionKeyFor(isArt, key)
	if optionKey == "" {
		return []string{}, nil
	}
	v, err := s.store.Option(ctx, optionKey)
	if err != nil {
		return nil, err
	}
	if v == nil {
		v = []string{}
	}
	return v, nil
}

// extendValueList normalizes one extend value the way v11 TypeService::
// extendValueList does: a comma-separated string is split on ',', every element
// is trimmed and empty elements dropped; a list of strings is trimmed and
// filtered the same way; any other shape yields an empty list. The result is
// nil when the value carries no usable element (the empty list means "not
// found" in the three-level fallback).
func extendValueList(value any) []string {
	switch v := value.(type) {
	case string:
		return splitTrim(v)
	case []string:
		out := make([]string, 0, len(v))
		for _, s := range v {
			if t := trimString(s); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if t := trimString(phpString(e)); t != "" {
				out = append(out, t)
			}
		}
		return out
	default:
		return nil
	}
}

// phpTrimChars is PHP trim()'s default character list (" \t\n\r\x00\x0B"), used
// by extendValueList's `trim((string)$v)`. It is deliberately narrower than
// strings.TrimSpace (which trims Unicode whitespace) to match v11 exactly.
const phpTrimChars = " \t\n\r\x00\x0B"

// trimString mirrors PHP trim() with its default character list.
func trimString(s string) string {
	return strings.Trim(s, phpTrimChars)
}

// splitTrim splits a v10 comma-separated string on ',' and trims/filters each
// element (v11 extendValueList's `explode(',')` + trim + drop-empty).
func splitTrim(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := trimString(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// phpString mirrors PHP's `(string)` cast for the scalar JSON values an extend
// object can carry. Strings pass through, null becomes "", bools become "1"/"",
// numbers become their decimal form, and anything else (nested arrays/objects)
// becomes "" (such values are rejected at write time; see TypeI18nValidate).
func phpString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "1"
		}
		return ""
	case int:
		return fmt.Sprintf("%d", t)
	case int64:
		return fmt.Sprintf("%d", t)
	case float64:
		return fmt.Sprintf("%v", t)
	default:
		return ""
	}
}

func boolPtr(b bool) *bool { return &b }
