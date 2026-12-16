package query

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
)

// Pagination bounds mirror v11 Pagination (page_max 1e9, per_page 1..100) and
// VodPosterListValidate (per_page 1..200).
const (
	pageMax          = 1_000_000_000
	listPerPageMax   = 100
	posterPerPageMax = 200
)

// orderColumns is the v11 VodListValidate order whitelist.
var orderColumns = []string{"updated_at", "id", "hits", "hits_day", "hits_week", "hits_month", "level"}

// posterFilters is the v11 VodPosterListValidate filter whitelist.
var posterFilters = []string{"all", "recommended", "not_recommended"}

// VodService is the D02 admin film read slice (v11 VodService::list/detail/
// posters). It holds only business rules: filter/sort/pagination validation and
// application, recycle scope, and detail assembly. All reads go through Store.
type VodService struct {
	store Store
}

// New returns a VodService backed by store.
func New(store Store) *VodService {
	return &VodService{store: store}
}

// List mirrors v11 VodService::list: apply the filter whitelist, exclude
// recycle-bin rows by default, order by the whitelisted column (desc, id desc
// tiebreak) or by name/id when repeat, and paginate. An out-of-range page/
// per_page or an unknown order fails ErrValidationFailed (422).
func (s *VodService) List(ctx context.Context, filter Filter, page, perPage int, order string, repeat bool) (*ListResult, error) {
	if page < 1 || page > pageMax || perPage < 1 || perPage > listPerPageMax {
		return nil, ErrValidationFailed
	}
	if !validOrder(order) {
		return nil, ErrValidationFailed
	}
	return s.list(ctx, filter, page, perPage, order, repeat)
}

// list is the shared list implementation (also used by Posters with its wider
// per_page bound). Pagination and order are already validated by the caller.
func (s *VodService) list(ctx context.Context, filter Filter, page, perPage int, order string, repeat bool) (*ListResult, error) {
	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}

	// v11 computes the repeat-name set from the whole non-recycled scope before
	// any filter, then applies it as an extra predicate on top of the filtered
	// query (list() `name IN (SELECT name FROM vod WHERE recycled_at IS NULL
	// GROUP BY name HAVING COUNT(*) > 1)`). Counting duplicates only among the
	// already-filtered survivors would wrongly drop a lone filtered row whose
	// name is duplicated elsewhere in the table.
	var repeatNames map[string]struct{}
	if repeat {
		repeatNames = duplicateNames(rows)
	}

	rows, parts, err := s.filterRows(ctx, rows, filter)
	if err != nil {
		return nil, err
	}

	if repeat {
		rows = filterRepeat(rows, repeatNames)
	}

	sortRows(rows, order, repeat)

	total := len(rows)
	pageRows := paginate(rows, page, perPage)
	items := toListItems(pageRows, parts)

	return &ListResult{Items: items, Total: total}, nil
}

// Posters mirrors v11 VodService::posters (issue #776): status=1 && pic<>” &&
// not recycled, scoped by filter (all/recommended/not_recommended), ordered
// level desc/hits desc, with the recommended_count summary. per_page is
// 1..200.
func (s *VodService) Posters(ctx context.Context, filter string, page, perPage int) (*PostersResult, error) {
	if !containsString(posterFilters, filter) {
		return nil, ErrValidationFailed
	}
	if page < 1 || page > pageMax || perPage < 1 || perPage > posterPerPageMax {
		return nil, ErrValidationFailed
	}

	base := Filter{Status: intPtr(1), Pic: strPtr("non_empty")}
	switch filter {
	case "recommended":
		base.LevelScope = strPtr("recommended")
	case "not_recommended":
		base.LevelScope = strPtr("not_recommended")
	}

	result, err := s.list(ctx, base, page, perPage, "level", false)
	if err != nil {
		return nil, err
	}

	recommended := result.Total
	if filter != "recommended" {
		rec := Filter{Status: intPtr(1), Pic: strPtr("non_empty"), LevelScope: strPtr("recommended")}
		recommended, err = s.count(ctx, rec)
		if err != nil {
			return nil, err
		}
	}

	return &PostersResult{Items: result.Items, Total: result.Total, RecommendedCount: recommended}, nil
}

// Detail mirrors v11 VodService::detail: the main row plus the split tables
// (play/down sources and urls, persons, plots, i18n) assembled. An unknown id
// fails ErrNotFound (404); a recycled row is still readable (v11: 回收站内也可读).
func (s *VodService) Detail(ctx context.Context, id uint32) (*Detail, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	parts, err := s.store.Parts(ctx, []uint32{id})
	if err != nil {
		return nil, err
	}

	return assembleDetail(*row, parts), nil
}

