// Package content is the HTTP adapter for the D17 「对外内容检索（只读）」
// OpenAPI v1 slice (v11 app/openapi/controller/Content.php,
// reference/raw/trace.tsv V27341/V27413):
//
//	GET /openapi/v1/content/{vod|art|manga}        → Content.index (list)
//	GET /openapi/v1/content/{vod|art|manga}/{id}   → Content.show (detail)
//
// It reuses the already-delivered orchestration slice
// server/service/openapi/content.Endpoint (auth → quota → Controller dispatch)
// without adding, duplicating or relaxing any query/filter/sort/visibility rule:
//
//   - the Endpoint runs the application-level HMAC signature + scope gate
//     (service/openapi/auth) first, then the rate-limit + daily-quota gate
//     (service/openapi/quota), and only then dispatches to the Controller,
//     which routes `:type` to the same read models as the front-site endpoints
//     (service/vod/public for vod, service/catalog/publicapi for art/manga);
//   - an unknown `:type` falls through to the Controller's default branch,
//     which returns not_found (404) — the second defence line behind the route
//     `pattern(['type' => 'vod|art|manga'])` the integrator adds at
//     registration time (never a 500, 17-open.md §A5);
//   - off-shelf (status!=1) and recycled rows are already excluded by the read
//     models' visibility predicate, so they never surface here.
//
// The list returns the v11 pagination envelope {items, pagination} and both
// endpoints carry the Content-Language header (the site language set, v11
// Lang::getLangSet(), echoed from the result). The response uses the v11
// front-end native envelope {"status":"ok"/"error", "data"/"error"/"message",
// "trace_id"} with the X-Trace-Id header (v11 ApiResponse::ok/paginated/error),
// not the GVA admin envelope. Rejections carry the v11 Retry-After header for
// the codes that own one: too_many_requests (the quota middleware's remaining
// rate-limit window) and dependency_unavailable (fixed 3s, matching the
// catalog/public adapter and conventions.md). open_app_quota_exceeded has no
// Retry-After (openapi.yaml: only too_many_requests carries it).
//
// The HTTP adapter duties are exactly: build the auth.Request from the raw
// request (method, verbatim path, raw query, body, and the X-App-Key /
// X-Timestamp / X-Nonce / X-Signature headers), resolve the per-request
// language/default-language, derive the client identity for the detail
// dispatch, call the Endpoint, and render the result or map the error 1:1 via
// content.Code / content.HTTPStatus.
//
// # Identity ordering (auth → quota → resolve identity, and the S51702 gap)
//
// v11 resolves the client identity inside the controller, i.e. only after the
// OpenApiAuthMiddleware + OpenApiQuotaMiddleware have passed (ClientIdentity::
// resolve runs on the token branch via UserAuthService::resolveRequestUser,
// which reads the member store). The Go service layer's Endpoint.Show takes a
// *pre-resolved* identity string (its signature, owned by S51702), so this
// adapter cannot run the member-store read after the auth gate through that
// call. To preserve the fixed order — a bad signature must fail 401
// open_app_signature_invalid, never surface a member-store outage as 503 — this
// adapter therefore resolves only the guest branch of ClientIdentity
// ("ip:<bucket>"), a pure derivation from the remote address that reads no
// dependency and can safely be computed before the Endpoint. The member branch
// (Bearer → "u:<id>") is deliberately not performed here; until S51702 grows a
// post-auth identity resolver hook on the Endpoint, art/manga detail's
// password-lock `restricted` field is computed against the guest identity only
// (the same member-group/purchase dimensions D08/D09 already declare unwired).
// This ordering limitation is recorded here rather than silently emulated.
//
// A component is not the whole site. The concrete GORM/Valkey adapters behind
// the Endpoint (auth.Store, quota.Store, credentials SecretProtector, the
// AppResolver → credentials.GetEffective, the nonce guard) and the route
// registration into the global router stay with the integrator.
// InitOpenApiContentRouter exposes the route group for mounting and tests; the
// caller owns the /openapi/v1 group prefix and must not add any authentication
// middleware upstream (the Endpoint owns the auth chain).
package content

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	svccontent "github.com/flipped-aurora/gin-vue-admin/server/service/openapi/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/gin-gonic/gin"
)

