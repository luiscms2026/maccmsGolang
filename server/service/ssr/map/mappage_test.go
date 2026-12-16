package mappage

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagination"
)

// memLister is a faithful in-memory VodLister test double. It models the
// public-vod read boundary's order=time behaviour (updated_at desc, id desc
// tiebreak — v11 ContentListOrder::apply for order=time) and paginates exactly
// as the production read service would, so the map slice can be exercised end
// to end without a database.
type memLister struct {
	items []Item
	last  Query
	calls int
}

func (m *memLister) List(_ context.Context, q Query) (Result, error) {
	m.calls++
	m.last = q
	if q.Order != OrderTime {
		return Result{}, errors.New("memLister: unexpected order " + q.Order)
	}
	items := append([]Item(nil), m.items...)
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID > items[j].ID
	})
	total := len(items)
	start := (q.Page - 1) * q.PerPage
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	end := start + q.PerPage
	if end > total {
		end = total
	}
	if end < start {
		end = start
	}
	return Result{Items: items[start:end], Total: total, Page: q.Page, PerPage: q.PerPage}, nil
}

// seedItems returns n items with deterministic descending ids and strictly
// increasing UpdatedAt values (the newest item has the largest id).
func seedItems(n int) []Item {
	base := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	items := make([]Item, n)
	for i := 0; i < n; i++ {
		items[i] = Item{
			ID:        uint32(i + 1),
			Name:      "vod-" + itoa(i+1),
			UpdatedAt: base.Add(time.Duration(i) * time.Minute),
		}
	}
	return items
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// TestD05 is the D05 domain entry for the HTML map page model slice. It
// aggregates the task acceptance assertions: the positive case (updated_at
// descending + 120 per page) and the negative case (an empty database yields a
// renderable empty list, not an error), plus the page bounds and cache-gate
// metadata contracts.
func TestD05(t *testing.T) {
	t.Run("descending_120_pagination", TestBuildDescending120Pagination)
	t.Run("empty_database_renderable_empty_list", TestBuildEmptyDatabaseRenderable)
	t.Run("page_clamped_to_minimum", TestBuildClampsPageToMinimum)
	t.Run("page_beyond_max_rejected", TestBuildRejectsPageBeyondMax)
	t.Run("lister_error_passes_through", TestBuildPassesThroughListerError)
	t.Run("cache_gate_metadata", TestBuildCarriesCacheGateMetadata)
	t.Run("total_pages_math", TestTotalPages)
}

// TestBuildDescending120Pagination is the positive case: with 250 vods the map
// page must request order=time at 120 per page, return the newest-first items,
// and paginate ceil(250/120)=3 pages (120/120/10).
func TestBuildDescending120Pagination(t *testing.T) {
	lister := &memLister{items: seedItems(250)}
	svc := New(lister)
	ctx := context.Background()

	// Page 1: full page, newest first.
	page1, err := svc.Build(ctx, "zh-Hans", 1)
	if err != nil {
		t.Fatalf("Build(page=1): %v", err)
	}
	if len(page1.Items) != PerPage {
		t.Fatalf("page 1 items = %d, want %d", len(page1.Items), PerPage)
	}
	assertDescending(t, page1.Items)
	if got := page1.Items[0].ID; got != 250 {
		t.Fatalf("page 1 first item id = %d, want 250 (newest first)", got)
	}
	if got := page1.Pagination; got != (Pagination{Page: 1, PerPage: PerPage, Total: 250, TotalPages: 3}) {
		t.Fatalf("page 1 pagination = %+v, want page=1 per_page=120 total=250 total_pages=3", got)
	}

	// The boundary was asked for order=time at exactly 120 per page.
	if got := lister.last; got != (Query{Order: OrderTime, Page: 1, PerPage: PerPage, Lang: "zh-Hans"}) {
		t.Fatalf("boundary query = %+v, want order=time page=1 per_page=120 lang=zh-Hans", got)
	}

	// Page 3: the tail of 250 % 120 = 10 items.
	page3, err := svc.Build(ctx, "zh-Hans", 3)
	if err != nil {
		t.Fatalf("Build(page=3): %v", err)
	}
	if len(page3.Items) != 10 {
		t.Fatalf("page 3 items = %d, want 10", len(page3.Items))
	}
	assertDescending(t, page3.Items)
	if got := page3.Pagination.TotalPages; got != 3 {
		t.Fatalf("page 3 total_pages = %d, want 3", got)
	}
}

// TestBuildEmptyDatabaseRenderable is the negative case: a read boundary that
// returns zero items must yield a renderable model with an empty (non-nil)
// item list, no error, and still carry the cache-gate metadata.
func TestBuildEmptyDatabaseRenderable(t *testing.T) {
	lister := &memLister{} // no items = empty database
	svc := New(lister)
	ctx := context.Background()

	m, err := svc.Build(ctx, "", 1)
	if err != nil {
		t.Fatalf("Build(empty db) = %v, want nil", err)
	}
	if m.Items == nil {
		t.Fatalf("empty db items is nil, want non-nil empty slice (renderable)")
	}
	if len(m.Items) != 0 {
		t.Fatalf("empty db items = %d, want 0", len(m.Items))
	}
	if got := m.Pagination; got != (Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 0}) {
		t.Fatalf("empty db pagination = %+v, want total=0 total_pages=0", got)
	}
	if m.PageType != cachepolicy.PageCategory || len(m.Tags) != 1 || m.Tags[0] != HomeTag {
		t.Fatalf("empty db metadata = page_type=%q tags=%v, want category/[home]", m.PageType, m.Tags)
	}
}

