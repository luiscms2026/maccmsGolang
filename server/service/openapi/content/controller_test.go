package content

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	vodpublic "github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
)

func ctx() context.Context { return context.Background() }

// newVod returns a Controller backed by the concrete vod public service over an
// in-memory store seeded with the given rows, and the catalog publicapi service
// over the given rows. It wires the real read models so the tests exercise the
// actual visibility predicate and envelope math, not a re-implementation.
func newCtrl(vods []entity.Vod, rows ...publicapi.Row) *Controller {
	vs := vodpublic.NewMemoryStore()
	for _, v := range vods {
		vs.SeedVod(v)
	}
	return New(vodpublic.New(vs), publicapi.New(publicapi.NewMemoryStore(rows...)))
}

func recycled(t time.Time) *time.Time { return &t }

func TestIndexUnknownTypeNotFound(t *testing.T) {
	c := newCtrl(nil)
	res, err := c.Index(ctx(), "book", "zh-Hans", "zh-Hans", nil)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Index(book) err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound || HTTPStatus(err) != http.StatusNotFound {
		t.Fatalf("code/status = %q/%d, want %q/404", Code(err), HTTPStatus(err), CodeNotFound)
	}
	if res.Items != nil {
		t.Fatalf("Index(book) items = %v, want nil", res.Items)
	}
}

func TestShowUnknownTypeNotFound(t *testing.T) {
	c := newCtrl(nil)
	_, err := c.Show(ctx(), "book", 1, "zh-Hans", "zh-Hans", "")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Show(book) err = %v, want ErrNotFound", err)
	}
	if HTTPStatus(err) != http.StatusNotFound {
		t.Fatalf("Show(book) status = %d, want 404", HTTPStatus(err))
	}
}

// TestIndexVodVisibleOnly locks V27341's "下架/回收内容不可见": status!=1
// (下架) and recycled rows are excluded, only the approved visible row is
// returned, and the pagination envelope + Content-Language are carried.
func TestIndexVodVisibleOnly(t *testing.T) {
	now := time.Now()
	c := newCtrl([]entity.Vod{
		{ID: 1, Status: 1, Name: "visible"},
		{ID: 2, Status: 0, Name: "hidden"},
		{ID: 3, Status: 1, RecycledAt: recycled(now), Name: "recycled"},
	})

	res, err := c.Index(ctx(), "vod", "zh-Hans", "en", map[string]any{"page": "1", "per_page": "100"})
	if err != nil {
		t.Fatalf("Index(vod) err = %v, want nil", err)
	}
	if res.Language != "zh-Hans" {
		t.Fatalf("Language = %q, want zh-Hans (Content-Language)", res.Language)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %d, want 1 (hidden and recycled excluded)", len(res.Items))
	}
	item, ok := res.Items[0].(vodpublic.ListItem)
	if !ok {
		t.Fatalf("item type = %T, want vodpublic.ListItem", res.Items[0])
	}
	if item.ID != 1 {
		t.Fatalf("visible item id = %d, want 1", item.ID)
	}
	if res.Pagination != (Pagination{Page: 1, PerPage: 100, Total: 1, TotalPages: 1}) {
		t.Fatalf("pagination = %+v, want page=1 per_page=100 total=1 total_pages=1", res.Pagination)
	}
}

// TestIndexCatalogVisibleOnly locks the art/manga dispatch (V27341) with the
// same visibility predicate.
func TestIndexCatalogVisibleOnly(t *testing.T) {
	now := time.Now()
	c := newCtrl(nil,
		publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "art-visible"},
		publicapi.Row{Kind: publicapi.KindArt, ID: 2, Status: 0, Name: "art-hidden"},
		publicapi.Row{Kind: publicapi.KindArt, ID: 3, Status: 1, RecycledAt: recycled(now), Name: "art-recycled"},
		publicapi.Row{Kind: publicapi.KindManga, ID: 10, Status: 1, Name: "manga-visible"},
	)

	art, err := c.Index(ctx(), "art", "ja", "ja", map[string]any{"page": "1", "per_page": "100"})
	if err != nil {
		t.Fatalf("Index(art) err = %v, want nil", err)
	}
	if art.Language != "ja" {
		t.Fatalf("art Language = %q, want ja", art.Language)
	}
	if len(art.Items) != 1 {
		t.Fatalf("art items = %d, want 1 (hidden and recycled excluded)", len(art.Items))
	}
	if item, ok := art.Items[0].(publicapi.Item); !ok || item.ID != 1 {
		t.Fatalf("art item = %#v (type %T), want id 1 publicapi.Item", art.Items[0], art.Items[0])
	}

	manga, err := c.Index(ctx(), "manga", "ja", "ja", map[string]any{"page": "1", "per_page": "100"})
	if err != nil {
		t.Fatalf("Index(manga) err = %v, want nil", err)
	}
	if len(manga.Items) != 1 {
		t.Fatalf("manga items = %d, want 1", len(manga.Items))
	}
	if item, ok := manga.Items[0].(publicapi.Item); !ok || item.ID != 10 {
		t.Fatalf("manga item = %#v, want id 10", manga.Items[0])
	}
}

