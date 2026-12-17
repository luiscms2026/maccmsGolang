// Package danmaku is the HTTP adapter for the D11 public danmaku endpoints:
//
//	GET  /api/danmaku              — one-shot status=1 episode pull
//	GET  /api/danmaku/dplayer      — DPlayer fixed-tuple format
//	POST /api/danmaku              — send (login gate / audit / publish)
//	POST /api/danmaku/:id/report   — report (login + 24h dedup)
//
// It maps the already-implemented server/service/social/danmaku slice
// (List / DPlayer / Create / Report) to HTTP, mirroring v11
// app/api/controller/Danmaku.php:
//
//   - parse the strict query shape (vod_id/sid/nid required, optional limit,
//     any unknown key is validation_failed),
//   - parse the strict JSON body shape for the send endpoint (vod_id/sid/nid/
//     play_time/text required, optional type/color/name, any unknown key is
//     validation_failed),
//   - resolve the optional member identity from the `Authorization: Bearer`
//     token (nil = guest; a resolver failure is dependency_unavailable),
//   - hand everything to the service slice and map its machine codes 1:1:
//     validation_failed/word_filter_rejected→422, unauthenticated→401,
//     not_found→404, danmaku_disabled→403, too_many_requests→429, and any
//     non-machine error (repository/broadcaster/dedup authority unavailable)
//     to dependency_unavailable→503.
//
// GET /api/danmaku/dplayer returns the third-party DPlayer contract
// {"code":1,"data":[[...],...]} without the ApiResponse envelope, exactly like
// v11 dplayer(); every other endpoint uses the v11 front-end envelope.
// POST /api/danmaku/{id}/report returns 204 No Content with the X-Trace-Id
// header (v11 ApiResponse::noContent).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests. The caller owns the /api group prefix and must add no
// authentication middleware upstream — all four endpoints are public in v11
// (Danmaku.php carries no UserAuth middleware; login gating is enforced inside
// the service slice). The concrete member-token resolution and client-IP
// resolution are injected here as small interfaces so the slice is testable
// with httptest + synthetic doubles and the production adapters can be wired by
// the integrator without touching this package.
package danmaku

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	svcdanmaku "github.com/flipped-aurora/gin-vue-admin/server/service/social/danmaku"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:392-395).
const (
	// ListPath is the public one-shot episode pull endpoint.
	ListPath = "/api/danmaku"
	// DPlayerPath is the DPlayer-player compatible pull endpoint.
	DPlayerPath = "/api/danmaku/dplayer"
)

// codeDependencyUnavailable mirrors v11 dependency_unavailable (503): a
// repository / broadcaster / dedup-authority failure surfaced as a raw
// (non-machine-code) error by the service slice.
const codeDependencyUnavailable = "dependency_unavailable"

// phpTrimChars is PHP trim()'s default character list, used to trim the Bearer
// token exactly as v11 UserAuthService::bearerToken does.
const phpTrimChars = " \t\n\r\x00\x0B"

// UserResolver resolves the authenticated member identity from the Bearer token
// (v11 UserAuthService::findUserByToken). A nil *svcdanmaku.Viewer means guest
// (absent, invalid or expired token, or a pending/banned account); only a store
// failure returns a non-nil error (mapped to 503 dependency_unavailable).
type UserResolver interface {
	Resolve(ctx context.Context, token string) (*svcdanmaku.Viewer, error)
}

// Api is the HTTP adapter for the four public danmaku endpoints. It holds the
// prebuilt *svcdanmaku.Service (bound to its repository, broadcaster, dedup
// authority and config provider) plus the per-request user resolver and client
// IP resolver; a missing dependency fails closed (503) instead of guessing.
type Api struct {
	svc      *svcdanmaku.Service
	users    UserResolver
	clientIP func(*gin.Context) string
}

