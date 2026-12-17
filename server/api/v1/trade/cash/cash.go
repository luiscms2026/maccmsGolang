// Package cash is the HTTP adapter for the D09 frontend withdrawal (提现)
// endpoints, mirroring v11 app/api/controller/Cash
// (app/api/controller/Cash.php:33-113, app/api/route/route.php:519-523,
// reference/raw/trace.tsv V38201 / V38250 / V38291 / V38324):
//
//   - POST /api/cash/apply      — submit a withdrawal request (freeze points);
//   - GET  /api/cash            — the member's own list, newest-first, paginated;
//   - GET  /api/cash/{id}       — one of the member's own rows (foreign → 404);
//   - POST /api/cash/{id}/cancel — the member withdraws their own still-pending row.
//
// It resolves the authenticated member identity, parses and validates the
// request shape (four-key whitelist / two-key query whitelist), delegates to the
// already-implemented service/trade/cash.Service.Apply/ListOwn/ShowOwn/Cancel
// and emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (conventions.md §2).
//
// Request contract (v11 Cash::apply + CashApplyValidate):
//
//   - the apply body white-list is exactly points / bank_name / bank_no /
//     payee_name — any extra key is 422 validation_failed (array_diff_key).
//     The v10 applyByMoney `money` entry is out of scope and is therefore an
//     unknown key here (422);
//   - points is a required integer ≥ 1 (v11 `integer|egt:1`);
//   - bank_name is required and ≤ 60 runes, bank_no and payee_name are required
//     and ≤ 30 runes (v11 `require|string|max`, mb_strlen rune count);
//   - a wrong JSON type, a body over maxApplyBodyBytes, or a trailing second
//     JSON document are 422 validation_failed.
//
// The list endpoint accepts only the page / per_page query keys (v11
// Pagination): page in [1,1e9], per_page in [1,100], defaults 1/20; any other
// query key or an out-of-bounds value is 422 validation_failed.
//
// Authentication is required (bearerAuth). The UserResolver resolves the member
// identity; an absent/invalid/expired token or a pending/banned member maps to
// 401 unauthenticated. A nil resolver denies everything (default deny).
//
// Error mapping (v11 ErrorCode, mirroring the cash package's sentinels):
//
//   - cash_disabled 403            — the withdrawal switch is off;
//   - cash_amount_below_min 422    — points below config.cash.cash_min;
//   - cash_not_pending 422         — the row already left status=0 (cancel race);
//   - not_found 404                — unknown id, or an id that belongs to another
//     member (showOwn/cancel merged "not found / not yours" semantics).
//
// Errors surfaced by the injected 18-domain Ledger (points_insufficient_balance
// 422 / validation_failed 422 / not_found 404 / internal_error 500) are mapped
// through ledger.Code, because service.Apply/Cancel propagate them verbatim.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (InitCashRouter exposes the routes for the integrator's
// mounting), the member-auth UserResolver concrete wiring (member token store,
// auth.Service.ResolveUser), the production GORM/Valkey adapters for the cash
// Store/Ledger and the ConfigSource reader (service/trade/cash.GormStore +
// the 18-domain ledger + config.cash scope). This file does not register routes
// into the global router.
package cash

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	cashsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cash"
	"github.com/gin-gonic/gin"
)

// CashApplyPath is the frontend withdrawal-apply endpoint path (v11 route.php:519).
const CashApplyPath = "/api/cash/apply"

// CashListPath is the frontend withdrawal-list endpoint path (v11 route.php:520).
// The show endpoint is CashListPath + "/{id}" and cancel is CashListPath +
// "/{id}/cancel".
const CashListPath = "/api/cash"

// maxApplyBodyBytes bounds the JSON request body read by the apply handler. The
// real payload is four small scalar fields; the limit exists so a client cannot
// force an unbounded read.
const maxApplyBodyBytes = 1 << 20 // 1 MiB

// maxBankNameLen is the v11 CashApplyValidate `bank_name => max:60` bound
// (mb_strlen, hence rune count).
const maxBankNameLen = 60

// maxBankNoLen is the v11 CashApplyValidate `bank_no => max:30` bound.
const maxBankNoLen = 30