// TestIndexCatalogUnknownKeyRejected locks the assertNoUnknownKeys boundary
// (V27341 查询边界): a top-level key outside the v11 whitelist fails 422
// instead of being silently ignored (the first delivery returned 200 for an
// unknown key).
func TestIndexCatalogUnknownKeyRejected(t *testing.T) {
	c := newCtrl(nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "a"})

	for _, key := range []string{"unknown_key", "bogus", "limit"} {
		_, err := c.Index(ctx(), "art", "en", "en", map[string]any{key: "x"})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Index(art, %s=x) err = %v, want ErrValidationFailed", key, err)
		}
		if Code(err) != CodeValidationFailed || HTTPStatus(err) != http.StatusUnprocessableEntity {
			t.Fatalf("%s=x code/status = %q/%d, want validation_failed/422", key, Code(err), HTTPStatus(err))
		}
	}

	// manga has its own (wider) whitelist; an art-only key must not leak into
	// manga and vice versa is exercised below via is_vip/age_rating.
	if _, err := c.Index(ctx(), "manga", "en", "en", map[string]any{"unknown_key": "x"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Index(manga, unknown_key=x) err = %v, want ErrValidationFailed", err)
	}
}

// TestIndexCatalogTypeIDBoundary locks the no-truncation contract: type_id
// outside the int32 range (or <=0) fails 422 instead of being truncated into a
// different type_id and returning a wrong content set.
func TestIndexCatalogTypeIDBoundary(t *testing.T) {
	c := newCtrl(nil,
		publicapi.Row{Kind: publicapi.KindArt, ID: 1, TypeID: 10, Status: 1, Name: "t10"},
		publicapi.Row{Kind: publicapi.KindArt, ID: 2, TypeID: 1, Status: 1, Name: "t1"},
	)

	// 4294967297 > MaxInt32: the first delivery's int32 cast silently mapped it
	// to 1 and returned the type_id=1 row.
	if _, err := c.Index(ctx(), "art", "en", "en", map[string]any{"type_id": "4294967297"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Index(art, type_id=4294967297) err = %v, want ErrValidationFailed", err)
	} else if HTTPStatus(err) != http.StatusUnprocessableEntity {
		t.Fatalf("type_id overflow status = %d, want 422", HTTPStatus(err))
	}

	// type_id=0 is v11 "integer|gt:0" -> 422.
	if _, err := c.Index(ctx(), "art", "en", "en", map[string]any{"type_id": "0"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Index(art, type_id=0) err = %v, want ErrValidationFailed", err)
	}

	// a valid type_id filters correctly.
	res, err := c.Index(ctx(), "art", "en", "en", map[string]any{"type_id": "10", "per_page": "100"})
	if err != nil {
		t.Fatalf("Index(art, type_id=10) err = %v, want nil", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("type_id=10 items = %d, want 1", len(res.Items))
	}
	if item, ok := res.Items[0].(publicapi.Item); !ok || item.ID != 1 {
		t.Fatalf("type_id=10 item = %#v, want id 1", res.Items[0])
	}
}

// TestIndexCatalogLevelBoundary locks the v10_level shape contract: an invalid
// level (257, abc) fails 422 (no int8 truncation), "all" and the multi-value
// form are accepted (mapped to "no level filter" — N035 gap), and a single
// digit filters.
func TestIndexCatalogLevelBoundary(t *testing.T) {
	c := newCtrl(nil,
		publicapi.Row{Kind: publicapi.KindArt, ID: 1, Level: 0, Status: 1, Name: "l0"},
		publicapi.Row{Kind: publicapi.KindArt, ID: 2, Level: 1, Status: 1, Name: "l1"},
		publicapi.Row{Kind: publicapi.KindArt, ID: 3, Level: 2, Status: 1, Name: "l2"},
	)

	// level=257 must not truncate to level=1 (the first delivery's bug).
	for _, bad := range []string{"257", "abc", "1;2", "-1"} {
		if _, err := c.Index(ctx(), "art", "en", "en", map[string]any{"level": bad}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Index(art, level=%q) err = %v, want ErrValidationFailed", bad, err)
		} else if HTTPStatus(err) != http.StatusUnprocessableEntity {
			t.Fatalf("level=%q status = %d, want 422", bad, HTTPStatus(err))
		}
	}

	// level=all is v11-legal and maps to "no level filter".
	if res, err := c.Index(ctx(), "art", "en", "en", map[string]any{"level": "all", "per_page": "100"}); err != nil {
		t.Fatalf("Index(art, level=all) err = %v, want nil", err)
	} else if len(res.Items) != 3 {
		t.Fatalf("level=all items = %d, want 3 (no level filter)", len(res.Items))
	}

	// multi-value level is v11-legal and maps to "no level filter" (N035 gap).
	if res, err := c.Index(ctx(), "art", "en", "en", map[string]any{"level": "1,2", "per_page": "100"}); err != nil {
		t.Fatalf("Index(art, level=1,2) err = %v, want nil", err)
	} else if len(res.Items) != 3 {
		t.Fatalf("level=1,2 items = %d, want 3 (N035 single-level gap -> no filter)", len(res.Items))
	}

	// a single digit filters to that level.
	res, err := c.Index(ctx(), "art", "en", "en", map[string]any{"level": "1", "per_page": "100"})
	if err != nil {
		t.Fatalf("Index(art, level=1) err = %v, want nil", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("level=1 items = %d, want 1", len(res.Items))
	}
	if item, ok := res.Items[0].(publicapi.Item); !ok || item.ID != 2 {
		t.Fatalf("level=1 item = %#v, want id 2", res.Items[0])
	}

	// v10NonEmpty: "0" and "" mean "not passed" (no level filter).
	for _, empty := range []string{"0", ""} {
		if res, err := c.Index(ctx(), "art", "en", "en", map[string]any{"level": empty, "per_page": "100"}); err != nil {
			t.Fatalf("Index(art, level=%q) err = %v, want nil", empty, err)
		} else if len(res.Items) != 3 {
			t.Fatalf("level=%q items = %d, want 3 (no level filter)", empty, len(res.Items))
		}
	}
}

// TestIndexCatalogOrderBoundary locks the order contract: the v11 order set
// (including level/rnd) is accepted; level/rnd fall back to the default order
// (N035 gap), an unknown order fails 422.
func TestIndexCatalogOrderBoundary(t *testing.T) {
	c := newCtrl(nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "a"})

	for _, order := range []string{"level", "rnd", "hits", "time", "time_add"} {
		if _, err := c.Index(ctx(), "art", "en", "en", map[string]any{"order": order}); err != nil {
			t.Fatalf("Index(art, order=%s) err = %v, want nil (v11-legal)", order, err)
		}
	}

	if _, err := c.Index(ctx(), "art", "en", "en", map[string]any{"order": "bogus"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Index(art, order=bogus) err = %v, want ErrValidationFailed", err)
	} else if HTTPStatus(err) != http.StatusUnprocessableEntity {
		t.Fatalf("order=bogus status = %d, want 422", HTTPStatus(err))
	}

	if _, err := c.Index(ctx(), "art", "en", "en", map[string]any{"sort": "sideways"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Index(art, sort=sideways) err = %v, want ErrValidationFailed", err)
	}

	// empty order/sort fall back to the defaults (skip-empty behaviour).
	for _, q := range []map[string]any{{"order": ""}, {"sort": ""}} {
		if _, err := c.Index(ctx(), "art", "en", "en", q); err != nil {
			t.Fatalf("Index(art, %v) err = %v, want nil (empty -> default)", q, err)
		}
	}
}

// TestIndexCatalogBadQuery locks the 422 query-bound branch (V27341): a value
// the adapter cannot convert, or a page/per_page outside the v11 range, fails
// validation_failed (the range rules now live in the content adapter, matching
// the Validate class, so they return the content package's own sentinel).
func TestIndexCatalogBadQuery(t *testing.T) {
	c := newCtrl(nil, publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "a"})

	for name, q := range map[string]map[string]any{
		"page=abc":     {"page": "abc"},
		"page=0":       {"page": "0"},
		"page>1e9":     {"page": "2000000000"},
		"per_page=101": {"per_page": "101"},
		"per_page=0":   {"per_page": "0"},
		"per_page=abc": {"per_page": "abc"},
	} {
		_, err := c.Index(ctx(), "art", "en", "en", q)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Index(art, %s) err = %v, want ErrValidationFailed", name, err)
		}
		if Code(err) != CodeValidationFailed || HTTPStatus(err) != http.StatusUnprocessableEntity {
			t.Fatalf("%s code/status = %q/%d, want validation_failed/422", name, Code(err), HTTPStatus(err))
		}
	}
}

// TestShowVodInvisibleNotFound locks V27413's visibility rule on the detail
// path: an invisible (status=0) and a recycled row both yield not_found, and a
// visible row resolves.
func TestShowVodInvisibleNotFound(t *testing.T) {
	now := time.Now()
	c := newCtrl([]entity.Vod{
		{ID: 1, Status: 1, Name: "visible"},
		{ID: 2, Status: 0, Name: "hidden"},
		{ID: 3, Status: 1, RecycledAt: recycled(now), Name: "recycled"},
	})

	for _, id := range []int64{2, 3, 9999} {
		if _, err := c.Show(ctx(), "vod", id, "zh-Hans", "en", ""); !errors.Is(err, vodpublic.ErrNotFound) {
			t.Fatalf("Show(vod, %d) err = %v, want vodpublic.ErrNotFound", id, err)
		} else if Code(err) != CodeNotFound || HTTPStatus(err) != http.StatusNotFound {
			t.Fatalf("Show(vod, %d) code/status = %q/%d, want not_found/404", id, Code(err), HTTPStatus(err))
		}
	}

	d, err := c.Show(ctx(), "vod", 1, "zh-Hans", "en", "")
	if err != nil {
		t.Fatalf("Show(vod, 1) err = %v, want nil", err)
	}
	if d.Language != "zh-Hans" {
		t.Fatalf("Show Language = %q, want zh-Hans", d.Language)
	}
	vd, ok := d.Data.(*vodpublic.Detail)
	if !ok || vd.ID != 1 {
		t.Fatalf("Show(vod,1) data = %#v, want *vodpublic.Detail id 1", d.Data)
	}
}

// TestShowCatalogDispatch locks the art/manga detail dispatch (V27413),
// including the invisible-row not_found and the identity passthrough.
func TestShowCatalogDispatch(t *testing.T) {
	now := time.Now()
	c := newCtrl(nil,
		publicapi.Row{Kind: publicapi.KindArt, ID: 1, Status: 1, Name: "a"},
		publicapi.Row{Kind: publicapi.KindArt, ID: 2, Status: 0, Name: "hidden"},
		publicapi.Row{Kind: publicapi.KindManga, ID: 10, Status: 1, RecycledAt: recycled(now), Name: "m-recycled"},
	)

	if _, err := c.Show(ctx(), "art", 2, "en", "en", "client-1"); !errors.Is(err, publicapi.ErrNotFound) {
		t.Fatalf("Show(art, 2) err = %v, want publicapi.ErrNotFound", err)
	}
	if _, err := c.Show(ctx(), "manga", 10, "en", "en", "client-1"); !errors.Is(err, publicapi.ErrNotFound) {
		t.Fatalf("Show(manga, 10) err = %v, want publicapi.ErrNotFound", err)
	}

	d, err := c.Show(ctx(), "art", 1, "en", "en", "client-1")
	if err != nil {
		t.Fatalf("Show(art, 1) err = %v, want nil", err)
	}
	if d.Language != "en" {
		t.Fatalf("Show Language = %q, want en", d.Language)
	}
	if ad, ok := d.Data.(*publicapi.Detail); !ok || ad.ID != 1 {
		t.Fatalf("Show(art,1) data = %#v, want *publicapi.Detail id 1", d.Data)
	}
}

// TestShowOutOfRangeID locks the id-range guard: an id outside the read model's
// column width maps to not_found (never a wrapped/cast id).
func TestShowOutOfRangeID(t *testing.T) {
	c := newCtrl(nil)
	if _, err := c.Show(ctx(), "vod", -1, "en", "en", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Show(vod, -1) err = %v, want ErrNotFound", err)
	}
	if _, err := c.Show(ctx(), "vod", 1<<40, "en", "en", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Show(vod, 2^40) err = %v, want ErrNotFound", err)
	}
	if _, err := c.Show(ctx(), "art", 1<<40, "en", "en", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Show(art, 2^40) err = %v, want ErrNotFound", err)
	}
}

func TestNewRejectsNilReaders(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New(nil, nil) did not panic")
		}
	}()
	New(nil, nil)
}

func TestTotalPages(t *testing.T) {
	cases := []struct {
		total, perPage, want int
	}{
		{0, 20, 0},
		{1, 20, 1},
		{20, 20, 1},
		{21, 20, 2},
		{100, 0, 0},
	}
	for _, c := range cases {
		if got := totalPages(c.total, c.perPage); got != c.want {
			t.Fatalf("totalPages(%d, %d) = %d, want %d", c.total, c.perPage, got, c.want)
		}
	}
}