// NewApi builds the adapter. svc is required for every endpoint; users feeds the
// send/report login gate (a nil users makes a token-bearing request fail closed
// with 503, while an absent token still resolves to guest). clientIP defaults to
// c.ClientIP() (the integrator swaps in the trusted-proxy-aware resolver).
func NewApi(svc *svcdanmaku.Service, users UserResolver) *Api {
	return &Api{svc: svc, users: users, clientIP: (*gin.Context).ClientIP}
}

// InitRouter mounts all four endpoints onto the given router group. The caller
// owns the /api group prefix and must add no authentication middleware upstream
// (公开组).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("danmaku", api.List)
	group.GET("danmaku/dplayer", api.DPlayer)
	group.POST("danmaku", api.Create)
	group.POST("danmaku/:id/report", api.Report)
}

// danmakuJSON is the public representation of one danmaku row (v11
// DanmakuService::formatPublic: id, vod_id, sid, nid, user_id, user_name,
// play_time, type, color, text, created_at — no ip/status/report). The service
// DTO carries no JSON tags, so the snake_case keys are spelled out here.
type danmakuJSON struct {
	ID        int64   `json:"id"`
	VodID     int64   `json:"vod_id"`
	SID       int32   `json:"sid"`
	NID       int32   `json:"nid"`
	UserID    int64   `json:"user_id"`
	UserName  string  `json:"user_name"`
	PlayTime  float64 `json:"play_time"`
	Type      int8    `json:"type"`
	Color     string  `json:"color"`
	Text      string  `json:"text"`
	CreatedAt string  `json:"created_at"`
}

func toJSON(d *svcdanmaku.DTO) danmakuJSON {
	return danmakuJSON{
		ID:        d.ID,
		VodID:     d.VodID,
		SID:       d.SID,
		NID:       d.NID,
		UserID:    d.UserID,
		UserName:  d.UserName,
		PlayTime:  d.PlayTime,
		Type:      d.Type,
		Color:     d.Color,
		Text:      d.Text,
		CreatedAt: d.CreatedAt,
	}
}

// createInput is the strict JSON body of POST /api/danmaku. Pointer fields
// carry presence: sid/nid/play_time/text are required, and 0 is a valid value
// for sid/nid/play_time, so absence must be distinguishable from zero.
type createInput struct {
	VodID    *int64   `json:"vod_id"`
	SID      *int32   `json:"sid"`
	NID      *int32   `json:"nid"`
	PlayTime *float64 `json:"play_time"`
	Type     *int8    `json:"type"`
	Color    *string  `json:"color"`
	Text     *string  `json:"text"`
	Name     *string  `json:"name"`
}

// bindCreate decodes the send body strictly: unknown keys are rejected
// (DisallowUnknownFields) and trailing non-whitespace data is rejected.
func bindCreate(c *gin.Context) (*createInput, error) {
	var in createInput
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("danmaku: trailing data in create body")
		}
		return nil, err
	}
	return &in, nil
}

// List handles GET /api/danmaku: the one-shot status=1 episode pull.
func (a *Api) List(c *gin.Context) {
	tid := traceID(c)
	vodID, sid, nid, limit, ok := a.parseListQuery(c, tid)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}
	rows, err := a.svc.List(c.Request.Context(), vodID, sid, nid, limit)
	if err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	out := make([]danmakuJSON, len(rows))
	for i := range rows {
		out[i] = toJSON(&rows[i])
	}
	a.writeOK(c, out, tid)
}

// DPlayer handles GET /api/danmaku/dplayer: the same episode pull rendered as
// the DPlayer fixed-length tuple list, wrapped in {"code":1,"data":[...]}
// (no ApiResponse envelope).
func (a *Api) DPlayer(c *gin.Context) {
	tid := traceID(c)
	vodID, sid, nid, limit, ok := a.parseListQuery(c, tid)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}
	rows, err := a.svc.DPlayer(c.Request.Context(), vodID, sid, nid, limit)
	if err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{"code": 1, "data": rows})
}

