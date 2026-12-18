// Package invite is the HTTP adapter for the D08 frontend member invite
// endpoints (v11 app/api/controller/UserInvite.php,
// reference/raw/routes.tsv 728–730):
//
//	POST /api/user/invite-code   — generate or retrieve my invite code (V24730)
//	GET  /api/user/invitees      — my downline list, by level (V24772)
//	GET  /api/user/invite/summary — my invite aggregation view (V24838)
//
// The business rules all live in the already-implemented service slice
// server/service/member/invitecode (GenerateCode / AssignCode / ListInvitees /
// Summary, v11 UserInviteService::generateCode/:116 listInvitees/:235
// summary/:427). This adapter only performs the v11 controller-level duties:
// resolve the authenticated member identity (bearerAuth, 401 for a guest),
// shape-validate the request (invitees: level required + integer 1..3, page
// 1..PAGE_MAX, per_page 1..100, unknown query key rejection; summary: any
// query key → 422), delegate to the service, and emit the v11 front-end
// envelope.
//
// Every endpoint is bearerAuth (v11 route-level UserAuth middleware). The
// identity is resolved before any request parsing, so a guest is rejected 401
// without ever touching the store — the same ordering the v11 route middleware
// guarantees. Unlike the records/oauth adapters, the resolver returns the
// invite-relevant member view (invitecode.User: id, invite_code, invite_count,
// invite_reward_level) rather than a bare user id, because Summary reads those
// three columns straight off the member row (v11 summary() uses the full
// request->authUser model). The frontend envelope mirrors v11 ApiResponse:
//
//	success   {"status":"ok","data":…,"trace_id":"…"}              (200)
//	paginated {"status":"ok","data":{"items":[…],"pagination":{…}},"trace_id":"…"} (200)
//	failure   {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Error mapping (v11 ErrorCode rows): validation_failed→422, unauthenticated→
// 401, internal_error→500. The only service sentinel with a machine code is
// invitecode.ErrValidationFailed (listInvitees level outside 1..3); a store
// failure, ErrRetriesExhausted or anything unrecognised maps to internal_error
// 500 and the underlying error text is never echoed.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the concrete member-auth UserResolver wiring (member
// token store + three-state re-check, and loading the invite_code/invite_count/
// invite_reward_level columns onto invitecode.User), and the production GORM
// user-table store. The inviter-status gate of resolveInviter (status!==1 is
// silently ignored) belongs to the sibling server/service/member/invite slice
// and is exercised at registration time, not by these three endpoints.
package invite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	invitecode "github.com/flipped-aurora/gin-vue-admin/server/service/member/invitecode"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:284-286).
const (
	InviteCodePath = "/api/user/invite-code"
	InviteesPath   = "/api/user/invitees"
	SummaryPath    = "/api/user/invite/summary"
)

// dateTimeLayout is v11 date('Y-m-d H:i:s'), the created_at wire shape.
const dateTimeLayout = "2006-01-02 15:04:05"

// Pagination bounds (v11 Pagination::PAGE_MAX / UserInviteeListValidate).
const (
	pageMax    = 1000000000
	perPageMax = 100
)

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields the invite-relevant member view (invitecode.User)
// with ok=true; an absent, malformed or expired token, or a pending/banned
// member, yields ok=false — which this adapter maps to 401 unauthenticated.
// Unlike the records/oauth resolvers it returns the full invitecode.User, not a
// bare id, because Summary reads invite_code/invite_count/invite_reward_level
// directly off the member row. The concrete resolver (member token store +
// three-state re-check + the invite columns) is wired by the integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) (u invitecode.User, ok bool)
}

// Service is the minimal slice of invitecode.Service this adapter needs. A
// concrete *invitecode.Service satisfies it; exposing only these three methods
// keeps the adapter structurally unable to reach anything beyond the front-end
// invite surface (e.g. the sibling member/invite inviter-resolution rules).
type Service interface {
	GenerateCode(ctx context.Context, u invitecode.User) (string, error)
	ListInvitees(ctx context.Context, userID uint32, q invitecode.ListQuery) (invitecode.InviteePage, error)
	Summary(ctx context.Context, u invitecode.User) (invitecode.InviteSummary, error)
}

