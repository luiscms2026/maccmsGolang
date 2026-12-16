// Package cover implements the D14 「影片 AI 封面生成与恢复」 slice
// (v11 app/common/service/ai/VodAiCoverService.php), the service behind
//
//	POST   /admin/ai/vods/{id}/cover   (generate, permission vod.update)
//	DELETE /admin/ai/vods/{id}/cover   (revert to the pre-first-generation cover)
//
// mirroring ContentAi::generateCover / revertCover (route.php:1565/1567).
//
// The workflow is synchronous (no ai_task enqueue) and reproduces v11 exactly:
//
//   - generate: prepare() gates on config.ai_cover.enabled (false →
//     ai_cover_disabled, 403) and config.ai_cover.api_key (empty →
//     ai_cover_key_missing, 422), loads the vod (missing → not_found, 404) and
//     builds the prompt; generate() asks the image generator for a picture
//     reference (a data:...;base64 URL or an https:// URL), stores it through
//     the annex ledger boundary, then writes vod.pic (always), vod.pic_thumb
//     (only when a thumbnail was produced) and — on the very first generation —
//     backs up the current vod.pic into vod.pic_original so it can be restored
//     (issue #794). After a successful write the slice records the call's spend
//     through the shared budget boundary and invalidates the content cache.
//   - revert: loads the vod (404), fails with ai_cover_original_missing (422)
//     when pic_original is empty, then restores pic = pic_original and clears
//     pic_original with a guarded UPDATE (WHERE id=? AND pic_original=?).
//
// The slice is pure logic plus injected collaborators, mirroring the sibling
// ai/themeai, ai/memberimage, ai/playlist and member/portrait slices:
//
//   - the `vod` table lives behind Store (read + conditional write);
//   - the image-generation outbound call lives behind ImageGenerator — the
//     production OpenAI /images/generations client (v11 AiImageClient) is left
//     to the integrator and MUST be built on the driver package's shared
//     primitives (driver.ValidateForSend SSRF boundary, driver Authorization
//     header, driver.AssertNotTestEnvironment as the first step). Its errors
//     are the driver package's error types (see mapImageError).
//   - the site-level budget ceiling lives behind BudgetGuard and is satisfied
//     by budget.Service (ai/budget, S1404's sibling);
//   - the generated image is persisted through ImageStore, the annex-injection
//     boundary (D16 附件台账, not wired yet — verified against a stand-in),
//     whose production adapter delegates to jobs/annex with MID=annex.MidVod.
//
// No database, network, bucket or real model call is touched here; MemoryStore
// and FakeImageGenerator back the tests with synthetic data only.
package cover

import (
	"errors"
	"strings"
)

// Vod is the `vod` row view the slice reads and writes. Name/Sub/Class/Area/
// Year/Blurb are the prompt inputs (v11 buildPrompt: name → sub → vod_class →
// area → year → blurb/content, each with its legacy column fallback resolved
// by the GORM adapter). Pic/PicThumb/PicOriginal are the cover columns;
// TypeID is the category used by cache invalidation.
type Vod struct {
	ID          int64
	Name        string
	Sub         string
	Class       string
	Area        string
	Year        string
	Blurb       string
	Pic         string
	PicThumb    string
	PicOriginal string
	TypeID      int64
}

// Config is the resolved `ai_cover` scope the slice reads (v11
// ConfigService::get('ai_cover')). Only the three entries the slice itself
// gates on are consulted; the image client's own credentials (api_base/model/
// size/quality) are read by the ImageGenerator adapter, not here.
type Config struct {
	// Enabled is ai_cover.enabled (false → ai_cover_disabled, 403).
	Enabled bool
	// APIKey is ai_cover.api_key (empty → ai_cover_key_missing, 422).
	APIKey string
	// PromptSuffix is ai_cover.prompt_suffix, appended to the built prompt.
	PromptSuffix string
}

// Result is the successful cover payload (v11 generate()/revert() result):
// {pic, pic_thumb, pic_original}.
type Result struct {
	Pic         string
	PicThumb    string
	PicOriginal string
}