// maxPayeeNameLen is the v11 CashApplyValidate `payee_name => max:30` bound.
const maxPayeeNameLen = 30

// pageMax is v11 Pagination::PAGE_MAX (1e9). The List handler rejects any page
// above it as validation_failed, which also keeps (page-1)*per_page from
// overflowing int.
const pageMax = 1000000000

// perPageMax is v11 Pagination's per_page upper bound.
const perPageMax = 100

// Service is the minimal slice of cash.Service this adapter needs: the four
// member-facing flows. A concrete *cash.Service satisfies it; exposing only
// Apply/ListOwn/ShowOwn/Cancel keeps the adapter structurally unable to reach
// the admin audit surfaces (Approve/Reject/BatchApprove/BatchDelete/List) and
// the raw store.
type Service interface {
	Apply(ctx context.Context, userID, points int64, bankName, bankNo, payeeName string) (*cashsvc.CashView, error)
	ListOwn(ctx context.Context, userID int64, page, perPage int) ([]*cashsvc.CashView, int64, error)
	ShowOwn(ctx context.Context, userID, id int64) (*cashsvc.CashView, error)
	Cancel(ctx context.Context, userID, id int64) (*cashsvc.CashView, error)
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

// CashApi is the HTTP adapter for the frontend withdrawal endpoints.
type CashApi struct {
	svc   Service
	users UserResolver
}

// NewCashApi builds the adapter. users may be nil to deny every request (401);
// a nil svc is a programming error and panics immediately — the endpoints are
// never usable without the service.
func NewCashApi(svc Service, users UserResolver) *CashApi {
	if svc == nil {
		panic("cash: nil service")
	}
	return &CashApi{svc: svc, users: users}
}

// InitCashRouter mounts the four frontend withdrawal routes onto the given
// router group. The caller owns the group prefix (normally /api) and any
// upstream middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitCashRouter(group *gin.RouterGroup, api *CashApi) {
	group.POST("cash/apply", api.Apply)
	group.GET("cash", api.ListOwn)
	group.GET("cash/:id", api.ShowOwn)
	group.POST("cash/:id/cancel", api.Cancel)
}

// applyRequest is the strict request DTO for POST /api/cash/apply. Fields are
// pointer-typed so an absent key is distinguishable from a present-but-empty
// one (both are 422, but for different v11 rules: missing → require, empty →
// require).
type applyRequest struct {
	Points    *int64  `json:"points"`
	BankName  *string `json:"bank_name"`
	BankNo    *string `json:"bank_no"`
	PayeeName *string `json:"payee_name"`
}

// cashView is the member-facing wire shape of one withdrawal, mirroring v11
// CashService::format (member side): id / user_id / status / points / money /
// bank_name / bank_no / payee_name / audited_at / created_at. audited_by is
// deliberately absent — it is only surfaced on the admin side (v11
// CashService::format forAdmin).
type cashView struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	Status    int8    `json:"status"`
	Points    int64   `json:"points"`
	Money     string  `json:"money"`
	BankName  string  `json:"bank_name"`
	BankNo    string  `json:"bank_no"`
	PayeeName string  `json:"payee_name"`
	AuditedAt *string `json:"audited_at"`
	CreatedAt string  `json:"created_at"`
}

// toView maps a service CashView to the member-facing wire shape. The service's
// member-facing views already carry AuditedBy=nil; this adapter never surfaces
// it regardless.
func toView(v *cashsvc.CashView) cashView {
	return cashView{
		ID:        v.ID,
		UserID:    v.UserID,
		Status:    int8(v.Status),
		Points:    v.Points,
		Money:     v.Money,
		BankName:  v.BankName,
		BankNo:    v.BankNo,
		PayeeName: v.PayeeName,
		AuditedAt: formatNullableTime(v.AuditedAt),
		CreatedAt: formatTime(v.CreatedAt),
	}
}

// cashTimeLayout is the v11 raw column format for cash.audited_at / created_at
// (PHP date('Y-m-d H:i:s')).
const cashTimeLayout = "2006-01-02 15:04:05"

func formatNullableTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(cashTimeLayout)
	return &s
}

func formatTime(t time.Time) string {
	return t.Format(cashTimeLayout)
}

