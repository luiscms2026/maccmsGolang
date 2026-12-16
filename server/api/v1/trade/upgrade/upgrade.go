// Package upgrade is the HTTP adapter for the D09 frontend member-group
// upgrade endpoint `POST /api/trade/groups/upgrade` (v11 Trade::upgradeGroup,
// app/api/controller/Trade.php:179, reference/raw/trace.tsv V37061). It parses
// and validates the request body, resolves the authenticated member identity,
// calls the already-implemented service/trade/upgrade.Service.Upgrade and
// emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (conventions.md §2).
//
// Request contract (v11 TradeUpgradeGroupValidate + Trade::upgradeGroup):
//
//   - the body white-list is exactly group_id / duration / idempotency_key /
//     coupon_id — any extra key is 422 validation_failed (array_diff_key);
//   - idempotency_key is required and capped at 120 bytes (missing or empty or
//     over-length → 422 validation_failed; v11 `require|string|max:120`);
//   - group_id must be an integer, duration a string, coupon_id an integer
//     (a wrong JSON type is 422 validation_failed);
//   - a present coupon_id below 1 is 422 validation_failed (v11 `integer|egt:1`);
//   - an unknown duration, a group id < 3 or a resolved price < 1 surfaces as
//     group_upgrade_invalid 422 from the service (S0900 pricing rule);
//   - a short balance surfaces as points_insufficient_balance 422 from the
//     18-domain ledger, with no write;
//   - a missing user row is not_found 404;
//   - a replay of an already-committed idempotency_key deducts nothing and
//     extends nothing — the service echoes the stored vip_end_at.
//
// Authentication is required (bearerAuth). The UserResolver resolves the
// member identity; an absent/invalid/expired token or a pending/banned member
// maps to 401 unauthenticated. A nil resolver denies everything (default
// deny), so the adapter can never succeed without a wired resolver.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the GORM
// adapters for GroupLoader/Store (production persistence, the separate
// service/trade/upgrade item), the scene=vip coupon_id consumption (D18 coupon
// domain — coupon_id is accepted and shape-validated but not consumed), the
// invite-commission distribution (nullable hook, 18-domain) and the global
// route registration. This file does not register routes into the global
// router; InitUpgradeRouter exposes the route for mounting and tests.
package upgrade

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	ledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	upgradesvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
	"github.com/gin-gonic/gin"
)

// UpgradePath is the frontend member-group upgrade endpoint path
// (v11 app/api/route/route.php:447).
const UpgradePath = "/api/trade/groups/upgrade"

// maxIdempotencyKeyLen caps the client idempotency_key at 120 bytes, mirroring
// v11 TradeUpgradeGroupValidate `idempotency_key => require|string|max:120`.
// Byte length (not rune count) is the conservative bound: the 18-domain ledger
// stores the key prefixed as `group_upgrade:<uid>:<key>` in a bounded
// points_log.idempotency_key column, so an over-long key must be rejected
// up-front (422) rather than truncate or fail the insert.
const maxIdempotencyKeyLen = 120

// maxUpgradeBodyBytes bounds the JSON request body read by this handler. The
// real payload is four small scalar fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded read.
const maxUpgradeBodyBytes = 1 << 20 // 1 MiB

