// Package public is the HTTP adapter for the D04 public search endpoints:
//
//	GET    /api/search            跨模块搜索（公开）
//	GET    /api/search/suggest    搜索联想（公开）
//	GET    /api/search/hot        热搜词（公开）
//	GET    /api/search/history    我的搜索历史（公开路径，游客恒空）
//	DELETE /api/search/history    清空我的搜索历史（公开路径，游客恒 no-op）
//	GET    /api/recommend         个性化推荐（公开，登录态可选）
//
// It maps the already-delivered service slices to gin, mirroring the v11
// controllers (app/api/controller/Search.php, Recommend.php) which only do
// "校验形状 → 取客户端 IP/登录态 → 调用 Service → 出参":
//
//   - server/service/search/service  (SearchService.Search)  — guard + 三级降级
//     编排；返回的 error 由 guard/query/singleflight 三个包各带机器码，本
//     适配器按码映射到 403 search_disabled / 403 search_verification_required /
//     429 too_many_requests(+Retry-After) / 422 validation_failed / 500。
//   - server/service/search/suggestflow (Service.Suggest) — 联想编排；空 wd
//     422、最少字数/限频返回空列表。请求键白名单（wd/module/lang）、module
//     取值白名单（in:all,vod,art,manga,topic,actor,role,website）与
//     search.enabled 门（403 search_disabled）是 suggestflow 明示留给接线层的，
//     由本适配器补齐，且顺序与 v11 suggest() 一致（module → 未知键 → 空 wd →
//     开关）。
//   - server/service/search/hotflow (Flow.Hot) — 热搜编排；内部自带
//     search.enabled 门（403 search_disabled）；limit 1..50 / days 1..365 的上
//     界由本适配器校验（422）。
//   - server/service/search/history (Service.UserHistory/ClearUserHistory) —
//     会员搜索历史；search.enabled 门（v11 assertEnabled）是该包明示留给接线
//     层的，由本适配器补齐；游客（userID<=0）读恒空、清空恒 204 no-op。
//   - server/service/search/recommendflow (Orchestrator.List) — 推荐编排；mid
//     非法 422、limit <1→12 / >30→30 的钳制由该编排处理；mid 的 shape 校验
//     （integer + in:1,2,12）与请求键白名单（limit/mid）由本适配器补齐。
//
// The response envelope is the v11 frontend-native envelope
// {"status":"ok","data":…,"trace_id":"…"} / {"status":"error","error":"<code>",
// "message":"<本地化>","trace_id":"…"} with the X-Trace-Id header, and 204 has
// no body (ApiResponse::noContent). Route registration stays with the
// integrator: InitPublicRouter exposes the route group for mounting and tests;
// the caller owns the /api group prefix and must add no authentication
// middleware upstream (公开组，登录态可选).
//
// A component is not the whole site: the concrete UserResolver (Bearer token →
// member id), the route/locale language resolver, and the search.enabled config
// read are injected as narrow boundaries; the per-module field enrichment
// suggest formatSuggestItem needs (name/pic) and recommend formatItem needs
// (vod year/area/duration, art/manga author/serial/remarks) is not produced by
// the suggestflow/recommendflow slices and is left unwired here.
package public

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/history"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
	searchsvc "github.com/flipped-aurora/gin-vue-admin/server/service/search/service"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggestflow"
	"github.com/gin-gonic/gin"
)

// Machine codes returned by this adapter, mirroring v11 ErrorCode strings.
const (
	codeValidationFailed           = "validation_failed"
	codeSearchDisabled             = "search_disabled"
	codeSearchVerificationRequired = "search_verification_required"
	codeTooManyRequests            = "too_many_requests"
	codeDependencyUnavailable      = "dependency_unavailable"
	codeInternalError              = "internal_error"
)

// suggestAllowedKeys mirrors v11 SearchService::ALLOWED_SUGGEST_KEYS
// (wd/module/lang); any other top-level query key is validation_failed (422).
var suggestAllowedKeys = map[string]struct{}{
	"wd": {}, "module": {}, "lang": {},
}

// suggestAllowedModules mirrors v11 SearchSuggestValidate's module `in:` rule
// (`in:all,vod,art,manga,topic,actor,role,website`). An absent module defaults
// to "all"; a present value outside this set (including the empty string) is
// validation_failed (422) — v11 rejects it instead of silently treating it as
// "all" or as a concrete module.
var suggestAllowedModules = map[string]struct{}{
	"all": {}, "vod": {}, "art": {}, "manga": {},
	"topic": {}, "actor": {}, "role": {}, "website": {},
}

