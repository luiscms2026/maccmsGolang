// Package i18n implements the D03 catalog multi-language fallback and
// read/write slice shared by the seven translated entities
// (type/art/manga/actor/role/topic/website): the *_i18n table model with its
// (entity_id, lang) composite primary key, the resolution rule "default
// language reads the main table, a non-default language reads the i18n table, a
// missing translation falls back to the default language with
// name_fallback=true", the translatedLangs computation that drives hreflang
// alternates, the un-enabled-language 404 guard (never a silent fallback), and
// the admin edit read/write that iterates the full 9-language set rather than
// the front-site enabled set.
//
// It mirrors v11 TypeService::detail / upsertI18nFields / translatedLangs /
// formatPublic (app/common/service/TypeService.php:311,765,1030,1444),
// ContentI18nRepository::normalize / write (app/common/service/content/
// ContentI18nRepository.php) and config/lang.php's allow_lang_list (9
// languages). Semantics are read-only of the v11 reference; nothing here
// recovers any v10 behavior.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface so a later GORM adapter can plug the seven
// *_i18n tables (and the main tables for the default-language name) without
// touching this package; tests run against the in-memory store with synthetic
// values only. No database, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / GORM adapter): the
// concrete per-entity translatable columns beyond `name` (seo_key/seo_des/
// seo_title for type and topic, sub/blurb/remarks/content for art/manga/actor/
// role, alias for actor, …), the cache-key bumpDomain invalidation that v11
// fires after a successful write, and the HTTP route mapping of the 404 for an
// un-enabled language prefix.
package i18n

