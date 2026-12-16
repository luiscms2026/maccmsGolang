package adminlog

import (
	"context"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
)

const (
	// vodMid is the v11 MID_MAP['vod'] value stored in the `{mid,id}` entries
	// the collect callback prepends into vod_search.result_ids.
	vodMid int8 = 1

	// CollectTopRows mirrors v11 SearchService::COLLECT_TOP_ROWS: the hottest
	// vod_search rows (ordered by hit_count DESC, last_hit_at DESC) the
	// callback inspects per ingest. The 1-hour in-memory reuse of that list
	// (COLLECT_TOP_ROWS_TTL) is a performance optimization left to the
	// integrator; reading it fresh each call is always correct.
	CollectTopRows = 50000
)

// VodRow is the new vod's matchable columns, mirroring appendCollectedVod's
// `$vod['name']`/`$vod['en']`/`$vod['sub']`. Only these columns participate in
// matching — tag/actor/director relations are intentionally not consulted at
// ingest time (v10 also looks only at these columns).
type VodRow struct {
	Name string
	En   string
	Sub  string
}

// column returns the vod field for a match column name ("name"/"en"/"sub"); an
// unknown column yields the empty string (v11 falls back to an empty value).
func (v VodRow) column(name string) string {
	switch name {
	case "name":
		return v.Name
	case "en":
		return v.En
	case "sub":
		return v.Sub
	default:
		return ""
	}
}

// CollectConfig carries the search config appendCollectedVod reads. Nil vs
// empty slices are distinguished to mirror v11's `??` defaults:
//
//   - Optimise nil (absent) resolves to the v11 default ["frontend","collect"]
//     (collect enabled); a non-nil Optimise is used verbatim, so an empty
//     slice disables the callback.
//   - MatchVod nil (absent) resolves to the default ["en","sub"] native
//     columns; an empty slice means name-only matching (and a non-default cache
//     identity).
type CollectConfig struct {
	Optimise   []string
	MatchVod   []string
	MatchArt   []string
	MatchManga []string
}

// VariantsFunc expands a keyword into its search variants, mirroring v11
// ChineseVariants::variants: the trimmed word, the whitespace-compacted word,
// then the t2s/s2t conversions (deduped, order preserved). The default returns
// the first two; the simplified/traditional conversions need the OpenCC tables
// and are injected by the integrator via SetVariants.
type VariantsFunc func(word string) []string

// DomainInvalidator is the cache invalidation boundary (v11
// CacheKey::bumpDomain('search')): after any row changed, the search response
// cache is invalidated so the next search reflects the prepended vod. A bump
// failure propagates (v11 bumpDomain is a write path that does not swallow
// errors).
type DomainInvalidator interface {
	// Bump bumps the search cache domain.
	Bump(ctx context.Context) error
}

// CacheRow is one vod_search row read by the collect callback: its search_key
// and word. The match profile is recovered from search_key by hashing word
// against each profile key (profileForSearchKey).
type CacheRow struct {
	SearchKey string
	Word      string
}

// Store is the persistence boundary for AppendCollectedVod: reading the top
// vod_search rows and prepending a vod id into a row's result_ids. Binding the
// real vod_search table is the integrator's job (the full GORM model and the
// JSON result_ids encoding are owned by the l2cache package); tests use an
// in-memory double.
type Store interface {
	// TopRows returns up to limit vod_search rows (search_key, word) ordered by
	// hit_count DESC, last_hit_at DESC (v11 collectTopRows). limit < 1 means no
	// limit.
	TopRows(ctx context.Context, limit int) ([]CacheRow, error)

	// ResultIDs returns the cached result_ids for searchKey; found is false
	// when no such search_key exists (the row was deleted after TopRows).
	ResultIDs(ctx context.Context, searchKey string) ([]l2cache.ResultID, bool, error)

	// PutResultIDs overwrites the row's result_ids and result_count with ids.
	PutResultIDs(ctx context.Context, searchKey string, ids []l2cache.ResultID) error
}

// Collector implements AppendCollectedVod.
type Collector struct {
	store      Store
	invalidate DomainInvalidator
	cfg        CollectConfig
	variants   VariantsFunc
}

// NewCollector returns a Collector backed by store and invalidate, reading cfg.
// The variant expansion defaults to defaultVariants (trim + compact); call
// SetVariants to inject the t2s/s2t conversions. store and invalidate must be
// non-nil.
func NewCollector(store Store, invalidate DomainInvalidator, cfg CollectConfig) *Collector {
	return &Collector{
		store:      store,
		invalidate: invalidate,
		cfg:        cfg,
		variants:   defaultVariants,
	}
}

// SetVariants wires the keyword variant expansion (v11 ChineseVariants::variants).
// A nil f resets to the default (trim + compact).
func (c *Collector) SetVariants(f VariantsFunc) {
	if f == nil {
		f = defaultVariants
	}
	c.variants = f
}

