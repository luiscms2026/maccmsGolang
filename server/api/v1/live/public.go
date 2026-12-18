package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/counter"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/publiccategory"
	"github.com/gin-gonic/gin"
)

// PublicReader is the public live-channel read slice this adapter needs
// (list/detail). A concrete *public.Service satisfies it.
type PublicReader interface {
	List(ctx context.Context, q public.LivePublicListQuery) (public.PublicLivePage, error)
	Detail(ctx context.Context, id uint32) (public.PublicLive, error)
}

// PublicCategoryReader is the public live-category read slice this adapter
// needs. A concrete *publiccategory.Service satisfies it.
type PublicCategoryReader interface {
	List(ctx context.Context, q publiccategory.ListQuery) (publiccategory.PublicCategoryPage, error)
}

// HitCounter is the click-count slice this adapter needs. A concrete
// *counter.Service satisfies it (Hit is the request path; Flush is the
// background buffer-flush path and is not routed here).
type HitCounter interface {
	Hit(ctx context.Context, id uint32) (counter.Echo, error)
}

// PublicApi is the HTTP adapter for the public live endpoints. It carries no
// actor/auth dependency: the endpoints are unauthenticated (v11 api routes
// 690–693).
type PublicApi struct {
	channels   PublicReader
	categories PublicCategoryReader
	hit        HitCounter
}

// NewPublicApi builds the adapter. channels/categories/hit are required (a nil
// one is a programming error, panicking here like the admin adapters).
func NewPublicApi(channels PublicReader, categories PublicCategoryReader, hit HitCounter) *PublicApi {
	if channels == nil || categories == nil || hit == nil {
		panic("live: nil service (channels/categories/hit are all required)")
	}
	return &PublicApi{channels: channels, categories: categories, hit: hit}
}

// InitPublicRouter mounts the public live endpoints onto the given router group
// (reference/raw/routes.tsv 690–693). The caller owns the /api group prefix and
// must add no authentication middleware upstream.
func InitPublicRouter(group *gin.RouterGroup, api *PublicApi) {
	group.GET("lives", api.ListChannels)
	group.GET("lives/:id", api.DetailChannel)
	group.GET("live-categories", api.ListCategories)
	group.POST("lives/:id/hit", api.Hit)
}

// ==================================================================
// Public channel endpoints.
// ==================================================================

// ListChannels handles GET /api/lives. The query is cate_id/page/per_page
// (LivePublicListValidate + LivePublicService::assertNoUnknownKeys); any other
// key, cate_id<=0 or an out-of-range page/per_page is 422.
func (a *PublicApi) ListChannels(c *gin.Context) {
	tid := traceID(c)
	q, err := public.NormalizeListQuery(queryMap(c))
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	page, err := a.channels.List(c.Request.Context(), q)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}
	a.writePaginated(c, mapItems(page.Items), page.Page, page.PerPage, page.Total, tid)
}

// DetailChannel handles GET /api/lives/:id. A missing or off-shelf channel is a
// single 404 (v11 does not distinguish "not exists" from "disabled").
func (a *PublicApi) DetailChannel(c *gin.Context) {
	tid := traceID(c)
	id, ok := parsePublicPathID(c, a, tid)
	if !ok {
		return
	}
	d, err := a.channels.Detail(c.Request.Context(), id)
	if err != nil {
		if public.Code(err) == public.CodeNotFound {
			a.writeError(c, http.StatusNotFound, codeNotFound, tid)
			return
		}
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}
	a.writeOK(c, mapDetail(d), tid)
}

// ==================================================================
// Public category endpoints.
// ==================================================================

// ListCategories handles GET /api/live-categories. The query is page/per_page
// only; any other key or an out-of-range page/per_page is 422.
func (a *PublicApi) ListCategories(c *gin.Context) {
	tid := traceID(c)
	q, err := publiccategory.NormalizeListQuery(queryMap(c))
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	page, err := a.categories.List(c.Request.Context(), q)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}
	a.writePaginated(c, page.Items, page.Page, page.PerPage, page.Total, tid)
}

// ==================================================================
// Hit endpoint.
// ==================================================================

// Hit handles POST /api/lives/:id/hit. A missing or off-shelf channel is a
// single 404; on success the response carries the four counters
// {hits, hits_day, hits_week, hits_month} (v11 returns 200 with a body — the
// controller "204 no body" comment is stale, see docs/reference/domains/13-live.md §H).
func (a *PublicApi) Hit(c *gin.Context) {
	tid := traceID(c)
	id, ok := parsePublicPathID(c, a, tid)
	if !ok {
		return
	}
	echo, err := a.hit.Hit(c.Request.Context(), id)
	if err != nil {
		// counter.Code returns "not_found" for a missing/off-shelf channel and
		// "" for a real storage failure.
		if counter.Code(err) == "not_found" {
			a.writeError(c, http.StatusNotFound, codeNotFound, tid)
			return
		}
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}
	a.writeOK(c, echo, tid)
}

