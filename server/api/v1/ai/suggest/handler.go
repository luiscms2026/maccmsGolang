// Package suggest is the HTTP adapter for the D14 front-end AI find-movie input
// suggestion slice (v11 `app/api/controller/AiResponses.php::suggest()`,
// `GET /api/ai/suggest`, reference/raw/trace.tsv V23990). It wires the
// already-delivered service slice server/service/aichat/suggest
// (AiSuggestService, S51401) to gin:
//
//	GET /api/ai/suggest?q=…   — public, no login
//
// The adapter only performs the v11 controller-level duties: switch the
// endpoint on/off (`ai_search.enabled` && `ai_search.responses_enabled`,
// v11 AiResponsesService::enabled — off maps to 404 not_found), shape-validate
// the query string (the only allowed key is `q`; any extra key or a `q` that is
// not a single string is 422 validation_failed), resolve the connection-level
// client IP for the rate limit, call the service and map its sentinel errors
// 1:1 to the v11 machine codes.
//
// Behaviour, mirroring v11 AiSuggestService::suggest:
//
//   - no `q` (empty) → admin manual hot words + log-aggregated hot words, up
//     to 8;
//   - with `q` → visible movie titles starting with `q` (hits DESC, id DESC)
//     first, then hot words containing `q`, up to 8;
//   - every item carries an executable fast `plan` ({input, metadata:
//     {search_mode: "fast"}});
//   - per-client-IP fixed-window rate limit (search.suggest_rate_ip /
//     search.suggest_rate_window_sec): over the limit returns an empty list
//     (200, no error); Valkey unavailable passes through (fail-open).
//
// Secret handling: this endpoint reads no secret and returns no credential — it
// only relays movie titles and hot words with a search plan.
//
// Out of scope (recorded, not wired — component ≠ whole site): the production
// adapters for the ai_search config scope, the vod title finder, the search
// hot-word provider and the shared Valkey RateStore are injected by the
// integrator when constructing the service; this file does not register routes
// into the global router (shared wiring stays with the integrator).
// InitSuggestRouter exposes the route group for mounting and tests. The caller
// owns the /api group prefix and must add no authentication middleware upstream
// (公开组, v11 AiResponses::suggest carries no UserAuth middleware).
package suggest

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"

	svcsuggest "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/suggest"
	"github.com/gin-gonic/gin"
)

// SuggestPath is the public endpoint path (v11 app/api/route/route.php,
// AiResponses::suggest).
const SuggestPath = "/api/ai/suggest"

// Api is the HTTP adapter for GET /api/ai/suggest. It holds the prebuilt
// suggest service; a missing service fails closed (500) instead of guessing.
type Api struct {
	service *svcsuggest.Service
}

// NewApi builds the adapter. service is required (a nil one makes the handler
// fail closed with 500 internal_error).
func NewApi(service *svcsuggest.Service) *Api {
	return &Api{service: service}
}

// InitSuggestRouter mounts GET /api/ai/suggest onto the given router group.
// The caller owns the group prefix (normally /api) and must add no
// authentication middleware upstream — the endpoint is public with no login
// (v11 AiResponses::suggest carries no UserAuth middleware). Route registration
// into the global router is the integrator's job.
func InitSuggestRouter(group *gin.RouterGroup, api *Api) {
	group.GET("ai/suggest", api.Suggest)
}

// Suggest handles GET /api/ai/suggest: switch the endpoint on (404), validate
// the query shape (422), then run the service and return the v11 success
// envelope. The only hard error the service surfaces is a title-store failure,
// mapped to 500 internal_error (v11 lets the vod query exception bubble up);
// the rate-limit over-limit and Valkey failure degrade to an empty/partial list
// inside the service (fail-open), never an HTTP error.
func (a *Api) Suggest(c *gin.Context) {
	if a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.service.Enabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	if err := svcsuggest.ValidateQuery(c.Request.URL.Query()); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	res, err := a.service.Suggest(c.Request.Context(), svcsuggest.Input{
		Q:  c.Query("q"),
		IP: c.RemoteIP(),
	})
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	a.writeOK(c, res)
}

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars (v11
// TraceId::PATTERN).
var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated (v11 TraceId::resolve).
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":{"items":[…]}, "trace_id":"…"} with the X-Trace-Id
// response header. v11 AiResponses::suggest returns ApiResponse::ok(...) and
// does NOT set Content-Language (unlike POST /api/ai/chat), so neither does
// this adapter.
func (a *Api) writeOK(c *gin.Context, res svcsuggest.Result) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     res,
		"trace_id": tid,
	})
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// messageFor returns the zh-Hans message for a machine code, matching v11
// app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "not_found":
		return "请求的资源不存在"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
