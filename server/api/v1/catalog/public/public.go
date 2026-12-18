// Package public is the HTTP adapter for the D03 front-site public API
// endpoints. It maps the already-delivered service slices to gin, mirroring
// the v11 api controllers (Art/Manga/Actor/Role/Topic/Website/Link.php) which
// only do "校验形状 → 取语言/身份 → 调用 Service → 出参":
//
//	GET    /api/arts|mangas|actors|roles|topics|websites      公开分页列表
//	GET    /api/arts|mangas|actors|roles|topics|websites/:id  公开详情
//	GET    /api/arts/:id/pages/:page                          文章单页正文（仅 art）
//	POST   /api/{kind}s/:id/hit                               点击计数（200 快照）
//	POST   /api/{kind}s/:id/digg                              顶/踩（204 无响应体）
//	POST   /api/{kind}s/:id/score                             评分（204 无响应体）
//	POST   /api/{kind}s/:id/password                          密码校验（art/manga）
//	GET    /api/topics/recommend                              专题推荐位
//	GET    /api/links                                         友情链接列表
//
// It delegates to:
//
//   - server/service/catalog/publicapi (Service.List/Detail/ArticlePage/Hit/
//     Digg/Score/VerifyPassword) — the six-kind read/count/vote/password slice;
//   - server/service/catalog/topicrecommend (Service.Recommend) — the topic
//     recommend slot;
//   - server/service/catalog/links (Service.PublicList) — the friend-link
//     public list.
//
// The response envelope is the v11 frontend-native envelope
// {"status":"ok","data":…,"trace_id":"…"} / {"status":"error","error":"<code>",
// "message":"<本地化>","trace_id":"…"} with the X-Trace-Id header (and
// Retry-After on 503/429), and 204 has no body (ApiResponse::noContent). Route
// registration stays with the
// integrator: InitPublicRouter exposes the route group for mounting; the
// caller owns the /api group prefix and must add no authentication middleware
// upstream (公开组，登录态可选).
//
// A component is not the whole site. The concrete UserResolver (Bearer token →
// member id) and the request/default language resolvers are injected as narrow
// boundaries, and the production GORM+Valkey Store adapters for the three
// service slices are the integrator's concern. The following v11 surface is
// deliberately NOT wired by this adapter and is documented rather than
// silently emulated:
//
//   - member-group visibility (PopedomFilterService) and the points/purchase
//     unlock dimension — D08/D09, per publicapi.Detail.Restricted the only
//     restricted dimension here is the password lock;
//   - the entity-specific list filters (letter/class/tag/author/ids/tid/name)
//     and the v10 multi-value `level` ("all", "1,3") — publicapi.ListFilter
//     only models type_id/level(int8)/wd, so those query keys are rejected 422
//     (fail-closed) rather than silently dropped;
//   - GET /api/types (V08970, separate task, depends on tree.PublicTree);
//   - GET /api/mangas/:id/chapters/:sid/:nid (V17350) — no publicapi chapter
//     method;
//   - POST /api/websites/:id/visit (V23255) — no publicapi visit method.
package public

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/links"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/topicrecommend"
	"github.com/gin-gonic/gin"
)

// Machine codes returned by this adapter, mirroring v11 ErrorCode strings.
const (
	codeValidationFailed      = "validation_failed"
	codeNotFound              = "not_found"
	codePasswordIncorrect     = "password_incorrect"
	codePasswordNotRequired   = "password_not_required"
	codeTooManyRequests       = "too_many_requests"
	codeDependencyUnavailable = "dependency_unavailable"
	codeInternalError         = "internal_error"
)

// timeLayout is the v11 wire datetime format (MySQL "Y-m-d H:i:s").
const timeLayout = "2006-01-02 15:04:05"

// maxBodyBytes bounds the POST request bodies (password/digg/score are tiny;
// the limit is purely defensive).
const maxBodyBytes = 1 << 20

// kindRoute maps one public content kind to its v11 wire path segment (the
// plural form: art→arts, manga→mangas, actor→actors, role→roles, topic→topics,
// website→websites).
type kindRoute struct {
	kind publicapi.Kind
	path string
}

// kindRoutes enumerates the six public content kinds in route order.
var kindRoutes = []kindRoute{
	{publicapi.KindArt, "arts"},
	{publicapi.KindManga, "mangas"},
	{publicapi.KindActor, "actors"},
	{publicapi.KindRole, "roles"},
	{publicapi.KindTopic, "topics"},
	{publicapi.KindWebsite, "websites"},
}