import (
	"errors"
	"sort"
	"time"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to a 422 / 404 response.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrValidationFailed maps to v11 validation_failed (422): a language is
	// outside the 9-language supported set, a write targets the default
	// language (whose content is the main-table fields, never an i18n row), or
	// the entity kind is not one of the seven translated entities.
	ErrValidationFailed = errors.New("i18n: validation_failed")
	// ErrNotFound maps to v11 not_found (404): the entity does not exist, or
	// the request language is not among the site's enabled languages (an
	// un-enabled language prefix must 404, never silently fall back).
	ErrNotFound = errors.New("i18n: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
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

// LangDefault is the factory default language tag (v11 config/lang.php
// default_lang). The default language's content is the main-table fields; it
// is never stored in an *_i18n table.
const LangDefault = "zh-Hans"

// supportedLangs is the system-wide 9-language ceiling (v11 config/lang.php
// allow_lang_list). Admin edit read/write iterates this full set regardless of
// which languages are currently enabled on the front site (lang.enabled),
// which is the "后台不受前台已启用语言集合影响" rule.
var supportedLangs = [...]string{
	"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt",
}

// SupportedLangs returns the 9-language full set as a fresh slice (so callers
// cannot mutate the package state).
func SupportedLangs() []string {
	return append([]string(nil), supportedLangs[:]...)
}

// IsSupported reports whether lang is one of the 9 supported languages — the
// ceiling against which admin writes are validated (v11 adminSupportedLangs /
// Config::get('lang.allow_lang_list')).
func IsSupported(lang string) bool {
	for _, l := range supportedLangs {
		if l == lang {
			return true
		}
	}
	return false
}

// Enabled reports whether a request language is servable. An empty lang means
// "no language prefix" (the default language) and is always servable, as is the
// default language code itself (the default language is always published); any
// other lang is servable only when it is among the site's enabled languages.
// An un-servable language must map to a 404 — never a silent fallback to the
// default language (v11 config/lang.php "未启用的语言前缀返回 404，不做静默
// 回退", because a silent fallback would manufacture unbounded duplicate-content
// URLs).
func Enabled(lang, defaultLang string, enabled []string) bool {
	if lang == "" || lang == defaultLang {
		return true
	}
	for _, l := range enabled {
		if l == lang {
			return true
		}
	}
	return false
}

// PickName resolves the display name for a request language, mirroring v11
// formatPublic's $pick (TypeService.php:1444):
//
//   - lang == defaultLang: the main-table name is used and the fallback flag is
//     always false (the default language never "falls back").
//   - lang != defaultLang with a present, non-empty translated name: the
//     translated name is used with fallback=false.
//   - lang != defaultLang with no (or an empty) translation: the default-
//     language name is returned with fallback=true (name_fallback).
//
// It is a pure function: translated may be the empty string to mean "no
// translation".
func PickName(lang, defaultLang, baseName, translated string) (name string, fallback bool) {
	if lang == defaultLang {
		return baseName, false
	}
	if translated == "" {
		return baseName, true
	}
	return translated, false
}

// TranslatedLangs returns the languages whose non-empty name translation
// exists for an entity, always with the default language first (v11
// TypeService::translatedLangs). It is the set of hreflang candidates before
// the enabled-language filter. names maps a non-default language to its
// translation name; empty names are treated as absent, and the default language
// itself is not read from names (its content is the main-table fields and is
// always "present"). The non-default languages are returned in ascending order
// for determinism (v11 preserves the query row order, which has no functional
// effect on hreflang alternates).
func TranslatedLangs(defaultLang string, names map[string]string) []string {
	langs := []string{defaultLang}

	keys := make([]string, 0, len(names))
	for lang, name := range names {
		if lang != defaultLang && name != "" {
			keys = append(keys, lang)
		}
	}
	sort.Strings(keys)

	return append(langs, keys...)
}

// HreflangLangs filters translated languages to the enabled set — the hreflang
// alternates to emit. translated is the output of TranslatedLangs (the default
// language first); the default language is always published, so it is kept even
// if it is absent from enabled. Un-enabled languages are never published, so a
// single-language site emits only the default language even when translations
// for other languages exist (单语不发布未启用语言链接).
func HreflangLangs(translated, enabled []string) []string {
	if len(translated) == 0 {
		return nil
	}
	enabledSet := make(map[string]bool, len(enabled))
	for _, l := range enabled {
		enabledSet[l] = true
	}

	out := []string{translated[0]}
	for _, l := range translated[1:] {
		if enabledSet[l] {
			out = append(out, l)
		}
	}
	return out
}

// Kind identifies one of the seven translated entities. It names the *_i18n
// table (Table) and its composite-primary-key foreign-key column (FKColumn),
// matching the v11 migrations: type_i18n (type_id, lang), art_i18n (art_id,
// lang), manga_i18n (manga_id, lang), actor_i18n (actor_id, lang), role_i18n
// (role_id, lang), topic_i18n (topic_id, lang), website_i18n (website_id,
// lang).
type Kind string

const (
	KindType    Kind = "type"
	KindArt     Kind = "art"
	KindManga   Kind = "manga"
	KindActor   Kind = "actor"
	KindRole    Kind = "role"
	KindTopic   Kind = "topic"
	KindWebsite Kind = "website"
)

// AllKinds lists the seven kinds in table-definition order.
func AllKinds() []Kind {
	return []Kind{KindType, KindArt, KindManga, KindActor, KindRole, KindTopic, KindWebsite}
}

// Table returns the *_i18n table name for the kind (type -> "type_i18n", …).
func (k Kind) Table() string { return string(k) + "_i18n" }

// FKColumn returns the composite-primary-key foreign-key column for the kind
// (type -> "type_id", …). Together with `lang` it forms the (entity_id, lang)
// primary key of the *_i18n table.
func (k Kind) FKColumn() string { return string(k) + "_id" }

// Valid reports whether the kind is one of the seven supported kinds.
func (k Kind) Valid() bool {
	switch k {
	case KindType, KindArt, KindManga, KindActor, KindRole, KindTopic, KindWebsite:
		return true
	default:
		return false
	}
}

// Translation is one *_i18n row. All seven tables share the composite primary
// key (entity_id, lang) plus the metadata columns status / source / updated_at;
// they differ only in the translatable text columns. This slice is
// entity-agnostic about those columns except Name, which every kind shares and
// is the only column the fallback / hreflang logic reads; the GORM adapter maps
// the per-kind extra columns (seo_* for type/topic, sub/blurb/remarks/content
// for art/manga/actor/role, alias for actor, …).
type Translation struct {
	EntityID int32
	Lang     string
	Name     string
	// Status is 0=机器翻译未校对 (machine-translated, unverified) or
	// 1=人工已校对 (manually verified); admin writes set 1.
	Status int8
	// Source is manual or mt.
	Source string
	// UpdatedAt is the row write time. v11 ContentI18nRepository::write sets
	// `updated_at` to the passed `$now` on every upsert; the GORM adapter owns
	// the same column.
	UpdatedAt time.Time
}

// Name is a resolved display name: the chosen text plus whether it fell back to
// the default language (name_fallback).
type Name struct {
	Value    string
	Fallback bool
}