// recommendAllowedKeys mirrors v11 Recommend::ALLOWED_QUERY_KEYS (limit/mid).
var recommendAllowedKeys = map[string]struct{}{
	"limit": {}, "mid": {},
}

// SearchService is the minimal slice of searchsvc.SearchService this adapter
// needs. A concrete *searchsvc.SearchService satisfies it; tests inject a
// fake for the error paths.
type SearchService interface {
	Search(ctx context.Context, in searchsvc.Input) (searchsvc.Result, error)
}

// SuggestService is the minimal slice of suggestflow.Service this adapter
// needs. A concrete *suggestflow.Service satisfies it.
type SuggestService interface {
	Suggest(ctx context.Context, in suggestflow.Input) (suggestflow.Result, error)
}

// HotFlow is the minimal slice of hotflow.Flow this adapter needs. A concrete
// *hotflow.Flow satisfies it.
type HotFlow interface {
	Hot(ctx context.Context, limit, days int) (hot.Result, error)
}

// HistoryService is the minimal slice of history.Service this adapter needs. A
// concrete *history.Service satisfies it.
type HistoryService interface {
	UserHistory(ctx context.Context, userID int64, limit int) ([]history.Item, error)
	ClearUserHistory(ctx context.Context, userID int64) error
}

// RecommendOrchestrator is the minimal slice of recommendflow.Orchestrator this
// adapter needs. A concrete *recommendflow.Orchestrator satisfies it.
type RecommendOrchestrator interface {
	List(ctx context.Context, ipBucket string, userID *int64, limit, mid int) ([]recommend.Item, error)
}

// UserResolver resolves the authenticated member id from the Bearer token
// (v11 UserAuthService::resolveRequestUser / findUserByToken). It returns 0
// for a guest (absent, invalid or expired token, or a pending/banned account)
// and a non-nil error only for a store/dependency failure, which the adapter
// maps to 503 dependency_unavailable.
type UserResolver interface {
	ResolveUserID(ctx context.Context, token string) (int64, error)
}

// Enabled reports whether search.enabled is true (v11 assertEnabled). It is
// applied to the suggest and history endpoints, whose service slices
// deliberately leave the switch to the wiring layer. A nil Enabled fails
// closed (false → 403 search_disabled), matching the guard and hotflow slices'
// zero-value-disabled stance.
type Enabled func(ctx context.Context) bool

// Deps holds the injected dependencies for Api. Each service may be nil; the
// corresponding handler then fails closed (500 internal_error) on first use.
// Users may be nil (a token-carrying request then fails 503); Enabled may be
// nil (search treated as disabled → 403); Lang defaults to "" (the route/locale
// resolver is the integrator's concern).
type Deps struct {
	Search    SearchService
	Suggest   SuggestService
	Hot       HotFlow
	History   HistoryService
	Recommend RecommendOrchestrator
	Users     UserResolver
	Enabled   Enabled
	// Lang resolves the route/locale language for the search/suggest response
	// (v11 Lang::getLangSet()); it feeds the search guard dedupe key and cache
	// key and is echoed as the Content-Language response header. nil → "".
	Lang func(c *gin.Context) string
}

// Api is the HTTP adapter for the six public search/recommend endpoints.
type Api struct {
	search    SearchService
	suggest   SuggestService
	hot       HotFlow
	history   HistoryService
	recommend RecommendOrchestrator
	users     UserResolver
	enabled   Enabled
	lang      func(*gin.Context) string
}

// NewApi builds the adapter. Missing dependencies fail closed at request time,
// never a placeholder success.
func NewApi(d Deps) *Api {
	a := &Api{
		search:    d.Search,
		suggest:   d.Suggest,
		hot:       d.Hot,
		history:   d.History,
		recommend: d.Recommend,
		users:     d.Users,
		enabled:   d.Enabled,
		lang:      d.Lang,
	}
	if a.lang == nil {
		a.lang = func(*gin.Context) string { return "" }
	}
	return a
}

