// Package typevisibility implements the D03 catalog type-web-page slice: the
// front-end category page data model and its visibility/404 rules, plus the
// per-language fallback and the hreflang alternate language set.
//
// It mirrors v11 TypeService::webPage / buildWebPage / flattenCatalogRows /
// translatedLangs / formatPublic
// (app/common/service/TypeService.php:910,930,1004,1030,1444) and the language
// rules those methods rely on:
//
//   - WebPage(en, lang) looks the type up by `en` (trimmed and lower-cased,
//     matching the case-insensitive `type.en` collation) among enabled rows
//     (status=1). A missing or disabled type yields a nil page — the HTTP/SSR
//     adapter maps that to 404 (v11 abort(404)).
//   - When the type has a parent (pid != 0), a parent row that exists but is
//     disabled (status != 1) makes the whole page 404 too (v11 独立审核第一轮
//     P2.6, WebTypeHttpTest「父分类 status=0 时，子分类页返回 404」). A pid
//     pointing at a missing row leaves parent nil and does not 404 — reproduced
//     as-is from TypeService::buildWebPage.
//   - The "category" filter row is every enabled type of the same mid flattened
//     to one dimension: top-level types (sort ASC) each followed by their own
//     children (sort ASC). Disabled types are excluded.
//   - Name/SEO fields resolve per language: the default language always uses
//     the main-table columns (never "falls back"); a non-default language uses
//     its type_i18n translation and, when absent or empty, falls back to the
//     default-language value with the corresponding `*_fallback` flag set
//     (v11 formatPublic pick).
//   - TranslatedLangs returns the default language plus every other language
//     that has a non-empty type_i18n name for the type — the input for the web
//     page's hreflang alternates. A language with no translation is therefore
//     never published as an alternate (WebTypeHttpTest「alternates 不含 ja」).
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `type` / `type_i18n` tables
// without touching this package. Tests run against the in-memory store with
// synthetic values only; no database, network or real data is involved.
//
// Out of scope for this slice (kept for later slices / cross-domain wiring):
// the Valkey read-through cache (webPage's CACHE_TTL=300 and the `type` domain
// versioned keys; v11 reads through CacheKey and degrades to a direct query
// when Valkey is unavailable — the integrator's concern), the `en` alias
// fallback through UrlRuleService::resolveTypeAliasFallback, the language-prefix
// gate (un-enabled language prefixes 404 in the controller, app/web/
// controller/Type.php:146 — D05 SSR's concern), the content-list query filters,
// popedom filtering, and the page-cache/canonical/alternate URL assembly. The
// enabled-language set (ConfigService lang.enabled) and the default language
// (lang.default) are supplied by D01 and passed in as arguments here.
package typevisibility

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// phpTrimChars is PHP trim()'s default character list, used by
// TypeService::webPage's `strtolower(trim($en))`.
const phpTrimChars = " \t\n\r\x00\x0B"

// TypeRow is the view of a `type` row the web-page slice needs. Status
// distinguishes enabled (1) from disabled (0); only enabled rows are returned
// for a page and only enabled rows appear in the flattened "category" row.
type TypeRow struct {
	ID       int32
	Name     string
	En       string
	Sort     int32
	Mid      int8
	Pid      int32
	Status   int8
	Logo     string
	Pic      string
	SeoTitle string
	SeoKey   string
	SeoDes   string
}

// Translation is the view of a `type_i18n` row the fallback slice needs. The
// web page only reads the translated name and SEO fields; status/source carry
// no information for public-read resolution (v11 forTypesInLang returns the
// full row but formatPublic only reads name/seo_*).
type Translation struct {
	Name     string
	SeoTitle string
	SeoKey   string
	SeoDes   string
}

