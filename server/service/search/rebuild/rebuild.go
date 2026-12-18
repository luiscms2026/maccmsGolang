// Package rebuild implements the D04 search MySQL fallback slice: the
// seven-table UNION ALL LIKE live query that rebuilds the ordered `{mid, id}`
// candidate list when the Valkey response cache, the Meili gateway and the
// `vod_search` second-level cache are all miss/unavailable, plus the
// `fetchRowsForPage` second-chance visibility check (`status=1 AND
// recycled_at IS NULL`) shared by both the Meili and the MySQL paths.
//
// It mirrors v11 SearchService::queryOrderedIds / buildUnion / fetchRowsForPage
// (app/common/service/SearchService.php:1346/1486/1583) and the ordering named
// in the D04 task: `module=all` merges the seven modules by
// `updated_at DESC, mid ASC, id DESC`.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Provider interface (see service.go) so the integrator can plug
// the seven content tables (vod/art/manga/topic/actor/role/website) without
// editing this package; until then tests run against a synthetic in-memory
// provider. No database, cache or network is touched.
//
// Out of scope here and left to the integrator: the Valkey response cache, the
// Meili gateway/breaker, the `vod_search` second-level cache row, the single
// flight lock, the ChineseVariants keyword expansion (this slice matches the
// original keyword only — v11's `variants()` always contains at least the
// original word), the config-driven match-column override, the tag/actor/
// director EXISTS matching, and the per-module disabled-type filter
// (`typeVisibleSql`). Keyword/module validation (`wd` empty → 422,
// `module=foo` → 422) lives in the query package and is intentionally not
// duplicated here.
package rebuild

import (
	"sort"
	"strings"
	"time"
)

// Content module ids (`mid`), the v11 SearchService::MID_MAP / MeiliMid
// authority: 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga.
const (
	MIDVod     int8 = 1
	MIDArt     int8 = 2
	MIDTopic   int8 = 3
	MIDActor   int8 = 8
	MIDRole    int8 = 9
	MIDWebsite int8 = 11
	MIDManga   int8 = 12
)

// MaxCachedIDs is the most ids a single keyword's `vod_search.result_ids` row
// caches (v11 SearchService::MAX_CACHED_IDS). The union query truncates its
// merged result to this many rows before writing the cache.
const MaxCachedIDs = 2000

// Modules is the ordered list of the seven content modules reachable through
// the search fallback path (v11 SearchService::MODULES). The order fixes the
// `module=all` expansion; the merged result ordering is `updated_at DESC,
// mid ASC, id DESC`, independent of this list. Treat it as read-only.
var Modules = []string{"vod", "art", "manga", "topic", "actor", "role", "website"}

// midForModule maps a module name to its mid, mirroring SearchService::MID_MAP.
var midForModule = map[string]int8{
	"vod": MIDVod, "art": MIDArt, "manga": MIDManga, "topic": MIDTopic,
	"actor": MIDActor, "role": MIDRole, "website": MIDWebsite,
}

// moduleForMid is the inverse of midForModule.
var moduleForMid = map[int8]string{
	MIDVod: "vod", MIDArt: "art", MIDManga: "manga", MIDTopic: "topic",
	MIDActor: "actor", MIDRole: "role", MIDWebsite: "website",
}

// MidForModule returns the mid for a module name and whether the module is one
// of the seven searchable modules. Unknown names return ok=false.
func MidForModule(module string) (mid int8, ok bool) {
	mid, ok = midForModule[module]
	return mid, ok
}

// ModuleForMid returns the module name for a mid, or "" for an unknown mid.
func ModuleForMid(mid int8) string {
	return moduleForMid[mid]
}

// OrderedID is one ordered `{mid, id}` candidate entry — the unit v11's
// resolveOrderedIds returns from the seven-table UNION (or the Meili /
// `vod_search` result list) and that fetchRowsForPage then re-resolves against
// the content tables. A {mid,id} pair identifies exactly one content row.
type OrderedID struct {
	Mid int8
	ID  int32
}

