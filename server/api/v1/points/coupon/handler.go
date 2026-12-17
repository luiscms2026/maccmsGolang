// Package coupon is the HTTP adapter for the D18 frontend coupon endpoints
// (v11 app/api/controller/Coupon.php, app/api/route/route.php:501-503,
// reference/raw/trace.tsv V37347/V37388/V37429):
//
//   - GET  /api/coupons          — 当前可领取的优惠券列表 (listClaimable);
//   - GET  /api/coupons/mine     — 当前会员已领取的优惠券 (myCoupons);
//   - POST /api/coupons/{id}/claim — 领取优惠券 (claim).
//
// It does only 形状校验 → 调用 Service → 出参: it resolves the authenticated
// member identity, validates the page/per_page query parameters (v11
// Pagination), delegates to the already-implemented
// service/points/coupon.Service (ListClaimable / ListMine / Claim) and emits
// the frontend v11-native envelope {"status":"ok","data":…,"trace_id":"…"}
// (gva.md 信封口径: the frontend keeps the v11 status/error/message/trace_id
// semantics; the admin-side GVA envelope belongs to the cmsadmin adapter).
//
// Error mapping (v11 ErrorCode state-mapping rows + trace.tsv V37429):
//
//   - coupon_not_found      404 — the coupon id does not exist;
//   - coupon_not_available  422 — disabled, outside [start_at,end_at], or
//     inventory exhausted (conditional update affected 0 rows);
//   - coupon_limit_exceeded 422 — the per-user seq slots are exhausted.
//
// The query-time expiry of a claimed-but-unused coupon (coupon_user.status
// 0→2 已过期 derived from coupon.end_at, never persisted) is produced by the
// service's ListMine (mine.go effectiveCouponUserStatus) and simply carried
// through by this adapter — the adapter never writes status back.
//
// Authentication is required (bearerAuth). The UserResolver resolves the member
// identity; an absent/invalid/expired token or a pending/banned member maps to
// 401 unauthenticated. A nil resolver denies everything (default deny), so the
// adapter can never succeed without a wired resolver.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (InitCouponRouter exposes the route group for mounting and
// tests), the concrete member-auth UserResolver (member token store,
// auth.Service.ResolveUser), and the production GORM Store adapter
// (service/points/coupon currently ships only MemoryStore; the integrator wires
// the real coupon/coupon_user tables and a real resolver). The list item omits
// the v11 `used` and `created_at` coupon columns because the service's minimal
// Coupon view does not carry them (service/points/coupon.Coupon) — expanding it
// belongs to the service slice, not this adapter. This file does not register
// routes into the global router.
package coupon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"time"

	couponsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:501-503). ClaimPath is the
// mounted route pattern; the concrete path for a coupon id is
// /api/coupons/{id}/claim.
const (
	ListPath  = "/api/coupons"
	MinePath  = "/api/coupons/mine"
	ClaimPath = "/api/coupons/:id/claim"
)

// datetimeLayout is the v11 DATETIME wire format ("2006-01-02 15:04:05",
// date('Y-m-d H:i:s')) used for start_at/end_at/created_at.
const datetimeLayout = "2006-01-02 15:04:05"

// Pagination bounds mirroring v11 app/common/validate/Pagination.php
// (page ∈ [1, 1e9], per_page ∈ [1, 100]; defaults 1/20).
const (
	pageMin        = 1
	pageMax        = 1000000000
	perPageMin     = 1
	perPageMax     = 100
	defaultPage    = 1
	defaultPerPage = 20
)

// Service is the minimal slice of couponsvc.Service this adapter needs. A
// concrete *couponsvc.Service satisfies it; exposing only the three read/claim
// methods keeps the adapter structurally unable to reach the pricing or admin
// surfaces (those belong to other slices).
type Service interface {
	ListClaimable(ctx context.Context, now time.Time, page, perPage int) (couponsvc.Page, error)
	ListMine(ctx context.Context, uid int64, now time.Time, page, perPage int) (couponsvc.MinePage, error)
	Claim(ctx context.Context, userID, couponID int64, now time.Time) (*couponsvc.IssuedCoupon, error)
}

