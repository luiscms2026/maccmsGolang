// Package cjnode implements the D10 custom-rule collection (CJ) node CRUD and
// three-stage publishing slice. It mirrors the v11 CjNodeService
// (app/common/service/cj/CjNodeService.php) node configuration CRUD and the
// v11 CjContentService (app/common/service/cj/CjContentService.php) three-stage
// dispatch, together with the cj_history md5 fingerprint dedupe that keeps a
// URL from being re-collected (issue #762).
//
// Scope covered here:
//
//   - node CRUD (create/update/delete/list/detail) with the v11 partial-update
//     semantics and field validation: mid restricted to [1,2,12], source_type
//     restricted to 1=序号页/2=多网址/3=单一网址 (4=RSS 不做), the
//     program_config conversion whitelist trim/strip_tags/html_entity_decode/
//     date (v11 取舍 9 — no arbitrary global function calls), and the
//     MAX_LIST_PAGES numbered-range boundary (source_type=1 ranges producing
//     more than 10000 list pages are rejected at save/preview, issue #762);
//   - the three-stage dispatch: startUrlFetch fans out one job per list page
//     (reusing service/collect/cj.BuildListPageURLs), startContentFetch/
//     startPublish select status-1/status-2 rows and dispatch jobs, and
//     startPublish silently ignores ids that do not exist / belong to another
//     node / are not in the pending-publish state (batch-selection semantics);
//   - the job-core persistence operations the three stages rely on, exposed for
//     the (later) job/network slices and testable now: the cj_history md5
//     INSERT-IGNORE dedupe + cj_content insert (IngestURL), the status 1→2
//     conditional update (AdvanceContent), and the status 2→3 conditional
//     update (CompleteContent), each a single atomic store operation so
//     at-least-once queue re-delivery is idempotent.
//
// The package is self-contained: persistence is expressed through the
// NodeStore/ContentStore interfaces so a later GORM adapter can plug the
// cj_node/cj_content/cj_history tables without editing this package; tests run
// against an in-memory store with synthetic values only. No database, network
// or real content is touched.
//
// Out of scope for this slice and left to later slices / the integrator:
//
//   - the HTTP routes, permissions (cj.read/cj.create/cj.update/cj.delete/
//     cj.run) and the 404/422 error-code mapping (the V27813–V28552 endpoint
//     surface, all "需关联控制器");
//   - the actual list-page/detail fetching and rule-engine string-cut/regex
//     extraction that the cj.url/cj.content/cj.publish jobs perform (network +
//     CjRuleEngine), and the PublishJob's re-use of the 8B
//     CollectIngestService::ingestItem vod/art/manga write (the ingest slice);
//   - the DeadlockRetry + row-lock (lock(true)) transaction wrapper and the
//     think-queue/at-least-once retry driver;
//   - the export/import rule-document endpoints (issue #259) and the
//     CjNodeV10Mapper legacy v10 row translation.
package cjnode

import (
	"crypto/md5"
	"encoding/hex"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 404/422 responses.
const (
	// CodeValidation is v11 ErrorCode::ValidationFailed, HTTP 422.
	CodeValidation = "validation_failed"
	// CodeNotFound is v11 ErrorCode::NotFound, HTTP 404.
	CodeNotFound = "not_found"
	// CodeProgramConvertInvalid is v11 ErrorCode::CjProgramConvertInvalid, 422.
	CodeProgramConvertInvalid = "cj_program_convert_invalid"
	// CodeRegexInvalid is v11 ErrorCode::CjRegexInvalid, 422.
	CodeRegexInvalid = "cj_regex_invalid"
)

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is; Code maps them back to
// their v11 machine codes. ErrListPagesOverLimit maps to 422 like
// ErrValidation (v11 assertListPageCount throws ValidationFailed with the
// cj.list_pages_over_limit message), but is kept distinct so tests and callers
// can pin the exact boundary.
var (
	ErrValidation            = errors.New("cjnode: validation_failed")
	ErrNotFound              = errors.New("cjnode: not_found")
	ErrProgramConvertInvalid = errors.New("cjnode: cj_program_convert_invalid")
	ErrRegexInvalid          = errors.New("cjnode: cj_regex_invalid")
	ErrListPagesOverLimit    = errors.New("cjnode: list_pages_over_limit")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrProgramConvertInvalid):
		return CodeProgramConvertInvalid
	case errors.Is(err, ErrRegexInvalid):
		return CodeRegexInvalid
	case errors.Is(err, ErrValidation), errors.Is(err, ErrListPagesOverLimit):
		return CodeValidation
	default:
		return ""
	}
}

// AllowedMids mirrors v11 CjNodeService::ALLOWED_MID: 1=vod 2=art 12=manga.
var AllowedMids = []int{1, 2, 12}

// AllowedConverts mirrors v11 CjNodeService::ALLOWED_CONVERTS (v11 取舍 9):
// the only conversion functions a program_config.convert list may name.
var AllowedConverts = []string{"trim", "strip_tags", "html_entity_decode", "date"}

// Field bounds mirrored from v11 CjNodeService / CjRuleEngine.
const (
	nameMaxLength    = 60
	charsetMaxLength = 8
	shortFieldMax    = 100
	urlMaxLength     = 500
	customizeMax     = 30
	// maxRuleLength is CjRuleEngine::MAX_RULE_LENGTH (url_page and the
	// *_html_rule long-text fields).
	maxRuleLength = 2000
	// maxPlayURLGroups is CjNodeService::MAX_PLAY_URL_GROUPS (== CUSTOMIZE_MAX).
	maxPlayURLGroups = customizeMax
)

// MaxListPages re-exports the v11 CjNodeService::MAX_LIST_PAGES boundary from
// the pure cj slice (the single source of truth for the list-page count).
const MaxListPages = cj.MaxListPages

// URLFingerprint returns the md5 hex of url — the cj_history primary key (v11
// md5((string) $url)). The store uses it both for the INSERT-IGNORE dedupe and
// for the cascade delete of history rows.
func URLFingerprint(url string) string {
	sum := md5.Sum([]byte(url))
	return hex.EncodeToString(sum[:])
}

func isAllowedMid(mid int) bool {
	for _, a := range AllowedMids {
		if a == mid {
			return true
		}
	}
	return false
}

func isAllowedConvert(name string) bool {
	for _, a := range AllowedConverts {
		if a == name {
			return true
		}
	}
	return false
}

// mapTargets mirrors v11 CjNodeService::mapTargets(): the allowed
// program_config map/convert target fields — the union of the three
// CollectIngestService::ITEM_FIELDS modules (vod/art/manga) plus the special
// `type` target (classification resolution, never written into the item). The
// order is type, then vod, then the art-only and manga-only additions.
func mapTargets() []string {
	return []string{
		"type",
		// vod
		"name", "sub", "en", "letter", "color", "pic", "pic_thumb", "pic_slide",
		"year", "area", "lang", "remarks", "actor", "director", "writer",
		"behind", "content", "blurb", "tag", "class", "serial", "total", "isend",
		"version", "state", "tv", "weekday", "pubdate", "duration", "author",
		"jumpurl", "reurl", "douban_id", "douban_score", "level", "lock",
		"copyright", "points", "points_play", "points_down", "trysee",
		"play_from", "play_server", "play_note", "play_url", "down_from",
		"down_server", "down_note", "down_url", "plot_name", "plot_detail",
		// art
		"title", "note", "from", "points_detail",
		// manga
		"age_rating",
	}
}

func isMapTarget(t string) bool {
	for _, a := range mapTargets() {
		if a == t {
			return true
		}
	}
	return false
}