// Machine codes carried by this package's errors, matching the v11 ErrorCode
// strings (app/common/enum/ErrorCode.php:714-718, 1361-1366) so the HTTP
// adapter maps them 1:1 (ai_cover_disabled → 403; key/original/response →
// 422; rate/quotas → 429).
const (
	// CodeDisabled mirrors ai_cover_disabled (403).
	CodeDisabled = "ai_cover_disabled"
	// CodeKeyMissing mirrors ai_cover_key_missing (422).
	CodeKeyMissing = "ai_cover_key_missing"
	// CodeOriginalMissing mirrors ai_cover_original_missing (422).
	CodeOriginalMissing = "ai_cover_original_missing"
	// CodeResponseInvalid mirrors ai_cover_response_invalid (422).
	CodeResponseInvalid = "ai_cover_response_invalid"
	// CodeRateLimited mirrors ai_cover_rate_limited (429). The per-admin
	// 5/min + 50/hour limiter (v11 consumeRateLimit) is a cache-backed concern
	// left to the integrator; the code is declared for the HTTP adapter.
	CodeRateLimited = "ai_cover_rate_limited"
	// CodeNotFound mirrors not_found (404).
	CodeNotFound = "not_found"
	// CodeDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429): the daily
	// call-count ceiling is reached, or the daily-spend stop tripped (v11
	// AiBudgetGuard 口径, reused via the budget boundary).
	CodeDailyQuotaExceeded = "ai_daily_quota_exceeded"
	// CodeDependencyUnavailable mirrors dependency_unavailable (503): the
	// budget counter (Valkey) cannot be read — fail closed.
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Error is a structured cover failure. Code carries the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1. Sentinel values are returned
// directly (never minted ad hoc), so errors.Is works with the exported
// sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a cover Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrDisabled mirrors ai_cover_disabled (403).
	ErrDisabled = &Error{Code: CodeDisabled}
	// ErrKeyMissing mirrors ai_cover_key_missing (422).
	ErrKeyMissing = &Error{Code: CodeKeyMissing}
	// ErrOriginalMissing mirrors ai_cover_original_missing (422).
	ErrOriginalMissing = &Error{Code: CodeOriginalMissing}
	// ErrResponseInvalid mirrors ai_cover_response_invalid (422).
	ErrResponseInvalid = &Error{Code: CodeResponseInvalid}
	// ErrNotFound mirrors not_found (404).
	ErrNotFound = &Error{Code: CodeNotFound}
	// ErrDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429).
	ErrDailyQuotaExceeded = &Error{Code: CodeDailyQuotaExceeded}
	// ErrDependencyUnavailable mirrors dependency_unavailable (503, fail closed).
	ErrDependencyUnavailable = &Error{Code: CodeDependencyUnavailable}
)

// prompt limits mirroring v11 VodAiCoverService::buildPrompt + clip.
const (
	nameMax     = 200
	subMax      = 120
	classMax    = 120
	areaMax     = 40
	yearMax     = 10
	summaryMax  = 400
	additionMax = 700
	promptMax   = 3900
	promptHead  = "Create a vertical cinematic poster illustration. No text or watermark.\n"
)

// BuildPrompt mirrors v11 VodAiCoverService::buildPrompt: it assembles the
// image-generation prompt from the vod's title/subtitle/genre/region/year/
// summary (each clipped and control-stripped), prepends the fixed style line
// and appends the prompt suffix and the caller's extra prompt (each clipped to
// 700 runes), then clips the whole prompt to 3900 runes. The final clip strips
// the 0x00–0x1F control range — including the '\n' separators — so the
// returned prompt is a single line, exactly like v11 (faithful reproduction,
// not "fixed").
func BuildPrompt(vod Vod, suffix, extra string) string {
	parts := []string{"Title: " + clip(vod.Name, nameMax)}
	for _, f := range []struct {
		val   string
		label string
		max   int
	}{
		{vod.Sub, "Subtitle", subMax},
		{vod.Class, "Genre", classMax},
		{vod.Area, "Region", areaMax},
		{vod.Year, "Year", yearMax},
	} {
		if strings.TrimSpace(f.val) != "" {
			parts = append(parts, f.label+": "+clip(f.val, f.max))
		}
	}
	if vod.Blurb != "" {
		parts = append(parts, "Summary: "+clip(stripTags(vod.Blurb), summaryMax))
	}

	prompt := promptHead + strings.Join(parts, "\n")
	for _, addition := range []string{suffix, extra} {
		if strings.TrimSpace(addition) != "" {
			prompt += "\n\n" + clip(addition, additionMax)
		}
	}
	return clip(prompt, promptMax)
}

// clip mirrors v11 VodAiCoverService::clip: it strips ASCII control characters
// (U+0000–U+001F and U+007F, the v11 `preg_replace('/[\x00-\x1F\x7F]/u')`
// range) and truncates to at most max UTF-8 runes (mb_substr).
func clip(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			continue
		}
		b.WriteRune(r)
	}
	return truncateRunes(b.String(), max)
}

// stripTags mirrors PHP strip_tags for the summary field: everything between
// '<' and the next '>' (or to end-of-string for a dangling '<') is dropped.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