// Hit is one UNION result row before the final `{mid,id}` projection: the
// content id, its module mid, the updated_at sort key, and the visibility
// decision inputs (Status, RecycledAt) the service needs to apply the
// `status=1 AND recycled_at IS NULL` filter without storage.
type Hit struct {
	Mid        int8
	ID         int32
	UpdatedAt  time.Time
	Status     int8
	RecycledAt *time.Time
}

// Row is one content row fetched for display by fetchRowsForPage. It carries
// the v11 envelope columns plus the visibility decision inputs. The service
// applies the second-chance visibility check (status=1 AND recycled_at IS NULL)
// so a delisted/recycled row is never returned even when its id survives in a
// stale Meili / `vod_search` result list.
type Row struct {
	Mid        int8
	ID         int32
	TypeID     int16
	Name       string
	Pic        string
	PicThumb   string
	Remarks    string
	Score      float64
	Hits       int32
	UpdatedAt  time.Time
	Status     int8
	RecycledAt *time.Time
}

// IsVisible reports whether a content row is publicly visible under the shared
// 02/03 visibility口径: status=1 and not recycled (recycled_at IS NULL). This is
// the single predicate both the union query (first check) and fetchRowsForPage
// (second-chance check) apply, mirroring v11's `status = 1 AND recycled_at IS
// NULL`.
func IsVisible(status int8, recycledAt *time.Time) bool {
	return status == 1 && recycledAt == nil
}

// HitVisible is IsVisible lifted onto a Hit for call sites that already hold
// the full row.
func HitVisible(h Hit) bool {
	return IsVisible(h.Status, h.RecycledAt)
}

// RowVisible is IsVisible lifted onto a Row.
func RowVisible(r Row) bool {
	return IsVisible(r.Status, r.RecycledAt)
}

// SortHits orders hits by `updated_at DESC, mid ASC, id DESC` — the v11
// `ORDER BY updated_at DESC, mid ASC, id DESC` on the UNION subquery. The
// mid/id tie-break keeps the order total (the {mid,id} pair is unique), so the
// result is deterministic regardless of module fetch order. It mutates hits in
// place and is stable for fully-equal rows.
func SortHits(hits []Hit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if !hits[i].UpdatedAt.Equal(hits[j].UpdatedAt) {
			return hits[i].UpdatedAt.After(hits[j].UpdatedAt)
		}
		if hits[i].Mid != hits[j].Mid {
			return hits[i].Mid < hits[j].Mid
		}
		return hits[i].ID > hits[j].ID
	})
}

// LikePattern builds a LIKE pattern for one keyword variant: the keyword
// wrapped in `%...%` with the LIKE wildcard characters (`%`, `_`) and the
// escape character (`!`) prefixed by `!`, mirroring v11 buildUnion's
// `'%' . addcslashes($v, "%_\\") . '%'` literal-match intent. The result
// matches the keyword as a substring.
//
// The escape character is `!` rather than backslash so the same literal
// semantics hold identically on MySQL and SQLite: MySQL 8.4 treats `\` as an
// escape inside string literals (so `LIKE ? ESCAPE '\'` is a 1064 syntax
// error), while SQLite's LIKE has no default escape character — `!` is
// unambiguous in both dialects and a literal backslash then needs no escaping.
// The companion queries in gorm.go issue `ESCAPE '!'`.
func LikePattern(wd string) string {
	var b strings.Builder
	b.Grow(len(wd) + 2)
	b.WriteByte('%')
	for _, r := range wd {
		if r == '%' || r == '_' || r == '!' {
			b.WriteByte('!')
		}
		b.WriteRune(r)
	}
	b.WriteByte('%')
	return b.String()
}

// MatchColumns returns the default native match columns for a module, mirroring
// v11 SearchService::matchColumns with the default `search.match_*` config
// (vod/art add en+sub, manga name only, topic name+en+sub, actor/role/website
// name+en). The config-driven override is the integrator's concern. An unknown
// module yields nil.
func MatchColumns(module string) []string {
	switch module {
	case "vod", "art":
		return []string{"name", "en", "sub"}
	case "manga":
		return []string{"name"}
	case "topic":
		return []string{"name", "en", "sub"}
	case "actor", "role", "website":
		return []string{"name", "en"}
	default:
		return nil
	}
}
