// Package l2cache implements the D04 search `vod_search` second-level cache
// slice: the MySQL fallback cache row that stores, for one keyword and match
// profile, the ordered `{mid,id}` candidate list built by the seven-table
// UNION, so a repeat query can skip the expensive rebuild until the row
// expires.
//
// It mirrors v11 SearchService::resolveOrderedIds's `vod_search` half plus
// clearExpiredCache (app/common/service/SearchService.php:1096-1201 and 1543),
// owning exactly:
//
//   - the `search_key` primary key construction — md5(keyword + match profile),
//     where the match profile is the native match-column identity
//     (`matchCacheIdentity`, "" for the default match columns, otherwise
//     ":" + sha256(json)) or the v10 legacy profile prefix (`index:` /
//     `suggest:`);
//   - the `result_ids` JSON encode/decode (`{mid,id}` entries, at most
//     MaxCachedIDs per keyword) and the fresh/expired boundary (`isFresh` is
//     `updated_at + cache_minutes*60 > now`, `clearExpiredCache` deletes
//     `updated_at <= now - cache_minutes*60`);
//   - the two write paths with SQL in-place `hit_count = hit_count + 1` — the
//     fresh-hit UPDATE and the rebuild INSERT ... ON DUPLICATE KEY UPDATE — so
//     concurrent hits never lose counts (no read-modify-write).
//
// Meili hits never write this table: the Meili gateway slice runs first and, on
// a hit, returns the ordered ids without ever reaching this package. This slice
// is only invoked on the MySQL fallback path, and its read path never writes —
// a miss only reports `hit=false`, leaving the rebuild+Write to the caller, so
// a Meili hit (or any path that skips the rebuild) leaves `vod_search`
// untouched. See the D04 task acceptance "Meili 命中不写本表".
//
// Persistence is expressed through the Store interface (see service.go) so the
// integrator can bind the real `vod_search` table without editing this package;
// a GORM adapter is in store.go and tests run against an in-memory store and a
// temp-file SQLite database. No Valkey, network or real data is touched.
package l2cache

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// CacheField is the fixed value written to `vod_search.field`, mirroring v11
// SearchService::CACHE_FIELD. It is record-only: the column does not
// participate in the cache lookup (search_key already fully identifies the row).
const CacheField = "name|sub|en"

// MaxCachedIDs is the most ids a single keyword's `vod_search.result_ids` row
// caches, mirroring v11 SearchService::MAX_CACHED_IDS (and the rebuild slice's
// MaxCachedIDs; kept local so this package stays self-contained).
const MaxCachedIDs = 2000

// Profile is the search match profile (匹配轮廓) that distinguishes cache rows,
// mirroring v11 SearchMatchProfile.
type Profile string

const (
	// ProfileNative is the v11 native profile: search_key = md5(word +
	// matchIdentity), where matchIdentity is "" for the default match columns.
	ProfileNative Profile = "native"
	// ProfileLegacyIndex is the v10 legacy index profile: search_key =
	// md5("index:" + word).
	ProfileLegacyIndex Profile = "index"
	// ProfileLegacySuggest is the v10 legacy suggest profile: search_key =
	// md5("suggest:" + word).
	ProfileLegacySuggest Profile = "suggest"
)

// MatchColumns is the native match-column config that shapes the match profile
// identity, mirroring v11 matchCacheIdentity's three keys: search.match_vod,
// search.match_art, search.match_manga.
type MatchColumns struct {
	Vod   []string
	Art   []string
	Manga []string
}

// DefaultMatchColumns is the v11 default match-column config (vod/art add
// en+sub, manga name only). A MatchColumns equal to this yields an empty match
// identity, so native keys collapse to md5(word). Treat it as read-only.
var DefaultMatchColumns = MatchColumns{
	Vod:   []string{"en", "sub"},
	Art:   []string{"en", "sub"},
	Manga: []string{},
}

// matchConfigJSON fixes the JSON key order for the native match identity so the
// sha256 bytes match v11 matchCacheIdentity's json_encode exactly
// (`{"match_vod":...,"match_art":...,"match_manga":...}` — PHP preserves the
// $defaults insertion order; a Go map would sort keys alphabetically and
// produce a different hash).
type matchConfigJSON struct {
	MatchVod   []string `json:"match_vod"`
	MatchArt   []string `json:"match_art"`
	MatchManga []string `json:"match_manga"`
}

