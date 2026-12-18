package content

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
)

// defaultCatalogPerPage is the v11 list default page size (20), matching the
// vod/public default and the publicapi MemoryStore's fallback.
const defaultCatalogPerPage = 20

// catalogPageMax mirrors v11 Pagination::PAGE_MAX (1e9): page is 1..1e9.
const catalogPageMax = 1_000_000_000

// catalogPerPageMax is the per_page upper bound (ArtPublicListValidate
// between:1,100).
const catalogPerPageMax = 100

// v10Level mirrors the v10_level regex shared by ArtPublicListValidate and
// MangaPublicListValidate (issue #656): "all" or a comma list of single
// decimal digits (0..9, at most 10 values). A value outside this shape (e.g.
// "257", "abc", "1;2") is rejected — the first delivery's int8 cast silently
// truncated level=257 to level=1.
var v10Level = regexp.MustCompile(`^(?:all|[0-9](?:,[0-9]){0,9})$`)

// catalogOrderColumns is the v11 list order whitelist shared by art/manga
// (ArtPublicListValidate::rule.order / MangaPublicListValidate::rule.order):
// the ContentListOrder::COLUMNS set plus the "rnd" random order. "level" and
// "rnd" are v11-legal but not modelled by the publicapi read model's order
// whitelist, so parseCatalogList accepts them and falls back to the default
// order (see doc.go §Read-model gaps).
var catalogOrderColumns = map[string]bool{
	"time": true, "time_add": true, "id": true, "hits": true,
	"hits_day": true, "hits_week": true, "hits_month": true, "score": true,
	"up": true, "down": true, "level": true, "rnd": true,
}

// artAllowedQueryKeys / mangaAllowedQueryKeys mirror the v11 assertNoUnknownKeys
// whitelists (ArtPublicService::ALLOWED_QUERY_KEYS and MangaPublicService::
// ALLOWED_QUERY_KEYS). A top-level key outside the set fails 422. The publicapi
// read model only models type_id/level/wd/order/sort/page/per_page; the
// remaining whitelisted keys (letter/class/tag/author/ids/tid/name and manga's
// is_vip/age_rating) are accepted at the shape layer but not extracted — they
// are an N035 read-model gap, not a content-orchestration one (the v11 services
// apply them in normalizeFilters, which the D03 public read model does not yet
// model). The difference from the first delivery is that the whitelist is now
// enforced, so an *unknown* key is rejected rather than silently ignored.
var artAllowedQueryKeys = map[string]bool{
	"type_id": true, "letter": true, "class": true, "tag": true, "author": true,
	"level": true, "order": true, "page": true, "per_page": true, "lang": true,
	"wd": true, "sort": true, "ids": true, "tid": true, "name": true,
}

var mangaAllowedQueryKeys = map[string]bool{
	"type_id": true, "letter": true, "class": true, "tag": true, "author": true,
	"is_vip": true, "age_rating": true, "level": true, "order": true, "page": true,
	"per_page": true, "lang": true, "wd": true, "sort": true, "ids": true, "tid": true,
	"name": true,
}

