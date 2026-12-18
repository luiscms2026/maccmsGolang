// Package contentseo implements the D14 内容 SEO 读/生成 slice
// (v11 app/common/service/ai/SeoAiService.php), the service behind
//
//	GET  /admin/ai/content/{mid}/{id}/seo   (read, permission ai_suggestion.read)
//	POST /admin/ai/content/{mid}/{id}/seo   (generate, permission ai_suggestion.create)
//
// mirroring ContentAi::seo / generateSeo (app/admin/controller/ContentAi.php:28,37).
//
// The workflow is synchronous (no ai_task enqueue) and reproduces v11 exactly:
//
//   - read: prepare() validates lang (one of the nine LANGUAGES) and mid
//     (vod/art/manga) and loads the content row (missing → not_found, 404),
//     then find() returns the stored seo_ai_result row for (mid, rid, lang) —
//     or nil when nothing has been generated yet.
//   - generate: prepare() builds the source payload, then generate() either
//     calls the AI driver (only when config.ai_seo is enabled + api_key set +
//     provider "openai", v11 canGenerate()) or falls back; a driver failure or
//     an unusable model response (invalid JSON, or empty normalized title)
//     also falls back. The result is persisted into seo_ai_result
//     (UK mid,rid,lang; status 1=generated/2=fallback; source_hash = sha1 of
//     the source payload) and returned as
//     {title, keywords, description, generation_status, source_hash}.
//
// The slice is pure logic plus injected collaborators (Store, ConfigProvider,
// driver.Driver, Invalidator). Permission checks (ai_suggestion.read/create)
// and the HTTP route are owned by the handler layer, not here. No MySQL/Valkey/
// network/real model call happens here: tests run against MemoryStore and
// driver.FakeDriver with synthetic data only.
package contentseo

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

// LANGUAGES is the nine supported output languages (v11 SeoAiService::LANGUAGES):
// lang code → human-readable target language name used in the prompt and the
// payload's target_lang/target_language fields.
var LANGUAGES = map[string]string{
	"zh-Hans": "Simplified Chinese",
	"zh-Hant": "Traditional Chinese",
	"en":      "English",
	"ja":      "Japanese",
	"ko":      "Korean",
	"de":      "German",
	"es":      "Spanish",
	"fr":      "French",
	"pt":      "Portuguese",
}

// LanguageName returns the v11 target-language name for lang, and whether lang
// is one of the nine supported codes.
func LanguageName(lang string) (string, bool) {
	name, ok := LANGUAGES[lang]
	return name, ok
}

// Content module ids for the seo_ai_result domain (v11 SeoAiService.php:37-38,
// 165-167, 174): 1=vod 2=art 8=manga. This slice reproduces the v11
// seo_ai_result mid convention exactly — the same `8 => manga` used by
// SeoAiService::prepare/persist/prompt, SeoAiStatusReader (vod 1 / art 2 /
// manga 8), MangaService::list (SeoAiStatusReader::forIds(8, ...)) and
// web/controller/Manga.php:176 (find(8, ...)).
//
// It deliberately does NOT use the site-wide MeiliMid 12=manga convention: the
// search_query_log and ai_suggestion tables use 12, but every seo_ai_result
// consumer in v11 uses 8, and confirmed.md B02 requires reproducing v11
// behavior as-is rather than normalizing it to the MeiliMid convention.
const (
	MidVod   = 1
	MidArt   = 2
	MidManga = 8
)

// tableFor returns the content table name for a known mid, or "" when unknown.
func tableFor(mid int64) string {
	switch mid {
	case MidVod:
		return "vod"
	case MidArt:
		return "art"
	case MidManga:
		return "manga"
	default:
		return ""
	}
}

// IsKnownMid reports whether mid is a content-SEO-capable module id (vod/art/manga).
func IsKnownMid(mid int64) bool { return tableFor(mid) != "" }

// Status is the seo_ai_result.status tinyint. The running v11 code is
// authoritative: 1=generated, 2=fallback (SeoAiService::persist). This differs
// from the migration's draft comment (0/1/2/3), which is stale.
type Status int8

const (
	// StatusGenerated is 1: an AI model produced the result.
	StatusGenerated Status = 1
	// StatusFallback is 2: generation was skipped or failed and the fallback
	// rule produced the result.
	StatusFallback Status = 2
)