// count returns the number of rows matching the filter (used by Posters for the
// recommended_count, which is independent of the page).
func (s *VodService) count(ctx context.Context, filter Filter) (int, error) {
	rows, err := s.store.List(ctx)
	if err != nil {
		return 0, err
	}
	rows, _, err = s.filterRows(ctx, rows, filter)
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

// filterRows applies the recycle scope, the main-table filters, and then the
// cross-table filters (which need the split-table parts) to the given rows,
// returning the surviving rows and the parts for their ids (v11 applyFilter).
func (s *VodService) filterRows(ctx context.Context, rows []entity.Vod, filter Filter) ([]entity.Vod, *Parts, error) {
	rows = applyRecycleScope(rows, filter.Recycle)
	rows = applyMainFilters(rows, filter)

	ids := vodIDs(rows)
	parts, err := s.store.Parts(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	rows = applyCrossFilters(rows, filter, parts)
	return rows, parts, nil
}

// applyRecycleScope keeps non-recycled rows (default) or only recycled rows
// (recycle=true), mirroring v11 whereNull/whereNotNull('recycled_at').
func applyRecycleScope(rows []entity.Vod, recycle bool) []entity.Vod {
	out := make([]entity.Vod, 0, len(rows))
	for _, r := range rows {
		if recycle {
			if r.RecycledAt != nil {
				out = append(out, r)
			}
		} else if r.RecycledAt == nil {
			out = append(out, r)
		}
	}
	return out
}

// applyMainFilters applies the main-table column filters (v11 applyFilter main
// where clauses).
func applyMainFilters(rows []entity.Vod, f Filter) []entity.Vod {
	out := make([]entity.Vod, 0, len(rows))
	for _, r := range rows {
		if f.TypeID != nil && uint32(r.TypeID) != uint32(*f.TypeID) && uint32(r.TypeID1) != uint32(*f.TypeID) {
			continue
		}
		if f.Level != nil && int(r.Level) != *f.Level {
			continue
		}
		if f.LevelScope != nil {
			if *f.LevelScope == "recommended" && r.Level == 0 {
				continue
			}
			if *f.LevelScope == "not_recommended" && r.Level != 0 {
				continue
			}
		}
		if f.Status != nil && r.Status != *f.Status {
			continue
		}
		if f.IsLocked != nil && int(r.IsLocked) != *f.IsLocked {
			continue
		}
		if f.Copyright != nil && int(r.Copyright) != *f.Copyright {
			continue
		}
		if f.IsEnd != nil && int(r.IsEnd) != *f.IsEnd {
			continue
		}
		if f.HasPlot != nil && int(r.HasPlot) != *f.HasPlot {
			continue
		}
		if f.HasPoints != nil {
			has := r.PointsPlay > 0 || r.PointsDown > 0
			if (*f.HasPoints == 1) != has {
				continue
			}
		}
		if f.State != nil && r.State != *f.State {
			continue
		}
		if f.Area != nil && r.Area != *f.Area {
			continue
		}
		if f.Lang != nil && r.Lang != *f.Lang {
			continue
		}
		if f.Weekday != nil && !strings.Contains(r.Weekday, *f.Weekday) {
			continue
		}
		if f.Pic != nil {
			if *f.Pic == "empty" && r.Pic != "" {
				continue
			}
			if *f.Pic == "non_empty" && r.Pic == "" {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// applyCrossFilters applies the cross-table filters (v11 applyFilter EXISTS /
// NOT EXISTS clauses) using the split-table parts.
func applyCrossFilters(rows []entity.Vod, f Filter, parts *Parts) []entity.Vod {
	out := make([]entity.Vod, 0, len(rows))
	for _, r := range rows {
		if f.HasPlay != nil {
			has := len(parts.PlaySources[r.ID]) > 0
			if (*f.HasPlay == 1) != has {
				continue
			}
		}
		if f.URL != nil && len(parts.PlayURLs[r.ID]) > 0 {
			// url==1 means "no play url rows at all".
			continue
		}
		if f.Player != nil {
			if *f.Player == "none" {
				if len(parts.PlaySources[r.ID]) > 0 {
					continue
				}
			} else if !anyPlayFlag(parts, r.ID, *f.Player) {
				continue
			}
		}
		if f.Downer != nil {
			if *f.Downer == "none" {
				if len(parts.DownSources[r.ID]) > 0 {
					continue
				}
			} else if !anyDownFlag(parts, r.ID, *f.Downer) {
				continue
			}
		}
		if f.Server != nil && !anyServer(parts, r.ID, *f.Server) {
			continue
		}
		if f.Wd != nil && !matchesWd(r, parts, *f.Wd) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// duplicateNames computes the v11 repeat-name set over the whole non-recycled
// scope (name IN (SELECT name FROM vod WHERE recycled_at IS NULL GROUP BY name
// HAVING COUNT(*) > 1)): every name that appears more than once among rows with
// recycled_at IS NULL, independent of the list filter.
func duplicateNames(rows []entity.Vod) map[string]struct{} {
	counts := map[string]int{}
	for _, r := range rows {
		if r.RecycledAt == nil {
			counts[r.Name]++
		}
	}
	names := make(map[string]struct{}, len(counts))
	for name, n := range counts {
		if n > 1 {
			names[name] = struct{}{}
		}
	}
	return names
}

// filterRepeat keeps only rows whose name is in the repeat set.
func filterRepeat(rows []entity.Vod, names map[string]struct{}) []entity.Vod {
	out := make([]entity.Vod, 0, len(rows))
	for _, r := range rows {
		if _, ok := names[r.Name]; ok {
			out = append(out, r)
		}
	}
	return out
}

// sortRows orders rows: repeat -> name asc/id asc (issue-#776 decision, repeat
// sort wins); otherwise the order column desc with id desc tiebreak (v11 list).
func sortRows(rows []entity.Vod, order string, repeat bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		if repeat {
			if rows[i].Name != rows[j].Name {
				return rows[i].Name < rows[j].Name
			}
			return rows[i].ID < rows[j].ID
		}
		if c := compareRows(rows[i], rows[j], order); c != 0 {
			return c > 0 // descending
		}
		return rows[i].ID > rows[j].ID
	})
}

// compareRows returns -1/0/1 for (a before/equal/after b) on the order column.
func compareRows(a, b entity.Vod, order string) int {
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
	case "level":
		if a.Level != b.Level {
			return cmpUint(uint64(a.Level), uint64(b.Level))
		}
		return cmpUint(uint64(a.Hits), uint64(b.Hits))
	default: // updated_at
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

// toListItems maps the page rows to the v11 list item shape, attaching the
// play_flags (per vod, ordered by sid asc).
func toListItems(rows []entity.Vod, parts *Parts) []ListItem {
	items := make([]ListItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, ListItem{
			ID:          r.ID,
			TypeID:      r.TypeID,
			TypeID1:     r.TypeID1,
			Name:        r.Name,
			En:          r.En,
			Status:      r.Status,
			Level:       r.Level,
			IsLocked:    r.IsLocked,
			Copyright:   r.Copyright,
			Pic:         r.Pic,
			Remarks:     r.Remarks,
			Hits:        r.Hits,
			HitsDay:     r.HitsDay,
			HitsWeek:    r.HitsWeek,
			HitsMonth:   r.HitsMonth,
			Score:       r.Score,
			PlayFlags:   playFlags(parts, r.ID),
			PublishedAt: r.PublishedAt,
			RecycledAt:  r.RecycledAt,
			CreatedAt:   r.CreatedAt,
			UpdatedAt:   r.UpdatedAt,
		})
	}
	return items
}

// playFlags returns the flags of a vod's play sources ordered by sid asc (v11
// loadPlayFlags).
func playFlags(parts *Parts, vodID uint32) []string {
	srcs := append([]entity.VodPlaySource(nil), parts.PlaySources[vodID]...)
	sort.SliceStable(srcs, func(i, j int) bool { return srcs[i].SID < srcs[j].SID })
	out := make([]string, 0, len(srcs))
	for _, s := range srcs {
		out = append(out, s.Flag)
	}
	return out
}

// assembleDetail builds the v11 detail shape: the main row plus grouped play/
// down sources, grouped persons, plots and i18n. tags/classes/relations are D03
// reads and stay empty.
func assembleDetail(row entity.Vod, parts *Parts) *Detail {
	return &Detail{
		Vod:         row,
		PlaySources: groupSources(playSourceRows(parts.PlaySources[row.ID]), playURLRows(parts.PlayURLs[row.ID])),
		DownSources: groupSources(downSourceRows(parts.DownSources[row.ID]), downURLRows(parts.DownURLs[row.ID])),
		Persons:     groupPersons(parts.Persons[row.ID]),
		Plots:       groupPlots(parts.Plots[row.ID]),
		Tags:        []string{},
		Classes:     []string{},
		Relations:   []any{},
		I18n:        formatI18n(parts.I18n[row.ID]),
	}
}

// sourceRow and urlRow normalize the structurally-identical play and down split
// tables so one grouping implementation serves both.
type sourceRow struct {
	ID     uint64
	SID    uint8
	Flag   string
	Server string
	Note   string
}

type urlRow struct {
	SourceID uint64
	NID      uint16
	Name     string
	URL      string
}

func playSourceRows(in []entity.VodPlaySource) []sourceRow {
	out := make([]sourceRow, len(in))
	for i, s := range in {
		out[i] = sourceRow{ID: s.ID, SID: s.SID, Flag: s.Flag, Server: s.Server, Note: s.Note}
	}
	return out
}

func playURLRows(in []entity.VodPlayURL) []urlRow {
	out := make([]urlRow, len(in))
	for i, u := range in {
		out[i] = urlRow{SourceID: u.SourceID, NID: u.NID, Name: u.Name, URL: u.URL}
	}
	return out
}

func downSourceRows(in []entity.VodDownSource) []sourceRow {
	out := make([]sourceRow, len(in))
	for i, s := range in {
		out[i] = sourceRow{ID: s.ID, SID: s.SID, Flag: s.Flag, Server: s.Server, Note: s.Note}
	}
	return out
}

func downURLRows(in []entity.VodDownURL) []urlRow {
	out := make([]urlRow, len(in))
	for i, u := range in {
		out[i] = urlRow{SourceID: u.SourceID, NID: u.NID, Name: u.Name, URL: u.URL}
	}
	return out
}

// groupSources groups urls by source id and orders sources by sid asc, urls by
// nid asc (v11 groupSources).
func groupSources(sources []sourceRow, urls []urlRow) []SourceGroup {
	bySource := map[uint64][]SourceURL{}
	for _, u := range urls {
		bySource[u.SourceID] = append(bySource[u.SourceID], SourceURL{Name: u.Name, URL: u.URL, NID: int(u.NID)})
	}

	srcs := append([]sourceRow(nil), sources...)
	sort.SliceStable(srcs, func(i, j int) bool { return srcs[i].SID < srcs[j].SID })

	out := make([]SourceGroup, 0, len(srcs))
	for _, s := range srcs {
		group := SourceGroup{Flag: s.Flag, Server: s.Server, Note: s.Note, SID: int(s.SID)}
		us := bySource[s.ID]
		sort.SliceStable(us, func(i, j int) bool { return us[i].NID < us[j].NID })
		if us == nil {
			us = []SourceURL{}
		}
		group.URLs = us
		out = append(out, group)
	}
	return out
}

// groupPersons groups names by role (v11 groupPersons: 1 actor / 2 director /
// 3 writer / 4 behind), ordered by role asc, sort asc.
func groupPersons(persons []entity.VodPerson) PersonGroups {
	ps := append([]entity.VodPerson(nil), persons...)
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Role != ps[j].Role {
			return ps[i].Role < ps[j].Role
		}
		return ps[i].Sort < ps[j].Sort
	})

	// v11 groupPersons seeds all four role keys with [] so an empty role
	// serializes as an empty array, never null.
	g := PersonGroups{
		Actor:    []string{},
		Director: []string{},
		Writer:   []string{},
		Behind:   []string{},
	}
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

// groupPlots orders plots by nid asc (v11 detail plots).
func groupPlots(plots []entity.VodPlot) []Plot {
	ps := append([]entity.VodPlot(nil), plots...)
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].NID < ps[j].NID })
	out := make([]Plot, 0, len(ps))
	for _, p := range ps {
		out = append(out, Plot{NID: int(p.NID), Name: p.Name, Detail: p.Detail})
	}
	return out
}

// formatI18n maps lang -> translatable fields (the five vod_i18n columns).
func formatI18n(rows []entity.VodI18n) map[string]map[string]string {
	out := make(map[string]map[string]string, len(rows))
	for _, r := range rows {
		out[r.Lang] = map[string]string{
			"name":    r.Name,
			"sub":     r.Sub,
			"blurb":   r.Blurb,
			"remarks": r.Remarks,
			"content": r.Content,
		}
	}
	return out
}

// --- cross-table predicates ---

func anyPlayFlag(parts *Parts, vodID uint32, code string) bool {
	for _, s := range parts.PlaySources[vodID] {
		if strings.EqualFold(s.Flag, code) {
			return true
		}
	}
	return false
}

func anyDownFlag(parts *Parts, vodID uint32, code string) bool {
	for _, s := range parts.DownSources[vodID] {
		if strings.EqualFold(s.Flag, code) {
			return true
		}
	}
	return false
}

func anyServer(parts *Parts, vodID uint32, code string) bool {
	for _, s := range parts.PlaySources[vodID] {
		if strings.EqualFold(s.Server, code) {
			return true
		}
	}
	for _, s := range parts.DownSources[vodID] {
		if strings.EqualFold(s.Server, code) {
			return true
		}
	}
	return false
}

func matchesWd(row entity.Vod, parts *Parts, wd string) bool {
	wl := strings.ToLower(wd)
	if strings.Contains(strings.ToLower(row.Name), wl) || strings.Contains(strings.ToLower(row.Sub), wl) {
		return true
	}
	for _, p := range parts.Persons[row.ID] {
		if p.Role == 1 && strings.Contains(strings.ToLower(p.Name), wl) {
			return true
		}
	}
	return false
}

// --- small helpers ---

func vodIDs(rows []entity.Vod) []uint32 {
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

func validOrder(order string) bool { return containsString(orderColumns, order) }

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func intPtr(v int) *int { return &v }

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