// CatalogService is the minimal slice of publicapi.Service this adapter needs.
// A concrete *publicapi.Service satisfies it; tests inject a fake for the
// error paths.
type CatalogService interface {
	List(ctx context.Context, kind publicapi.Kind, f publicapi.ListFilter, q publicapi.ListQuery) (publicapi.ListResult, error)
	Detail(ctx context.Context, kind publicapi.Kind, id int32, identity string) (*publicapi.Detail, error)
	ArticlePage(ctx context.Context, id int32, page int, identity string) (*publicapi.ArticlePage, error)
	Hit(ctx context.Context, kind publicapi.Kind, id int32) (*publicapi.HitSnapshot, error)
	Digg(ctx context.Context, kind publicapi.Kind, id int32, direction publicapi.Direction, identity string) (publicapi.VoteDelta, error)
	Score(ctx context.Context, kind publicapi.Kind, id int32, value int32, identity string) (publicapi.ScoreDelta, error)
	VerifyPassword(ctx context.Context, kind publicapi.Kind, id int32, pwd string, identity string) error
}

// RecommendService is the minimal slice of topicrecommend.Service this adapter
// needs. A concrete *topicrecommend.Service satisfies it.
type RecommendService interface {
	Recommend(ctx context.Context, q topicrecommend.Query, lang, defaultLang string) (*topicrecommend.Result, error)
}

// LinkService is the minimal slice of links.Service this adapter needs. A
// concrete *links.Service satisfies it.
type LinkService interface {
	PublicList(ctx context.Context, typeFilter *int8, lang, defaultLang string) ([]links.LinkPublic, error)
}

// UserResolver resolves the authenticated member id from the Bearer token
// (v11 UserAuthService::resolveRequestUser). It returns 0 for a guest (absent,
// invalid or expired token) and a non-nil error only for a store/dependency
// failure, which the adapter maps to 503 dependency_unavailable. It is only
// consulted when a Bearer token is present; a nil resolver with a token-bearing
// request fails closed (503).
type UserResolver interface {
	ResolveUserID(ctx context.Context, token string) (int64, error)
}

// Deps holds the injected dependencies for Api. Each service may be nil; the
// corresponding handler then fails closed (500 internal_error) on first use.
// Users may be nil (a token-carrying request then fails 503); Lang/DefaultLang
// default to "" when nil (the route/locale resolver is the integrator's
// concern).
type Deps struct {
	Catalog   CatalogService
	Recommend RecommendService
	Links     LinkService
	Users     UserResolver
	// Lang resolves the request language (v11 Lang::getLangSet()); it is echoed
	// as the Content-Language response header. nil → "".
	Lang func(c *gin.Context) string
	// DefaultLang resolves the site default language (v11 defaultLang()); the
	// default language's content is the main-table fields. nil → "".
	DefaultLang func(c *gin.Context) string
}

// Api is the HTTP adapter for the D03 front-site public catalog endpoints.
type Api struct {
	catalog     CatalogService
	recommend   RecommendService
	links       LinkService
	users       UserResolver
	lang        func(*gin.Context) string
	defaultLang func(*gin.Context) string
}

