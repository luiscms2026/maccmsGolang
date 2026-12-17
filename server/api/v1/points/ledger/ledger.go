// Package ledger is the HTTP adapter for the D18 A1 member points endpoints
// (v11 app/api/controller/UserPoints.php:35-64,66-104,
// app/common/service/points/PointsLedgerService.php balance()/myLedger(),
// reference/raw/routes.tsv 731-732):
//
//	GET /api/user/points        Show   (balance + recent ledger pagination, V34501)
//	GET /api/user/points/ledger Ledger (biz_type / start_date / end_date / page /
//	                                     per_page filtered, strictly read-only, V34538)
//
// The business rules (signed ledger writes, freeze conservation, idempotency,
// the biz_type / date-range filtering, the id-DESC ordering and 1-based
// pagination, and the read-only contract) all live in the already-implemented
// service slice server/service/points/ledger (Balance / List). This adapter
// only performs the v11 controller-level duties: resolve the authenticated
// member identity (bearerAuth, 401 for a guest), shape validate the query
// (strict integers, per-key string length caps, unknown-query-key rejection),
// then map the service's sentinel errors to the v11 machine codes
// (validation_failed→422, not_found→404, unknown→internal_error→500).
//
// Every endpoint is bearerAuth (v11 route-level UserAuth middleware). The
// identity is resolved before any query parsing, so a guest is rejected 401
// without ever touching the store — the same ordering the v11 route middleware
// guarantees. The frontend envelope mirrors v11 ApiResponse:
//
//	success  {"status":"ok","data":…,"trace_id":"…"}          (200)
//	points   data = {"balance":…,"items":[…],"pagination":{…}}
//	ledger   data = {"items":[…],"pagination":{…}}
//	failure  {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the
// DELETE /api/user/points/ledger destroy endpoint (v11 UserPoints::destroy /
// deleteOwnLedger, routes.tsv 733 — a separate slice and not one of the A1
// read endpoints), the query_range_max_days span cap (it reads the points
// config scope, which the ledger service slice does not yet wire), and the
// production GORM / member-token-store adapters. This file does not register
// routes into the global router (shared wiring stays with the integrator);
// InitPointsRouter exposes the route group for mounting and tests.
//
// One recorded service-level difference from v11 (not re-implemented here,
// owned by server/service/points/ledger): the service validates dates with
// time.Parse("2006-01-02"), which is stricter than v11's DateTimeImmutable
// parsing; it accepts only Y-m-d while v11 also accepts e.g. "2026-1-1".
package ledger

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	svcledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/gin-gonic/gin"
)

// Query shape bounds and pagination limits (v11 PointsBalanceQueryValidate /
// PointsLedgerListValidate + Pagination).
const (
	// pageMax is v11 Pagination::PAGE_MAX.
	pageMax = 1000000000
	// perPageMax is v11 Pagination per_page upper bound (between:1,100).
	perPageMax = 100
	// defaultPage / defaultPerPage are the v11 controller defaults when the
	// keys are absent.
	defaultPage    = 1
	defaultPerPage = 20
	// bizTypeMax is v11 PointsLedgerListValidate biz_type `string|max:50`.
	bizTypeMax = 50
	// dateMax is v11 PointsLedgerListValidate start_date/end_date
	// `string|max:32`.
	dateMax = 32
)

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check) is wired by the integrator; member auth is a separate
// model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// LedgerService is the minimal read slice of ledger.Service this adapter
// needs. A concrete *ledger.Service satisfies it. Both methods are strictly
// read-only (they never touch user.points / points_froze).
type LedgerService interface {
	Balance(ctx context.Context, uid int64) (int64, error)
	List(ctx context.Context, uid int64, bizType, startDate, endDate string, page, perPage int) (*svcledger.ListResult, error)
}

// Api is the HTTP adapter for the two member points endpoints. It holds the
// ledger read service and the identity resolver; a nil resolver denies every
// request (401), and a nil service fails its endpoints closed (500) instead of
// silently succeeding.
type Api struct {
	svc   LedgerService
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401).
func NewApi(svc LedgerService, users UserResolver) *Api {
	return &Api{svc: svc, users: users}
}

// InitPointsRouter mounts the two endpoints onto the given router group. The
// caller owns the group prefix (normally /api) and any upstream middleware
// (the bearer token extraction + member resolution is the integrator's
// wiring); this adapter performs the resolution through its UserResolver,
// never by parsing the Authorization header itself. Route registration into
// the global router stays with the integrator.
func InitPointsRouter(group *gin.RouterGroup, api *Api) {
	user := group.Group("user")
	user.GET("points", api.Show)
	user.GET("points/ledger", api.Ledger)
}

// --- wire views ---

// ledgerItemView is the read-side wire shape (v11 PointsLedgerService::
// formatRow): the eight public fields, without idempotent_replay (that flag is
// only present on the write-path format()).
type ledgerItemView struct {
	ID           int64  `json:"id"`
	UserID       int64  `json:"user_id"`
	Delta        int64  `json:"delta"`
	BalanceAfter int64  `json:"balance_after"`
	BizType      string `json:"biz_type"`
	BizID        string `json:"biz_id"`
	Remark       string `json:"remark"`
	CreatedAt    string `json:"created_at"`
}

func ledgerItemsView(items []svcledger.Entry) []ledgerItemView {
	out := make([]ledgerItemView, 0, len(items))
	for _, e := range items {
		out = append(out, ledgerItemView{
			ID:           e.ID,
			UserID:       e.UserID,
			Delta:        e.Delta,
			BalanceAfter: e.BalanceAfter,
			BizType:      e.BizType,
			BizID:        e.BizID,
			Remark:       e.Remark,
			CreatedAt:    e.CreatedAt,
		})
	}
	return out
}

