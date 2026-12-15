// Package cj implements the D10 custom-rule collection (CJ) slice for the
// numbered/multi/single list-page URL set and its count boundary. It mirrors
// v11 CjRuleEngine::buildListPageUrls / numberedPageCount
// (app/common/service/cj/CjRuleEngine.php:305,337) and the
// CjNodeService::MAX_LIST_PAGES guard
// (app/common/service/cj/CjNodeService.php:105,233).
//
// The slice is pure and self-contained: it never reads the database and never
// performs network I/O. Callers (save/preview) run AssertListPageCount before
// persisting, and the queue dispatcher uses BuildListPageURLs to fan out one
// job per list page. Unlike the resource-station collect run, the CJ list-page
// count is fully determined by the node config (numbered start/end/step, the
// line count of a multi-URL textarea, or a single URL) and needs no runtime
// state machine.
//
// Out of scope for this slice (kept for later slices / cross-domain wiring):
// the node CRUD validation (mid/source_type/par_num bounds), the three-stage
// cj.url/cj.content/cj.publish job dispatch, the cj_history md5 fingerprint
// dedupe, and the rule engine's string-cut/regex extraction.
package cj

import (
	"errors"
	"strconv"
	"strings"
)

// SourceType is a cj_node source_type: 1=序号页 2=多网址 3=单一网址
// (4=RSS 不做, v11 取舍 9).
type SourceType int

const (
	// SourceTypeNumbered expands url_page's `(*)` placeholder across a page range.
	SourceTypeNumbered SourceType = 1
	// SourceTypeMultiURL treats url_page as CRLF-separated list-page URLs.
	SourceTypeMultiURL SourceType = 2
	// SourceTypeSingleURL treats the whole url_page as the single list page.
	SourceTypeSingleURL SourceType = 3
)

// AllowedSourceTypes mirrors CjNodeService::ALLOWED_SOURCE_TYPE.
var AllowedSourceTypes = []SourceType{SourceTypeNumbered, SourceTypeMultiURL, SourceTypeSingleURL}

// IsAllowedSourceType reports whether st is a supported source_type.
func IsAllowedSourceType(st SourceType) bool {
	for _, a := range AllowedSourceTypes {
		if a == st {
			return true
		}
	}
	return false
}

// MaxListPages mirrors CjNodeService::MAX_LIST_PAGES (issue #762): a numbered
// node must not generate more than this many list pages. Enforced only at
// save/preview time; migrated historical nodes are not re-checked.
const MaxListPages = 10000

// ParNumMax mirrors the `par_num` tinyint-unsigned column bound (255).
const ParNumMax = 255

// PagesizeMax mirrors the preview bound for pagesize_start/end (65535),
// applied only by CjNodeService::previewListPageUrls. The save/persist path
// does not cap pagesize: it only requires strictUint (no upper bound); the
// column width (smallint/mediumint unsigned) is the only save-time limit.
const PagesizeMax = 65535

// CollOrderMax mirrors v10: coll_order is only 0/1/2 and never participates in
// collection order (issue #945).
const CollOrderMax = 2

// ErrListPagesOverLimit maps to v11 `cj.list_pages_over_limit` (422 on save).
var ErrListPagesOverLimit = errors.New("cj: list_pages_over_limit")

// NumberedPageCount reports how many numbered list pages the [start,end] range
// with the given step yields, without materializing any URL. It mirrors
// CjRuleEngine::numberedPageCount: end<start collapses to a single page and
// step<1 collapses to 1 (v10 would loop forever on a zero step).
func NumberedPageCount(start, end, step int) int {
	if end < start {
		end = start
	}
	if step < 1 {
		step = 1
	}
	return (end-start)/step + 1
}

// AssertListPageCount rejects a numbered range that would produce more than
// MaxListPages list pages. It is the count boundary used by save/preview before
// a source_type=1 node is persisted.
func AssertListPageCount(start, end, step int) error {
	if NumberedPageCount(start, end, step) > MaxListPages {
		return ErrListPagesOverLimit
	}
	return nil
}

// ListPageConfig is the subset of a cj_node row needed to compute its list-page
// URL set.
type ListPageConfig struct {
	SourceType    SourceType
	URLPage       string
	PagesizeStart int
	PagesizeEnd   int
	ParNum        int
}

// BuildListPageURLs computes the full list-page URL set for a node config,
// mirroring CjRuleEngine::buildListPageUrls:
//
//   - SourceTypeNumbered substitutes url_page's `(*)` with each page number in
//     the range (see BuildNumberedURLs);
//   - SourceTypeMultiURL splits url_page on CRLF, trimming each line and
//     dropping blank lines;
//   - SourceTypeSingleURL yields the whole url_page, or nothing when empty;
//   - any other source_type yields nothing (RSS unsupported in v11).
//
// The result order is generation order; coll_order does not participate.
func BuildListPageURLs(cfg ListPageConfig) []string {
	switch cfg.SourceType {
	case SourceTypeNumbered:
		return BuildNumberedURLs(cfg.URLPage, cfg.PagesizeStart, cfg.PagesizeEnd, cfg.ParNum)
	case SourceTypeMultiURL:
		return splitCRLFLines(cfg.URLPage)
	case SourceTypeSingleURL:
		if cfg.URLPage == "" {
			return []string{}
		}
		return []string{cfg.URLPage}
	default:
		return []string{}
	}
}

// BuildNumberedURLs substitutes every `(*)` placeholder in urlPage with the
// page number for start, start+step, ... up to and including end. It mirrors
// CjRuleEngine::buildNumberedUrls: end<start collapses to end=start (one URL)
// and step<1 collapses to 1 (v10 would loop forever on a zero step).
func BuildNumberedURLs(urlPage string, start, end, step int) []string {
	if end < start {
		end = start
	}
	if step < 1 {
		step = 1
	}

	urls := make([]string, 0, (end-start)/step+1)
	for i := start; i <= end; i += step {
		urls = append(urls, strings.ReplaceAll(urlPage, "(*)", strconv.Itoa(i)))
	}
	return urls
}

// splitCRLFLines mirrors the v11 multi-URL branch: explode on "\r\n", trim each
// element with PHP trim's default charlist, then drop empties.
func splitCRLFLines(text string) []string {
	parts := strings.Split(text, "\r\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(p, " \t\n\r\x00\v")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