// Service is the minimal slice of upgrade.Service this adapter needs: the
// transactional upgrade. A concrete *upgrade.Service satisfies it; exposing
// only Upgrade keeps the adapter structurally unable to reach the quotation
// or persistence internals.
type Service interface {
	Upgrade(ctx context.Context, userID int64, groupID int, duration, idempotencyKey string, now time.Time) (upgradesvc.UpgradeResult, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth
// endpoint. A valid member session yields (userID, true); an absent, malformed
// or expired token, or a pending/banned member, yields (0, false) — which this
// adapter maps to 401 unauthenticated. The concrete resolver (member token
// store + three-state re-check, auth.Service.ResolveUser) is wired by the
// integrator; member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// UpgradeApi is the HTTP adapter for POST /api/trade/groups/upgrade.
type UpgradeApi struct {
	svc   Service
	users UserResolver
	now   func() time.Time
}

// NewUpgradeApi builds the adapter. users may be nil to deny every request
// (401); a nil svc is a programming error and panics immediately — the
// endpoint is never usable without the service.
func NewUpgradeApi(svc Service, users UserResolver) *UpgradeApi {
	if svc == nil {
		panic("upgrade: nil service")
	}
	return &UpgradeApi{svc: svc, users: users, now: time.Now}
}

// InitUpgradeRouter mounts POST /api/trade/groups/upgrade onto the given
// router group. The caller owns the group prefix (normally /api) and any
// upstream middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitUpgradeRouter(group *gin.RouterGroup, api *UpgradeApi) {
	group.POST("trade/groups/upgrade", api.Upgrade)
}

// upgradeRequest is the strict request DTO. group_id/duration/idempotency_key
// are pointer-typed so an absent key is distinguishable from a present-but-zero
// one; coupon_id is accepted and shape-validated for compatibility but
// intentionally not consumed (the scene=vip coupon path is out of scope for
// this slice).
type upgradeRequest struct {
	GroupID        *int    `json:"group_id"`
	Duration       *string `json:"duration"`
	IdempotencyKey *string `json:"idempotency_key"`
	CouponID       *int64  `json:"coupon_id"`
}

// upgradeResponse is the frontend response data (v11 upgrade() return minus the
// out-of-scope coupon_id): {group_id, duration, points, vip_end_at}.
type upgradeResponse struct {
	GroupID  int    `json:"group_id"`
	Duration string `json:"duration"`
	Points   int64  `json:"points"`
	VipEndAt string `json:"vip_end_at"`
}

// Upgrade handles POST /api/trade/groups/upgrade. It resolves the member
// identity (401 when unauthenticated), binds and validates the body
// (validation_failed 422 for unknown keys, wrong types, a missing/over-long
// idempotency_key or an out-of-range coupon_id), delegates the atomic
// transaction to the service and maps the service/ledger sentinel errors to
// the v11 machine codes.
func (a *UpgradeApi) Upgrade(c *gin.Context) {
	var userID int64
	var ok bool
	if a.users != nil {
		userID, ok = a.users.ResolveUser(c)
	}
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	req, err := bindUpgradeRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	if err := validateUpgradeRequest(req); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	groupID := 0
	if req.GroupID != nil {
		groupID = *req.GroupID
	}
	duration := ""
	if req.Duration != nil {
		duration = *req.Duration
	}

	res, err := a.svc.Upgrade(c.Request.Context(), userID, groupID, duration, *req.IdempotencyKey, a.now())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, upgradeResponse{
		GroupID:  res.GroupID,
		Duration: res.Duration,
		Points:   res.Points,
		VipEndAt: res.VipEndAt.Format(upgradesvc.DateTimeLayout),
	})
}

// bindUpgradeRequest decodes the request body strictly: unknown keys, wrong
// JSON types, a body over maxUpgradeBodyBytes and a trailing second JSON
// document are all rejected, matching v11's TradeUpgradeGroupValidate +
// array_diff_key collapse into validation_failed.
func bindUpgradeRequest(c *gin.Context) (*upgradeRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUpgradeBodyBytes)
	var req upgradeRequest
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage (v11 reads exactly one
	// body object; io.EOF means the body is fully consumed).
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("upgrade: trailing data")
	}
	return &req, nil
}

// validateUpgradeRequest applies the v11 TradeUpgradeGroupValidate shape rules
// this adapter owns: idempotency_key is required and capped at 120 bytes, and
// a present coupon_id must be >= 1. group_id/duration are handed to the service
// verbatim (a missing group_id resolves to 0 and a missing duration to "", both
// of which the service rejects with group_upgrade_invalid, matching the task's
// 「组<3 / 未知 duration → group_upgrade_invalid」口径).
func validateUpgradeRequest(req *upgradeRequest) error {
	if req.IdempotencyKey == nil || *req.IdempotencyKey == "" {
		return errors.New("upgrade: idempotency_key is required")
	}
	if len(*req.IdempotencyKey) > maxIdempotencyKeyLen {
		return errors.New("upgrade: idempotency_key too long")
	}
	if req.CouponID != nil && *req.CouponID < 1 {
		return errors.New("upgrade: coupon_id must be >= 1")
	}
	return nil
}

// writeServiceError maps the service/ledger sentinel errors to v11 machine
// codes and HTTP statuses. The upgrade package's own sentinels take
// precedence (group_upgrade_invalid/validation_failed/not_found), then the
// 18-domain ledger codes (points_insufficient_balance/not_found/…), and any
// other error falls back to a generic internal_error — the underlying error
// text is never echoed.
func (a *UpgradeApi) writeServiceError(c *gin.Context, err error) {
	if code := upgradesvc.Code(err); code != "" {
		a.writeError(c, upgradesvc.HTTPStatus(err), code)
		return
	}
	if code := ledger.Code(err); code != "" {
		a.writeError(c, ledgerHTTPStatus(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// ledgerHTTPStatus maps the 18-domain ledger machine codes that can surface
// through upgrade.Service.Upgrade to their v11 HTTP statuses.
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
func (a *UpgradeApi) writeOK(c *gin.Context, data any) {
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
func (a *UpgradeApi) writeError(c *gin.Context, httpStatus int, code string) {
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
	case "group_upgrade_invalid":
		return "会员组升级参数无效"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