// TestBuildClampsPageToMinimum verifies the v11 max(1, (int)$page) pre-clamp:
// page 0 and negative page both resolve to page 1.
func TestBuildClampsPageToMinimum(t *testing.T) {
	lister := &memLister{items: seedItems(5)}
	svc := New(lister)
	ctx := context.Background()

	for _, page := range []int{0, -5} {
		m, err := svc.Build(ctx, "zh-Hans", page)
		if err != nil {
			t.Fatalf("Build(page=%d): %v", page, err)
		}
		if m.Pagination.Page != 1 {
			t.Fatalf("page=%d clamped to %d, want 1", page, m.Pagination.Page)
		}
		if got := lister.last.Page; got != 1 {
			t.Fatalf("page=%d boundary saw page %d, want 1", page, got)
		}
	}
}

// TestBuildRejectsPageBeyondMax verifies the v11 Pagination::assertPageWithinMax
// upper bound: a page above PageMax is validation_failed, never truncated.
func TestBuildRejectsPageBeyondMax(t *testing.T) {
	lister := &memLister{items: seedItems(1)}
	svc := New(lister)
	ctx := context.Background()

	_, err := svc.Build(ctx, "zh-Hans", pagination.PageMax+1)
	if err == nil {
		t.Fatalf("Build(page=PageMax+1) = nil, want validation_failed")
	}
	if got := pagination.Code(err); got != "validation_failed" {
		t.Fatalf("Build(page=PageMax+1) code = %q, want validation_failed", got)
	}
	if lister.calls != 0 {
		t.Fatalf("rejected page reached the boundary %d times, want 0", lister.calls)
	}
}

// TestBuildPassesThroughListerError verifies a read failure is surfaced, not
// silently turned into an empty list (an empty list only comes from a zero
// result, not from an error).
func TestBuildPassesThroughListerError(t *testing.T) {
	want := errors.New("vod read down")
	svc := New(errLister{err: want})

	_, err := svc.Build(context.Background(), "zh-Hans", 1)
	if !errors.Is(err, want) {
		t.Fatalf("Build read error = %v, want %v", err, want)
	}
}

// TestBuildCarriesCacheGateMetadata verifies the fixed cache-gate half of the
// model: page type category, the HOME_TAG invalidation tag, route /map and the
// page query-key whitelist.
func TestBuildCarriesCacheGateMetadata(t *testing.T) {
	lister := &memLister{items: seedItems(1)}
	svc := New(lister)

	m, err := svc.Build(context.Background(), "en", 2)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if m.PageType != cachepolicy.PageCategory {
		t.Fatalf("page_type = %q, want %q (category)", m.PageType, cachepolicy.PageCategory)
	}
	if len(m.Tags) != 1 || m.Tags[0] != HomeTag {
		t.Fatalf("tags = %v, want [%q] (HOME_TAG)", m.Tags, HomeTag)
	}
	if m.Route != Route {
		t.Fatalf("route = %q, want %q", m.Route, Route)
	}
	if m.Lang != "en" {
		t.Fatalf("lang = %q, want en", m.Lang)
	}
	if len(m.AllowedKeys) != 1 || m.AllowedKeys[0] != "page" {
		t.Fatalf("allowed_keys = %v, want [page]", m.AllowedKeys)
	}
	if m.Module != Module || m.ChannelBase != ChannelBase {
		t.Fatalf("module/channel_base = %q/%q, want %q/%q", m.Module, m.ChannelBase, Module, ChannelBase)
	}
}

// TestTotalPages verifies the ceil(total/per_page) pagination math, including
// the exact-multiple and non-positive per_page edges.
func TestTotalPages(t *testing.T) {
	tests := []struct {
		total, perPage, want int
	}{
		{0, 120, 0},
		{1, 120, 1},
		{120, 120, 1},
		{121, 120, 2},
		{250, 120, 3},
		{360, 120, 3},
		{5, 0, 0},
		{5, -1, 0},
	}
	for _, tt := range tests {
		if got := totalPages(tt.total, tt.perPage); got != tt.want {
			t.Fatalf("totalPages(%d, %d) = %d, want %d", tt.total, tt.perPage, got, tt.want)
		}
	}
}

// assertDescending asserts items are in non-increasing UpdatedAt order with
// id-desc tiebreaks, i.e. the order=time (updated_at desc) contract.
func assertDescending(t *testing.T, items []Item) {
	t.Helper()
	for i := 1; i < len(items); i++ {
		prev, cur := items[i-1], items[i]
		switch {
		case prev.UpdatedAt.After(cur.UpdatedAt):
			// ok
		case prev.UpdatedAt.Equal(cur.UpdatedAt):
			if prev.ID < cur.ID {
				t.Fatalf("items[%d]/items[%d] id tiebreak out of order: %d < %d", i-1, i, prev.ID, cur.ID)
			}
		default:
			t.Fatalf("items[%d]/items[%d] not descending by updated_at: %s < %s", i-1, i, prev.UpdatedAt, cur.UpdatedAt)
		}
	}
}

// errLister is a VodLister stub that always returns the given error.
type errLister struct{ err error }

func (e errLister) List(context.Context, Query) (Result, error) { return Result{}, e.err }