// maxBodyBytes bounds the request body read for the signature (the content
// endpoints are GET, so the body is empty in practice; the bound is purely
// defensive).
const maxBodyBytes = 1 << 20 // 1 MiB

// timeLayout is the v11 wire datetime format (MySQL "Y-m-d H:i:s"), used only
// for the art/manga item projection (publicapi.Item has no JSON tags).
const timeLayout = "2006-01-02 15:04:05"

// dependencyUnavailableRetryAfter is the fixed Retry-After for the
// dependency_unavailable 503 response (v11 conventions.md: 依赖故障响应带
// Retry-After; the catalog/public adapter uses the same fixed 3s).
const dependencyUnavailableRetryAfter = 3 * time.Second

// Machine codes returned by this adapter, mirroring v11 ErrorCode strings. The
// auth/quota codes are delegated through content.Code and kept verbatim; the
// remaining codes are this adapter's own fixed strings.
const (
	codeNotFound         = "not_found"
	codeValidationFailed = "validation_failed"
	codeInternalError    = "internal_error"
)

// Deps holds the injected dependencies for Api. Endpoint is the prebuilt
// auth → quota → dispatch chain (service/openapi/content.Endpoint); a nil one
// makes the handler fail closed (500 internal_error). Lang / DefaultLang
// default to "" when nil (the route/locale resolver is the integrator's
// concern).
type Deps struct {
	Endpoint *svccontent.Endpoint
	// Lang resolves the request language (v11 Lang::getLangSet()); it is echoed
	// as the Content-Language response header and fed to the read models. nil → "".
	Lang func(c *gin.Context) string
	// DefaultLang resolves the site default language (v11 defaultLang()); the
	// default language's content is the main-table fields. nil → "".
	DefaultLang func(c *gin.Context) string
}

// Api is the HTTP adapter for GET /openapi/v1/content/{type}[/{id}].
type Api struct {
	endpoint    *svccontent.Endpoint
	lang        func(*gin.Context) string
	defaultLang func(*gin.Context) string
}

// NewApi builds the adapter. A nil Endpoint fails closed at request time (500),
// never a placeholder success; nil lang/defaultLang fall back to "".
func NewApi(d Deps) *Api {
	a := &Api{
		endpoint:    d.Endpoint,
		lang:        d.Lang,
		defaultLang: d.DefaultLang,
	}
	if a.lang == nil {
		a.lang = func(*gin.Context) string { return "" }
	}
	if a.defaultLang == nil {
		a.defaultLang = func(*gin.Context) string { return "" }
	}
	return a
}

// InitOpenApiContentRouter mounts the content list/detail endpoints onto the
// given router group (reference/raw/trace.tsv V27341/V27413). The caller owns
// the /openapi/v1 group prefix and the route-level `pattern(['type' =>
// 'vod|art|manga', 'id' => '\d+'])` constraint (or its gin equivalent) — this
// adapter enforces the `:type` default-branch 404 and the `:id` digit-shape 404
// as the second defence line, but does not register into the global router
// (shared wiring stays with the integrator).
func InitOpenApiContentRouter(group *gin.RouterGroup, api *Api) {
	group.GET("content/:type", api.Index)
	group.GET("content/:type/:id", api.Show)
}