// AppendCollectedVod implements the D10 collect-ingest callback (v11
// SearchService::appendCollectedVod): when search.vod_search_optimise contains
// "collect" and vodID >= 1, it inspects the hottest vod_search rows and, for
// each whose keyword matches the new vod's name/en/sub columns, prepends
// `{mid:1, id:vodID}` to result_ids (already present → no write, so replay is
// idempotent) and bumps the search cache domain once if any row changed.
func (c *Collector) AppendCollectedVod(ctx context.Context, vodID int64, vod VodRow) error {
	if vodID < 1 || !optimiseContainsCollect(c.cfg.Optimise) {
		return nil
	}

	rows, err := c.store.TopRows(ctx, CollectTopRows)
	if err != nil {
		return err
	}

	identity := l2cache.MatchIdentity(l2cache.MatchColumns{
		Vod: c.cfg.MatchVod, Art: c.cfg.MatchArt, Manga: c.cfg.MatchManga,
	})

	changed := false
	for _, row := range rows {
		if row.Word == "" {
			continue
		}
		profile, ok := profileForSearchKey(row.Word, identity, row.SearchKey)
		if !ok {
			continue
		}
		if !vodMatchesWord(vod, row.Word, profile, c.cfg.MatchVod, c.variants) {
			continue
		}
		ids, found, err := c.store.ResultIDs(ctx, row.SearchKey)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		newIDs, didChange := PrependVodID(ids, vodID)
		if !didChange {
			continue
		}
		if err := c.store.PutResultIDs(ctx, row.SearchKey, newIDs); err != nil {
			return err
		}
		changed = true
	}

	if changed {
		return c.invalidate.Bump(ctx)
	}
	return nil
}

// optimiseContainsCollect reports whether search.vod_search_optimise contains
// "collect", mirroring v11's in_array('collect', $optimise ?? ['frontend',
// 'collect']): a nil (absent) Optimise resolves to the default (which includes
// "collect"); a non-nil Optimise is used verbatim.
func optimiseContainsCollect(optimise []string) bool {
	if optimise == nil {
		optimise = []string{"frontend", "collect"}
	}
	for _, o := range optimise {
		if o == "collect" {
			return true
		}
	}
	return false
}

// profileForSearchKey recovers the match profile of a vod_search row by hashing
// its word against each profile's search_key construction (v11
// appendCollectedVod's match() over the three md5 forms); an unknown key yields
// ok=false and is skipped.
func profileForSearchKey(word, identity, searchKey string) (l2cache.Profile, bool) {
	switch searchKey {
	case l2cache.Key(word, l2cache.ProfileNative, identity):
		return l2cache.ProfileNative, true
	case l2cache.Key(word, l2cache.ProfileLegacyIndex, ""):
		return l2cache.ProfileLegacyIndex, true
	case l2cache.Key(word, l2cache.ProfileLegacySuggest, ""):
		return l2cache.ProfileLegacySuggest, true
	default:
		return "", false
	}
}

// vodMatchesWord reports whether any of word's variants appears
// case-insensitively in any of the vod's match columns for the profile,
// mirroring v11 vodMatchesWord (mb_stripos over ChineseVariants::variants ×
// matchColumns('vod', $profile)).
func vodMatchesWord(vod VodRow, word string, profile l2cache.Profile, matchVod []string, variants VariantsFunc) bool {
	for _, variant := range expandVariants(word, variants) {
		if variant == "" {
			continue
		}
		for _, col := range vodMatchColumns(profile, matchVod) {
			value := vod.column(col)
			if value != "" && containsFold(value, variant) {
				return true
			}
		}
	}
	return false
}

// vodMatchColumns returns the vod match columns for a profile, mirroring v11
// matchColumns('vod', $profile): the legacy index/suggest profiles match
// name+en only; the native profile matches name plus the configured en/sub
// columns (nil → the default ["en","sub"], deduped, "name" always first).
func vodMatchColumns(profile l2cache.Profile, matchVod []string) []string {
	switch profile {
	case l2cache.ProfileLegacyIndex, l2cache.ProfileLegacySuggest:
		return []string{"name", "en"}
	default: // native (unknown profiles fold to native, like v11's else branch)
		cols := []string{"name"}
		seen := map[string]bool{"name": true}
		if matchVod == nil {
			matchVod = []string{"en", "sub"}
		}
		for _, c := range matchVod {
			if (c == "en" || c == "sub") && !seen[c] {
				cols = append(cols, c)
				seen[c] = true
			}
		}
		return cols
	}
}

// PrependVodID prepends {mid:1, id:vodID} to ids, mirroring v11
// prependCachedId: if the entry is already present it returns the slice
// unchanged with changed=false (replay idempotent); otherwise the new entry is
// placed first and the result truncated to l2cache.MaxCachedIDs. The id is
// narrowed to int32 because vod_search.result_ids ids are int32 across the
// search domain (l2cache.ResultID / rebuild.OrderedID).
func PrependVodID(ids []l2cache.ResultID, vodID int64) ([]l2cache.ResultID, bool) {
	id := int32(vodID)
	for _, e := range ids {
		if e.Mid == vodMid && e.ID == id {
			return ids, false
		}
	}
	out := make([]l2cache.ResultID, 0, len(ids)+1)
	out = append(out, l2cache.ResultID{Mid: vodMid, ID: id})
	out = append(out, ids...)
	if len(out) > l2cache.MaxCachedIDs {
		out = out[:l2cache.MaxCachedIDs]
	}
	return out, true
}

// expandVariants runs the variant expansion, defaulting to defaultVariants.
func expandVariants(word string, variants VariantsFunc) []string {
	if variants == nil {
		variants = defaultVariants
	}
	return variants(word)
}

// defaultVariants returns the trimmed word and its whitespace-compacted form
// (deduped, order preserved) — the deterministic part of v11
// ChineseVariants::variants. The t2s/s2t conversions are the integrator's
// concern (OpenCC tables) and are injected via SetVariants.
func defaultVariants(word string) []string {
	word = strings.TrimSpace(word)
	if word == "" {
		return nil
	}
	compact := strings.Join(strings.Fields(word), "")
	out := []string{word}
	if compact != "" && compact != word {
		out = append(out, compact)
	}
	return out
}

// containsFold reports whether s contains substr case-insensitively, the Go
// equivalent of mb_stripos($s, $substr) !== false for search matching:
// strings.ToLower applies Unicode case folding (a no-op for Han characters).
func containsFold(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}
