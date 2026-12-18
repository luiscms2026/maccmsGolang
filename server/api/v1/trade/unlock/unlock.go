// Package unlock is the HTTP adapter for the D09 frontend content-unlock
// endpoint `POST /api/trade/content/unlock` (v11 Trade::unlockContent,
// app/api/controller/Trade.php:152, reference/raw/trace.tsv V37009). It parses
// and validates the request body, resolves the authenticated member identity,
// calls the already-implemented service/trade/unlock.UnlockService.Unlock and
// emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (conventions.md §2).
//
// Request contract (v11 TradeUnlockContentValidate + Trade::unlockContent):
//
//   - the body white-list is exactly mid / dimension / id / sid / nid — any
//     extra key is 422 validation_failed (array_diff_key);
//   - mid is required and one of vod/art/manga, dimension is required and one
//     of view/play/down (membership only; the mid:dimension cross product is
//     the service's to judge);
//   - id is required, a positive integer (v11 `integer|egt:1`);
//   - sid/nid are optional integers defaulting to 0, bounded to 0..255 /
//     0..65535 (v11 `integer|between`); a wrong JSON type or out-of-range value
//     is 422 validation_failed.
//
// Authentication is required (bearerAuth). The UserResolver resolves the member
// identity; an absent/invalid/expired token or a pending/banned member maps to
// 401 unauthenticated. A nil resolver denies everything (default deny).
//
// Response mapping (v11 ContentUnlockService::unlock):
//
//   - a fresh unlock -> {unlocked:true, points:<price>, already:false};
//   - an already-unlocked idempotent replay -> {unlocked:true, points:0,
//     already:true}, with no second deduction and no second content_unlock row;
//   - a missing content row -> not_found 404;
//   - a not-chargeable content/dimension or a coordinate that does not exist ->
//     validation_failed 422;
//   - a short balance -> points_insufficient_balance 422 from the 18-domain
//     ledger, with no write.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the GORM
// adapters for ContentRowLookup/Store (production persistence, the separate
// service/trade/unlock item), the real member token store (UserResolver is
// wired by the integrator; member auth is a separate model from the admin
// JWT), the down-quota exchange, the invite-commission hook, the `buy` access
// log and the global route registration. This file does not register routes
// into the global router; InitUnlockRouter exposes the route for mounting and
// tests.
package unlock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"

	ledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	unlocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"github.com/gin-gonic/gin"
)

// UnlockPath is the frontend content-unlock endpoint path (v11 route.php).
const UnlockPath = "/api/trade/content/unlock"

// maxUnlockBodyBytes bounds the JSON request body read by this handler. The
// real payload is five small scalar fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded read.
const maxUnlockBodyBytes = 1 << 20 // 1 MiB

// The v11 TradeUnlockContentValidate column-width bounds for the optional
// per-episode/page/chapter coordinates (content_unlock.sid tinyint unsigned /
// nid smallint unsigned).
const (
	maxSid = 255
	maxNid = 65535
)

// Service is the minimal slice of unlock.UnlockService this adapter needs: the
// transactional unlock. A concrete *unlock.UnlockService satisfies it;
// exposing only Unlock keeps the adapter structurally unable to reach the
// scope-rules internals.
type Service interface {
	Unlock(ctx context.Context, userID int64, mid, dimension string, targetID uint32, sid, nid int) (*unlocksvc.UnlockResult, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check, auth.Service.ResolveUser) is wired by the integrator;
// member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// UnlockApi is the HTTP adapter for POST /api/trade/content/unlock.
type UnlockApi struct {
	svc   Service
	users UserResolver
}

// NewUnlockApi builds the adapter. users may be nil to deny every request
// (401); a nil svc is a programming error and panics immediately — the
// endpoint is never usable without the service.
func NewUnlockApi(svc Service, users UserResolver) *UnlockApi {
	if svc == nil {
		panic("unlock: nil service")
	}
	return &UnlockApi{svc: svc, users: users}
}

// InitUnlockRouter mounts POST /api/trade/content/unlock onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitUnlockRouter(group *gin.RouterGroup, api *UnlockApi) {
	group.POST("trade/content/unlock", api.Unlock)
}

// unlockRequest is the strict request DTO. mid/dimension/id are pointer-typed
// so an absent key is distinguishable from a present-but-empty one; sid/nid are
// optional and default to 0 when absent (v11 `$data['sid'] ?? 0`).
type unlockRequest struct {
	Mid       *string `json:"mid"`
	Dimension *string `json:"dimension"`
	ID        *uint32 `json:"id"`
	Sid       *int    `json:"sid"`
	Nid       *int    `json:"nid"`
}

// unlockResponse is the frontend response data, mirroring the v11 unlock()
// return exactly: {unlocked, points, already}. Points is 0 whenever already is
// true (idempotent fast path or replay).
type unlockResponse struct {
	Unlocked bool  `json:"unlocked"`
	Points   int64 `json:"points"`
	Already  bool  `json:"already"`
}

