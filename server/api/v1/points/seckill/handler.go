// Package seckill is the HTTP adapter for the D18 frontend seckill endpoints
// (v11 app/api/controller/Seckill.php, app/api/route/route.php:507-508,
// reference/raw/trace.tsv V37468/V37509):
//
//   - GET  /api/seckills                 — 当前进行中的秒杀活动 (listActive);
//   - POST /api/seckills/{id}/purchase   — 秒杀下单 (purchase).
//
// It does only 形状校验 → 调用 Service → 出参: it resolves the authenticated
// member identity, validates the page/per_page query parameters (v11
// Pagination), delegates to the already-implemented service slices —
// seckilladmin.Service.ListActive for the running list and seckill.Service.
// Purchase for the order — and emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (gva.md 信封口径: the frontend keeps
// the v11 status/error/message/trace_id semantics; the admin-side GVA envelope
// belongs to the cmsadmin adapter).
//
// Error mapping (v11 ErrorCode state-mapping rows + trace.tsv V37509):
//
//   - seckill_not_found       404 — the seckill id does not exist;
//   - seckill_not_active      422 — status != 1 or outside [start_at,end_at];
//   - seckill_sold_out        422 — the conditional stock update affected 0 rows;
//   - seckill_limit_exceeded  422 — the per-user seq slots are exhausted;
//   - points_insufficient_balance 422 — the ledger deduction failed (propagated
//     verbatim from the wired ledger; the service transaction rolls the stock
//     increment and the seq row back — see service/points/seckill);
//   - group_upgrade_invalid   422 — the vip_group target is missing/disabled.
//
// The list only ever surfaces the running activities (status=1 inside the
// window) because ListActive owns that decision; disabled/expired/not-started
// rows are filtered out inside the service, never here.
//
// Authentication is required (bearerAuth). The UserResolver resolves the member
// identity; an absent/invalid/expired token or a pending/banned member maps to
// 401 unauthenticated. A nil resolver denies everything (default deny), so the
// adapter can never succeed without a wired resolver.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (InitSeckillRouter exposes the route group for mounting and
// tests), the concrete member-auth UserResolver (member token store,
// auth.Service.ResolveUser), the production GORM Store adapters
// (seckilladmin.NewGormStore / a seckill.Store BeginPurchaser GORM adapter) and
// the ledger/vip wiring into seckill.Service.NewWithLedger — those are the
// integrator's wiring-phase jobs. This file does not register routes into the
// global router.
package seckill

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"net/http"
	"regexp"
	"strconv"
	"time"

	svcledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	svcseckill "github.com/flipped-aurora/gin-vue-admin/server/service/points/seckill"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/seckilladmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:507-508). PurchasePath is the
// mounted route pattern; the concrete path for a seckill id is
// /api/seckills/{id}/purchase.
const (
	ListPath     = "/api/seckills"
	PurchasePath = "/api/seckills/:id/purchase"
)

// PrefixSeckill mirrors v11 OrderCodeGenerator::PREFIX_SECKILL ("SK"). The
// order code is strtoupper(prefix) + date('YmdHis') + a 6-digit random suffix,
// exactly like v11 SeckillService::purchase.
const PrefixSeckill = "SK"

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

// Lister is the minimal slice of seckilladmin.Service this adapter needs for
// GET /api/seckills: the running-activities list. A concrete *seckilladmin.
// Service satisfies it (its ListActive already applies the status+window filter
// and the purchased_count/limit_reached enrichment).
type Lister interface {
	ListActive(ctx context.Context, uid int64, page, perPage int) (*seckilladmin.ActivePage, error)
}

