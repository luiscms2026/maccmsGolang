package public

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

func ctx() context.Context { return context.Background() }

// normalize runs NormalizeListQuery and fails the test on an unexpected error.
func normalize(t *testing.T, raw map[string]string) LivePublicListQuery {
	t.Helper()
	q, err := NormalizeListQuery(raw)
	if err != nil {
		t.Fatalf("NormalizeListQuery(%v) = %v, want nil", raw, err)
	}
	return q
}

// wantValidation asserts NormalizeListQuery rejects raw with validation_failed.
func wantValidation(t *testing.T, raw map[string]string) {
	t.Helper()
	_, err := NormalizeListQuery(raw)
	if err == nil {
		t.Fatalf("NormalizeListQuery(%v) = nil, want validation_failed", raw)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("NormalizeListQuery(%v) code = %q, want %q", raw, got, CodeValidationFailed)
	}
}

// TestD13 is the D13 domain entry point (live public read slice). It groups
// the acceptance assertions under the spec G4/G6 labels so checkgojson can
// verify non-empty run/pass events for this domain.
func TestD13(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("detail_disabled_404", TestDetailDisabledIsNotFound)
		t.Run("cate_id_zero_visible", TestDetailCateIDZeroStillVisible)
		t.Run("urls_sort_asc_preserve_gap", TestDetailURLsSortAscPreservesGap)
		t.Run("per_page_zero_422", TestNormalizeListQueryPerPageBounds)
		t.Run("list_visibility", TestListFiltersDisabledAndKeepsUncategorized)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("detail_contract_fields", TestDetailContentAssembled)
		t.Run("web_detail_invisible_nil", TestWebDetailNilOnInvisible)
		t.Run("store_error_propagation", TestServicePropagatesStoreErrors)
	})
}

func TestNormalizeListQueryDefaults(t *testing.T) {
	q := normalize(t, nil)
	if q.CateID != nil {
		t.Fatalf("CateID = %v, want nil (no filter)", q.CateID)
	}
	if q.Page != PageDefault || q.PerPage != PerPageDefault {
		t.Fatalf("(page, per_page) = (%d, %d), want (%d, %d)",
			q.Page, q.PerPage, PageDefault, PerPageDefault)
	}

	q = normalize(t, map[string]string{"page": "3", "per_page": "50", "cate_id": "7"})
	if q.CateID == nil || *q.CateID != 7 {
		t.Fatalf("CateID = %v, want 7", q.CateID)
	}
	if q.Page != 3 || q.PerPage != 50 {
		t.Fatalf("(page, per_page) = (%d, %d), want (3, 50)", q.Page, q.PerPage)
	}
}

func TestNormalizeListQueryCateIDMustBeGtZero(t *testing.T) {
	// cate_id=0 is a validation failure — the filter requires gt:0 (v11
	// `integer|gt:0`); it is NOT "no filter" (absence is "no filter").
	wantValidation(t, map[string]string{"cate_id": "0"})
	wantValidation(t, map[string]string{"cate_id": "-1"})
	wantValidation(t, map[string]string{"cate_id": "5.5"})
	wantValidation(t, map[string]string{"cate_id": "abc"})
	wantValidation(t, map[string]string{"cate_id": ""})
	// Beyond the INT UNSIGNED column width is rejected (the column cannot hold
	// such a value; v11's loose `integer` would return an empty page instead).
	wantValidation(t, map[string]string{"cate_id": "4294967296"})

	// Max uint32 is a valid positive integer.
	q := normalize(t, map[string]string{"cate_id": "4294967295"})
	if q.CateID == nil || *q.CateID != 4294967295 {
		t.Fatalf("CateID = %v, want 4294967295", q.CateID)
	}
}

func TestNormalizeListQueryPageBounds(t *testing.T) {
	wantValidation(t, map[string]string{"page": "0"})
	wantValidation(t, map[string]string{"page": "-1"})
	wantValidation(t, map[string]string{"page": "1000000001"}) // PageMax+1
	wantValidation(t, map[string]string{"page": "1.5"})
	wantValidation(t, map[string]string{"page": "abc"})

	q := normalize(t, map[string]string{"page": "1000000000"})
	if q.Page != PageMax {
		t.Fatalf("page = %d, want %d", q.Page, PageMax)
	}
}