// Index handles GET /openapi/v1/content/{type}: build the signed request, run
// the Endpoint's auth → quota → dispatch chain, and render the pagination
// envelope with the Content-Language header. An unknown `:type` reaches the
// Controller's default branch → 404 not_found; an auth/quota rejection or a
// query-bound 422 short-circuits before the read models.
func (a *Api) Index(c *gin.Context) {
	tid := traceID(c)

	if a.endpoint == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	typ := c.Param("type")
	res, err := a.endpoint.Index(c.Request.Context(), buildAuthRequest(c), typ, a.lang(c), a.defaultLang(c), queryMap(c))
	if err != nil {
		a.writeContentError(c, err, tid)
		return
	}

	a.langHeader(c, res.Language)
	a.writePaginated(c, projectListItems(typ, res.Items), res.Pagination, tid)
}

// Show handles GET /openapi/v1/content/{type}/{id}: parse the digit-shaped
// `:id`, derive the guest client identity (v11 ClientIdentity::resolve's
// no-token branch — a pure IP derivation, no dependency read), run the
// Endpoint's auth → quota → dispatch chain, and render the detail envelope with
// the Content-Language header. The member branch of the identity (Bearer →
// "u:<id>") is not performed here — see the package doc's identity ordering
// note (S51702).
func (a *Api) Show(c *gin.Context) {
	tid := traceID(c)

	if a.endpoint == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	id, ok := a.pathID(c, tid)
	if !ok {
		return
	}

	typ := c.Param("type")

	// The detail dispatch feeds identity to publicapi.Detail's password-lock
	// `restricted` check (art/manga only; showVod ignores it). Only the guest
	// identity is derived here — a pure computation from the remote address that
	// touches no dependency — so a bad signature can never surface a
	// member-store failure as 503 before the auth gate. Resolving the member
	// identity (Bearer → "u:<id>") requires the member store and must happen
	// *after* auth + quota; Endpoint.Show takes a pre-resolved identity string
	// (service-layer signature), so that timing is an S51702 ordering gap,
	// recorded in the package doc rather than emulated here.
	identity := guestIdentity(c)

	res, err := a.endpoint.Show(c.Request.Context(), buildAuthRequest(c), typ, id, a.lang(c), a.defaultLang(c), identity)
	if err != nil {
		a.writeContentError(c, err, tid)
		return
	}

	a.langHeader(c, res.Language)
	a.writeOK(c, projectDetail(typ, res.Data), tid)
}

// ——— request assembly ———

// buildAuthRequest maps the raw HTTP request onto the auth.Request the Endpoint
// signs over. Path is the verbatim request path ("?"-less, leading "/" kept);
// RawQuery is the bytes after "?" without the "?"; Body is the raw body bytes
// (empty for GET). The four headers carry the application credential inputs.
func buildAuthRequest(c *gin.Context) auth.Request {
	body, _ := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes))
	return auth.Request{
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		RawQuery:  c.Request.URL.RawQuery,
		Body:      body,
		AppKey:    c.GetHeader("X-App-Key"),
		Timestamp: c.GetHeader("X-Timestamp"),
		Nonce:     c.GetHeader("X-Nonce"),
		Signature: c.GetHeader("X-Signature"),
	}
}

// queryMap returns every query parameter as a single-string map (last value
// wins), so the read models see the v11 `$request->get()` shape (all string
// values, and PHP resolves a duplicated key to its last occurrence — page=1&
// page=bad therefore yields "bad", which the query validator rejects 422).
func queryMap(c *gin.Context) map[string]any {
	q := c.Request.URL.Query()
	m := make(map[string]any, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			m[k] = vs[len(vs)-1]
		}
	}
	return m
}

// ——— client identity (v11 ClientIdentity::resolve, guest branch only) ———

// guestIdentity derives the v11 guest client identity ("ip:<bucket>") from the
// request's remote address. It is a pure computation (no store read), so it can
// be derived before the Endpoint's auth gate without ever touching a
// dependency. The member branch of ClientIdentity::resolve (Bearer → "u:<id>")
// is deliberately NOT implemented here — see the package doc's identity
// ordering note (S51702).
func guestIdentity(c *gin.Context) string {
	return "ip:" + rateLimitBucket(clientIP(c))
}