// NewApi builds the adapter. Missing dependencies fail closed at request time,
// never a placeholder success.
func NewApi(d Deps) *Api {
	a := &Api{
		catalog:     d.Catalog,
		recommend:   d.Recommend,
		links:       d.Links,
		users:       d.Users,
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

// InitPublicRouter mounts the public catalog endpoints onto the given router
// group (reference/raw/routes.tsv / trace.tsv V15287/V16410-V23350, minus the
// V08970 /api/types, V17350 manga chapters and V23255 website visit entries
// that are separate tasks / out of this slice). The caller owns the /api group
// prefix and must add no authentication middleware upstream — all endpoints
// are public with optional login.
func InitPublicRouter(group *gin.RouterGroup, api *Api) {
	for _, k := range kindRoutes {
		group.GET(k.path, api.handleList(k.kind))
		group.GET(k.path+"/:id", api.handleDetail(k.kind))
		group.POST(k.path+"/:id/hit", api.handleHit(k.kind))
		group.POST(k.path+"/:id/digg", api.handleDigg(k.kind))
		group.POST(k.path+"/:id/score", api.handleScore(k.kind))
		if k.kind.HasPassword() {
			group.POST(k.path+"/:id/password", api.handleVerifyPassword(k.kind))
		}
	}
	// art-only single page; page is [1-9]\d* in v11 (route-level, 404 on 0 or
	// leading-zero), parsed in the handler.
	group.GET("arts/:id/pages/:page", api.handleArticlePage)
	// literal routes registered after the dynamic kind segments; gin's router
	// prioritises the static form.
	group.GET("topics/recommend", api.handleRecommend)
	group.GET("links", api.handleLinks)
}

// langHeader echoes the request language as the Content-Language response
// header (v11 ->header(['Content-Language' => $lang])).
func (a *Api) langHeader(c *gin.Context) {
	if l := a.lang(c); l != "" {
		c.Header("Content-Language", l)
	}
}

// ——— identity resolution ———

// identity resolves the v11 ClientIdentity string for the request: "u:<id>"
// for a logged-in member, "ip:<rate-limit-bucket>" for a guest. It writes the
// failure envelope (503) and returns ok=false only when a token is present but
// the resolver is missing or failed.
func (a *Api) identity(c *gin.Context, tid string) (string, bool) {
	token := bearerToken(c)
	if token != "" {
		if a.users == nil {
			a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
			return "", false
		}
		id, err := a.users.ResolveUserID(c.Request.Context(), token)
		if err != nil {
			a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
			return "", false
		}
		if id > 0 {
			return "u:" + strconv.FormatInt(id, 10), true
		}
	}
	return "ip:" + rateLimitBucket(clientIP(c)), true
}

// bearerToken extracts the trimmed token from the Authorization header, or ""
// when the header is absent or does not match the Bearer shape (v11
// UserAuthService::bearerToken, /^Bearer\s+(.+)$/i).
func bearerToken(c *gin.Context) string {
	v := c.GetHeader("Authorization")
	const prefix = "Bearer "
	if len(v) < len(prefix) || !strings.EqualFold(v[:len(prefix)], prefix) {
		return ""
	}
	return strings.Trim(v[len(prefix):], " \t\n\r\x00\x0B")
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

// ——— trace id ———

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

// ——— query helpers ———

// queryMap returns every query parameter as a single-string map (first value
// wins), so the topicrecommend service's ParseQuery sees unknown keys verbatim.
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

// withoutLang returns q with the `lang` key removed. The `lang` query
// parameter is the request-language dimension (v11
// TopicPublicService::ALLOWED_RECOMMEND_QUERY_KEYS contains lang;
// config/lang.php detect_var='lang'), consumed by the injected Lang resolver,
// not a recommend query key — topicrecommend.ParseQuery rejects it as unknown.
// Stripping it here lets the adapter consume the language while keeping the
// recommend service's query whitelist (num/ids/start/by) intact.
func withoutLang(q map[string]string) map[string]string {
	if _, ok := q["lang"]; !ok {
		return q
	}
	out := make(map[string]string, len(q)-1)
	for k, v := range q {
		if k != "lang" {
			out[k] = v
		}
	}
	return out
}

// listAllowedKey reports whether k is one of the list query keys modelled by
// publicapi.Service (ListFilter{type_id,level,wd} + ListQuery{page,per_page,
// order,sort}) plus the `lang` request-language dimension. `lang` is in v11
// ArtPublicService::ALLOWED_QUERY_KEYS (config/lang.php detect_var='lang'); it
// is consumed by the injected Lang resolver (via langHeader) and never passed
// to the service, so it must not be rejected. The v11 keys this slice does not
// model (letter/class/tag/author/ids/tid/name and the v10 multi-value level)
// are rejected 422 rather than silently ignored.
func listAllowedKey(k string) bool {
	switch k {
	case "type_id", "level", "wd", "page", "per_page", "order", "sort", "lang":
		return true
	default:
		return false
	}
}

// intQuery32 parses an optional int32 query parameter. It returns
// present=false when absent. A present-but-non-integer (v11 think-validate
// `integer`) value writes 422 and returns ok=false; the range check
// (type_id>0) stays in the service.
func (a *Api) intQuery32(c *gin.Context, name string, tid string) (v int32, present, ok bool) {
	raw, has := c.GetQuery(name)
	if !has {
		return 0, false, true
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return 0, true, false
	}
	return int32(n), true, true
}

// intQuery8 parses an optional int8 query parameter (the list `level` filter).
// A present-but-non-integer value writes 422; the 0-9 range check stays in the
// service (publicapi.validateFilter).
func (a *Api) intQuery8(c *gin.Context, name string, tid string) (v int8, present, ok bool) {
	raw, has := c.GetQuery(name)
	if !has {
		return 0, false, true
	}
	n, err := strconv.ParseInt(raw, 10, 8)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return 0, true, false
	}
	return int8(n), true, true
}

// ——— path helpers ———

// pathID parses the :id path parameter against v11's `\d+` route pattern:
// non-digit (including a minus sign) or an overflowing value is a route miss
// (404), while "0"/"00" parse to 0 and flow to the service, which reports
// not_found.
func (a *Api) pathID(c *gin.Context, tid string) (int32, bool) {
	raw := c.Param("id")
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, codeNotFound, tid)
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		a.writeError(c, http.StatusNotFound, codeNotFound, tid)
		return 0, false
	}
	return int32(n), true
}