func TestNormalizeListQueryPerPageBounds(t *testing.T) {
	// Acceptance assertion: per_page=0 → 422 (validation_failed).
	wantValidation(t, map[string]string{"per_page": "0"})
	wantValidation(t, map[string]string{"per_page": "-1"})
	wantValidation(t, map[string]string{"per_page": "101"})
	wantValidation(t, map[string]string{"per_page": "abc"})

	for _, v := range []string{"1", "100"} {
		q := normalize(t, map[string]string{"per_page": v})
		if q.PerPage < 1 || q.PerPage > PerPageMax {
			t.Fatalf("per_page = %d for %q, want within [1,100]", q.PerPage, v)
		}
	}
}

func TestNormalizeListQueryUnknownKeyRejected(t *testing.T) {
	wantValidation(t, map[string]string{"cate_id": "1", "extra": "x"})
	wantValidation(t, map[string]string{"hits": "1"})
	wantValidation(t, map[string]string{"lang": "zh-Hans"})
}

func newSvc(rows []LiveRow, urls map[uint32][]PublicLiveURL) *Service {
	return New(NewMemoryStore(rows, urls))
}

func TestDetailDisabledIsNotFound(t *testing.T) {
	svc := newSvc([]LiveRow{
		{ID: 1, CateID: 1, Status: visibility.StatusDisabled, Name: "停用"},
	}, nil)

	// Acceptance assertion: disabled channel detail → 404 (ErrNotFound), and it
	// is indistinguishable from a missing channel.
	for _, id := range []uint32{1, 999999} {
		_, err := svc.Detail(ctx(), id)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("Detail(%d) = %v, want ErrNotFound", id, err)
		}
		if got := Code(err); got != CodeNotFound {
			t.Fatalf("Detail(%d) code = %q, want %q", id, got, CodeNotFound)
		}
	}
}

func TestDetailCateIDZeroStillVisible(t *testing.T) {
	// Acceptance assertion: a channel with no category (cate_id=0) is still
	// visible — visibility does not require a category (issue #1388).
	svc := newSvc([]LiveRow{
		{ID: 9, CateID: 0, Status: visibility.StatusEnabled, Name: "无分类频道"},
	}, nil)

	d, err := svc.Detail(ctx(), 9)
	if err != nil {
		t.Fatalf("Detail(9) = %v, want nil (cate_id=0 must be visible)", err)
	}
	if d.CateID != 0 || d.Name != "无分类频道" {
		t.Fatalf("Detail(9) = %+v, want cate_id=0 channel", d)
	}
}

func TestDetailURLsSortAscPreservesGap(t *testing.T) {
	// Acceptance assertion: sort (1,3,7) is returned as-is — ordered by sort
	// ASC and never compressed to (1,2,3). Seed out of order to prove the
	// service orders rather than trusting insertion order.
	svc := newSvc([]LiveRow{
		{ID: 1, Status: visibility.StatusEnabled, Name: "央视"},
	}, map[uint32][]PublicLiveURL{
		1: {
			{Sort: 7, Quality: "超清", Protocol: "rtmp", URL: "rtmp://e/7"},
			{Sort: 1, Quality: "标清", Protocol: "hls", URL: "https://e/1.m3u8"},
			{Sort: 3, Quality: "高清", Protocol: "flv", URL: "https://e/3.flv"},
		},
	})

	d, err := svc.Detail(ctx(), 1)
	if err != nil {
		t.Fatalf("Detail(1) = %v, want nil", err)
	}
	if want := []int{1, 3, 7}; !reflect.DeepEqual(sorts(d.URLs), want) {
		t.Fatalf("urls sorts = %v, want %v (gaps must not be compressed)", sorts(d.URLs), want)
	}
	want := []PublicLiveURL{
		{Sort: 1, Quality: "标清", Protocol: "hls", URL: "https://e/1.m3u8"},
		{Sort: 3, Quality: "高清", Protocol: "flv", URL: "https://e/3.flv"},
		{Sort: 7, Quality: "超清", Protocol: "rtmp", URL: "rtmp://e/7"},
	}
	if !reflect.DeepEqual(d.URLs, want) {
		t.Fatalf("urls = %#v, want %#v", d.URLs, want)
	}
}

