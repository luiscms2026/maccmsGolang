package publiccategory

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

// normalize runs NormalizeListQuery and fails the test on an unexpected error.
func normalize(t *testing.T, raw map[string]string) ListQuery {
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

// TestD13 is the D13 domain entry point (live category public read slice). It
// groups the acceptance assertions under the V23401 label (GET
// /api/live-categories in reference/raw/trace.tsv) so checkgojson can verify
// non-empty run/pass events for this endpoint.
func TestD13(t *testing.T) {
	t.Run("V23401", func(t *testing.T) {
		t.Run("disabled_category_not_returned", TestListExcludesDisabledCategories)
		t.Run("unknown_key_422", TestNormalizeListQueryUnknownKeyRejected)
		t.Run("page_per_page_bounds_422", TestNormalizeListQueryBounds)
		t.Run("field_trimming_four_keys", TestListItemsTrimmedToFourKeys)
		t.Run("sort_asc_id_asc", TestListOrdering)
	})
}

func TestNormalizeListQueryDefaults(t *testing.T) {
	q := normalize(t, nil)
	if q.Page != PageDefault || q.PerPage != PerPageDefault {
		t.Fatalf("(page, per_page) = (%d, %d), want (%d, %d)",
			q.Page, q.PerPage, PageDefault, PerPageDefault)
	}

	q = normalize(t, map[string]string{"page": "3", "per_page": "50"})
	if q.Page != 3 || q.PerPage != 50 {
		t.Fatalf("(page, per_page) = (%d, %d), want (3, 50)", q.Page, q.PerPage)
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
	// Acceptance assertion: foo=1 → 422 (validation_failed).
	wantValidation(t, map[string]string{"foo": "1"})
	wantValidation(t, map[string]string{"page": "1", "extra": "x"})
	wantValidation(t, map[string]string{"cate_id": "1"})
	wantValidation(t, map[string]string{"status": "1"})
}

func TestNormalizeListQueryBounds(t *testing.T) {
	TestNormalizeListQueryPageBounds(t)
	TestNormalizeListQueryPerPageBounds(t)
}

func newSvc(rows []CategoryRow) *Service {
	return New(NewMemoryStore(rows), nil)
}

func TestListExcludesDisabledCategories(t *testing.T) {
	// Acceptance assertion: status=0 categories must not appear in the public
	// list; status=1 categories must.
	svc := newSvc([]CategoryRow{
		{ID: 1, Sort: 0, Status: StatusEnabled, Name: "央视", En: "cctv", Pic: "https://e/1.png"},
		{ID: 2, Sort: 0, Status: StatusDisabled, Name: "停用", En: "off", Pic: "https://e/2.png"},
		{ID: 3, Sort: 0, Status: StatusEnabled, Name: "卫视", En: "ws", Pic: "https://e/3.png"},
	})

	page, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d, want 2 (disabled category excluded)", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(page.Items))
	}
	for _, it := range page.Items {
		if it.ID == 2 {
			t.Fatalf("disabled category id=2 leaked into the public list: %+v", page.Items)
		}
	}
}

func TestListItemsTrimmedToFourKeys(t *testing.T) {
	// Acceptance assertion: returned items contain exactly id/name/en/pic —
	// no sort, no status, nothing else.
	svc := newSvc([]CategoryRow{
		{ID: 1, Sort: 7, Status: StatusEnabled, Name: "央视", En: "cctv", Pic: "https://e/1.png"},
	})

	page, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(page.Items))
	}

	got := jsonKeys(t, page.Items[0])
	want := []string{"en", "id", "name", "pic"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("item keys = %v, want %v (exactly four keys)", got, want)
	}

	// The value-level trim: only the four fields are populated.
	it := page.Items[0]
	if it.ID != 1 || it.Name != "央视" || it.En != "cctv" || it.Pic != "https://e/1.png" {
		t.Fatalf("item = %+v, want id/name/en/pic populated", it)
	}
}

func TestListOrdering(t *testing.T) {
	// sort ASC, id ASC: 10 first, then equal-sort broken by id ascending.
	svc := newSvc([]CategoryRow{
		{ID: 4, Sort: 50, Status: StatusEnabled, Name: "c50-id4"},
		{ID: 1, Sort: 10, Status: StatusEnabled, Name: "b10-id1"},
		{ID: 3, Sort: 10, Status: StatusEnabled, Name: "a10-id3"},
		{ID: 2, Sort: 30, Status: StatusEnabled, Name: "d30-id2"},
		{ID: 5, Sort: 0, Status: StatusDisabled, Name: "disabled"},
	})

	page, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if page.Total != 4 {
		t.Fatalf("total = %d, want 4 (disabled excluded)", page.Total)
	}
	if want := []uint32{1, 3, 2, 4}; !reflect.DeepEqual(idsOf(page.Items), want) {
		t.Fatalf("ids = %v, want %v (sort ASC, id ASC)", idsOf(page.Items), want)
	}
}

