package content

import (
	"context"
	"math"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	vodpublic "github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
)

// VodReader is the subset of service/vod/public.Service the content endpoint
// uses (list + detail). The concrete *vodpublic.Service satisfies it; tests may
// inject a fake.
type VodReader interface {
	List(ctx context.Context, raw map[string]any, lang, defaultLang string) (*vodpublic.ListResult, error)
	Detail(ctx context.Context, id uint32, lang, defaultLang string) (*vodpublic.Detail, error)
}

// CatalogReader is the subset of service/catalog/publicapi.Service used for the
// art/manga types (list + detail). The concrete *publicapi.Service satisfies it;
// tests may inject a fake.
type CatalogReader interface {
	List(ctx context.Context, kind publicapi.Kind, f publicapi.ListFilter, q publicapi.ListQuery) (publicapi.ListResult, error)
	Detail(ctx context.Context, kind publicapi.Kind, id int32, identity string) (*publicapi.Detail, error)
}

// Controller is the pure dispatch orchestration (v11 Content::index/show): it
// routes the `:type` path segment to the matching public read model and never
// applies, duplicates or relaxes any query/visibility rule itself.
type Controller struct {
	vod     VodReader
	catalog CatalogReader
}

// New returns a Controller over the two read models. Both are required: a nil
// VodReader or CatalogReader panics immediately (the same "refuse startup"
// stance as the auth/quota slices) rather than failing at dispatch time.
func New(vod VodReader, catalog CatalogReader) *Controller {
	if vod == nil {
		panic("openapi/content: nil vod reader")
	}
	if catalog == nil {
		panic("openapi/content: nil catalog reader")
	}
	return &Controller{vod: vod, catalog: catalog}
}

// catalogKind maps the wire `:type` segment to the catalog Kind. It returns
// ok=false for any value other than art/manga, so the dispatch's default
// branch stays the single source of the not_found decision.
func catalogKind(typ string) (publicapi.Kind, bool) {
	switch typ {
	case "art":
		return publicapi.KindArt, true
	case "manga":
		return publicapi.KindManga, true
	default:
		return 0, false
	}
}

// Index implements Content::index: dispatch `:type` to the matching list read
// model and wrap the result in the pagination envelope with the resolved
// Content-Language. An unknown `:type` returns ErrNotFound (404 not_found) —
// the explicit default branch that guards against a broken route pattern
// falling through to a 500.
func (c *Controller) Index(ctx context.Context, typ, lang, defaultLang string, query map[string]any) (ListResult, error) {
	switch typ {
	case "vod":
		return c.indexVod(ctx, lang, defaultLang, query)
	case "art", "manga":
		kind, _ := catalogKind(typ)
		return c.indexCatalog(ctx, kind, lang, query)
	default:
		return ListResult{}, ErrNotFound
	}
}

// Show implements Content::show: dispatch `:type` to the matching detail read
// model and carry the resolved Content-Language. An unknown `:type` returns
// ErrNotFound; an invisible/missing row yields the read model's own ErrNotFound
// (both are not_found, matching v11 which does not distinguish them).
func (c *Controller) Show(ctx context.Context, typ string, id int64, lang, defaultLang, identity string) (DetailResult, error) {
	switch typ {
	case "vod":
		return c.showVod(ctx, id, lang, defaultLang)
	case "art", "manga":
		kind, _ := catalogKind(typ)
		return c.showCatalog(ctx, kind, id, lang, identity)
	default:
		return DetailResult{}, ErrNotFound
	}
}

func (c *Controller) indexVod(ctx context.Context, lang, defaultLang string, query map[string]any) (ListResult, error) {
	res, err := c.vod.List(ctx, query, lang, defaultLang)
	if err != nil {
		return ListResult{}, err
	}
	items := make([]any, len(res.Items))
	for i := range res.Items {
		items[i] = res.Items[i]
	}
	return ListResult{
		Items: items,
		Pagination: Pagination{
			Page:       res.Page,
			PerPage:    res.PerPage,
			Total:      res.Total,
			TotalPages: totalPages(res.Total, res.PerPage),
		},
		Language: lang,
	}, nil
}

func (c *Controller) indexCatalog(ctx context.Context, kind publicapi.Kind, lang string, query map[string]any) (ListResult, error) {
	f, q, err := parseCatalogList(kind, query)
	if err != nil {
		return ListResult{}, err
	}
	res, err := c.catalog.List(ctx, kind, f, q)
	if err != nil {
		return ListResult{}, err
	}
	items := make([]any, len(res.Items))
	for i := range res.Items {
		items[i] = res.Items[i]
	}
	return ListResult{
		Items: items,
		Pagination: Pagination{
			Page:       res.Page,
			PerPage:    res.PerPage,
			Total:      int(res.Total),
			TotalPages: totalPages(int(res.Total), res.PerPage),
		},
		Language: lang,
	}, nil
}

func (c *Controller) showVod(ctx context.Context, id int64, lang, defaultLang string) (DetailResult, error) {
	if id < 0 || id > math.MaxUint32 {
		return DetailResult{}, ErrNotFound
	}
	d, err := c.vod.Detail(ctx, uint32(id), lang, defaultLang)
	if err != nil {
		return DetailResult{}, err
	}
	return DetailResult{Data: d, Language: lang}, nil
}

func (c *Controller) showCatalog(ctx context.Context, kind publicapi.Kind, id int64, lang, identity string) (DetailResult, error) {
	if id < math.MinInt32 || id > math.MaxInt32 {
		return DetailResult{}, ErrNotFound
	}
	d, err := c.catalog.Detail(ctx, kind, int32(id), identity)
	if err != nil {
		return DetailResult{}, err
	}
	return DetailResult{Data: d, Language: lang}, nil
}

// totalPages mirrors v11 ApiResponse::paginated total_pages: ceil(total/
// per_page), 0 when per_page is not positive (which the read models never
// produce).
func totalPages(total, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return (total + perPage - 1) / perPage
}
