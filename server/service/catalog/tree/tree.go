// Package tree implements the D03 catalog taxonomy read model: the admin
// category tree with per-category content counts (Tree), the extended
// single-category view (Detail) and the per-category content list
// (ContentList). It mirrors v11 TypeService::tree / detail / contentList plus
// the countsByType / formatDetail helpers
// (app/common/service/TypeService.php:156,265,311,1373,1410).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface so a later GORM adapter can plug the `type` table
// and the per-mid content tables (vod/art/actor/website/manga) without touching
// this package; until then tests run against an in-memory store with synthetic
// values only. No database, network or real data is involved.
//
// Out of scope for this slice (kept for later slices / cross-domain wiring):
//   - PublicTree (/api/types, V08970) and the member-group visibility filtering
//     (PopedomFilter) that wraps every public read path — those are T26/D08.
//   - effectiveExtend (/admin/types/{id}/extend, V08908) with its three-level
//     extend fallback.
//   - i18n: Detail's 9-language translation grid and the default-language
//     fallback are the i18n slice's concern (T28); this package returns the
//     base-language row fields only.
//   - The full public-list filter/order contract (area/year/letter/order/sort,
//     hit counting, password unlock): ContentList is the raw per-type read
//     model, ordered by id, without visibility or translation enrichment. The
//     final public item shape is assembled by the public-api slice (N035) on
//     top of this read model.
package tree