// MatchIdentity returns the native match-profile identity suffix, mirroring v11
// SearchService::matchCacheIdentity: "" when cfg equals the default match
// columns, otherwise ":" + sha256(json(cfg)). The caller passes the result as
// the identity argument to Key for the native profile.
func MatchIdentity(cfg MatchColumns) string {
	// An absent (nil) slice falls back to that field's default, mirroring v11
	// matchCacheIdentity's `$config[$key] ?? $default`.
	vod := cfg.Vod
	if vod == nil {
		vod = DefaultMatchColumns.Vod
	}
	art := cfg.Art
	if art == nil {
		art = DefaultMatchColumns.Art
	}
	manga := cfg.Manga
	if manga == nil {
		manga = DefaultMatchColumns.Manga
	}
	if slicesEqual(vod, DefaultMatchColumns.Vod) &&
		slicesEqual(art, DefaultMatchColumns.Art) &&
		slicesEqual(manga, DefaultMatchColumns.Manga) {
		return ""
	}
	// Normalize nil to an empty slice so json.Marshal emits `[]` (not `null`),
	// matching PHP's json_encode of an empty array.
	if vod == nil {
		vod = []string{}
	}
	if art == nil {
		art = []string{}
	}
	if manga == nil {
		manga = []string{}
	}
	raw, _ := json.Marshal(matchConfigJSON{MatchVod: vod, MatchArt: art, MatchManga: manga})
	sum := sha256.Sum256(raw)
	return ":" + hex.EncodeToString(sum[:])
}

// Key returns the `vod_search` primary key (`search_key`) for a keyword and
// match profile, mirroring v11 resolveOrderedIds:
//
//   - ProfileNative: md5(word + identity), where identity is MatchIdentity(cfg)
//     ("" for the default match columns). identity is ignored for legacy
//     profiles.
//   - ProfileLegacyIndex / ProfileLegacySuggest: md5(profile + ":" + word).
//
// The 32 lowercase hex chars are stored in the char(32) ascii_bin primary key.
func Key(word string, profile Profile, identity string) string {
	switch profile {
	case ProfileLegacyIndex, ProfileLegacySuggest:
		return md5Hex(string(profile) + ":" + word)
	default: // native (and any unknown value folds to native, like v11's else branch)
		return md5Hex(word + identity)
	}
}

// ResultID is one cached `{mid, id}` candidate entry — the unit stored in
// `vod_search.result_ids`. The pair identifies exactly one content row across
// the seven searchable modules. It is shape-compatible with the rebuild slice's
// OrderedID so the integrator can convert between them directly.
type ResultID struct {
	Mid int8  `json:"mid"`
	ID  int32 `json:"id"`
}

// EncodeResultIDs serializes ids into the `vod_search.result_ids` JSON payload:
// an array of `{mid,id}` objects, truncated to MaxCachedIDs entries. The JSON
// carries no HTML/unicode/slash escaping divergence from v11's
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES because the entries are
// integers only. json.Marshal cannot fail for this shape.
func EncodeResultIDs(ids []ResultID) string {
	if len(ids) > MaxCachedIDs {
		ids = ids[:MaxCachedIDs]
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// DecodeResultIDs parses a `vod_search.result_ids` JSON payload back into the
// ordered id list, mirroring v11 decodeIds' defensive shape: an empty or
// non-decodable payload yields an empty list, and entries missing a usable
// (positive) mid or id are dropped. Values are decoded as strict integers (a
// float/string/negative id is rejected rather than cast), which is stricter
// than v11's (int) cast but never matters for payloads this package wrote.
func DecodeResultIDs(raw string) []ResultID {
	if raw == "" {
		return nil
	}
	var ids []ResultID
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	var out []ResultID
	for _, id := range ids {
		if id.Mid > 0 && id.ID > 0 {
			out = append(out, id)
		}
	}
	return out
}

// Row is one `vod_search` row in the domain shape (see service.go's Store for
// how it is persisted). LastHitAt/UpdatedAt use the zero time to mean NULL.
type Row struct {
	SearchKey   string
	Word        string
	Field       string
	HitCount    int64
	ResultCount int
	ResultIDs   []ResultID
	LastHitAt   time.Time
	UpdatedAt   time.Time
}

// IsFresh reports whether a row updated at updatedAt is still fresh at now under
// cacheMinutes, mirroring v11 isFresh: updatedAt + cacheMinutes*60 > now
// (strictly greater). cacheMinutes is clamped to at least 1 (v11 max(1, ...)).
// A zero (NULL) updatedAt is never fresh.
func IsFresh(updatedAt time.Time, cacheMinutes int, now time.Time) bool {
	return updatedAt.Add(time.Duration(clampMinutes(cacheMinutes)) * time.Minute).After(now)
}

// ExpiryCutoff returns the clearExpiredCache delete boundary: now - cacheMinutes
// minutes (cacheMinutes clamped to at least 1). Rows with updated_at <= cutoff
// are expired — the exact complement of IsFresh, so together they partition
// every row with no gap or overlap (v11 clearExpiredCache vs isFresh).
func ExpiryCutoff(cacheMinutes int, now time.Time) time.Time {
	return now.Add(-time.Duration(clampMinutes(cacheMinutes)) * time.Minute)
}

// clampMinutes mirrors v11 max(1, cache_minutes).
func clampMinutes(cacheMinutes int) int {
	if cacheMinutes < 1 {
		return 1
	}
	return cacheMinutes
}

// md5Hex returns the 32-char lowercase hex md5 of s.
func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// slicesEqual reports element-wise equality, treating nil and empty as equal
// (so a nil MatchColumns slice still matches an empty default slice).
func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