func TestDetailContentAssembled(t *testing.T) {
	svc := newSvc([]LiveRow{
		{
			ID: 1, CateID: 2, Status: visibility.StatusEnabled, Name: "央视",
			Sub: "CCTV", En: "cctv", Pic: "https://e/p.png", Blurb: "简介",
			Content: "正文", Hits: 10, HitsDay: 2, HitsWeek: 3, HitsMonth: 4,
			UpdatedAt: "2026-09-10 12:00:00",
		},
	}, nil)

	d, err := svc.Detail(ctx(), 1)
	if err != nil {
		t.Fatalf("Detail(1) = %v, want nil", err)
	}
	if d.Name != "央视" || d.En != "cctv" || d.Content != "正文" || d.Hits != 10 {
		t.Fatalf("Detail(1) = %+v, want assembled fields", d)
	}
	if d.HitsDay != 2 || d.HitsWeek != 3 || d.HitsMonth != 4 {
		t.Fatalf("detail counters = (%d,%d,%d), want (2,3,4)", d.HitsDay, d.HitsWeek, d.HitsMonth)
	}
}

func TestWebDetailNilOnInvisible(t *testing.T) {
	svc := newSvc([]LiveRow{
		{ID: 1, Status: visibility.StatusEnabled, Name: "启用"},
		{ID: 2, Status: visibility.StatusDisabled, Name: "停用"},
	}, nil)

	got, err := svc.WebDetail(ctx(), 1)
	if err != nil || got == nil || got.Name != "启用" {
		t.Fatalf("WebDetail(1) = (%v, %v), want (*PublicLive 启用, nil)", got, err)
	}

	// Disabled and missing both yield (nil, nil) — the controller maps to 404.
	for _, id := range []uint32{2, 999999} {
		got, err := svc.WebDetail(ctx(), id)
		if err != nil || got != nil {
			t.Fatalf("WebDetail(%d) = (%v, %v), want (nil, nil)", id, got, err)
		}
	}
}