import (
	"context"
	"errors"
	"sort"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("tree: validation_failed")
	ErrNotFound         = errors.New("tree: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Module ids mirroring v11 TypeService::ALLOWED_MID /
// TypeService::CONTENT_LIST_MIDS (v10 mac_get_mid_code: 1=vod 2=art 3=topic
// 8=actor 9=role 11=website 12=manga).
const (
	MIDVod     int8 = 1
	MIDArt     int8 = 2
	MIDTopic   int8 = 3
	MIDActor   int8 = 8
	MIDRole    int8 = 9
	MIDWebsite int8 = 11
	MIDManga   int8 = 12
)

// allowedMids is the set of type.mid values Tree accepts as a filter
// (TypeService::ALLOWED_MID). topic(3) and role(9) are valid type mids even
// though they have no content table.
var allowedMids = map[int8]struct{}{
	MIDVod: {}, MIDArt: {}, MIDTopic: {}, MIDActor: {}, MIDRole: {}, MIDWebsite: {}, MIDManga: {},
}

// contentListMids is the set of mids ContentList can serve — the five content
// tables that carry a type_id column (TypeService::CONTENT_LIST_MIDS). topic(3)
// and role(9) have no type_id column, so ContentList returns no list for them.
var contentListMids = map[int8]struct{}{
	MIDVod: {}, MIDArt: {}, MIDActor: {}, MIDWebsite: {}, MIDManga: {},
}

// Type is the full view of a `type` row needed by the read model, mirroring
// v11 TypeService::formatDetail (the admin type-tree/detail fields).
type Type struct {
	ID     int32  // type.id (smallint, positive)
	Name   string // display name
	En     string // URL alias
	Sort   int16  // ordering (smallint, smaller first)
	Mid    int8   // module id (tinyint)
	Pid    int32  // parent id (smallint, 0 = top-level)
	Status int8   // 1=enabled, 0=disabled

	// Theme template names (tpl, tpl_list, tpl_detail, tpl_play, tpl_down).
	Tpl       string
	TplList   string
	TplDetail string
	TplPlay   string
	TplDown   string

	// SEO fields.
	SEOKey   string
	SEODes   string
	SEOTitle string

	UnionIDs []int32        // json array of positive integers (1-65535)
	Extend   map[string]any // json object; string or []string values
	Logo     string
	Pic      string
	JumpURL  string
}

// TypeNode is a category-tree node: the full type detail plus its content
// count (cc) and its children. It mirrors v11 TypeService::tree(), which is
// exactly two levels deep: top-level nodes carry children (formatDetail + cc),
// and the children carry no grandchildren (their Children slice is nil).
type TypeNode struct {
	Type
	// Cc is the category's content count. For a top-level node it is the
	// category's own content plus its children's content (the type_id_1
	// rollup); for a child it is the child's own content only.
	Cc       int64
	Children []TypeNode
}

// ParentOption is a same-mid top-level category candidate for the parent
// selector, mirroring the `parent_options` array of v11 TypeService::detail()
// (fields id/name/en only).
type ParentOption struct {
	ID   int32
	Name string
	En   string
}

// TypeDetail is the extended single-category view, mirroring v11
// TypeService::detail(): the full type fields plus the same-mid top-level
// parent candidates (excluding the type itself). The 9-language i18n grid is
// out of scope (see the package doc).
type TypeDetail struct {
	Type
	ParentOptions []ParentOption
}

// ContentItem is the minimal content-row view returned by ContentList,
// mirroring the common subset of the vod/art/actor/website/manga rows. It is a
// raw read model: no visibility filtering, translation fallback or hit/pic
// enrichment is applied here (those are the public-api slice's concern).
type ContentItem struct {
	ID      int32 // content table primary key
	TypeID  int32 // owning type_id
	TypeID1 int32 // derived parent type_id_1
	Name    string
	En      string
	Status  int8 // 1=enabled, 0=disabled
}

// ContentListQuery carries the pagination parameters for ContentList. Zero
// values are normalized to the defaults (Page=1, PerPage=DefaultPerPage).
type ContentListQuery struct {
	Page    int
	PerPage int
}

// ContentListPage is the paginated content-list result, mirroring the v11
// {items, total, page, per_page} shape.
type ContentListPage struct {
	Items   []ContentItem
	Total   int64
	Page    int
	PerPage int
}

// Pagination bounds for ContentList. v11 explicit per_page is validated to
// 1-100 (the device-default 20/24 split is a web-theme concern and is left to
// the caller); the read model only clamps out-of-range values defensively.
const (
	DefaultPerPage = 20
	MaxPerPage     = 100
)

// ContentCount is one (type_id, type_id_1) group's aggregated content count
// across the content tables — the GROUP BY result of v11 countsByType. Rows
// with a zero count are omitted by the store.
type ContentCount struct {
	TypeID  int32
	TypeID1 int32
	Count   int64
}

// Store is the persistence boundary for the taxonomy read model. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// List returns all type rows. Ordering is not required: the service sorts
	// them (SortTypes) so ordering stays a service concern.
	List(ctx context.Context) ([]Type, error)
	// Find returns the type with the given id, or found=false.
	Find(ctx context.Context, id int32) (*Type, bool, error)
	// ContentCounts returns the content counts grouped by (type_id, type_id_1)
	// across every content table (vod/art/actor/website/manga), mirroring v11
	// countsByType. The service derives the per-category direct counts and the
	// type_id_1 rollup from these rows.
	ContentCounts(ctx context.Context) ([]ContentCount, error)
	// ListContent returns the content rows of the table mapped by mid whose
	// type_id equals typeID, ordered by id ascending, paginated by page
	// (1-based) and perPage. It returns the page items and the total matching
	// count. mid is guaranteed to be in contentListMids and page/perPage are
	// already normalized by the service.
	ListContent(ctx context.Context, mid int8, typeID int32, page, perPage int) (items []ContentItem, total int64, err error)
}

// Service implements the D03 taxonomy read model.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// SortTypes orders rows by sort ASC, id ASC in place, matching v11
// `order('sort', 'asc')->order('id', 'asc')`. The pair (sort, id) is a total
// order because id is the primary key, so the result is deterministic even for
// equal sort values.
func SortTypes(rows []Type) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Sort != rows[j].Sort {
			return rows[i].Sort < rows[j].Sort
		}
		return rows[i].ID < rows[j].ID
	})
}