// pathPage parses the :page path parameter against v11's `[1-9]\d*` route
// pattern: "0", a leading zero ("01") or any non-digit is a route miss (404).
func (a *Api) pathPage(c *gin.Context, tid string) (int, bool) {
	raw := c.Param("page")
	if raw == "" || raw[0] < '1' || raw[0] > '9' {
		a.writeError(c, http.StatusNotFound, codeNotFound, tid)
		return 0, false
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, codeNotFound, tid)
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		a.writeError(c, http.StatusNotFound, codeNotFound, tid)
		return 0, false
	}
	return n, true
}

// ——— body helpers ———

// strictBody reads the POST body (bounded), rejects a non-object body, and
// returns the raw key→value map. It mirrors v11's (array) $request->post()
// plus array_diff_key unknown-key rejection; the per-field validation stays in
// each handler.
func (a *Api) strictBody(c *gin.Context, tid string) (map[string]json.RawMessage, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		// Malformed JSON, a JSON array/string/number, or a null literal that
		// unmarshals to a nil map: none of them is the expected object shape.
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return nil, false
	}
	return raw, true
}

// rejectUnknownBodyKeys writes 422 when raw contains a key outside allowed
// (v11 array_diff_key). It returns true to continue, false after writing.
func (a *Api) rejectUnknownBodyKeys(c *gin.Context, raw map[string]json.RawMessage, tid string, allowed ...string) bool {
	for k := range raw {
		known := false
		for _, want := range allowed {
			if k == want {
				known = true
				break
			}
		}
		if !known {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return false
		}
	}
	return true
}

// stringBodyField decodes a raw JSON value as a string; ok is false for any
// non-string (number, bool, null, object, array).
func stringBodyField(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// int32BodyField decodes a raw JSON value as an int32; ok is false for any
// non-integer (float, string, bool, null, object, array) or an out-of-range
// value (v11 strict_uint / integer semantics).
func int32BodyField(raw json.RawMessage) (int32, bool) {
	var n int32
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return n, true
}

// ——— error mapping ———

// statusFor maps an adapter machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case codeValidationFailed, codePasswordIncorrect, codePasswordNotRequired:
		return http.StatusUnprocessableEntity
	case codeNotFound:
		return http.StatusNotFound
	case codeTooManyRequests:
		return http.StatusTooManyRequests
	case codeDependencyUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// retryAfterSeconds returns the Retry-After value (seconds, a positive
// integer) for the machine codes that carry a retry hint, or ok=false for
// codes without one (v11 conventions.md: 依赖故障响应带 Retry-After, 429 带
// 剩余窗口秒数). dependency_unavailable is fixed at 3, matching
// PasswordUnlockService/ContentVoteService (`Retry-After: 3`).
// too_many_requests carries the remaining window seconds; the rate limiter is
// unwired here (the integrator's concern) and the service never returns the
// sentinel yet, so it falls back to 1 — the v11 lower bound max(1, …) — rather
// than omitting the contract header.
func retryAfterSeconds(code string) (int, bool) {
	switch code {
	case codeDependencyUnavailable:
		return 3, true
	case codeTooManyRequests:
		return 1, true
	default:
		return 0, false
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case codeValidationFailed:
		return "参数校验失败"
	case codeNotFound:
		return "请求的资源不存在"
	case codePasswordIncorrect:
		return "密码不正确"
	case codePasswordNotRequired:
		return "该内容未设置这一路密码，无需校验"
	case codeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case codeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "服务器内部错误，请稍后再试"
	}
}

// writeError maps a publicapi/service error to the failure envelope. It uses
// the package Code() helpers of publicapi/topicrecommend/links (each returns
// the v11 machine code or "" for a raw storage failure).
func (a *Api) writeServiceError(c *gin.Context, code string, tid string) {
	if code == "" {
		code = codeInternalError
	}
	a.writeError(c, statusFor(code), code, tid)
}

// ——— envelope writers ———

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
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage int, total int64, tid string) {
	totalPages := 0
	if perPage > 0 && total > 0 {
		totalPages = int((total + int64(perPage) - 1) / int64(perPage))
	}
	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, tid)
}

// writeNoContent emits a 204 with no body (v11 ApiResponse::noContent) and the
// X-Trace-Id header.
func (a *Api) writeNoContent(c *gin.Context, tid string) {
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with
// a correct HTTP status, the X-Trace-Id header and (for the codes that carry
// one) the Retry-After header. The message is fixed and generic — the
// underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string, tid string) {
	c.Header("X-Trace-Id", tid)
	if sec, ok := retryAfterSeconds(code); ok {
		c.Header("Retry-After", strconv.Itoa(sec))
	}
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}