// ClaimCounter counts the issued coupon_user rows for (couponID, userID),
// backing the `claimed` flag of GET /api/coupons (v11 in_array(coupon_id,
// claimed) — a coupon is "claimed" once the user holds at least one row).
// couponsvc.Store already declares exactly this method, so the concrete
// MemoryStore / future GORM store satisfy it with no wrapper.
type ClaimCounter interface {
	CountClaims(ctx context.Context, couponID, userID int64) (int, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver is wired by the
// integrator; member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// CouponApi is the HTTP adapter for the /api/coupons endpoint family.
type CouponApi struct {
	svc    Service
	users  UserResolver
	claims ClaimCounter
	now    func() time.Time
}

// NewCouponApi builds the adapter. users may be nil to deny every request
// (401). A nil svc or claims is a programming error and panics immediately —
// the list endpoint cannot produce the v11 `claimed` flag without a claim
// counter, so an un-wired adapter is never silently wrong.
func NewCouponApi(svc Service, users UserResolver, claims ClaimCounter) *CouponApi {
	if svc == nil {
		panic("coupon: nil service")
	}
	if claims == nil {
		panic("coupon: nil claim counter")
	}
	return &CouponApi{svc: svc, users: users, claims: claims, now: time.Now}
}

// InitCouponRouter mounts the /api/coupons endpoint family onto the given
// router group. The caller owns the group prefix (normally /api) and any
// upstream middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitCouponRouter(group *gin.RouterGroup, api *CouponApi) {
	group.GET("coupons", api.List)
	group.GET("coupons/mine", api.Mine)
	group.POST("coupons/:id/claim", api.Claim)
}

// couponItem is one list-claimable item: the service's Coupon view plus the
// v11 `claimed` flag. Target is the decoded coupon.target JSON (array/object)
// or null, matching v11 format()'s json_decode(..., true). start_at/end_at are
// "2006-01-02 15:04:05" strings or null.
type couponItem struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Value    string  `json:"value"`
	MinPrice string  `json:"min_price"`
	Scene    string  `json:"scene"`
	Target   any     `json:"target"`
	Total    int64   `json:"total"`
	Received int64   `json:"received"`
	PerUser  int     `json:"per_user"`
	StartAt  *string `json:"start_at"`
	EndAt    *string `json:"end_at"`
	Status   int8    `json:"status"`
	Claimed  bool    `json:"claimed"`
}

// mineItem is one claimed coupon of the mine list, carrying the effective
// status (0 未使用 / 1 已使用 / 2 已过期) computed by the service at query time.
type mineItem struct {
	ID       int64   `json:"id"`
	CouponID int64   `json:"coupon_id"`
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	MinPrice string  `json:"min_price"`
	Status   int8    `json:"status"`
	StartAt  *string `json:"start_at"`
	EndAt    *string `json:"end_at"`
}

// claimResponse mirrors v11 claim()'s return {id, coupon_id, status, created_at}.
type claimResponse struct {
	ID        int64  `json:"id"`
	CouponID  int64  `json:"coupon_id"`
	Status    int8   `json:"status"`
	CreatedAt string `json:"created_at"`
}

// List handles GET /api/coupons: the claimable coupons (status=1 inside the
// validity window) with the per-item `claimed` flag for the current member.
func (a *CouponApi) List(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	page, perPage, ok := parsePagination(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	pg, err := a.svc.ListClaimable(c.Request.Context(), a.now(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]couponItem, 0, len(pg.Items))
	for _, cp := range pg.Items {
		held, err := a.claims.CountClaims(c.Request.Context(), cp.ID, userID)
		if err != nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error")
			return
		}
		items = append(items, newCouponItem(cp, held > 0))
	}
	a.writePaginated(c, items, page, perPage, pg.Total)
}