// Apply handles POST /api/cash/apply. It resolves the member identity (401 when
// unauthenticated), binds and validates the body against the four-key whitelist
// (validation_failed 422 for unknown keys, wrong types, a missing/invalid
// points or an invalid bank/payee field), delegates the atomic freeze+insert to
// the service and maps the service/ledger sentinel errors to the v11 machine
// codes. Success is HTTP 201 (v11 ApiResponse::ok(..., 201)).
func (a *CashApi) Apply(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	req, err := bindApplyRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	if err := validateApplyRequest(req); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	v, err := a.svc.Apply(c.Request.Context(), userID, *req.Points, *req.BankName, *req.BankNo, *req.PayeeName)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOKStatus(c, http.StatusCreated, toView(v))
}

// ListOwn handles GET /api/cash. It resolves the member identity (401 when
// unauthenticated), validates the page/per_page query whitelist (422 for
// unknown keys or out-of-bounds values), delegates to the service and returns
// the paginated envelope {items, pagination:{page,per_page,total,total_pages}}.
func (a *CashApi) ListOwn(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}

	rows, total, err := a.svc.ListOwn(c.Request.Context(), userID, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]cashView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toView(r))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

// ShowOwn handles GET /api/cash/{id}. It resolves the member identity (401),
// rejects an id outside the v11 route shape \d+ (404 not_found, matching the
// framework's no-route 404), delegates the owner-scoped lookup to the service
// and maps a missing or foreign row to not_found 404.
func (a *CashApi) ShowOwn(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	id, ok := parseID(c.Param("id"))
	if !ok {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	v, err := a.svc.ShowOwn(c.Request.Context(), userID, id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, toView(v))
}

// Cancel handles POST /api/cash/{id}/cancel. It resolves the member identity
// (401), rejects an id outside the v11 route shape (404), delegates the
// owner-scoped pending-cancel to the service and maps not_found 404 /
// cash_not_pending 422. The body is ignored (v11 Cash::cancel reads none).
func (a *CashApi) Cancel(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	id, ok := parseID(c.Param("id"))
	if !ok {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	v, err := a.svc.Cancel(c.Request.Context(), userID, id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, toView(v))
}

// resolveUser resolves the member identity through the wired resolver. A nil
// resolver (or a resolver reporting !ok) is default deny.
func (a *CashApi) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		return 0, false
	}
	return a.users.ResolveUser(c)
}

// applyKeys is the exact case-sensitive whitelist for POST /api/cash/apply,
// mirroring v11 CashApplyValidate + array_diff_key (app/api/controller/
// Cash.php). Go's encoding/json matches struct tags case-insensitively, so
// relying on DisallowUnknownFields alone would let {"Points":…} / {"POINTS":…}
// / {"Bank_Name":…} through; v11's array_diff_key is case-sensitive and must
// reject those as validation_failed. The raw object keys are therefore checked
// against this set before any typed field decoding.
var applyKeys = map[string]struct{}{
	"points":     {},
	"bank_name":  {},
	"bank_no":    {},
	"payee_name": {},
}

// bindApplyRequest decodes the request body strictly: a key outside the
// case-sensitive four-key whitelist, wrong JSON types, a body over
// maxApplyBodyBytes and a trailing second JSON document are all rejected,
// matching v11's CashApplyValidate + array_diff_key collapse into
// validation_failed.
func bindApplyRequest(c *gin.Context) (*applyRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxApplyBodyBytes)

	// Decode the top-level object into a raw map first so its keys can be
	// checked case-sensitively. Decoding straight into the typed DTO would
	// fold {"Points":…} onto the `points` field (encoding/json ignores case),
	// which silently accepts keys v11's array_diff_key rejects.
	raw := make(map[string]json.RawMessage)
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage (v11 reads exactly one
	// body object; io.EOF means the body is fully consumed).
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("cash: trailing data")
	}
	for k := range raw {
		if _, ok := applyKeys[k]; !ok {
			return nil, errors.New("cash: unknown key")
		}
	}

	// Re-marshal the validated object and decode into the typed DTO, keeping
	// exact type checks (a string points, a float points, a null bank field
	// etc. all fail here or in validateApplyRequest) and rejecting unknown
	// fields as defense in depth.
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var req applyRequest
	dec2 := json.NewDecoder(bytes.NewReader(buf))
	dec2.DisallowUnknownFields()
	if err := dec2.Decode(&req); err != nil {
		return nil, err
	}
	return &req, nil
}