// parseCatalogList maps the raw query map (as PHP `$request->get()` delivers,
// all string values) onto the typed publicapi.ListFilter + ListQuery for the
// art/manga dispatch. It enforces the v11 list contract at the shape/boundary
// layer (the Validate class + assertNoUnknownKeys), then the read model applies
// its own (narrower) validation:
//
//   - unknown top-level keys fail 422 (the per-kind whitelist above);
//   - page (1..1e9), per_page (1..100), type_id (1..MaxInt32), order (the v11
//     order set) and sort (asc/desc) are parsed strictly — a malformed or
//     out-of-range value fails 422, never truncated into a different value;
//   - level is parsed per v10_level: "all" and the multi-value form ("1,2")
//     map to "no level filter" (the read model's single-Level filter cannot
//     express an IN-list — N035 gap), a single digit maps to that level;
//   - order "level"/"rnd" are v11-legal but not modelled by the read model, so
//     they fall back to the default order ("" = updated_at — N035 gap).
func parseCatalogList(kind publicapi.Kind, raw map[string]any) (publicapi.ListFilter, publicapi.ListQuery, error) {
	var (
		f publicapi.ListFilter
		q publicapi.ListQuery
	)

	allowed := artAllowedQueryKeys
	if kind == publicapi.KindManga {
		allowed = mangaAllowedQueryKeys
	}
	for k := range raw {
		if !allowed[k] {
			return f, q, ErrValidationFailed
		}
	}

	page, err := positiveIntRange(raw, "page", 1, catalogPageMax, 1)
	if err != nil {
		return f, q, err
	}
	perPage, err := positiveIntRange(raw, "per_page", 1, catalogPerPageMax, defaultCatalogPerPage)
	if err != nil {
		return f, q, err
	}
	q.Page = page
	q.PerPage = perPage

	if v, present := raw["type_id"]; present {
		n, ok := strictInt32(v)
		if !ok || n <= 0 {
			return f, q, ErrValidationFailed
		}
		f.TypeID = &n
	}

	if v, present := raw["level"]; present {
		s, isStr := v.(string)
		if !isStr {
			return f, q, ErrValidationFailed
		}
		// v10NonEmpty: "" and "0" mean "not passed" (no level filter),
		// matching ContentListFilters::common and vod/public's levelFilter.
		if s == "" || s == "0" {
			// no level filter
		} else if !v10Level.MatchString(s) {
			return f, q, ErrValidationFailed
		} else if !strings.Contains(s, ",") && s != "all" {
			// a single digit (1..9 here, "0" was handled above) filters.
			n, err := strconv.Atoi(s)
			if err != nil {
				return f, q, ErrValidationFailed
			}
			l := int8(n)
			f.Level = &l
		}
		// "all" and the multi-value form ("1,2") map to "no level filter"
		// (the single-Level read model cannot express an IN-list — N035 gap).
	}

	if v, present := raw["order"]; present {
		s, isStr := v.(string)
		if !isStr || s == "" {
			// non-string or empty -> the default order (""), matching the
			// v11 validator's skip-empty behaviour.
		} else if !catalogOrderColumns[s] {
			return f, q, ErrValidationFailed
		} else if s != "level" && s != "rnd" {
			q.Order = s
		}
		// "level" and "rnd" are v11-legal but not modelled by the read model;
		// they fall back to the default order ("" = updated_at — N035 gap).
	}

	if v, present := raw["sort"]; present {
		s, isStr := v.(string)
		if !isStr || s == "" {
			// non-string or empty -> the default sort ("desc").
		} else if s != "asc" && s != "desc" {
			return f, q, ErrValidationFailed
		} else {
			q.Sort = s
		}
	}

	if v, present := raw["wd"]; present {
		s, isStr := v.(string)
		if !isStr {
			return f, q, ErrValidationFailed
		}
		s = strings.TrimSpace(s)
		if s != "" {
			f.Wd = &s
		}
	}

	return f, q, nil
}

// positiveIntRange reads a query value as a strict integer within [min, max],
// returning def when the key is absent. A present-but-malformed value or an
// out-of-range value fails ErrValidationFailed (422). This mirrors the v11
// validators' integer + range rules without any narrowing cast.
func positiveIntRange(raw map[string]any, key string, min, max, def int) (int, error) {
	v, present := raw[key]
	if !present {
		return def, nil
	}
	n, ok := strictInt64(v)
	if !ok || n < int64(min) || n > int64(max) {
		return 0, ErrValidationFailed
	}
	return int(n), nil
}

// strictInt32 parses v as an int32 without truncation: a value outside
// [MinInt32, MaxInt32] is rejected. This is what the first delivery's
// int32(n) cast got wrong (type_id=4294967297 silently became 1).
func strictInt32(v any) (int32, bool) {
	n, ok := strictInt64(v)
	if !ok || n < math.MinInt32 || n > math.MaxInt32 {
		return 0, false
	}
	return int32(n), true
}

// strictInt64 accepts a PHP-native-int analogue — a Go int (and narrower signed
// widths), a whole float64 (JSON number) or a digit-only string with no leading
// zero (except "0") — and returns it without narrowing. It rejects booleans,
// fractional floats, NaN/Inf, values beyond the exactly-representable float64
// integer range (2^53) and malformed strings. The callers re-check the target
// range (int32 for type_id, the v11 ranges for page/per_page).
//
// It is a local copy of vod/public's unexported strictInt because that helper
// is not exported; keeping the same semantics avoids drift between the two
// query adapters (recorded in the delivery notes as a future-export item).
func strictInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint:
		if uint64(n) > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case uint32:
		return int64(n), true
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) {
			return 0, false
		}
		// Beyond 2^53 a float64 cannot represent every integer exactly; reject
		// rather than risk a lossy float→int conversion.
		if n > 9007199254740992 || n < -9007199254740992 {
			return 0, false
		}
		return int64(n), true
	case string:
		if n == "" {
			return 0, false
		}
		if n != "0" && n[0] == '0' {
			return 0, false
		}
		out, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0, false
		}
		return out, true
	default:
		return 0, false
	}
}