// TypePublic is the language-resolved public view of a type row (v11
// formatPublic): id/en/sort/mid/pid are pass-through, and name/seo_* carry the
// resolved value plus a `*_fallback` flag. Logo/pic are added by the web-page
// slice on top of this view (TypeNode), matching buildWebPage's `+ ['logo'=>…,
// 'pic'=>…]`.
type TypePublic struct {
	ID               int32
	En               string
	Sort             int32
	Mid              int8
	Pid              int32
	Name             string
	NameFallback     bool
	SeoTitle         string
	SeoTitleFallback bool
	SeoKey           string
	SeoKeyFallback   bool
	SeoDes           string
	SeoDesFallback   bool
}

// TypeNode is the web-page entry for the current type and each flattened
// category row: the language-resolved public fields plus the logo/pic the
// template renders.
type TypeNode struct {
	TypePublic
	Logo string
	Pic  string
}

// ParentRef is the trimmed parent reference returned by the web page (v11
// buildWebPage's parent array): only the identity, alias, resolved name and its
// fallback flag — no SEO/logo/pic.
type ParentRef struct {
	ID           int32
	En           string
	Name         string
	NameFallback bool
}

// WebPage is the category page payload (v11 buildWebPage's return shape): the
// current type, the flattened same-mid category row (children), and the parent
// reference (nil for top-level types).
type WebPage struct {
	Type     TypeNode
	Children []TypeNode
	Parent   *ParentRef
}

// Store is the persistence boundary for the web-page slice. A GORM adapter
// implements it in production against the `type` / `type_i18n` tables;
// MemoryStore backs tests and local dev.
type Store interface {
	// FindEnabledByEn returns the enabled type (status=1) whose en matches
	// case-insensitively (mirroring the `utf8mb4_0900_ai_ci` column collation),
	// or nil when no enabled row matches. The en is already trimmed and
	// lower-cased by the service.
	FindEnabledByEn(ctx context.Context, en string) (*TypeRow, error)
	// FindByID returns the type with the given id regardless of status, or nil
	// when it does not exist. The web-page slice uses it for the parent lookup.
	FindByID(ctx context.Context, id int32) (*TypeRow, error)
	// CatalogRows returns the enabled types (status=1) of the given mid.
	// Ordering is not required: the service sorts and flattens them.
	CatalogRows(ctx context.Context, mid int8) ([]TypeRow, error)
	// Translations returns the type_i18n rows for the given ids in lang, keyed
	// by type_id. A translation with an empty name is still returned; the
	// service treats an empty value as "no translation" and falls back, matching
	// v11 formatPublic's null-or-empty check.
	Translations(ctx context.Context, ids []int32, lang string) (map[int32]Translation, error)
	// TranslationNames returns the type_i18n name for every language that has a
	// translation row for the type, keyed by lang. It backs TranslatedLangs.
	TranslationNames(ctx context.Context, id int32) (map[string]string, error)
}

// Service implements the D03 category web-page slice.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// WebPage builds the category page for en in lang (defaultLang is the site's
// configured default language). It returns a nil page — mapped by the caller to
// HTTP 404 — when:
//
//   - no enabled type matches en (missing or status != 1), or
//   - the type's parent exists but is disabled (parent.status != 1, v11 P2.6).
//
// A parent id that does not resolve to a row leaves Parent nil and still yields
// a page (reproduced from TypeService::buildWebPage). A non-nil error reports a
// store failure only.
func (s *Service) WebPage(ctx context.Context, en, lang, defaultLang string) (*WebPage, error) {
	en = strings.ToLower(strings.Trim(en, phpTrimChars))

	t, err := s.store.FindEnabledByEn(ctx, en)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, nil
	}

	useDefault := lang == defaultLang
	translations := map[int32]Translation{}
	if !useDefault {
		translations, err = s.store.Translations(ctx, []int32{t.ID}, lang)
		if err != nil {
			return nil, err
		}
	}

	rows, err := s.store.CatalogRows(ctx, t.Mid)
	if err != nil {
		return nil, err
	}

	if !useDefault && len(rows) > 0 {
		ids := make([]int32, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		more, err := s.store.Translations(ctx, ids, lang)
		if err != nil {
			return nil, err
		}
		for id, tr := range more {
			translations[id] = tr
		}
	}

	children := buildChildren(rows, lang, defaultLang, translations)

	var parent *ParentRef
	if t.Pid != 0 {
		parentRow, err := s.store.FindByID(ctx, t.Pid)
		if err != nil {
			return nil, err
		}
		if parentRow != nil && parentRow.Status != 1 {
			return nil, nil
		}
		if parentRow != nil {
			parentTranslations := map[int32]Translation{}
			if !useDefault {
				parentTranslations, err = s.store.Translations(ctx, []int32{parentRow.ID}, lang)
				if err != nil {
					return nil, err
				}
			}
			p := formatPublic(*parentRow, lang, defaultLang, parentTranslations)
			parent = &ParentRef{ID: p.ID, En: p.En, Name: p.Name, NameFallback: p.NameFallback}
		}
	}

	return &WebPage{
		Type: TypeNode{
			TypePublic: formatPublic(*t, lang, defaultLang, translations),
			Logo:       t.Logo,
			Pic:        t.Pic,
		},
		Children: children,
		Parent:   parent,
	}, nil
}