// validateApplyRequest applies the v11 CashApplyValidate shape rules this
// adapter owns: points is a required integer ≥ 1, and bank_name/bank_no/
// payee_name are required non-empty strings capped at 60/30/30 runes
// (mb_strlen, matching v11).
func validateApplyRequest(req *applyRequest) error {
	if req.Points == nil || *req.Points < 1 {
		return errors.New("cash: points must be a positive integer")
	}
	if req.BankName == nil || *req.BankName == "" || utf8.RuneCountInString(*req.BankName) > maxBankNameLen {
		return errors.New("cash: bank_name required, max 60 chars")
	}
	if req.BankNo == nil || *req.BankNo == "" || utf8.RuneCountInString(*req.BankNo) > maxBankNoLen {
		return errors.New("cash: bank_no required, max 30 chars")
	}
	if req.PayeeName == nil || *req.PayeeName == "" || utf8.RuneCountInString(*req.PayeeName) > maxPayeeNameLen {
		return errors.New("cash: payee_name required, max 30 chars")
	}
	return nil
}

// pageParams reads and validates the page/per_page query params (defaults
// 1/20), mirroring v11 Pagination: page in [1,1e9], per_page in [1,100].
// Unlike other list adapters that ignore unknown query keys, v11 Cash::index
// runs array_diff_key($query, ['page','per_page']) and rejects any unknown key
// as validation_failed, so this handler does the same.
func (a *CashApi) pageParams(c *gin.Context) (int, int, bool) {
	for k := range c.Request.URL.Query() {
		if k != "page" && k != "per_page" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false
		}
	}

	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// parseID validates the :id path parameter against the v11 route pattern \d+
// (one or more digits). A non-digit or overflowing id yields ok=false — the
// caller maps it to not_found 404, matching the v11 framework's no-route 404
// for a path that does not match `->pattern(['id' => '\d+'])`.
func parseID(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// writeServiceError maps the cash-service sentinel errors and the 18-domain
// ledger errors to v11 machine codes and HTTP statuses. The cash package's own
// sentinels take precedence (cash_disabled 403, cash_amount_below_min/
// cash_not_pending 422, not_found 404, internal_error 500), then the ledger
// codes (points_insufficient_balance/validation_failed 422, not_found 404,
// internal_error 500). Any other error falls back to a generic internal_error —
// the underlying error text is never echoed.
func (a *CashApi) writeServiceError(c *gin.Context, err error) {
	if code := cashsvc.Code(err); code != "" {
		a.writeError(c, cashsvc.HTTPStatus(err), code)
		return
	}
	if code := ledger.Code(err); code != "" {
		a.writeError(c, ledgerHTTPStatus(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// ledgerHTTPStatus maps the 18-domain ledger machine codes that can surface
// through Apply/Cancel to their v11 HTTP statuses.
func ledgerHTTPStatus(code string) int {
	switch code {
	case "not_found":
		return http.StatusNotFound
	case "validation_failed", "points_insufficient_balance", "points_biz_type_invalid":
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
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated, mirroring
// v11 TraceId::resolve/generate.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDPattern.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope with HTTP 200.
func (a *CashApi) writeOK(c *gin.Context, data any) {
	a.writeOKStatus(c, http.StatusOK, data)
}

// writeOKStatus emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the given HTTP status and the
// X-Trace-Id response header.
func (a *CashApi) writeOKStatus(c *gin.Context, httpStatus int, data any) {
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
func (a *CashApi) writeError(c *gin.Context, httpStatus int, code string) {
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
	case "cash_disabled":
		return "提现功能未开放"
	case "cash_amount_below_min":
		return "提现积分数低于最低门槛"
	case "cash_not_pending":
		return "该提现申请当前状态不是待审核"
	case "points_insufficient_balance":
		return "积分余额不足"
	case "points_biz_type_invalid":
		return "积分业务类型无效"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
