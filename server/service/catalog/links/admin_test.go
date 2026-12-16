package links

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// ---- helpers ---------------------------------------------------------------

func strPtr(s string) *string { return &s }
func int8Ptr(v int8) *int8    { return &v }
func int32Ptr(v int32) *int32 { return &v }

type recordingInvalidator struct {
	mu      sync.Mutex
	domains []string
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.domains = append(r.domains, domain)
	return nil
}

func (r *recordingInvalidator) Domains() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.domains...)
}

type fakeFetcher struct {
	body string
	err  error
}

func (f fakeFetcher) Fetch(_ context.Context, _ string) (string, error) {
	return f.body, f.err
}

// mustCreate drives a valid Create through the service and fails the test on
// error, returning the persisted row.
func mustCreate(t *testing.T, svc *Service, in LinkInput) *Link {
	t.Helper()
	row, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create(%+v): %v", in, err)
	}
	return row
}

func validInput() LinkInput {
	return LinkInput{
		Type:   int8Ptr(0),
		Name:   strPtr("示例友链"),
		URL:    strPtr("https://a.example/"),
		Logo:   strPtr("https://a.example/logo.png"),
		Sort:   int32Ptr(0),
		Status: int8Ptr(1),
	}
}

// ---- TestD03 acceptance umbrella --------------------------------------------

// TestD03 is the friend-link admin CRUD / back-link acceptance umbrella. G04
// mirrors domains/03-catalog.md G4: create with field validation, the
// status=0 -> public-list-disappears cache-invalidation assertion, batch
// physical delete with link_i18n cascade, batch-edit all-or-nothing rollback,
// and the check-back-link result shape.
func TestD03(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("create_validates_fields_and_persists", testCreateValidates)
		t.Run("update_status_zero_hides_public_list_and_bumps_domain", testUpdateStatusZero)
		t.Run("delete_and_batch_delete_cascade_i18n", testDeleteCascadesI18n)
		t.Run("batch_update_rolls_back_on_any_invalid_row", testBatchUpdateRollsBack)
		t.Run("check_back_link_returns_normal_site_url_wap_url_error", testCheckBackLink)
		t.Run("detail_returns_row_or_not_found", testDetail)
	})
}

func testCreateValidates(t *testing.T) {
	// Positive: valid input persists with defaults applied where omitted.
	svc := New(NewMemoryStore())
	row := mustCreate(t, svc, validInput())
	if row.ID == 0 {
		t.Fatalf("Create id = 0, want assigned")
	}
	if row.Name != "示例友链" || row.URL != "https://a.example/" || row.Status != 1 {
		t.Fatalf("Create row = %+v", row)
	}

	// Defaults: omitted type/sort/status land on 0/0/1; name+url required.
	def := New(NewMemoryStore())
	d := mustCreate(t, def, LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example")})
	if d.Type != 0 || d.Sort != 0 || d.Status != 1 || d.Logo != "" {
		t.Fatalf("defaults = %+v", d)
	}

	cases := []struct {
		name string
		in   LinkInput
	}{
		{"type out of enum", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Type: int8Ptr(2)}},
		{"type negative", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Type: int8Ptr(-1)}},
		{"name empty", LinkInput{Name: strPtr(""), URL: strPtr("https://n.example")}},
		{"name missing", LinkInput{URL: strPtr("https://n.example")}},
		{"name over 60 runes", LinkInput{Name: strPtr(strings.Repeat("名", 61)), URL: strPtr("https://n.example")}},
		{"name control char", LinkInput{Name: strPtr("a\u0000b"), URL: strPtr("https://n.example")}},
		{"url empty", LinkInput{Name: strPtr("n"), URL: strPtr("")}},
		{"url missing", LinkInput{Name: strPtr("n")}},
		{"url javascript scheme", LinkInput{Name: strPtr("n"), URL: strPtr("javascript:alert(1)")}},
		{"url encoded javascript", LinkInput{Name: strPtr("n"), URL: strPtr("javascript&#58;alert(1)")}},
		{"url over 255 runes", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example/" + strings.Repeat("u", 256))}},
		{"logo javascript scheme", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Logo: strPtr("data:image/png")}},
		{"sort over max", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Sort: int32Ptr(32768)}},
		{"sort under min", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Sort: int32Ptr(-32769)}},
		{"status out of enum", LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Status: int8Ptr(2)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc := New(NewMemoryStore())
			_, err := svc.Create(context.Background(), c.in)
			if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("Create(%+v) err = %v, want ErrValidationFailed", c.in, err)
			}
			if code := Code(err); code != CodeValidationFailed {
				t.Fatalf("Code = %q, want %q", code, CodeValidationFailed)
			}
		})
	}

	// Boundary sort values are accepted.
	svc2 := New(NewMemoryStore())
	if _, err := svc2.Create(context.Background(), LinkInput{Name: strPtr("n"), URL: strPtr("https://n.example"), Sort: int32Ptr(sortMin)}); err != nil {
		t.Fatalf("Create(sort=min) err = %v", err)
	}
	if _, err := svc2.Create(context.Background(), LinkInput{Name: strPtr("n2"), URL: strPtr("https://n2.example"), Sort: int32Ptr(sortMax)}); err != nil {
		t.Fatalf("Create(sort=max) err = %v", err)
	}
}