// Purchaser is the minimal slice of seckill.Service this adapter needs for
// POST /api/seckills/{id}/purchase. A concrete *seckill.Service satisfies it.
type Purchaser interface {
	Purchase(ctx context.Context, userID, seckillID int64, orderCode string) (*svcseckill.Purchase, error)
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

// CodeGenerator produces a seckill order-code candidate from now, mirroring
// v11 OrderCodeGenerator::generate. It is injectable so tests can drive the
// order code deterministically.
type CodeGenerator func(now time.Time) string

// DefaultCodeGenerator returns a CodeGenerator using math/rand/v2 for the
// 6-digit random suffix in [100000, 999999] (v11 random_int(100000, 999999)).
func DefaultCodeGenerator() CodeGenerator {
	return func(now time.Time) string {
		return PrefixSeckill + now.Format("20060102150405") + fmt.Sprintf("%06d", 100000+mathrand.IntN(900000))
	}
}

// Api is the HTTP adapter for the /api/seckills endpoint family.
type Api struct {
	list     Lister
	purchase Purchaser
	users    UserResolver
	code     CodeGenerator
	now      func() time.Time
}

// NewApi builds the adapter. users may be nil to deny every request (401). A
// nil list or purchase is a programming error and panics immediately — the two
// endpoints cannot work without their service slices, so an un-wired adapter is
// never silently wrong.
func NewApi(list Lister, purchase Purchaser, users UserResolver) *Api {
	if list == nil {
		panic("seckill: nil list service")
	}
	if purchase == nil {
		panic("seckill: nil purchase service")
	}
	return &Api{
		list:     list,
		purchase: purchase,
		users:    users,
		code:     DefaultCodeGenerator(),
		now:      time.Now,
	}
}

// InitSeckillRouter mounts the /api/seckills endpoint family onto the given
// router group. The caller owns the group prefix (normally /api) and any
// upstream middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitSeckillRouter(group *gin.RouterGroup, api *Api) {
	group.GET("seckills", api.List)
	group.POST("seckills/:id/purchase", api.Purchase)
}

// listItem is one running-seckill list item (v11 SeckillService::format plus
// the purchased_count/limit_reached enrichment). start_at/end_at are
// "2006-01-02 15:04:05" strings or null.
type listItem struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	TargetType     string  `json:"target_type"`
	TargetID       int64   `json:"target_id"`
	TargetLong     string  `json:"target_long"`
	OriginPoints   int64   `json:"origin_points"`
	PricePoints    int64   `json:"price_points"`
	Total          int64   `json:"total"`
	Sold           int64   `json:"sold"`
	PerUser        int     `json:"per_user"`
	StartAt        *string `json:"start_at"`
	EndAt          *string `json:"end_at"`
	Status         int     `json:"status"`
	CreatedAt      string  `json:"created_at"`
	PurchasedCount int     `json:"purchased_count"`
	LimitReached   bool    `json:"limit_reached"`
}

// purchaseResponse mirrors v11 purchase()'s return
// {id, seckill_id, order_code, price_points, vip_end_at}. vip_end_at is null
// for non-vip_group targets (v11 `$vip['vip_end_at'] ?? null`).
type purchaseResponse struct {
	ID          int64   `json:"id"`
	SeckillID   int64   `json:"seckill_id"`
	OrderCode   string  `json:"order_code"`
	PricePoints int64   `json:"price_points"`
	VipEndAt    *string `json:"vip_end_at"`
}

// List handles GET /api/seckills: the running seckill activities (status=1 and
// inside [start_at, end_at]) with each item's purchased_count and
// limit_reached for the current member.
func (a *Api) List(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	page, perPage, ok := parsePagination(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	pg, err := a.list.ListActive(c.Request.Context(), userID, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]listItem, 0, len(pg.Items))
	for _, it := range pg.Items {
		items = append(items, newListItem(it))
	}
	a.writePaginated(c, items, page, perPage, pg.Total)
}

// Purchase handles POST /api/seckills/{id}/purchase. The id path parameter must
// be a decimal integer (v11 route pattern \d+); a non-numeric id yields the
// same 404 seckill_not_found as a non-existent id (v11's route pattern never
// matches non-digits, and purchase() of a missing id throws seckill_not_found).
// On success it returns 201 with {id, seckill_id, order_code, price_points,
// vip_end_at}.
func (a *Api) Purchase(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	seckillID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "seckill_not_found")
		return
	}

	orderCode := a.code(a.now())
	p, err := a.purchase.Purchase(c.Request.Context(), userID, seckillID, orderCode)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	var vipEndAt *string
	if p.VipEndAt != "" {
		v := p.VipEndAt
		vipEndAt = &v
	}
	a.writeOK(c, http.StatusCreated, purchaseResponse{
		ID:          p.SeckillID,
		SeckillID:   p.SeckillID,
		OrderCode:   p.OrderCode,
		PricePoints: p.PricePoints,
		VipEndAt:    vipEndAt,
	})
}