// GenerationStatus returns the v11 outward-facing string enum
// ("generated"/"fallback") for the status.
func (s Status) GenerationStatus() string {
	if s == StatusGenerated {
		return "generated"
	}
	return "fallback"
}

// Content is the raw content-row snapshot prepare() reads (v11
// `Db::name($table)->where('id', $rid)->find()`). Content is the raw column
// value before strip_tags / $$$ removal; the service strips it.
type Content struct {
	Name    string
	Sub     string
	Content string
	Blurb   string
	Year    string
	Area    string
	Lang    string
}

// Payload is prepare()'s output (v11 prepare return shape): the source
// snapshot used for both the prompt and the source_hash. The json tags mirror
// the v11 payload array keys exactly (including the duplicate target_lang /
// target_language and obj_id) so SourceHash reproduces the v11 sha1 input
// shape.
type Payload struct {
	Mid            int64  `json:"mid"`
	RID            int64  `json:"rid"`
	ObjID          int64  `json:"obj_id"`
	Lang           string `json:"lang"`
	TargetLang     string `json:"target_lang"`
	TargetLanguage string `json:"target_language"`
	Name           string `json:"name"`
	Subtitle       string `json:"subtitle"`
	Blurb          string `json:"blurb"`
	Content        string `json:"content"`
	Class          string `json:"class"`
	Tag            string `json:"tag"`
	Year           string `json:"year"`
	Area           string `json:"area"`
	ContentLang    string `json:"content_lang"`
	SiteName       string `json:"site_name"`
}

// SourceHash returns the sha1 hex of the canonical JSON encoding of the payload
// (v11 persist(): sha1(json_encode($payload, JSON_UNESCAPED_UNICODE |
// JSON_UNESCAPED_SLASHES))). Field order follows the struct order (matching the
// v11 array insertion order), and HTML escaping is disabled so the digest
// reproduces the PHP flags (raw UTF-8, no slash escaping, no <>& escaping).
func (p Payload) SourceHash() string {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		// Encoding this struct can never fail (no unsupported types); guard
		// defensively so a hash is still produced in the impossible case.
		return ""
	}
	raw := strings.TrimSuffix(buf.String(), "\n")
	sum := sha1.Sum([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// SEO is the outward-facing result (v11 find()/persist() return shape):
// {title, keywords, description, generation_status, source_hash}.
type SEO struct {
	Title            string
	Keywords         string
	Description      string
	GenerationStatus string
	SourceHash       string
}

// Row is one seo_ai_result row (v11 seo_ai_result table, migration
// 20260910000013). Only the columns the slice reads/writes are modelled; the
// integrator's GORM adapter owns the full table mapping.
type Row struct {
	ID          int64
	Mid         int64
	RID         int64
	ObjUUID     string
	Lang        string
	Title       string
	Keywords    string
	Description string
	Provider    string
	Model       string
	SourceHash  string
	Error       string
	Status      Status
	CreatedAt   string
	UpdatedAt   string
}

// Config is the resolved config snapshot the slice reads fresh per call: the
// ai_seo scope (enabled/api_key/provider/api_base/model/timeout) plus the site
// name (config.site.name) used in the fallback title and the payload. Zero
// values mean "not configured" and are interpreted fail-closed (canGenerate
// false → fallback, never a real outbound call).
type Config struct {
	Enabled  bool
	APIKey   string
	Provider string
	APIBase  string
	Model    string
	Timeout  float64
	SiteName string
}

// ConfigProvider returns the resolved config, read fresh per call. A nil
// provider yields the zero Config (fail-closed: canGenerate false → fallback).
type ConfigProvider func() Config

// Machine codes carried by this package's errors, matching the v11 ErrorCode
// strings (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed mirrors validation_failed (422): unknown mid or lang.
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors not_found (404): the content row does not exist.
	CodeNotFound = "not_found"
)

// Error is a structured contentseo failure. Code carries the v11 ErrorCode
// machine string; sentinel values are returned directly, so errors.Is works.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a contentseo
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrValidation mirrors validation_failed (422): unknown mid or lang.
	ErrValidation = &Error{Code: CodeValidationFailed}
	// ErrNotFound mirrors not_found (404): the content row is absent.
	ErrNotFound = &Error{Code: CodeNotFound}
)