// Mine handles GET /api/coupons/mine: the calling member's claimed coupons,
// with the effective status derived at query time (expired unused rows read as
// status 2 and are never persisted). The service scopes by user_id, so another
// member's coupons never surface.
func (a *CouponApi) Mine(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	page, perPage, ok := parsePagination(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	pg, err := a.svc.ListMine(c.Request.Context(), userID, a.now(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]mineItem, 0, len(pg.Items))
	for _, m := range pg.Items {
		items = append(items, mineItem{
			ID:       m.ID,
			CouponID: m.CouponID,
			Name:     m.Name,
			Value:    m.Value,
			MinPrice: m.MinPrice,
			Status:   m.Status,
			StartAt:  formatTime(m.StartAt),
			EndAt:    formatTime(m.EndAt),
		})
	}
	a.writePaginated(c, items, page, perPage, pg.Total)
}

// Claim handles POST /api/coupons/{id}/claim. The id path parameter must be a
// decimal integer (v11 route pattern \d+); a non-numeric id yields the same
// 404 coupon_not_found as a non-existent id (v11's route pattern never matches
// non-digits, and claim() of a missing id throws coupon_not_found). On success
// it returns 201 with the issued coupon_user row.
func (a *CouponApi) Claim(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	couponID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, couponsvc.CodeCouponNotFound)
		return
	}

	issued, err := a.svc.Claim(c.Request.Context(), userID, couponID, a.now())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, http.StatusCreated, claimResponse{
		ID:        issued.ID,
		CouponID:  issued.CouponID,
		Status:    issued.Status,
		CreatedAt: issued.CreatedAt.Format(datetimeLayout),
	})
}

// resolveUser resolves the member identity or writes 401 unauthenticated.
func (a *CouponApi) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	return userID, true
}

// newCouponItem maps a service Coupon view plus the claimed flag to the wire
// item. Target is decoded (null on empty/invalid JSON, mirroring v11
// json_decode(..., true)); times are formatted or null.
func newCouponItem(c couponsvc.Coupon, claimed bool) couponItem {
	return couponItem{
		ID:       c.ID,
		Name:     c.Name,
		Type:     c.Type,
		Value:    c.Value,
		MinPrice: c.MinPrice,
		Scene:    c.Scene,
		Target:   decodeTarget(c.Target),
		Total:    c.Total,
		Received: c.Received,
		PerUser:  c.PerUser,
		StartAt:  formatTime(c.StartAt),
		EndAt:    formatTime(c.EndAt),
		Status:   c.Status,
		Claimed:  claimed,
	}
}

// parsePagination reads and validates the page/per_page query parameters
// (defaults 1/20, bounds mirroring v11 Pagination). A present but non-integer
// or out-of-range value makes ok=false — the handler maps that to 422
// validation_failed. Absent parameters keep their defaults; unknown query keys
// are ignored (v11 index() reads only page/per_page).
func parsePagination(c *gin.Context) (page, perPage int, ok bool) {
	page = defaultPage
	perPage = defaultPerPage
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < pageMin || n > pageMax {
			return 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < perPageMin || n > perPageMax {
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// formatTime renders a *time.Time as the v11 DATETIME string, or nil for null.
func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(datetimeLayout)
	return &s
}

// decodeTarget decodes the raw coupon.target JSON string into an arbitrary
// JSON value (array/object), returning nil for an empty string or invalid JSON
// — matching v11 format()'s json_decode((string)$row['target'], true).
func decodeTarget(raw string) any {
	if raw == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil
	}
	return v
}

// writePaginated emits the v11 ApiResponse::paginated success data shape
// {items, pagination:{page, per_page, total, total_pages}}.
func (a *CouponApi) writePaginated(c *gin.Context, items any, page, perPage, total int) {
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	a.writeOK(c, http.StatusOK, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

// writeServiceError maps the coupon-service sentinel errors to v11 machine
// codes and HTTP statuses (coupon_not_found 404; coupon_not_available /
// coupon_limit_exceeded 422). Any other error falls back to a generic
// internal_error — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *CouponApi) writeServiceError(c *gin.Context, err error) {
	switch code := couponsvc.Code(err); code {
	case couponsvc.CodeCouponNotFound:
		a.writeError(c, http.StatusNotFound, code)
	case couponsvc.CodeCouponNotAvailable, couponsvc.CodeCouponLimitExceeded:
		a.writeError(c, http.StatusUnprocessableEntity, code)
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error")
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
func (a *CouponApi) writeOK(c *gin.Context, httpStatus int, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(httpStatus, gin.H{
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
func (a *CouponApi) writeError(c *gin.Context, httpStatus int, code string) {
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
	case "coupon_not_found":
		return "优惠券不存在"
	case "coupon_not_available":
		return "优惠券当前不可领取"
	case "coupon_limit_exceeded":
		return "已达到该优惠券的限领数量"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