// Create handles POST /api/danmaku: the send path (login gate / audit / publish).
func (a *Api) Create(c *gin.Context) {
	tid := traceID(c)

	in, err := bindCreate(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, svcdanmaku.CodeValidationFailed, tid)
		return
	}
	// Shape validation before any dependency or identity access (v11 validates
	// before resolving the user), so a malformed body is 422 even when a
	// dependency is down.
	if in.VodID == nil || *in.VodID <= 0 ||
		in.SID == nil || *in.SID < 0 ||
		in.NID == nil || *in.NID < 0 ||
		in.PlayTime == nil ||
		in.Text == nil {
		a.writeError(c, http.StatusUnprocessableEntity, svcdanmaku.CodeValidationFailed, tid)
		return
	}

	viewer, ok := a.resolveViewer(c, tid)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}

	req := svcdanmaku.CreateRequest{
		VodID:    *in.VodID,
		SID:      *in.SID,
		NID:      *in.NID,
		PlayTime: *in.PlayTime,
		Type:     typeOrDefault(in.Type),
		Color:    strOrEmpty(in.Color),
		Text:     *in.Text,
		Name:     strOrEmpty(in.Name),
	}

	dto, err := a.svc.Create(c.Request.Context(), viewer, a.clientIP(c), req)
	if err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	a.writeOK(c, toJSON(dto), tid)
}

// Report handles POST /api/danmaku/{id}/report: login + 24h dedup.
func (a *Api) Report(c *gin.Context) {
	tid := traceID(c)

	// v11 route `danmaku/:id/report` casts the id to int; a non-numeric id
	// becomes 0 and the lookup misses → not_found (same exit as a missing id).
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, svcdanmaku.CodeNotFound, tid)
		return
	}

	viewer, ok := a.resolveViewer(c, tid)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}

	outcome, err := a.svc.Report(c.Request.Context(), id, viewer)
	if err != nil {
		a.writeServiceError(c, err, tid)
		return
	}
	// v11 maps ReportOutcome::Closed (target exists but status!=1) to 404,
	// the same exit as a missing id; Counted and Duplicate are both 204.
	if outcome == svcdanmaku.ReportClosed {
		a.writeError(c, http.StatusNotFound, svcdanmaku.CodeNotFound, tid)
		return
	}
	a.writeNoContent(c, tid)
}

// parseListQuery validates the shared List/DPlayer query shape: vod_id/sid/nid
// required (vod_id>0, sid/nid>=0), optional limit>0, and any unknown key is
// validation_failed. It returns limit=0 for "absent" so the service resolves
// pull_limit_default.
func (a *Api) parseListQuery(c *gin.Context, tid string) (int64, int32, int32, int, bool) {
	if !a.rejectExtraKeys(c, tid, "vod_id", "sid", "nid", "limit") {
		return 0, 0, 0, 0, false
	}

	raw, has := c.GetQuery("vod_id")
	if !has {
		a.writeValidation(c, tid)
		return 0, 0, 0, 0, false
	}
	vodID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || vodID <= 0 {
		a.writeValidation(c, tid)
		return 0, 0, 0, 0, false
	}

	sid, ok := a.requiredNonNegativeInt32(c, "sid", tid)
	if !ok {
		return 0, 0, 0, 0, false
	}
	nid, ok := a.requiredNonNegativeInt32(c, "nid", tid)
	if !ok {
		return 0, 0, 0, 0, false
	}

	limit := 0
	if raw, has := c.GetQuery("limit"); has {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			a.writeValidation(c, tid)
			return 0, 0, 0, 0, false
		}
		limit = v
	}

	return vodID, sid, nid, limit, true
}