// resolveUser resolves the member identity or writes 401 unauthenticated.
func (a *Api) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok || userID <= 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	return userID, true
}

// newListItem maps a seckilladmin.ActiveItem to the wire item. start_at/end_at
// are formatted or null.
func newListItem(it seckilladmin.ActiveItem) listItem {
	return listItem{
		ID:             it.ID,
		Name:           it.Name,
		TargetType:     it.TargetType,
		TargetID:       it.TargetID,
		TargetLong:     it.TargetLong,
		OriginPoints:   it.OriginPoints,
		PricePoints:    it.PricePoints,
		Total:          it.Total,
		Sold:           it.Sold,
		PerUser:        it.PerUser,
		StartAt:        formatTime(it.StartAt),
		EndAt:          formatTime(it.EndAt),
		Status:         it.Status,
		CreatedAt:      it.CreatedAt,
		PurchasedCount: it.PurchasedCount,
		LimitReached:   it.LimitReached,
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

// datetimeLayout is the v11 DATETIME wire format ("2006-01-02 15:04:05",
// date('Y-m-d H:i:s')) used for start_at/end_at/created_at.
const datetimeLayout = "2006-01-02 15:04:05"

// writePaginated emits the v11 ApiResponse::paginated success data shape
// {items, pagination:{page, per_page, total, total_pages}}.
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage, total int) {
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

// writeServiceError maps the service sentinel errors to v11 machine codes and
// HTTP statuses. seckill_not_found is 404; seckill_not_active /
// seckill_sold_out / seckill_limit_exceeded are 422; the cross-domain ledger
// (points_insufficient_balance) and vip (group_upgrade_invalid) errors are
// mapped by their own packages and also 422. Any other error falls back to a
// generic internal_error — the underlying error text is never echoed, so no
// internal detail can leak.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, svcseckill.ErrSeckillNotFound):
		a.writeError(c, http.StatusNotFound, "seckill_not_found")
	case errors.Is(err, svcseckill.ErrSeckillNotActive):
		a.writeError(c, http.StatusUnprocessableEntity, "seckill_not_active")
	case errors.Is(err, svcseckill.ErrSeckillSoldOut):
		a.writeError(c, http.StatusUnprocessableEntity, "seckill_sold_out")
	case errors.Is(err, svcseckill.ErrSeckillLimitExceeded):
		a.writeError(c, http.StatusUnprocessableEntity, "seckill_limit_exceeded")
	default:
		if code := svcledger.Code(err); code != "" {
			a.writeError(c, statusFor(code), code)
			return
		}
		if code := upgrade.Code(err); code != "" {
			a.writeError(c, statusFor(code), code)
			return
		}
		a.writeError(c, http.StatusInternalServerError, "internal_error")
	}
}

// statusFor maps a v11 machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case "unauthenticated":
		return http.StatusUnauthorized
	case "not_found", "seckill_not_found":
		return http.StatusNotFound
	case "validation_failed", "points_biz_type_invalid",
		"points_insufficient_balance", "group_upgrade_invalid":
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
func (a *Api) writeOK(c *gin.Context, httpStatus int, data any) {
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

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "seckill_not_found":
		return "秒杀活动不存在"
	case "seckill_not_active":
		return "秒杀活动未在进行中"
	case "seckill_sold_out":
		return "秒杀库存已售罄"
	case "seckill_limit_exceeded":
		return "已达到该秒杀活动的限购数量"
	case "points_insufficient_balance":
		return "积分余额不足"
	case "group_upgrade_invalid":
		return "会员组升级参数无效"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