// TranslatedLangs returns the languages the web page should publish as hreflang
// alternates for the type: the default language always first, followed by every
// other language that has a non-empty type_i18n name (ascending for
// determinism). A language without a translation is excluded, so a single-
// language page never publishes an untranslated alternate (WebTypeHttpTest
// 「alternates 不含 ja」).
func (s *Service) TranslatedLangs(ctx context.Context, typeID int32, defaultLang string) ([]string, error) {
	langs := []string{defaultLang}
	names, err := s.store.TranslationNames(ctx, typeID)
	if err != nil {
		return nil, err
	}

	var extra []string
	for lang, name := range names {
		if lang != defaultLang && name != "" {
			extra = append(extra, lang)
		}
	}
	sort.Strings(extra)
	return append(langs, extra...), nil
}

// buildChildren flattens the same-mid enabled rows to one dimension — top-level
// types (sort ASC) each followed by their own children (sort ASC) — and applies
// the language resolution, matching v11 flattenCatalogRows + buildWebPage.
func buildChildren(rows []TypeRow, lang, defaultLang string, translations map[int32]Translation) []TypeNode {
	flat := flattenCatalogRows(rows)
	out := make([]TypeNode, len(flat))
	for i, r := range flat {
		out[i] = TypeNode{
			TypePublic: formatPublic(r, lang, defaultLang, translations),
			Logo:       r.Logo,
			Pic:        r.Pic,
		}
	}
	return out
}

// flattenCatalogRows mirrors v11 TypeService::flattenCatalogRows: group the
// already sort-ordered rows by pid, then emit each top-level row (pid=0)
// followed by its own children, so the flat list is top-level-first in sort
// order with each parent immediately followed by its children.
func flattenCatalogRows(rows []TypeRow) []TypeRow {
	sortCatalogRows(rows)

	byParent := make(map[int32][]TypeRow)
	var topLevel []TypeRow
	for _, r := range rows {
		if r.Pid == 0 {
			topLevel = append(topLevel, r)
		} else {
			byParent[r.Pid] = append(byParent[r.Pid], r)
		}
	}

	flat := make([]TypeRow, 0, len(rows))
	for _, top := range topLevel {
		flat = append(flat, top)
		flat = append(flat, byParent[top.ID]...)
	}
	return flat
}

// sortCatalogRows orders rows by sort ASC, id ASC in place. v11 orders only by
// `sort ASC`; the id tie-breaker keeps equal-sort rows deterministic (the same
// convention as buildPublicTree's `order('sort')->order('id')`).
func sortCatalogRows(rows []TypeRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Sort != rows[j].Sort {
			return rows[i].Sort < rows[j].Sort
		}
		return rows[i].ID < rows[j].ID
	})
}