// requiredNonNegativeInt32 reads a required query param that must parse to an
// int32 >= 0.
func (a *Api) requiredNonNegativeInt32(c *gin.Context, key, tid string) (int32, bool) {
	raw, has := c.GetQuery(key)
	if !has {
		a.writeValidation(c, tid)
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || v < 0 {
		a.writeValidation(c, tid)
		return 0, false
	}
	return int32(v), true
}

// rejectExtraKeys rejects any query key outside the allowed set (v11
// array_diff_key). Returns false (and writes the 422) when an unknown key is
// present.
func (a *Api) rejectExtraKeys(c *gin.Context, tid string, allowed ...string) bool {
	set := make(map[string]struct{}, len(allowed))
	for _, k := range allowed {
		set[k] = struct{}{}
	}
	for k := range c.Request.URL.Query() {
		if _, ok := set[k]; !ok {
			a.writeValidation(c, tid)
			return false
		}
	}
	return true
}

// resolveViewer resolves the optional member identity from the Bearer token.
// An absent token is a guest (nil, no error); a resolver failure is
// dependency_unavailable.
func (a *Api) resolveViewer(c *gin.Context, tid string) (*svcdanmaku.Viewer, bool) {
	token := bearerToken(c)
	if token == "" {
		return nil, true
	}
	if a.users == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return nil, false
	}
	v, err := a.users.Resolve(c.Request.Context(), token)
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return nil, false
	}
	return v, true
}

// writeServiceError maps a service-slice error to the v11 front-end envelope:
// a machine-code Error maps 1:1; any other (raw dependency) error maps to
// dependency_unavailable→503.
func (a *Api) writeServiceError(c *gin.Context, err error, tid string) {
	if code := svcdanmaku.Code(err); code != "" {
		a.writeError(c, statusFor(code), code, tid)
		return
	}
	a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
}

func typeOrDefault(t *int8) int8 {
	if t == nil {
		return 0
	}
	return *t
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// bearerTokenRe matches v11 UserAuthService::bearerToken
// (/^Bearer\s+(.+)$/i): "Bearer" case-insensitive, then at least one ASCII
// whitespace character, then at least one captured character.
var bearerTokenRe = regexp.MustCompile(`(?i)^Bearer[ \t\n\r\f\v]+(.+)$`)

// bearerToken extracts the trimmed token from the Authorization header, or ""
// when the header is absent or does not match the Bearer shape (v11
// UserAuthService::bearerToken).
func bearerToken(c *gin.Context) string {
	m := bearerTokenRe.FindStringSubmatch(c.GetHeader("Authorization"))
	if m == nil {
		return ""
	}
	return strings.Trim(m[1], phpTrimChars)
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

// statusFor maps a danmaku machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case svcdanmaku.CodeDanmakuDisabled:
		return http.StatusForbidden
	case svcdanmaku.CodeUnauthenticated:
		return http.StatusUnauthorized
	case svcdanmaku.CodeNotFound:
		return http.StatusNotFound
	case svcdanmaku.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case svcdanmaku.CodeValidationFailed, svcdanmaku.CodeWordFilterRejected:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case svcdanmaku.CodeValidationFailed:
		return "参数校验失败"
	case svcdanmaku.CodeUnauthenticated:
		return "请先登录"
	case svcdanmaku.CodeNotFound:
		return "请求的资源不存在"
	case svcdanmaku.CodeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case svcdanmaku.CodeWordFilterRejected:
		return "内容包含敏感词，已被拒绝"
	case svcdanmaku.CodeDanmakuDisabled:
		return "站长已关闭弹幕功能"
	case codeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "内部错误"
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

// writeNoContent emits v11 ApiResponse::noContent: 204 with the X-Trace-Id
// header and no body.
func (a *Api) writeNoContent(c *gin.Context, tid string) {
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// writeValidation is the short-hand for the 422 validation_failed response.
func (a *Api) writeValidation(c *gin.Context, tid string) {
	a.writeError(c, http.StatusUnprocessableEntity, svcdanmaku.CodeValidationFailed, tid)
}