func TestListPaginationAndTotal(t *testing.T) {
	rows := make([]CategoryRow, 0, 5)
	for i := 1; i <= 5; i++ {
		rows = append(rows, CategoryRow{
			ID: uint32(i), Sort: uint32(i), Status: StatusEnabled,
			Name: "c" + string(rune('0'+i)),
		})
	}
	svc := newSvc(rows)

	page, err := svc.List(ctx(), ListQuery{Page: 2, PerPage: 2})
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
	page, err = svc.List(ctx(), ListQuery{Page: 99, PerPage: 2})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if page.Total != 5 || len(page.Items) != 0 {
		t.Fatalf("page 99 = total %d items %d, want total 5 items 0", page.Total, len(page.Items))
	}
}

// countingStore records how many times List is called so the cache behaviour
// can be observed without a network cache.
type countingStore struct {
	calls int
	rows  []CategoryRow
	err   error
}

func (s *countingStore) List(_ context.Context) ([]CategoryRow, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.rows, nil
}

func TestListCachesPagesUpToMaxCachedPage(t *testing.T) {
	store := &countingStore{rows: []CategoryRow{
		{ID: 1, Sort: 0, Status: StatusEnabled, Name: "央视", En: "cctv"},
	}}
	svc := New(store, NewMemoryCache(nil))

	// page 1 (≤ MaxCachedPage): first call builds and caches, second hits cache.
	if _, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20}); err != nil {
		t.Fatalf("List(1) = %v, want nil", err)
	}
	if store.calls != 1 {
		t.Fatalf("store calls after first List = %d, want 1", store.calls)
	}
	if _, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20}); err != nil {
		t.Fatalf("List(1) again = %v, want nil", err)
	}
	if store.calls != 1 {
		t.Fatalf("store calls after cached List = %d, want 1 (cache hit)", store.calls)
	}
}

func TestListSkipsCacheAboveMaxCachedPage(t *testing.T) {
	store := &countingStore{rows: []CategoryRow{
		{ID: 1, Sort: 0, Status: StatusEnabled, Name: "央视", En: "cctv"},
	}}
	svc := New(store, NewMemoryCache(nil))

	// page 11 (> MaxCachedPage): built directly, never cached.
	for i := 1; i <= 2; i++ {
		if _, err := svc.List(ctx(), ListQuery{Page: 11, PerPage: 20}); err != nil {
			t.Fatalf("List(11) #%d = %v, want nil", i, err)
		}
	}
	if store.calls != 2 {
		t.Fatalf("store calls after two page-11 Lists = %d, want 2 (direct query, no cache)", store.calls)
	}
}

func TestListNilCacheBuildsDirectly(t *testing.T) {
	store := &countingStore{rows: []CategoryRow{
		{ID: 1, Sort: 0, Status: StatusEnabled, Name: "央视", En: "cctv"},
	}}
	svc := New(store, nil)

	for i := 1; i <= 2; i++ {
		if _, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20}); err != nil {
			t.Fatalf("List #%d = %v, want nil", i, err)
		}
	}
	if store.calls != 2 {
		t.Fatalf("store calls with nil cache = %d, want 2 (always direct)", store.calls)
	}
}

func TestMemoryCacheExpiry(t *testing.T) {
	base := time.Now()
	clock := func() time.Time { return base }
	c := NewMemoryCache(clock)

	c.Set(ctx(), 1, 20, PublicCategoryPage{Total: 1})
	if _, ok := c.Get(ctx(), 1, 20); !ok {
		t.Fatalf("Get before expiry = not found, want found")
	}

	// Advance past the TTL: the entry must expire lazily on Get.
	base = base.Add(CacheTTL + time.Second)
	if _, ok := c.Get(ctx(), 1, 20); ok {
		t.Fatalf("Get after expiry = found, want expired")
	}
	if c.Len() != 0 {
		t.Fatalf("Len after expiry = %d, want 0", c.Len())
	}
}

func TestServicePropagatesStoreErrors(t *testing.T) {
	sentinel := errors.New("storage: boom")
	svc := New(&countingStore{err: sentinel}, nil)

	if _, err := svc.List(ctx(), ListQuery{Page: 1, PerPage: 20}); !errors.Is(err, sentinel) || Code(err) != "" {
		t.Fatalf("List store error = %v (code %q), want sentinel with empty code", err, Code(err))
	}
}

func TestCodeHelper(t *testing.T) {
	if Code(&ValidationError{Code: CodeValidationFailed}) != CodeValidationFailed {
		t.Fatalf("Code(validation) mismatch")
	}
	if Code(errors.New("other")) != "" {
		t.Fatalf("Code(other) must be empty")
	}
}

func jsonKeys(t *testing.T, v any) []string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func idsOf(items []PublicCategory) []uint32 {
	out := make([]uint32, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}