// Api is the HTTP adapter for the three member invite endpoints.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc fails its endpoints closed (500) instead of silently succeeding.
func NewApi(svc Service, users UserResolver) *Api {
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the three endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware (the bearer
// token extraction + member resolution is the integrator's wiring); this
// adapter performs the resolution through its UserResolver, never by parsing
// the Authorization header itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	user := group.Group("user")
	user.POST("invite-code", api.InviteCode)
	user.GET("invitees", api.Invitees)
	user.GET("invite/summary", api.Summary)
}

// inviteeView is the downline wire shape (v11 listInvitees item): exactly the
// three public fields id/nick_name/created_at. created_at is formatted to the
// v11 Y-m-d H:i:s shape (the service carries a time.Time).
type inviteeView struct {
	ID        uint32 `json:"id"`
	NickName  string `json:"nick_name"`
	CreatedAt string `json:"created_at"`
}

// InviteCode handles POST /api/user/invite-code (V24730): generate or retrieve
// the member's invite code. Idempotent — an existing code is returned
// unchanged; otherwise a new one is assigned. The response data is exactly
// {"invite_code":"<code>"} (v11 ApiResponse::ok(['invite_code' => $code])).
func (a *Api) InviteCode(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	code, err := a.svc.GenerateCode(c.Request.Context(), u)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"invite_code": code})
}

// Invitees handles GET /api/user/invitees (V24772): the member's downline at
// the requested level (1/2/3 → pid/pid_2/pid_3), paginated and projected onto
// the three public fields. Validation (v11 UserInviteeListValidate +
// assertNoUnknownKeys): level required integer 1..3; page integer 1..PAGE_MAX;
// per_page integer 1..100; any unknown query key → 422.
func (a *Api) Invitees(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "level", "page", "per_page") {
		return
	}

	level, levelPresent, ok := a.intQuery(c, "level", 1, 3)
	if !ok {
		return
	}
	if !levelPresent {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	page, _, ok := a.intQuery(c, "page", 1, pageMax)
	if !ok {
		return
	}
	perPage, _, ok := a.intQuery(c, "per_page", 1, perPageMax)
	if !ok {
		return
	}

	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	result, err := a.svc.ListInvitees(c.Request.Context(), u.ID, invitecode.ListQuery{
		Level:   int(level),
		Page:    int(page),
		PerPage: int(perPage),
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]inviteeView, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, inviteeView{
			ID:        it.ID,
			NickName:  it.NickName,
			CreatedAt: it.CreatedAt.Format(dateTimeLayout),
		})
	}
	totalPages := int64(0)
	if result.PerPage > 0 {
		totalPages = (result.Total + int64(result.PerPage) - 1) / int64(result.PerPage)
	}
	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        result.Page,
			"per_page":    result.PerPage,
			"total":       result.Total,
			"total_pages": totalPages,
		},
	})
}

// Summary handles GET /api/user/invite/summary (V24838): the read-only invite
// aggregation view (invite_code, per-level downline counts, milestone status
// and next tier, and the four invite points totals). It takes no query
// parameters — any query key is 422 (v11 summary() throws ValidationFailed when
// request->get() !== []).
func (a *Api) Summary(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	result, err := a.svc.Summary(c.Request.Context(), u)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, result)
}

// --- shared helpers ---

// resolveUser resolves the member identity and enforces bearerAuth. It returns
// false after writing the 401 failure response for a guest (absent/invalid/
// expired token, a pending/banned member, a nil resolver, or an id of 0).
func (a *Api) resolveUser(c *gin.Context) (invitecode.User, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return invitecode.User{}, false
	}
	u, ok := a.users.ResolveUser(c)
	if !ok || u.ID == 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return invitecode.User{}, false
	}
	return u, true
}

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// assertNoUnknownKeys on invitees). It returns false after writing the 422.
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

// writeServiceError maps the service sentinel errors to v11 machine codes and
// HTTP statuses. The only sentinel with a machine code is
// invitecode.ErrValidationFailed (validation_failed); everything else
// (store failure, retries exhausted, unrecognised) is internal_error. The
// underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := invitecode.Code(err); code != "" {
		a.writeError(c, statusFor(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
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