func testUpdateStatusZero(t *testing.T) {
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "友链A", URL: "https://a.example", Logo: "", Sort: 0, Status: 1})
	inv := &recordingInvalidator{}
	svc := New(store, WithInvalidator(inv))

	// Public list exposes the enabled row.
	if got, err := svc.PublicList(context.Background(), nil, "zh-Hans", "zh-Hans"); err != nil || len(got) != 1 {
		t.Fatalf("PublicList before = (%v, %v), want 1 row", got, err)
	}

	// Backend disables the row: status=0.
	if _, err := svc.Update(context.Background(), 1, LinkInput{Status: int8Ptr(0)}); err != nil {
		t.Fatalf("Update(status=0): %v", err)
	}

	// The public list disappears immediately (no TTL wait)...
	if got, err := svc.PublicList(context.Background(), nil, "zh-Hans", "zh-Hans"); err != nil || len(got) != 0 {
		t.Fatalf("PublicList after = (%v, %v), want 0 rows", got, err)
	}

	// ...and the write fired the `link` domain invalidation.
	if domains := inv.Domains(); len(domains) != 1 || domains[0] != "link" {
		t.Fatalf("BumpDomain calls = %v, want exactly [\"link\"]", domains)
	}
}

func testDeleteCascadesI18n(t *testing.T) {
	store := NewMemoryStore(
		Link{ID: 1, Type: 0, Name: "a", URL: "https://a.example", Sort: 0, Status: 1},
		Link{ID: 2, Type: 0, Name: "b", URL: "https://b.example", Sort: 0, Status: 1},
	)
	store.SetName(1, "ja", "日本語A")
	store.SetName(2, "ja", "日本語B")
	svc := New(store)

	// Single delete cascades link_i18n and rejects unknown ids.
	if err := svc.Delete(context.Background(), 1); err != nil {
		t.Fatalf("Delete(1): %v", err)
	}
	if _, found, _ := store.FindByID(context.Background(), 1); found {
		t.Fatalf("link 1 must be gone")
	}
	if names, _ := store.Names(context.Background(), []int32{1}, "ja"); len(names) != 0 {
		t.Fatalf("link_i18n for 1 must be gone, got %v", names)
	}
	if err := svc.Delete(context.Background(), 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(999) err = %v, want ErrNotFound", err)
	}

	// Batch delete ignores unknown ids, deletes the rest, cascades i18n.
	n, err := svc.DeleteMany(context.Background(), []int32{2, 999, 2})
	if err != nil || n != 1 {
		t.Fatalf("DeleteMany = (%d, %v), want (1, nil)", n, err)
	}
	if _, found, _ := store.FindByID(context.Background(), 2); found {
		t.Fatalf("link 2 must be gone")
	}
	if names, _ := store.Names(context.Background(), []int32{2}, "ja"); len(names) != 0 {
		t.Fatalf("link_i18n for 2 must be gone, got %v", names)
	}
}