// Unlock handles POST /api/trade/content/unlock. It resolves the member
// identity (401 when unauthenticated), binds and validates the body against
// the five-key whitelist (validation_failed 422 for unknown keys, wrong types
// or out-of-range coordinates), delegates the atomic transaction to the
// service and maps the service/ledger sentinel errors to the v11 machine codes.
func (a *UnlockApi) Unlock(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	req, err := bindUnlockRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	if err := validateUnlockRequest(req); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	sid, nid := 0, 0
	if req.Sid != nil {
		sid = *req.Sid
	}
	if req.Nid != nil {
		nid = *req.Nid
	}

	res, err := a.svc.Unlock(c.Request.Context(), userID, *req.Mid, *req.Dimension, *req.ID, sid, nid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, unlockResponse{Unlocked: res.Unlocked, Points: res.Points, Already: res.Already})
}

// resolveUser resolves the member identity through the wired resolver. A nil
// resolver (or a resolver reporting !ok) is default deny.
func (a *UnlockApi) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		return 0, false
	}
	return a.users.ResolveUser(c)
}

// bindUnlockRequest decodes the request body strictly: unknown keys, wrong JSON
// types, a body over maxUnlockBodyBytes and a trailing second JSON document are
// all rejected, matching v11's TradeUnlockContentValidate + array_diff_key
// collapse into validation_failed.
func bindUnlockRequest(c *gin.Context) (*unlockRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUnlockBodyBytes)
	var req unlockRequest
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage (v11 reads exactly one
	// body object; io.EOF means the body is fully consumed).
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("unlock: trailing data")
	}
	return &req, nil
}

// validateUnlockRequest applies the v11 TradeUnlockContentValidate shape rules
// this adapter owns: mid/dimension membership, id >= 1, and the sid/nid
// column-width bounds. The mid:dimension cross product is not validated here —
// it is the service's job (v11's HTTP validate layer only checks membership,
// not the cross product).
func validateUnlockRequest(req *unlockRequest) error {
	if req.Mid == nil || !isKnownMid(*req.Mid) {
		return errors.New("unlock: invalid mid")
	}
	if req.Dimension == nil || !isKnownDimension(*req.Dimension) {
		return errors.New("unlock: invalid dimension")
	}
	if req.ID == nil || *req.ID < 1 {
		return errors.New("unlock: id must be >= 1")
	}
	if req.Sid != nil && (*req.Sid < 0 || *req.Sid > maxSid) {
		return errors.New("unlock: sid out of range")
	}
	if req.Nid != nil && (*req.Nid < 0 || *req.Nid > maxNid) {
		return errors.New("unlock: nid out of range")
	}
	return nil
}

// isKnownMid reports whether mid is one of the v11 content models
// (TradeUnlockContentValidate `in:vod,art,manga`).
func isKnownMid(mid string) bool {
	switch mid {
	case unlocksvc.MidVod, unlocksvc.MidArt, unlocksvc.MidManga:
		return true
	default:
		return false
	}
}

// isKnownDimension reports whether dimension is one of the v11 unlock
// dimensions (TradeUnlockContentValidate `in:view,play,down`).
func isKnownDimension(dimension string) bool {
	switch dimension {
	case unlocksvc.DimensionView, unlocksvc.DimensionPlay, unlocksvc.DimensionDown:
		return true
	default:
		return false
	}
}

// writeServiceError maps the service/ledger sentinel errors to v11 machine
// codes and HTTP statuses. The unlock package's own sentinels take precedence
// (not_found 404, validation_failed 422 for a not-chargeable target or invalid
// coordinates), then the 18-domain ledger codes (points_insufficient_balance /
// not_found / …), and any other error falls back to a generic internal_error —
// the underlying error text is never echoed.
func (a *UnlockApi) writeServiceError(c *gin.Context, err error) {
	if code := unlocksvc.Code(err); code != "" {
		a.writeError(c, unlocksvc.HTTPStatus(err), code)
		return
	}
	if code := ledger.Code(err); code != "" {
		a.writeError(c, ledgerHTTPStatus(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// ledgerHTTPStatus maps the 18-domain ledger machine codes that can surface
// through unlock.UnlockService.Unlock to their v11 HTTP statuses.
func ledgerHTTPStatus(code string) int {
	switch code {
	case "not_found":
		return http.StatusNotFound
	case "points_insufficient_balance", "validation_failed", "points_biz_type_invalid":
		return http.StatusUnprocessableEntity
	case "too_many_requests":
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDPattern.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *UnlockApi) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *UnlockApi) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "not_found":
		return "请求的资源不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "points_insufficient_balance":
		return "积分余额不足"
	case "points_biz_type_invalid":
		return "不支持的积分业务类型"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