// clientIP returns the connection-level remote address (c.RemoteIP, the
// REMOTE_ADDR host portion), never a forwarded header (v11 ClientIp::resolve
// defaults to trusting no reverse proxy).
func clientIP(c *gin.Context) string {
	return c.RemoteIP()
}

// rateLimitBucket mirrors v11 ClientIp::rateLimitBucket: IPv4 (and IPv4-mapped
// IPv6) is not aggregated; a real IPv6 is aggregated to its /64 prefix.
func rateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is6() {
		return ip
	}
	if addr.Is4In6() {
		return addr.Unmap().String()
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}

// ——— path helpers ———

// pathID parses the :id path parameter against v11's `\d+` route pattern:
// non-digit or an overflowing value is a route miss (404), while a digit value
// flows to the Endpoint (the Controller applies its own id-range guard).
func (a *Api) pathID(c *gin.Context, tid string) (int64, bool) {
	raw := c.Param("id")
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, codeNotFound, 0, tid)
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, codeNotFound, 0, tid)
		return 0, false
	}
	return n, true
}

// ——— DTO projections (art/manga only; vodpublic types already carry JSON tags) ———

// catalogListItemDTO projects publicapi.Item (no JSON tags) onto the v11 wire
// shape shared with the front-site list (snake_case keys).
type catalogListItemDTO struct {
	ID        int32   `json:"id"`
	TypeID    int32   `json:"type_id"`
	Name      string  `json:"name"`
	Sub       string  `json:"sub"`
	En        string  `json:"en"`
	Hits      int32   `json:"hits"`
	HitsDay   int32   `json:"hits_day"`
	HitsWeek  int32   `json:"hits_week"`
	HitsMonth int32   `json:"hits_month"`
	Up        int32   `json:"up"`
	Down      int32   `json:"down"`
	Score     float64 `json:"score"`
	ScoreNum  int32   `json:"score_num"`
	PageCount int32   `json:"page_count"`
	UpdatedAt string  `json:"updated_at"`
}

// pageMetaDTO is one article page descriptor.
type pageMetaDTO struct {
	Page  int    `json:"page"`
	Title string `json:"title"`
}

// catalogDetailDTO projects publicapi.Detail onto the wire shape: the list
// fields plus the password lock (pwd_set/restricted) and, for art, the
// per-page descriptors.
type catalogDetailDTO struct {
	catalogListItemDTO
	PwdSet     bool          `json:"pwd_set"`
	Restricted bool          `json:"restricted"`
	Pages      []pageMetaDTO `json:"pages"`
}

// projectListItems maps the Controller's []any items to their wire shape. For
// art/manga the concrete elements are publicapi.Item (no JSON tags) and are
// projected; for vod the elements are vodpublic.ListItem (already tagged) and
// pass through verbatim. A nil slice is normalised to [] so JSON never emits
// null.
func projectListItems(typ string, items []any) any {
	if items == nil {
		return []any{}
	}
	if typ == "art" || typ == "manga" {
		out := make([]catalogListItemDTO, 0, len(items))
		for _, it := range items {
			if item, ok := it.(publicapi.Item); ok {
				out = append(out, toCatalogListItem(item))
			}
		}
		return out
	}
	return items
}

// projectDetail maps the Controller's detail data to its wire shape: art/manga
// details (publicapi.Detail, no JSON tags) are projected; vod details
// (vodpublic.Detail, already tagged) pass through verbatim.
func projectDetail(typ string, data any) any {
	if typ == "art" || typ == "manga" {
		if d, ok := data.(*publicapi.Detail); ok {
			return toCatalogDetail(d)
		}
		return data
	}
	return data
}