// ==================================================================
// Wire DTOs (public).
// ==================================================================

// publicListItemDTO is the public list-item shape (v11
// LivePublicService::formatListItem, OpenAPI `PublicLiveListItem`) with the
// snake_case JSON keys.
type publicListItemDTO struct {
	ID        uint32 `json:"id"`
	CateID    uint32 `json:"cate_id"`
	Name      string `json:"name"`
	Sub       string `json:"sub"`
	En        string `json:"en"`
	Pic       string `json:"pic"`
	Blurb     string `json:"blurb"`
	Hits      uint32 `json:"hits"`
	HitsDay   uint32 `json:"hits_day"`
	HitsWeek  uint32 `json:"hits_week"`
	HitsMonth uint32 `json:"hits_month"`
	UpdatedAt string `json:"updated_at"`
}

// publicURLDTO is one live_url row in the public detail output (OpenAPI
// `LiveUrlEntry`).
type publicURLDTO struct {
	Sort     int    `json:"sort"`
	Quality  string `json:"quality"`
	Protocol string `json:"protocol"`
	URL      string `json:"url"`
}

// publicDetailDTO is the public detail shape (v11 LivePublicService::
// buildDetail, OpenAPI `PublicLive`): list-item fields + content + urls.
type publicDetailDTO struct {
	publicListItemDTO
	Content string         `json:"content"`
	URLs    []publicURLDTO `json:"urls"`
}

func mapItems(items []public.PublicLiveListItem) []publicListItemDTO {
	out := make([]publicListItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, publicListItemDTO{
			ID: it.ID, CateID: it.CateID, Name: it.Name, Sub: it.Sub,
			En: it.En, Pic: it.Pic, Blurb: it.Blurb,
			Hits: it.Hits, HitsDay: it.HitsDay, HitsWeek: it.HitsWeek, HitsMonth: it.HitsMonth,
			UpdatedAt: it.UpdatedAt,
		})
	}
	return out
}

func mapDetail(d public.PublicLive) publicDetailDTO {
	out := publicDetailDTO{
		publicListItemDTO: publicListItemDTO{
			ID: d.ID, CateID: d.CateID, Name: d.Name, Sub: d.Sub,
			En: d.En, Pic: d.Pic, Blurb: d.Blurb,
			Hits: d.Hits, HitsDay: d.HitsDay, HitsWeek: d.HitsWeek, HitsMonth: d.HitsMonth,
			UpdatedAt: d.UpdatedAt,
		},
		Content: d.Content,
		URLs:    make([]publicURLDTO, 0, len(d.URLs)),
	}
	for _, u := range d.URLs {
		out.URLs = append(out.URLs, publicURLDTO{Sort: u.Sort, Quality: u.Quality, Protocol: u.Protocol, URL: u.URL})
	}
	return out
}

// ==================================================================
// Public helpers (v11 frontend-native envelope).
// ==================================================================

// queryMap returns every query parameter as a single-string map (first value
// wins), so the public list services' assertNoUnknownKeys sees unknown keys
// verbatim.
func queryMap(c *gin.Context) map[string]string {
	q := c.Request.URL.Query()
	m := make(map[string]string, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			m[k] = vs[0]
		}
	}
	return m
}

// parsePublicPathID parses the :id path parameter. A non-numeric id does not
// match the v11 \d+ route and is 404, not 422.
func parsePublicPathID(c *gin.Context, a *PublicApi, tid string) (uint32, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusNotFound, codeNotFound, tid)
		return 0, false
	}
	return uint32(n), true
}

// validTraceID reports whether v is exactly 32 lowercase hex chars (the v11
// trace id shape).
func validTraceID(v string) bool {
	if len(v) != 32 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); validTraceID(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id header.
func (a *PublicApi) writeOK(c *gin.Context, data any, tid string) {
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} inside the success
// envelope.
func (a *PublicApi) writePaginated(c *gin.Context, items any, page, perPage, total int, tid string) {
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
		"data": gin.H{
			"items": items,
			"pagination": gin.H{
				"page":        page,
				"per_page":    perPage,
				"total":       total,
				"total_pages": totalPages(total, perPage),
			},
		},
		"trace_id": tid,
	})
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with
// a correct HTTP status and the X-Trace-Id header. The message is fixed and
// generic — the underlying error text is never echoed.
func (a *PublicApi) writeError(c *gin.Context, httpStatus int, code string, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  publicMessageForCode(code),
		"trace_id": tid,
	})
}

// publicMessageForCode returns the zh-Hans message for a machine code.
func publicMessageForCode(code string) string {
	switch code {
	case codeValidationFailed:
		return "参数校验失败"
	case codeNotFound:
		return "请求的资源不存在"
	default:
		return "服务器内部错误，请稍后再试"
	}
}
