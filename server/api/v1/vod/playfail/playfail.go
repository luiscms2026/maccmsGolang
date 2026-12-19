// Package playfail is the HTTP adapter for the D02 「播放失败反馈」两个原生
// 前台上报端点 (v11 app/api/controller/PlayFail.php:27 report 与
// app/api/controller/Vod.php:99 playFail):
//
//	POST /api/play-fails           (顶层资源路径, V15334)
//	POST /api/vods/{id}/play-fail  (deprecated 兼容入口, V15926)
//
// 两个端点共享同一份业务实现, 与 v11 的收敛一致: 旧入口把 URL 路径里的
// vod_id 拼回请求体后转调同一份报告逻辑, 不存在"从旧端点绕开新端点限流"的
// 后门 (stage-12 任务包 12C 独立审核裁定)。本适配器只做控制器层职责:
//
//   - 读入请求体并交给 server/service/vod/playfail 的形状校验与事件归一
//     (顶层入口 Normalize, 旧入口 NormalizeLegacy —— 后者先跑
//     VodPlayFailValidate 的 sid/nid 列宽与 event 白名单, 再把路径 vod_id
//     以"路径优先"覆盖进请求体);
//   - 解析客户端真实来源 IP (c.RemoteIP, 不信任任何转发头);
//   - 把归一后的 playfail.Report 交给 server/service/vod/playfailreport
//     的 Report —— 那里是限流 (SocialRateLimiter 通用 IP 60s/30 + 单线路
//     300s/1)、线路存在性校验 (routeExists) 与 CounterBuffer 累加的唯一
//     属主;
//   - 把两类哨兵错误映射回 v11 信封: validation_failed → 422,
//     too_many_requests → 429 (带 Retry-After), 其余依赖/存储错误 → 500。
//
// 成功为 204 No Content (v11 ApiResponse::noContent), 不套用成功信封但保留
// X-Trace-Id 头; 失败为 {"status":"error","error":"<code>","message":"<本地化>",
// "trace_id":"…"}。无鉴权 (v11 两个端点是公开组, 不挂 UserAuth 中间件)。
//
// 本文件不把路由挂进全局 router (共享接线留给整合人); InitPlayFailRouter
// 暴露路由组供挂载与测试。调用方负责 /api 组前缀, 不得在上游加鉴权中间件。
// 生产 Valkey SocialRateLimiter、vod_play_source/vod_play_url 路由查询、
// CounterBuffer 与 PlayFailIpStore 适配器由整合人接线 (它们都在
// playfailreport.Service 的注入端口之后), 组件不等于整站。
package playfail

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfailreport"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:92,111; reference/raw/routes.tsv
// 643/648, trace.tsv V15334/V15926).
const (
	// TopLevelPath is POST /api/play-fails.
	TopLevelPath = "/api/play-fails"
	// LegacyPath is POST /api/vods/:id/play-fail (deprecated).
	LegacyPath = "/api/vods/:id/play-fail"
)

// Machine codes returned by this adapter, mirroring v11 ErrorCode strings
// (errors.tsv: validation_failed 422, too_many_requests 429, not_found 404).
const (
	codeValidationFailed = "validation_failed"
	codeTooManyRequests  = "too_many_requests"
	codeNotFound         = "not_found"
	codeInternalError    = "internal_error"
)

// maxBodyBytes bounds the POST body (a play-fail report is a tiny JSON object:
// vod_id/sid/nid/event/reason). The limit is purely defensive for an anonymous
// public write endpoint.
const maxBodyBytes = 64 << 10

// Reporter is the minimal slice of *playfailreport.Service this adapter needs.
// A concrete *playfailreport.Service satisfies it; tests inject a fake for the
// error paths. The service already applies the two SocialRateLimiter assertions
// (60s/30 generic IP, 300s/1 per IP per route), the route-existence check and
// the CounterBuffer accumulation, keyed on the client IP passed here.
type Reporter interface {
	Report(ctx context.Context, clientIP string, r playfail.Report) error
}

// Api is the HTTP adapter for the two play-fail report entries. It holds the
// prebuilt report service; a nil service fails closed (500) instead of
// guessing.
type Api struct {
	svc Reporter
}

// NewApi builds the adapter. svc may be nil (the handler then fails closed on
// first use, mirroring the openapp/comment adapters' fail-closed stance).
func NewApi(svc Reporter) *Api {
	return &Api{svc: svc}
}

// InitPlayFailRouter mounts both report entries onto the given router group.
// The caller owns the /api group prefix and must add no authentication
// middleware upstream (公开组). The static `play-fails` path is declared
// separately from the `vods/:id/play-fail` param route; gin matches them
// independently, so no static-over-param precedence is needed.
func InitPlayFailRouter(group *gin.RouterGroup, api *Api) {
	group.POST("play-fails", api.Report)
	group.POST("vods/:id/play-fail", api.ReportLegacy)
}