func testBatchUpdateRollsBack(t *testing.T) {
	store := NewMemoryStore(
		Link{ID: 1, Type: 0, Name: "a", URL: "https://a.example", Sort: 0, Status: 1},
		Link{ID: 2, Type: 0, Name: "b", URL: "https://b.example", Sort: 0, Status: 1},
	)
	svc := New(store)

	// First item valid, second item invalid (sort out of range): whole batch
	// rolls back, no partial success.
	_, err := svc.UpdateMany(context.Background(), []LinkBatchItem{
		{ID: 1, Input: LinkInput{Name: strPtr("改过")}},
		{ID: 2, Input: LinkInput{Sort: int32Ptr(40000)}},
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("UpdateMany err = %v, want ErrValidationFailed", err)
	}
	r1, _, _ := store.FindByID(context.Background(), 1)
	if r1.Name != "a" {
		t.Fatalf("id 1 name = %q, want unchanged \"a\" (rollback)", r1.Name)
	}
	r2, _, _ := store.FindByID(context.Background(), 2)
	if r2.Sort != 0 {
		t.Fatalf("id 2 sort = %d, want unchanged 0 (rollback)", r2.Sort)
	}

	// An unknown id also rejects the whole batch with ErrNotFound, nothing written.
	_, err = svc.UpdateMany(context.Background(), []LinkBatchItem{
		{ID: 1, Input: LinkInput{Name: strPtr("x")}},
		{ID: 999, Input: LinkInput{Name: strPtr("y")}},
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateMany(unknown id) err = %v, want ErrNotFound", err)
	}
	if r1, _, _ := store.FindByID(context.Background(), 1); r1.Name != "a" {
		t.Fatalf("id 1 name = %q, want unchanged \"a\" (rollback)", r1.Name)
	}

	// Fully valid batch updates all rows.
	n, err := svc.UpdateMany(context.Background(), []LinkBatchItem{
		{ID: 1, Input: LinkInput{Name: strPtr("新A")}},
		{ID: 2, Input: LinkInput{Name: strPtr("新B")}},
	})
	if err != nil || n != 2 {
		t.Fatalf("UpdateMany(valid) = (%d, %v), want (2, nil)", n, err)
	}
	if r1, _, _ := store.FindByID(context.Background(), 1); r1.Name != "新A" {
		t.Fatalf("id 1 name = %q, want 新A", r1.Name)
	}
}

func testCheckBackLink(t *testing.T) {
	// Normal: the page source contains the site host.
	svc := New(NewMemoryStore(), WithFetcher(fakeFetcher{body: "<a href=\"https://www.a.test/\">x</a>"}))
	res := svc.CheckBackLink(context.Background(), "https://target.example", "https://www.a.test/", "m.a.test")
	if !res.Normal || res.SiteURL != "www.a.test" || res.WapURL != "m.a.test" || res.Error != "" {
		t.Fatalf("normal result = %+v", res)
	}

	// Wap-only match counts too.
	svc = New(NewMemoryStore(), WithFetcher(fakeFetcher{body: "m.a.test"}))
	res = svc.CheckBackLink(context.Background(), "https://target.example", "https://www.a.test/", "m.a.test")
	if !res.Normal {
		t.Fatalf("wap-only match = %+v, want Normal true", res)
	}

	// No match -> normal false, no error.
	svc = New(NewMemoryStore(), WithFetcher(fakeFetcher{body: "nothing here"}))
	res = svc.CheckBackLink(context.Background(), "https://target.example", "https://www.a.test/", "m.a.test")
	if res.Normal || res.Error != "" {
		t.Fatalf("no-match result = %+v, want Normal false Error empty", res)
	}

	// Empty site url -> site_url_empty.
	svc = New(NewMemoryStore(), WithFetcher(fakeFetcher{body: "x"}))
	res = svc.CheckBackLink(context.Background(), "https://target.example", "", "m.a.test")
	if res.Normal || res.Error != "site_url_empty" {
		t.Fatalf("empty site url result = %+v, want Error site_url_empty", res)
	}

	// Fetch failures map to their machine reasons.
	for _, c := range []struct {
		fetchErr error
		want     string
	}{
		{ErrFetchBlocked, "blocked"},
		{ErrFetchTooLarge, "too_large"},
		{ErrFetchNetwork, "network"},
	} {
		svc := New(NewMemoryStore(), WithFetcher(fakeFetcher{err: c.fetchErr}))
		res := svc.CheckBackLink(context.Background(), "https://target.example", "https://www.a.test/", "m.a.test")
		if res.Normal || res.Error != c.want {
			t.Fatalf("fetch %v result = %+v, want Error %q", c.fetchErr, res, c.want)
		}
	}
}

func testDetail(t *testing.T) {
	store := NewMemoryStore(Link{ID: 7, Type: 1, Name: "内页", URL: "https://inner.example", Logo: "https://inner.example/l.png", Sort: 3, Status: 1})
	svc := New(store)

	row, err := svc.Detail(context.Background(), 7)
	if err != nil || row.ID != 7 || row.Type != 1 || row.Sort != 3 {
		t.Fatalf("Detail(7) = (%+v, %v)", row, err)
	}
	if _, err := svc.Detail(context.Background(), 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(999) err = %v, want ErrNotFound", err)
	}
}

// ---- focused negative / boundary cases -------------------------------------

// TestUpdateMergesAndValidates verifies update merge semantics: omitted fields
// keep the stored value, submitted fields are validated and overwritten.
func TestUpdateMergesAndValidates(t *testing.T) {
	store := NewMemoryStore(Link{ID: 1, Type: 0, Name: "旧名", URL: "https://old.example", Logo: "https://old.example/l.png", Sort: 5, Status: 1})
	svc := New(store)

	row, err := svc.Update(context.Background(), 1, LinkInput{Name: strPtr("新名")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if row.Name != "新名" || row.URL != "https://old.example" || row.Sort != 5 || row.Status != 1 {
		t.Fatalf("merged row = %+v", row)
	}

	// Invalid submitted scheme on update is rejected and leaves the row intact.
	if _, err := svc.Update(context.Background(), 1, LinkInput{URL: strPtr("ftp://x")}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Update(bad url) err = %v, want ErrValidationFailed", err)
	}
	if got, _, _ := store.FindByID(context.Background(), 1); got.URL != "https://old.example" {
		t.Fatalf("url after rejected update = %q, want unchanged", got.URL)
	}

	// Unknown id -> ErrNotFound.
	if _, err := svc.Update(context.Background(), 999, LinkInput{Name: strPtr("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(999) err = %v, want ErrNotFound", err)
	}
}

// TestCheckBackLinkWithoutScheme verifies the site-url scheme stripping:
// "https://www.a.test/" compares as "www.a.test" (sub-directories kept).
func TestCheckBackLinkWithoutScheme(t *testing.T) {
	svc := New(NewMemoryStore(), WithFetcher(fakeFetcher{body: "www.a.test/cms/"}))
	res := svc.CheckBackLink(context.Background(), "https://target.example", "https://a.test/cms/", "")
	if !res.Normal || res.SiteURL != "a.test/cms" {
		t.Fatalf("subdir result = %+v, want Normal true SiteURL a.test/cms", res)
	}
}

// TestCreateRejectsDisallowedFormatChar ensures the FormatCharGuard equivalent
// fires on a zero-width-space name.
func TestCreateRejectsDisallowedFormatChar(t *testing.T) {
	svc := New(NewMemoryStore())
	_, err := svc.Create(context.Background(), LinkInput{Name: strPtr("a\u200Bb"), URL: strPtr("https://n.example")})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(zwsp name) err = %v, want ErrValidationFailed", err)
	}
}