// Tree returns the admin category tree with per-category content counts,
// mirroring v11 TypeService::tree(). When mid is non-nil only top-level types
// of that module are returned (their children always follow, grouped by pid —
// exactly like v11, which filters only the top-level rows); when mid is nil the
// whole tree is returned. A non-nil mid outside the allowed module set fails
// with ErrValidationFailed.
//
// The tree is two levels deep: each top-level node lists its children. A
// top-level node's Cc is its own content plus its children's content (via the
// type_id_1 rollup); a child's Cc is its own content only. Empty categories
// have Cc == 0.
func (s *Service) Tree(ctx context.Context, mid *int8) ([]TypeNode, error) {
	if mid != nil {
		if _, ok := allowedMids[*mid]; !ok {
			return nil, ErrValidationFailed
		}
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	SortTypes(rows)

	direct, rollup, err := s.aggregateCounts(ctx)
	if err != nil {
		return nil, err
	}

	childrenByParent := make(map[int32][]Type)
	topLevel := make([]Type, 0, len(rows))
	for _, r := range rows {
		if r.Pid == 0 {
			topLevel = append(topLevel, r)
		} else {
			childrenByParent[r.Pid] = append(childrenByParent[r.Pid], r)
		}
	}

	out := make([]TypeNode, 0, len(topLevel))
	for _, top := range topLevel {
		if mid != nil && top.Mid != *mid {
			continue
		}

		kids := childrenByParent[top.ID]
		children := make([]TypeNode, 0, len(kids))
		for _, c := range kids {
			children = append(children, TypeNode{
				Type: c,
				Cc:   direct[c.ID],
			})
		}

		cc := direct[top.ID] + rollup[top.ID]
		out = append(out, TypeNode{
			Type:     top,
			Cc:       cc,
			Children: children,
		})
	}
	return out, nil
}

// aggregateCounts turns the store's raw (type_id, type_id_1) counts into the
// direct and rollup maps of v11 countsByType: direct[typeID] accumulates every
// row whose type_id equals typeID; rollup[typeID1] accumulates every row whose
// type_id_1 is positive, giving each parent the total of its children's
// content.
func (s *Service) aggregateCounts(ctx context.Context) (direct, rollup map[int32]int64, err error) {
	counts, err := s.store.ContentCounts(ctx)
	if err != nil {
		return nil, nil, err
	}
	direct = make(map[int32]int64)
	rollup = make(map[int32]int64)
	for _, c := range counts {
		direct[c.TypeID] += c.Count
		if c.TypeID1 > 0 {
			rollup[c.TypeID1] += c.Count
		}
	}
	return direct, rollup, nil
}

// Detail returns the extended single-category view, mirroring v11
// TypeService::detail(): the full type fields plus the same-mid top-level
// parent candidates (id/name/en, ordered by sort ASC, id ASC) excluding the
// type itself. A missing id fails with ErrNotFound.
func (s *Service) Detail(ctx context.Context, id int32) (*TypeDetail, error) {
	t, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	SortTypes(rows)

	candidates := make([]Type, 0, len(rows))
	for _, r := range rows {
		if r.Pid == 0 && r.Mid == t.Mid && r.ID != t.ID {
			candidates = append(candidates, r)
		}
	}

	options := make([]ParentOption, 0, len(candidates))
	for _, c := range candidates {
		options = append(options, ParentOption{ID: c.ID, Name: c.Name, En: c.En})
	}

	return &TypeDetail{Type: *t, ParentOptions: options}, nil
}

// ContentList returns the paginated content rows of the table mapped by mid
// whose type_id equals typeID, ordered by id ascending, mirroring v11
// TypeService::contentList()'s per-mid dispatch without the public-list
// visibility/translation layers. A mid without a content table (topic=3,
// role=9) yields (nil, nil) — "no list" rather than an error, exactly like
// v11's `default => null`.
//
// The query's Page/PerPage are normalized first: page below 1 becomes 1,
// per_page below 1 becomes DefaultPerPage and per_page above MaxPerPage is
// clamped to MaxPerPage.
func (s *Service) ContentList(ctx context.Context, typeID int32, mid int8, q ContentListQuery) (*ContentListPage, error) {
	if _, ok := contentListMids[mid]; !ok {
		return nil, nil
	}
	if typeID <= 0 {
		return nil, ErrValidationFailed
	}

	page, perPage := normalizePagination(q)

	items, total, err := s.store.ListContent(ctx, mid, typeID, page, perPage)
	if err != nil {
		return nil, err
	}
	return &ContentListPage{
		Items:   items,
		Total:   total,
		Page:    page,
		PerPage: perPage,
	}, nil
}

// normalizePagination clamps the pagination query to sane bounds.
func normalizePagination(q ContentListQuery) (page, perPage int) {
	page = q.Page
	if page < 1 {
		page = 1
	}
	perPage = q.PerPage
	if perPage < 1 {
		perPage = DefaultPerPage
	} else if perPage > MaxPerPage {
		perPage = MaxPerPage
	}
	return page, perPage
}