// Report handles POST /api/play-fails (V15334): read the body, normalize it
// (vod_id carried in the body), then run the shared report pipeline.
func (a *Api) Report(c *gin.Context) {
	tid := traceID(c)

	body, ok := a.readBody(c, tid)
	if !ok {
		return
	}
	r, err := playfail.Normalize(body)
	if err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	a.run(c, r, tid)
}

// ReportLegacy handles POST /api/vods/{id}/play-fail (V15926, deprecated):
// resolve the path vod_id (route pattern \d+, non-digit → 404), then normalize
// with the legacy shape checks and the path vod_id merged last (path wins over
// any body vod_id).
func (a *Api) ReportLegacy(c *gin.Context) {
	tid := traceID(c)

	vodID, ok := a.pathVodID(c, tid)
	if !ok {
		return
	}
	body, ok := a.readBody(c, tid)
	if !ok {
		return
	}
	r, err := playfail.NormalizeLegacy(vodID, body)
	if err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	a.run(c, r, tid)
}

// run executes the shared report pipeline for both entries and writes the
// 204 No Content success (v11 ApiResponse::noContent).
func (a *Api) run(c *gin.Context, r playfail.Report, tid string) {
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}
	if err := a.svc.Report(c.Request.Context(), clientIP(c), r); err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
}

// ==================================================================
// Binding helpers.
// ==================================================================

// readBody reads the request body once, bounded, as raw JSON. The service-level
// shape validation (object shape, unknown keys, required keys, strict uint,
// event/reason) runs afterwards inside Normalize/NormalizeLegacy; a body that
// cannot be read (over the bound, malformed I/O) is validation_failed 422.
func (a *Api) readBody(c *gin.Context, tid string) (json.RawMessage, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return nil, false
	}
	return json.RawMessage(data), true
}

// pathVodID parses the :id path parameter against v11's `\d+` route pattern: a
// non-digit segment (or an overflowing value) is a route miss (404 not_found),
// while "0"/"01" parse to an int and flow to the service (which rejects a
// non-existent vod_id=0 route as validation_failed via routeExists).
func (a *Api) pathVodID(c *gin.Context, tid string) (int, bool) {
	raw := c.Param("id")
	for i := 0; i < len(raw); i++ {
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

// clientIP returns the connection-level remote address (c.RemoteIP, the
// REMOTE_ADDR host portion), never a forwarded header. v11 ClientIp::resolve
// defaults to trusting no reverse proxy; trusting a caller-supplied
// X-Forwarded-For/X-Real-IP here would let an anonymous caller rotate the
// header and bypass the per-IP rate limits. The playfailreport service derives
// the rate-limit bucket from this address itself.
func clientIP(c *gin.Context) string {
	return c.RemoteIP()
}

// ==================================================================
// Error mapping.
// ==================================================================

// resolveCode resolves the machine code across the two reused slices:
// playfailreport.Code (too_many_requests / validation_failed sentinels, plus
// any wrapped service error) and playfail.ValidationCode (the pure-validation
// slice's validation_failed). Unknown errors yield "" (→ internal_error).
func resolveCode(err error) string {
	if err == nil {
		return ""
	}
	if c := playfailreport.Code(err); c != "" {
		return c
	}
	if c := playfail.ValidationCode(err); c != "" {
		return c
	}
	return ""
}

// statusFor maps an adapter machine code to its HTTP status (errors.tsv:
// validation_failed 422, too_many_requests 429, not_found 404).
func statusFor(code string) int {
	switch code {
	case codeValidationFailed:
		return http.StatusUnprocessableEntity
	case codeTooManyRequests:
		return http.StatusTooManyRequests
	case codeNotFound:
		return http.StatusNotFound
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
	case codeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case codeNotFound:
		return "请求的资源不存在"
	default:
		return "服务器内部错误，请稍后再试"
	}
}

// retryAfterSeconds returns the Retry-After header value for the codes that
// carry one. v11 429 too_many_requests carries the remaining window seconds
// (lower bound max(1, ttl)); playfailreport.Report collapses the rate-limit
// miss to a plain sentinel without the window TTL, so this adapter uses the
// lower bound 1 rather than omitting the contract header.
func retryAfterSeconds(code string) (int, bool) {
	if code == codeTooManyRequests {
		return 1, true
	}
	return 0, false
}

// writeServiceError maps a reused-service error to a v11 machine code and HTTP
// status. The message is fixed and generic — the underlying error text is never
// echoed, so no internal detail leaks into the response.
func (a *Api) writeServiceError(c *gin.Context, err error, tid string) {
	code := resolveCode(err)
	if code == "" {
		code = codeInternalError
	}
	a.writeError(c, statusFor(code), code, tid)
}

// ==================================================================
// Envelope writers.
// ==================================================================

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status, the X-Trace-Id header and (for the codes that carry one)
// the Retry-After header.
func (a *Api) writeError(c *gin.Context, httpStatus int, code, tid string) {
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