// paginationView is v11 ApiResponse::paginated's pagination block.
func paginationView(r *svcledger.ListResult) gin.H {
	totalPages := int64(0)
	if r.PerPage > 0 {
		totalPages = (r.Total + int64(r.PerPage) - 1) / int64(r.PerPage)
	}
	return gin.H{
		"page":        r.Page,
		"per_page":    r.PerPage,
		"total":       r.Total,
		"total_pages": totalPages,
	}
}

// --- Show (GET /api/user/points) ---

// Show handles GET /api/user/points: the current balance (user.points) plus the
// most recent ledger page. Only page/per_page are accepted as query keys (v11
// PointsBalanceQueryValidate + array_diff_key); any other key is 422
// validation_failed. Balance is read first (not_found 404 when the account is
// gone), then the unfiltered ledger page (List with empty biz_type / dates).
func (a *Api) Show(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "page", "per_page") {
		return
	}

	page, perPage, ok := a.pageQuery(c)
	if !ok {
		return
	}

	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	balance, err := a.svc.Balance(c.Request.Context(), userID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	result, err := a.svc.List(c.Request.Context(), userID, "", "", "", page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, gin.H{
		"balance":    balance,
		"items":      ledgerItemsView(result.Items),
		"pagination": paginationView(result),
	})
}

// --- Ledger (GET /api/user/points/ledger) ---

// Ledger handles GET /api/user/points/ledger: the paginated ledger filtered by
// biz_type and the inclusive [start_date 00:00:00, end_date 23:59:59] window.
// Only biz_type/start_date/end_date/page/per_page are accepted as query keys
// (v11 PointsLedgerListValidate + array_diff_key); any other key is 422. The
// service owns the date-range pairing / parsing / inversion and page/per_page
// >= 1 checks and maps failures to validation_failed; this adapter only
// enforces the per-key string length caps.
func (a *Api) Ledger(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "biz_type", "start_date", "end_date", "page", "per_page") {
		return
	}

	bizType, ok := a.stringQuery(c, "biz_type", bizTypeMax)
	if !ok {
		return
	}
	startDate, ok := a.stringQuery(c, "start_date", dateMax)
	if !ok {
		return
	}
	endDate, ok := a.stringQuery(c, "end_date", dateMax)
	if !ok {
		return
	}
	page, perPage, ok := a.pageQuery(c)
	if !ok {
		return
	}

	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	result, err := a.svc.List(c.Request.Context(), userID, bizType, startDate, endDate, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, gin.H{
		"items":      ledgerItemsView(result.Items),
		"pagination": paginationView(result),
	})
}

// --- shared helpers ---

// resolveUser resolves the member identity and enforces bearerAuth. It returns
// false after writing the 401 failure response for a guest (absent/invalid/
// expired token or a pending/banned member) or a nil resolver (default deny).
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

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// array_diff_key on the controller). It returns false after writing the 422
// response.
func (a *Api) rejectUnknownQueryKeys(c *gin.Context, allowed ...string) bool {
	for k := range c.Request.URL.Query() {
		known := false
		for _, want := range allowed {
			if k == want {
				known = true
				break
			}
		}
		if !known {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return false
		}
	}
	return true
}

// stringQuery reads an optional string query parameter and enforces its v11
// max length. Absent keys pass through as "" (the service treats "" as "no
// filter"); an over-length value writes 422 and returns ok=false.
func (a *Api) stringQuery(c *gin.Context, name string, maxLen int) (value string, ok bool) {
	v, present := c.GetQuery(name)
	if !present {
		return "", true
	}
	if len(v) > maxLen {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return "", false
	}
	return v, true
}

// intQuery reads an optional integer query parameter. present reports whether
// the key was supplied; ok is false after writing the 422 response for a
// non-integer or out-of-range value (v11 think-validate `integer` + range).
func (a *Api) intQuery(c *gin.Context, name string, min, max int64) (value int64, present, ok bool) {
	v, present := c.GetQuery(name)
	if !present {
		return 0, false, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < min || n > max {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, true, false
	}
	return n, true, true
}

// pageQuery reads and defaults page/per_page per v11: page defaults to 1
// (1..PAGE_MAX), per_page defaults to 20 (1..100).
func (a *Api) pageQuery(c *gin.Context) (page, perPage int, ok bool) {
	pageV, _, pageOK := a.intQuery(c, "page", 1, pageMax)
	if !pageOK {
		return 0, 0, false
	}
	perV, _, perOK := a.intQuery(c, "per_page", 1, perPageMax)
	if !perOK {
		return 0, 0, false
	}
	page = defaultPage
	if pageV > 0 {
		page = int(pageV)
	}
	perPage = defaultPerPage
	if perV > 0 {
		perPage = int(perV)
	}
	return page, perPage, true
}

// writeServiceError maps the ledger sentinel errors to v11 machine codes and
// HTTP statuses. The underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := svcledger.Code(err)
	if code == "" {
		code = "internal_error"
	}
	a.writeError(c, statusFor(code), code)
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

// statusFor maps a v11 machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case "validation_failed":
		return http.StatusUnprocessableEntity
	case "unauthenticated":
		return http.StatusUnauthorized
	case "not_found":
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "not_found":
		return "请求的资源不存在"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, data any) {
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