func TestListFiltersDisabledAndKeepsUncategorized(t *testing.T) {
	svc := newSvc([]LiveRow{
		{ID: 1, CateID: 0, Status: visibility.StatusEnabled, Name: "无分类", UpdatedAt: "2026-09-01 00:00:00"},
		{ID: 2, CateID: 5, Status: visibility.StatusDisabled, Name: "停用", UpdatedAt: "2026-09-03 00:00:00"},
		{ID: 3, CateID: 5, Status: visibility.StatusEnabled, Name: "启用", UpdatedAt: "2026-09-02 00:00:00"},
	}, nil)

	// Unfiltered: disabled excluded, cate_id=0 channel included → total 2.
	page, err := svc.List(ctx(), LivePublicListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if page.Total != 2 {
		t.Fatalf("unfiltered total = %d, want 2 (disabled excluded, cate_id=0 kept)", page.Total)
	}
	ids := idsOf(page.Items)
	if !reflect.DeepEqual(ids, []uint32{3, 1}) { // updated_at DESC: 03 > 02 > 01
		t.Fatalf("unfiltered ids = %v, want [3 1]", ids)
	}

	// Filtered by cate_id=5: only the enabled channel 3 remains.
	five := uint32(5)
	page, err = svc.List(ctx(), LivePublicListQuery{CateID: &five, Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List(cate_id=5) = %v, want nil", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != 3 {
		t.Fatalf("cate_id=5 page = %+v, want single channel 3", page)
	}
}

func TestListCateOrderingSortDescIDAsc(t *testing.T) {
	// With a cate_id filter the order is sort DESC, id ASC (issue #810).
	svc := newSvc([]LiveRow{
		{ID: 10, CateID: 5, Status: visibility.StatusEnabled, Sort: 5, Name: "a"},
		{ID: 11, CateID: 5, Status: visibility.StatusEnabled, Sort: 10, Name: "b"},
		{ID: 12, CateID: 5, Status: visibility.StatusEnabled, Sort: 10, Name: "c"},
		{ID: 13, CateID: 5, Status: visibility.StatusEnabled, Sort: 0, Name: "d"},
	}, nil)

	five := uint32(5)
	page, err := svc.List(ctx(), LivePublicListQuery{CateID: &five, Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if want := []uint32{11, 12, 10, 13}; !reflect.DeepEqual(idsOf(page.Items), want) {
		t.Fatalf("ids = %v, want %v (sort DESC, id ASC)", idsOf(page.Items), want)
	}
}

func TestListPaginationAndTotal(t *testing.T) {
	rows := make([]LiveRow, 0, 5)
	for i := 1; i <= 5; i++ {
		rows = append(rows, LiveRow{
			ID: uint32(i), Status: visibility.StatusEnabled,
			Name: "c" + string(rune('0'+i)), UpdatedAt: "2026-09-0" + string(rune('0'+i)) + " 00:00:00",
		})
	}
	svc := newSvc(rows, nil)

	page, err := svc.List(ctx(), LivePublicListQuery{Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if page.Total != 5 {
		t.Fatalf("total = %d, want 5", page.Total)
	}
	if page.Page != 2 || page.PerPage != 2 {
		t.Fatalf("(page, per_page) = (%d, %d), want (2, 2)", page.Page, page.PerPage)
	}
	if len(page.Items) != 2 {
		t.Fatalf("page 2 items = %d, want 2", len(page.Items))
	}

	// Out-of-range page: empty items, total preserved.
	page, err = svc.List(ctx(), LivePublicListQuery{Page: 99, PerPage: 2})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if page.Total != 5 || len(page.Items) != 0 {
		t.Fatalf("page 99 = total %d items %d, want total 5 items 0", page.Total, len(page.Items))
	}
}

func TestCodeHelper(t *testing.T) {
	if Code(&ValidationError{Code: CodeValidationFailed}) != CodeValidationFailed {
		t.Fatalf("Code(validation) mismatch")
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(not_found) mismatch")
	}
	if Code(errors.New("other")) != "" {
		t.Fatalf("Code(other) must be empty")
	}
}

// scriptedStore lets a test script each Store method to exercise the
// error-propagation branches MemoryStore never hits (it never fails).
type scriptedStore struct {
	list   func(cateID *uint32) ([]LiveRow, error)
	detail func(id uint32) (*LiveRow, error)
	urls   func(id uint32) ([]PublicLiveURL, error)
}

func (s *scriptedStore) List(_ context.Context, cateID *uint32) ([]LiveRow, error) {
	return s.list(cateID)
}

func (s *scriptedStore) Detail(_ context.Context, id uint32) (*LiveRow, error) {
	return s.detail(id)
}

func (s *scriptedStore) URLs(_ context.Context, id uint32) ([]PublicLiveURL, error) {
	return s.urls(id)
}

// TestServicePropagatesStoreErrors pins the failure-path contract: a store
// (infrastructure) error is propagated unchanged and is NOT mis-mapped to
// validation_failed (422) or not_found (404) — Code(err) stays "" so the HTTP
// adapter surfaces a 500.
func TestServicePropagatesStoreErrors(t *testing.T) {
	sentinel := errors.New("storage: boom")
	s := &scriptedStore{
		list:   func(*uint32) ([]LiveRow, error) { return nil, sentinel },
		detail: func(uint32) (*LiveRow, error) { return nil, sentinel },
		urls:   func(uint32) ([]PublicLiveURL, error) { return nil, sentinel },
	}
	svc := New(s)
	c := ctx()

	if _, err := svc.List(c, LivePublicListQuery{Page: 1, PerPage: 20}); !errors.Is(err, sentinel) || Code(err) != "" {
		t.Errorf("List store error = %v (code %q), want sentinel with empty code", err, Code(err))
	}
	if _, err := svc.Detail(c, 1); !errors.Is(err, sentinel) || Code(err) != "" {
		t.Errorf("Detail store error = %v (code %q), want sentinel with empty code", err, Code(err))
	}
	if _, err := svc.WebDetail(c, 1); !errors.Is(err, sentinel) || Code(err) != "" {
		t.Errorf("WebDetail store error = %v (code %q), want sentinel with empty code", err, Code(err))
	}

	// Detail whose row read succeeds but whose urls read fails still propagates.
	s.detail = func(uint32) (*LiveRow, error) {
		return &LiveRow{ID: 1, Status: visibility.StatusEnabled}, nil
	}
	if _, err := svc.Detail(c, 1); !errors.Is(err, sentinel) || Code(err) != "" {
		t.Errorf("Detail urls store error = %v (code %q), want sentinel with empty code", err, Code(err))
	}
}

func sorts(urls []PublicLiveURL) []int {
	out := make([]int, len(urls))
	for i, u := range urls {
		out[i] = u.Sort
	}
	return out
}

func idsOf(items []PublicLiveListItem) []uint32 {
	out := make([]uint32, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}