// formatPublic resolves a row's name and SEO fields for lang, mirroring v11
// TypeService::formatPublic's pick: the default language always uses the
// main-table value (never flagged as fallback); a non-default language uses the
// translation when present and non-empty, otherwise the main-table value with
// the fallback flag set.
func formatPublic(r TypeRow, lang, defaultLang string, translations map[int32]Translation) TypePublic {
	useDefault := lang == defaultLang
	tr := translations[r.ID]

	name, nameFallback := pick(useDefault, r.Name, tr.Name)
	seoTitle, seoTitleFallback := pick(useDefault, r.SeoTitle, tr.SeoTitle)
	seoKey, seoKeyFallback := pick(useDefault, r.SeoKey, tr.SeoKey)
	seoDes, seoDesFallback := pick(useDefault, r.SeoDes, tr.SeoDes)

	return TypePublic{
		ID:               r.ID,
		En:               r.En,
		Sort:             r.Sort,
		Mid:              r.Mid,
		Pid:              r.Pid,
		Name:             name,
		NameFallback:     nameFallback,
		SeoTitle:         seoTitle,
		SeoTitleFallback: seoTitleFallback,
		SeoKey:           seoKey,
		SeoKeyFallback:   seoKeyFallback,
		SeoDes:           seoDes,
		SeoDesFallback:   seoDesFallback,
	}
}

// pick mirrors v11 formatPublic's inner pick: use the default value when the
// language is the default language or when there is no (or an empty)
// translation; otherwise use the translation. The second result is the
// `*_fallback` flag, true only when a non-default language falls back to the
// default-language value.
func pick(useDefault bool, base, tr string) (string, bool) {
	if useDefault || tr == "" {
		return base, !useDefault
	}
	return tr, false
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	byID map[int32]*TypeRow
	byEn map[string]*TypeRow
	i18n map[int32]map[string]Translation
	next int32
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...TypeRow) *MemoryStore {
	m := &MemoryStore{
		byID: make(map[int32]*TypeRow, len(seed)),
		byEn: make(map[string]*TypeRow, len(seed)),
		i18n: make(map[int32]map[string]Translation),
		next: 1,
	}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

// insert stores a defensive copy of r and advances the id counter.
func (m *MemoryStore) insert(r TypeRow) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
}

// SetTranslation records a type_i18n row for (id, lang). It is a test/dev
// helper. An empty name still records the row (the service treats empty as "no
// translation"), matching v11 forTypesInLang which keeps the row regardless of
// name.
func (m *MemoryStore) SetTranslation(id int32, lang string, tr Translation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.i18n[id] == nil {
		m.i18n[id] = make(map[string]Translation)
	}
	m.i18n[id][lang] = tr
}

// FindEnabledByEn implements Store.
func (m *MemoryStore) FindEnabledByEn(_ context.Context, en string) (*TypeRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.byEn[strings.ToLower(en)]; ok && t.Status == 1 {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id int32) (*TypeRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.byID[id]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

// CatalogRows implements Store.
func (m *MemoryStore) CatalogRows(_ context.Context, mid int8) ([]TypeRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TypeRow, 0, len(m.byID))
	for _, t := range m.byID {
		if t.Status == 1 && t.Mid == mid {
			out = append(out, *t)
		}
	}
	return out, nil
}

// Translations implements Store.
func (m *MemoryStore) Translations(_ context.Context, ids []int32, lang string) (map[int32]Translation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[int32]Translation, len(ids))
	for _, id := range ids {
		if src := m.i18n[id]; src != nil {
			if tr, ok := src[lang]; ok {
				out[id] = tr
			}
		}
	}
	return out, nil
}

// TranslationNames implements Store.
func (m *MemoryStore) TranslationNames(_ context.Context, id int32) (map[string]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]string)
	if src := m.i18n[id]; src != nil {
		for lang, tr := range src {
			out[lang] = tr.Name
		}
	}
	return out, nil
}