// InitPublicRouter mounts the six public endpoints onto the given router group
// (reference/raw/routes.tsv / trace.tsv V23562/V24123/V24204/V24275/V24310/
// V22983). The caller owns the /api group prefix and must add no authentication
// middleware upstream — all endpoints are public with optional login.
func InitPublicRouter(group *gin.RouterGroup, api *Api) {
	group.GET("search", api.Search)
	group.GET("search/suggest", api.Suggest)
	group.GET("search/hot", api.Hot)
	group.GET("search/history", api.History)
	group.DELETE("search/history", api.ClearHistory)
	group.GET("recommend", api.Recommend)
}

// searchEnabled reports whether the search switch is on for the suggest and
// history endpoints (fail-closed when no checker is wired).
func (a *Api) searchEnabled(ctx context.Context) bool {
	if a.enabled == nil {
		return false
	}
	return a.enabled(ctx)
}

// userID resolves the optional member id from the Bearer token (0 = guest). It
// writes the failure envelope (503) and returns ok=false when a token is
// present but the resolver is missing or failed.
func (a *Api) userID(c *gin.Context, tid string) (int64, bool) {
	token := bearerToken(c)
	if token == "" {
		return 0, true
	}
	if a.users == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, 0, tid)
		return 0, false
	}
	id, err := a.users.ResolveUserID(c.Request.Context(), token)
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, 0, tid)
		return 0, false
	}
	return id, true
}

// queryMap returns every query parameter as a single-string map (first value
// wins), so the search service's assertNoUnknownKeys sees unknown keys verbatim.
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

// intQuery parses an optional bounded query integer (default when absent,
// 422 when present-but-invalid or out of range), mirroring think-validate's
// integer + between/egt/elt rules.
func intQuery(c *gin.Context, key string, def, min, max int) (int, bool) {
	v, present := c.GetQuery(key)
	if !present {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// visitorID mirrors v11 Search::suggest's visitor identity:
// md5((userID>0 ? "u:".userID : "guest") . "|" . user-agent).
func visitorID(userID int64, userAgent string) string {
	id := "guest"
	if userID > 0 {
		id = "u:" + strconv.FormatInt(userID, 10)
	}
	sum := md5.Sum([]byte(id + "|" + userAgent))
	return hex.EncodeToString(sum[:])
}

// mapSearchError maps a searchsvc.SearchService error to (code, retryAfter).
// The service returns guard.Error (search_disabled / search_verification_required
// / too_many_requests), query.ErrValidationFailed, or singleflight.Error
// (too_many_requests); anything else is a raw repository failure (internal).
func mapSearchError(err error) (code string, retryAfter int) {
	if code = guard.Code(err); code != "" {
		return code, guard.RetryAfterSeconds(err)
	}
	if code = query.Code(err); code != "" {
		return code, 0
	}
	if code = singleflight.Code(err); code != "" {
		return code, int(singleflight.RetryAfter(err) / time.Second)
	}
	return codeInternalError, 0
}

// statusFor maps an adapter machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case codeValidationFailed:
		return http.StatusUnprocessableEntity
	case codeSearchDisabled, codeSearchVerificationRequired:
		return http.StatusForbidden
	case codeTooManyRequests:
		return http.StatusTooManyRequests
	case codeDependencyUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case codeValidationFailed:
		return "参数校验失败"
	case codeSearchDisabled:
		return "搜索功能已被站长关闭"
	case codeSearchVerificationRequired:
		return "请先完成验证再继续搜索"
	case codeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case codeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "服务器内部错误，请稍后再试"
	}
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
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
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage, total int, tid string) {
	totalPages := 0
	if perPage > 0 && total > 0 {
		totalPages = (total + perPage - 1) / perPage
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
// a correct HTTP status and the X-Trace-Id header. The message is fixed and
// generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string, retryAfter int, tid string) {
	c.Header("X-Trace-Id", tid)
	if retryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(retryAfter))
	}
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// bearerTokenRe matches v11 UserAuthService::bearerToken (/^Bearer\s+(.+)$/i).
var bearerTokenRe = regexp.MustCompile(`(?i)^Bearer[ \t\n\r\f\v]+(.+)$`)

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// bearerToken extracts the trimmed token from the Authorization header, or ""
// when the header is absent or does not match the Bearer shape.
func bearerToken(c *gin.Context) string {
	m := bearerTokenRe.FindStringSubmatch(c.GetHeader("Authorization"))
	if m == nil {
		return ""
	}
	return strings.Trim(m[1], phpTrimChars)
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
		return ip // invalid or IPv4: return as-is
	}
	if addr.Is4In6() {
		return addr.Unmap().String()
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars.
var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