func toCatalogListItem(it publicapi.Item) catalogListItemDTO {
	return catalogListItemDTO{
		ID:        it.ID,
		TypeID:    it.TypeID,
		Name:      it.Name,
		Sub:       it.Sub,
		En:        it.En,
		Hits:      it.Hits,
		HitsDay:   it.HitsDay,
		HitsWeek:  it.HitsWeek,
		HitsMonth: it.HitsMonth,
		Up:        it.Up,
		Down:      it.Down,
		Score:     it.Score,
		ScoreNum:  it.ScoreNum,
		PageCount: it.PageCount,
		UpdatedAt: it.UpdatedAt.Format(timeLayout),
	}
}

func toCatalogDetail(d *publicapi.Detail) catalogDetailDTO {
	pages := make([]pageMetaDTO, 0, len(d.Pages))
	for _, p := range d.Pages {
		pages = append(pages, pageMetaDTO{Page: p.Page, Title: p.Title})
	}
	return catalogDetailDTO{
		catalogListItemDTO: toCatalogListItem(d.Item),
		PwdSet:             d.PwdSet,
		Restricted:         d.Restricted,
		Pages:              pages,
	}
}

// ——— envelope writers ———

// langHeader echoes the result language as the Content-Language response header
// (v11 ->header(['Content-Language' => $lang])). An empty language (nil Lang
// resolver) leaves the header unset.
func (a *Api) langHeader(c *gin.Context, lang string) {
	if lang != "" {
		c.Header("Content-Language", lang)
	}
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id header.
func (a *Api) writeOK(c *gin.Context, data any, tid string) {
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
func (a *Api) writePaginated(c *gin.Context, items any, p svccontent.Pagination, tid string) {
	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        p.Page,
			"per_page":    p.PerPage,
			"total":       p.Total,
			"total_pages": p.TotalPages,
		},
	}, tid)
}

// writeContentError maps the Endpoint error to its v11 machine code and HTTP
// status via content.Code/content.HTTPStatus, and attaches the Retry-After
// header for the codes that own one (too_many_requests carries the quota
// middleware's remaining window; dependency_unavailable carries the fixed 3s).
// An unknown/infrastructure error becomes 500 internal_error; the underlying
// error text is never echoed.
func (a *Api) writeContentError(c *gin.Context, err error, tid string) {
	code := svccontent.Code(err)
	status := svccontent.HTTPStatus(err)
	if code == "" {
		code = codeInternalError
		status = http.StatusInternalServerError
	}
	var retryAfter time.Duration
	switch code {
	case quota.CodeTooManyRequests:
		retryAfter = quota.RetryAfter(err)
		if retryAfter <= 0 {
			retryAfter = time.Second // v11 lower bound max(1, …)
		}
	case publicapi.CodeDependencyUnavailable:
		retryAfter = dependencyUnavailableRetryAfter
	}
	a.writeError(c, status, code, retryAfter, tid)
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status, the X-Trace-Id header and (when retryAfter > 0) the
// Retry-After header. The message is fixed and generic — the underlying error
// text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string, retryAfter time.Duration, tid string) {
	c.Header("X-Trace-Id", tid)
	if retryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	}
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case codeValidationFailed:
		return "参数校验失败"
	case codeNotFound:
		return "请求的资源不存在"
	case quota.CodeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case publicapi.CodeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	case auth.CodeSignatureInvalid:
		return "签名校验失败，请检查密钥与签名算法"
	case auth.CodeTimestampExpired:
		return "请求时间戳已过期或超出允许的时间偏差，请校准本地时钟"
	case auth.CodeNonceReplayed:
		return "该 nonce 已被使用，请为每次请求生成新的 nonce"
	case auth.CodeDisabled:
		return "该应用已被禁用，请联系站长启用后重试"
	case auth.CodeScopeDenied:
		return "该应用未被授予调用此接口所需的权限范围（scope）"
	case quota.CodeQuotaExceeded:
		return "该应用今日调用次数已达配额上限，请明天再试或联系管理员提高配额"
	default:
		return "服务器内部错误，请稍后再试"
	}
}

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated (v11 TraceId::resolve).
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); validTraceID(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// validTraceID reports whether v is exactly 32 lowercase hex chars.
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
