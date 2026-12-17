package public

import (
	"context"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
)

// pageMax mirrors v11 Pagination::PAGE_MAX (1e9): page is 1..1e9 and per_page
// is 1..100 (VodPublicListValidate).
const pageMax = 1_000_000_000

// listPerPageMax is the per_page upper bound (VodPublicListValidate between:1,100).
const listPerPageMax = 100

// Service implements the D02 public vod read slice (v11 VodPublicService::list
// and ::detail, app/common/service/VodPublicService.php:241/301): `GET
// /api/vods` and `GET /api/vods/{id}`. It only ever reads visible films
// (status==1 AND recycled_at IS NULL) and enriches rows with the requested
// language's i18n (falling back to the default language and setting the
// *_fallback flags).
//
// It is a Store-interface + MemoryStore slice only: no HTTP adapter, no cache,
// no Meili, no GORM adapter (those belong to the integrator; see doc.go for the
// full deferred list). `identity`-driven behaviours (the type_id 403 gate and
// the present() access gating) are not part of this slice.
type Service struct {
	store Store
	rng   *rand.Rand
}

// New returns a Service backed by store. The rnd order uses rng; tests may
// replace the unexported rng field for determinism.
func New(store Store) *Service {
	return &Service{store: store, rng: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

// visible is the public visibility predicate: status==1 (已审) AND
// recycled_at IS NULL (not in the recycle bin). This is the exact v11
// `visibleQuery()` core (`where('status', 1)->whereNull('recycled_at')`); the
// cross-domain exclusions (disabled types, popedom_filter, kanjutheme midnight)
// are applied by the integrator and are out of this slice's data sources.
func visible(status int, recycledAt *time.Time) bool {
	return status == int(publish.StatusApproved) && recycledAt == nil
}

// List mirrors v11 VodPublicService::list: enforce the filter whitelist and
// shape validation (422), read only visible films, apply the whitelisted
// filters, order and paginate, and enrich each item with the requested
// language's i18n (name/sub/remarks fallback to the default language with the
// *_fallback flags).
func (s *Service) List(ctx context.Context, raw map[string]any, lang, defaultLang string) (*ListResult, error) {
	f, err := NewFilter(raw)
	if err != nil {
		return nil, err
	}
	page, perPage, err := pagination(raw)
	if err != nil {
		return nil, err
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}

	rows = applyMainFilters(rows, f)

	// Cross-table filters (wd/actor/director) need the persons split table.
	parts, err := s.store.Parts(ctx, vodIDs(rows))
	if err != nil {
		return nil, err
	}
	rows = applyCrossFilters(rows, f, parts)

	sortRows(rows, f, s.rng)

	total := len(rows)
	pageRows := paginate(rows, page, perPage)
	items := formatListItems(pageRows, parts, lang, defaultLang)

	return &ListResult{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// Detail mirrors v11 VodPublicService::detail (app/common/service/
// VodPublicService.php:301): the visible main row plus the split-table i18n/
// person/plot enrichment. An unknown id and an invisible row (status!=1 or
// recycled) both yield ErrNotFound (404 not_found) — v11 does not distinguish
// them.
func (s *Service) Detail(ctx context.Context, id uint32, lang, defaultLang string) (*Detail, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil || !visible(row.Status, row.RecycledAt) {
		return nil, ErrNotFound
	}

	parts, err := s.store.Parts(ctx, []uint32{id})
	if err != nil {
		return nil, err
	}

	useDefault := lang == defaultLang
	tr := i18nFor(parts, id, lang)
	item := formatListItem(*row, useDefault, tr)

	content, contentFall := pick(useDefault, row.Content, trField(tr, "content"))
	blurb, blurbFall := pick(useDefault, row.Blurb, trField(tr, "blurb"))

	d := detailFromItem(item)
	d.Content = content
	d.ContentFall = contentFall
	d.Blurb = blurb
	d.BlurbFall = blurbFall
	d.PicSlide = row.PicSlide
	d.Total = row.Total
	d.Serial = row.Serial
	d.TV = row.TV
	d.Weekday = row.Weekday
	d.Duration = row.Duration
	d.Pubdate = row.Pubdate
	d.DoubanID = row.DoubanID
	d.DoubanScore = row.DoubanScore
	d.JumpURL = row.JumpURL
	d.Copyright = row.Copyright
	d.TrySee = row.TrySee
	d.Up = row.Up
	d.Down = row.Down
	d.ScoreNum = row.ScoreNum
	d.Persons = groupPersons(parts.Persons[id])
	d.Plots = plotsFor(parts.Plots[id])
	d.Tags = []string{}
	d.Classes = []string{}
	d.PlaySources = []any{}
	d.DownSources = []any{}

	return &d, nil
}

// pagination reads and validates page (1..1e9, default 1) and per_page (1..100,
// default 20), mirroring VodPublicListValidate. An out-of-range or malformed
// value fails ErrValidationFailed (422).
func pagination(raw map[string]any) (page, perPage int, err error) {
	page, perPage = 1, 20
	if v, ok := raw["page"]; ok {
		n, isInt := strictInt(v)
		if !isInt || n < 1 || n > pageMax {
			return 0, 0, ErrValidationFailed
		}
		page = n
	}
	if v, ok := raw["per_page"]; ok {
		n, isInt := strictInt(v)
		if !isInt || n < 1 || n > listPerPageMax {
			return 0, 0, ErrValidationFailed
		}
		perPage = n
	}
	return page, perPage, nil
}

// applyMainFilters keeps only visible rows and applies the main-table filters.
func applyMainFilters(rows []entity.Vod, f Filter) []entity.Vod {
	out := make([]entity.Vod, 0, len(rows))
	for _, r := range rows {
		if !visible(r.Status, r.RecycledAt) {
			continue
		}
		if f.TypeID != nil && uint32(r.TypeID) != uint32(*f.TypeID) && uint32(r.TypeID1) != uint32(*f.TypeID) {
			continue
		}
		if len(f.Tid) > 0 && !containsUint(f.Tid, uint32(r.TypeID)) && !containsUint(f.Tid, uint32(r.TypeID1)) {
			continue
		}
		if !containsFold(f.Area, r.Area) {
			continue
		}
		if !containsFold(f.VodLang, r.Lang) {
			continue
		}
		if !containsFold(f.State, r.State) {
			continue
		}
		if !containsFold(f.Version, r.Version) {
			continue
		}
		if len(f.Letter) > 0 && !containsFold(f.Letter, r.Letter) {
			continue
		}
		if len(f.Level) > 0 && !containsInt(f.Level, int(r.Level)) {
			continue
		}
		if f.YearMin != nil && (r.Year < *f.YearMin || r.Year > *f.YearMax) {
			continue
		}
		if f.Plot != nil && int(r.HasPlot) != int(*f.Plot) {
			continue
		}
		if f.IsEnd != nil && int(r.IsEnd) != int(*f.IsEnd) {
			continue
		}
		if f.IDsSet && !containsUint(f.IDs, uint32(r.ID)) {
			continue
		}
		if len(f.Name) > 0 && !anyContainsFold(r.Name, f.Name) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// applyCrossFilters applies the filters that need the split tables (wd keyword
// over name/sub/actor and the actor/director person role matches).
func applyCrossFilters(rows []entity.Vod, f Filter, parts *Parts) []entity.Vod {
	out := make([]entity.Vod, 0, len(rows))
	for _, r := range rows {
		if f.Wd != nil && !matchesWd(r, parts, *f.Wd) {
			continue
		}
		if len(f.Actor) > 0 && !matchesPerson(parts, r.ID, 1, f.Actor) {
			continue
		}
		if len(f.Director) > 0 && !matchesPerson(parts, r.ID, 2, f.Director) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// matchesWd mirrors the v11 wd keyword (name/sub/actor substring match). The
// 繁简变体 expansion (ChineseVariants) and the Meili recall path are deferred
// (see doc.go); this is the plain case-insensitive substring form.
func matchesWd(r entity.Vod, parts *Parts, wd string) bool {
	w := strings.ToLower(wd)
	if strings.Contains(strings.ToLower(r.Name), w) || strings.Contains(strings.ToLower(r.Sub), w) {
		return true
	}
	for _, p := range parts.Persons[r.ID] {
		if p.Role == 1 && strings.Contains(strings.ToLower(p.Name), w) {
			return true
		}
	}
	return false
}

// matchesPerson mirrors the v11 actor/director filter: EXISTS a vod_person row
// with the given role whose name matches any term (LIKE %term%, %/_ treated as
// literals — case-insensitive substring).
func matchesPerson(parts *Parts, vodID uint32, role uint8, terms []string) bool {
	for _, p := range parts.Persons[vodID] {
		if p.Role != role {
			continue
		}
		for _, t := range terms {
			if strings.Contains(strings.ToLower(p.Name), strings.ToLower(t)) {
				return true
			}
		}
	}
	return false
}

// sortRows orders rows by the whitelisted order column (id desc tiebreak) or,
// for rnd, a random shuffle. The rnd window narrowing (ContentListRandom) is
// deferred.
func sortRows(rows []entity.Vod, f Filter, rng *rand.Rand) {
	if f.Order == "rnd" {
		rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if c := compareOrder(rows[i], rows[j], f.Order); c != 0 {
			if f.Sort == "asc" {
				return c < 0
			}
			return c > 0
		}
		if f.Sort == "asc" {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].ID > rows[j].ID
	})
}

// compareOrder returns -1/0/1 for (a before/equal/after b) on the order column.
func compareOrder(a, b entity.Vod, order string) int {
	switch order {
	case "id":
		return cmpUint(uint64(a.ID), uint64(b.ID))
	case "hits":
		return cmpUint(uint64(a.Hits), uint64(b.Hits))
	case "hits_day":
		return cmpUint(uint64(a.HitsDay), uint64(b.HitsDay))
	case "hits_week":
		return cmpUint(uint64(a.HitsWeek), uint64(b.HitsWeek))
	case "hits_month":
		return cmpUint(uint64(a.HitsMonth), uint64(b.HitsMonth))
	case "score":
		return cmpFloat(a.Score, b.Score)
	case "up":
		return cmpUint(uint64(a.Up), uint64(b.Up))
	case "down":
		return cmpUint(uint64(a.Down), uint64(b.Down))
	case "level":
		return cmpUint(uint64(a.Level), uint64(b.Level))
	case "time_add":
		return cmpTime(a.CreatedAt, b.CreatedAt)
	default: // "time" -> updated_at
		return cmpTime(a.UpdatedAt, b.UpdatedAt)
	}
}

// paginate returns the rows of page (1-based), clamped to the slice bounds like
// v11 DeferredPage (an over-range page yields an empty page, never a panic).
func paginate(rows []entity.Vod, page, perPage int) []entity.Vod {
	start := (page - 1) * perPage
	if start > len(rows) {
		start = len(rows)
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}

// formatListItems maps the page rows to the v11 public list item shape, applying
// the i18n name/sub/remarks fallback per row.
func formatListItems(rows []entity.Vod, parts *Parts, lang, defaultLang string) []ListItem {
	useDefault := lang == defaultLang
	items := make([]ListItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, formatListItem(r, useDefault, i18nFor(parts, r.ID, lang)))
	}
	return items
}

// i18nFor returns the vod_i18n row for the requested lang, or nil when absent
// (or when the language is the default — v11 skips the i18n query entirely).
func i18nFor(parts *Parts, vodID uint32, lang string) *entity.VodI18n {
	for _, r := range parts.I18n[vodID] {
		if r.Lang == lang {
			return &r
		}
	}
	return nil
}

// formatListItem builds one v11 formatListItem entry with the fallback flags.
func formatListItem(r entity.Vod, useDefault bool, tr *entity.VodI18n) ListItem {
	name, nameFall := pick(useDefault, r.Name, trField(tr, "name"))
	sub, subFall := pick(useDefault, r.Sub, trField(tr, "sub"))
	remarks, remFall := pick(useDefault, r.Remarks, trField(tr, "remarks"))

	return ListItem{
		ID: r.ID, TypeID: r.TypeID, TypeID1: r.TypeID1,
		Name: name, NameFall: nameFall,
		Sub: sub, SubFall: subFall,
		En: r.En, Letter: r.Letter, Pic: r.Pic, PicThumb: r.PicThumb,
		Remarks: remarks, RemFall: remFall,
		Year: r.Year, Area: r.Area, Lang: r.Lang, State: r.State, Version: r.Version,
		Score: r.Score, Hits: r.Hits, HitsDay: r.HitsDay, HitsWeek: r.HitsWeek,
		HitsMonth: r.HitsMonth, IsEnd: r.IsEnd, UpdatedAt: r.UpdatedAt,
	}
}

// pick mirrors v11 VodPublicService::pick (app/common/service/
// VodPublicService.php:1825): when the default language is in use, or the
// translation is absent/empty, return the default value with fallback set to
// !useDefault (true only for a non-default language that lacked a usable
// translation); otherwise return the translation with fallback false.
func pick(useDefault bool, defaultValue string, translated *string) (string, bool) {
	if useDefault || translated == nil || *translated == "" {
		return defaultValue, !useDefault
	}
	return *translated, false
}

// trField returns a pointer to the requested vod_i18n translatable column, or
// nil when there is no translation row.
func trField(tr *entity.VodI18n, field string) *string {
	if tr == nil {
		return nil
	}
	switch field {
	case "name":
		return &tr.Name
	case "sub":
		return &tr.Sub
	case "remarks":
		return &tr.Remarks
	case "content":
		return &tr.Content
	case "blurb":
		return &tr.Blurb
	default:
		return nil
	}
}

// detailFromItem copies the ListItem fields into a Detail (v11 buildDetail
// returns formatListItem(...) merged with the detail-only columns).
func detailFromItem(item ListItem) Detail {
	return Detail{
		ID: item.ID, TypeID: item.TypeID, TypeID1: item.TypeID1,
		Name: item.Name, NameFall: item.NameFall,
		Sub: item.Sub, SubFall: item.SubFall,
		En: item.En, Letter: item.Letter, Pic: item.Pic, PicThumb: item.PicThumb,
		Remarks: item.Remarks, RemFall: item.RemFall,
		Year: item.Year, Area: item.Area, Lang: item.Lang, State: item.State,
		Version: item.Version, Score: item.Score,
		Hits: item.Hits, HitsDay: item.HitsDay, HitsWeek: item.HitsWeek,
		HitsMonth: item.HitsMonth, IsEnd: item.IsEnd, UpdatedAt: item.UpdatedAt,
	}
}

// groupPersons groups names by role (v11 groupPersons: 1 actor / 2 director /
// 3 writer / 4 behind), ordered by role asc, sort asc. All four keys are
// always present (empty array, never null).
func groupPersons(persons []entity.VodPerson) PersonGroups {
	ps := append([]entity.VodPerson(nil), persons...)
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Role != ps[j].Role {
			return ps[i].Role < ps[j].Role
		}
		return ps[i].Sort < ps[j].Sort
	})
	g := PersonGroups{Actor: []string{}, Director: []string{}, Writer: []string{}, Behind: []string{}}
	for _, p := range ps {
		switch p.Role {
		case 1:
			g.Actor = append(g.Actor, p.Name)
		case 2:
			g.Director = append(g.Director, p.Name)
		case 3:
			g.Writer = append(g.Writer, p.Name)
		case 4:
			g.Behind = append(g.Behind, p.Name)
		}
	}
	return g
}

// plotsFor orders plots by nid asc (v11 plotsFor).
func plotsFor(plots []entity.VodPlot) []Plot {
	ps := append([]entity.VodPlot(nil), plots...)
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].NID < ps[j].NID })
	out := make([]Plot, 0, len(ps))
	for _, p := range ps {
		out = append(out, Plot{NID: int(p.NID), Name: p.Name, Detail: p.Detail})
	}
	return out
}

// --- small helpers ---

func vodIDs(rows []entity.Vod) []uint32 {
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

// containsFold reports whether vals contains s (empty vals matches everything,
// mirroring "no filter").
func containsFold(vals []string, s string) bool {
	if len(vals) == 0 {
		return true
	}
	for _, v := range vals {
		if v == s {
			return true
		}
	}
	return false
}

func anyContainsFold(s string, terms []string) bool {
	sl := strings.ToLower(s)
	for _, t := range terms {
		if strings.Contains(sl, strings.ToLower(t)) {
			return true
		}
	}
	return false
}

func containsInt(vals []int, n int) bool {
	for _, v := range vals {
		if v == n {
			return true
		}
	}
	return false
}

func containsUint(vals []uint32, n uint32) bool {
	for _, v := range vals {
		if v == n {
			return true
		}
	}
	return false
}

func cmpUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func cmpTime(a, b *time.Time) int {
	at, bt := time.Time{}, time.Time{}
	if a != nil {
		at = *a
	}
	if b != nil {
		bt = *b
	}
	switch {
	case at.Before(bt):
		return -1
	case at.After(bt):
		return 1
	default:
		return 0
	}
}
