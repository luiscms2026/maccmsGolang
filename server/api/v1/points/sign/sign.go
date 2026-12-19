// Package sign is the HTTP adapter for the D18 frontend daily sign-in slice
// (v11 app/api/controller/Sign.php, reference/raw/trace.tsv V35512/V35560/
// V35588). It maps the three already-implemented service slices to the member
// API:
//
//	POST /api/sign/checkin               → sign.Service.Checkin
//	GET  /api/sign/info                  → sign.Service.Info
//	POST /api/sign/milestones/:id/claim  → milestone.Service.Claim
//
// and emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (ApiResponse::ok) for success and
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} for
// failure (ApiResponse::error), with the X-Trace-Id response header.
//
// Error mapping (v11 ErrorCode + reference/raw/trace.tsv):
//
//   - a same-day duplicate checkin surfaces as sign_already_signed 422
//     (sign.Code(err) → CodeAlreadySigned);
//   - a missing/disabled milestone surfaces as sign_milestone_not_found 404
//     (milestone.NotFoundCode);
//   - a milestone whose required streak is not reached surfaces as
//     sign_milestone_not_eligible 422 (milestone.NotEligibleCode);
//   - an absent/invalid/expired member session maps to 401 unauthenticated;
//   - any query string on GET /api/sign/info maps to 422 validation_failed
//     (v11 Sign::info throws on $query !== []);
//   - a milestone id outside the v11 route shape `\d+` (route.php:302) maps to
//     not_found 404 — it never reaches the controller in v11; the bare id "0"
//     does match `\d+` and flows through to the service, which yields
//     sign_milestone_not_found 404;
//   - any other error is internal_error 500 — the underlying text is never
//     echoed.
//
// Authentication is required (bearerAuth / v11 UserAuth middleware). The
// UserResolver resolves the member identity; a nil resolver denies everything
// (default deny), so the adapter can never succeed without a wired resolver.
// The concrete resolver (member token store, auth.Service.ResolveUser) is
// wired by the integrator — member auth is a separate model from the admin JWT.
//
// Out of scope here (recorded, not wired — component ≠ whole site):
//
//   - the checkin points reward (ledger sign_in record + daily_sign task
//     progress) and the info() checkin_points config field — the sign service
//     slice deliberately excludes them, so this adapter's checkin response
//     carries signed_today/sign_date/serial_days only (no points/balance_after),
//     and info carries signed_today/serial_days/signed_dates/milestones (no
//     checkin_points, no milestone icon/description columns);
//   - the GORM persistence adapters for the sign/milestone stores (production
//     persistence is the separate service-layer integration item);
//   - the global route registration. This file does not register routes into
//     the global router; InitSignRouter exposes the route group for mounting
//     and tests.
package sign

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	signsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
	"github.com/gin-gonic/gin"
)

// Frontend route paths (v11 app/api/route/route.php:300–302). ClaimMilestonePath
// carries the gin :id placeholder used by InitSignRouter.
const (
	CheckinPath        = "/api/sign/checkin"
	InfoPath           = "/api/sign/info"
	ClaimMilestonePath = "/api/sign/milestones/:id/claim"
)

// CheckinService is the minimal slice of sign.Service this adapter needs for
// the checkin/info endpoints. A concrete *sign.Service satisfies it. Info is
// also the only exposed source of the current consecutive streak
// (CurrentSerialDays), which the milestone claim handler needs as the
// serialDays argument to milestone.Service.Claim — v11 claimMilestone reads
// currentSerialDays from the same rows, so Info().SerialDays is the faithful
// Go equivalent.
type CheckinService interface {
	Checkin(ctx context.Context, userID int64) (*signsvc.CheckinResult, error)
	Info(ctx context.Context, userID int64) (*signsvc.InfoResult, error)
}

// ClaimService is the minimal slice of milestone.Service this adapter needs:
// the eligibility + idempotency claim decision. A concrete *milestone.Service
// satisfies it; exposing only Claim keeps the adapter structurally unable to
// reach the milestone store internals.
type ClaimService interface {
	Claim(ctx context.Context, userID, milestoneID int64, serialDays int) (milestone.Result, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver is wired by the
// integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// Api is the HTTP adapter for the frontend sign-in endpoints.
type Api struct {
	checkin CheckinService
	claim   ClaimService
	users   UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil checkin or claim service is a programming error and panics immediately —
// the endpoints are never usable without their services.
func NewApi(checkin CheckinService, claim ClaimService, users UserResolver) *Api {
	if checkin == nil {
		panic("sign: nil checkin service")
	}
	if claim == nil {
		panic("sign: nil claim service")
	}
	return &Api{checkin: checkin, claim: claim, users: users}
}

// InitSignRouter mounts the three frontend sign-in endpoints onto the given
// router group. The caller owns the group prefix (normally /api) and any
// upstream middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitSignRouter(group *gin.RouterGroup, api *Api) {
	group.POST("sign/checkin", api.Checkin)
	group.GET("sign/info", api.Info)
	group.POST("sign/milestones/:id/claim", api.ClaimMilestone)
}

// checkinResponse is the success data for POST /api/sign/checkin. It carries
// exactly the fields the sign.Service.Checkin slice computes (signed_today /
// sign_date / serial_days); the v11 points / balance_after reward fields are
// the reward slice's and are intentionally absent here.
type checkinResponse struct {
	SignedToday bool   `json:"signed_today"`
	SignDate    string `json:"sign_date"`
	SerialDays  int    `json:"serial_days"`
}

// milestoneStatusResponse is the per-milestone claim-status view info() exposes
// (v11 SignInService::milestoneStatuses minus the icon/description columns,
// which the sign service slice does not model).
type milestoneStatusResponse struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Days      int    `json:"days"`
	Points    int64  `json:"points"`
	Achieved  bool   `json:"achieved"`
	Claimed   bool   `json:"claimed"`
	Claimable bool   `json:"claimable"`
}

// infoResponse is the success data for GET /api/sign/info. SignedDates and
// Milestones are normalized to empty slices (never null), matching v11
// array_values / array_map of an empty set.
type infoResponse struct {
	SignedToday bool                      `json:"signed_today"`
	SerialDays  int                       `json:"serial_days"`
	SignedDates []string                  `json:"signed_dates"`
	Milestones  []milestoneStatusResponse `json:"milestones"`
}

// claimResponse is the success data for POST /api/sign/milestones/:id/claim.
// BalanceAfter is a pointer so that a fresh grant always carries the field —
// even when the balance is 0 (v11 returns (int)$result['balance_after']
// unconditionally on a fresh grant) — while an already_claimed response omits
// it (v11 omits balance_after from the already_claimed branch).
type claimResponse struct {
	MilestoneID    int64  `json:"milestone_id"`
	Points         int64  `json:"points"`
	AlreadyClaimed bool   `json:"already_claimed"`
	BalanceAfter   *int64 `json:"balance_after,omitempty"`
}

// Checkin handles POST /api/sign/checkin: resolve the member identity (401 when
// unauthenticated), delegate the insert to the service and map the
// sign_already_signed duplicate to 422.
func (a *Api) Checkin(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	res, err := a.checkin.Checkin(c.Request.Context(), userID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, checkinResponse{
		SignedToday: res.SignedToday,
		SignDate:    res.SignDate,
		SerialDays:  res.SerialDays,
	})
}

// Info handles GET /api/sign/info: resolve the member identity (401), reject
// any query string as validation_failed (v11 Sign::info throws on
// $query !== []), then return the streak / signed dates / milestone statuses.
func (a *Api) Info(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	res, err := a.checkin.Info(c.Request.Context(), userID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	signedDates := res.SignedDates
	if signedDates == nil {
		signedDates = []string{}
	}
	milestones := make([]milestoneStatusResponse, 0, len(res.Milestones))
	for _, m := range res.Milestones {
		milestones = append(milestones, milestoneStatusResponse{
			ID:        m.ID,
			Name:      m.Name,
			Days:      m.Days,
			Points:    m.Points,
			Achieved:  m.Achieved,
			Claimed:   m.Claimed,
			Claimable: m.Claimable,
		})
	}

	a.writeOK(c, infoResponse{
		SignedToday: res.SignedToday,
		SerialDays:  res.SerialDays,
		SignedDates: signedDates,
		Milestones:  milestones,
	})
}

// ClaimMilestone handles POST /api/sign/milestones/:id/claim: parse and
// validate the milestone id (a non-`\d+` id is not_found 404, mirroring the
// v11 route pattern), compute the current streak via the checkin service's
// Info (v11 claimMilestone reads currentSerialDays) and delegate the
// eligibility + idempotency decision to the milestone service.
func (a *Api) ClaimMilestone(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}

	info, err := a.checkin.Info(c.Request.Context(), userID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	res, err := a.claim.Claim(c.Request.Context(), userID, id, info.SerialDays)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := claimResponse{
		MilestoneID:    res.MilestoneID,
		Points:         res.Points,
		AlreadyClaimed: res.AlreadyClaimed,
	}
	// v11 omits balance_after from the already_claimed response; only a fresh
	// grant carries it (always present, even when 0).
	if !res.AlreadyClaimed {
		balanceAfter := res.BalanceAfter
		out.BalanceAfter = &balanceAfter
	}
	a.writeOK(c, out)
}

// resolveUser resolves the member identity and writes the 401 failure when it
// cannot. A nil resolver denies everything (default deny).
func (a *Api) resolveUser(c *gin.Context) (int64, bool) {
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

// milestoneIDPattern mirrors the v11 route pattern `id => '\d+'`
// (app/api/route/route.php:302): one or more ASCII digits. An id outside this
// shape never reaches the controller in v11 (framework 404), which this
// adapter reproduces as not_found 404. The bare id "0" matches the pattern and
// flows through to the service, where `WHERE id=0` yields sign_milestone_not_found.
var milestoneIDPattern = regexp.MustCompile(`^[0-9]+$`)

// pathID parses and validates the :id path parameter against the v11 `\d+`
// route shape, returning not_found 404 for anything outside it (including an
// int64-overflowing digit string, which is unreachable for any real milestone
// id).
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if !milestoneIDPattern.MatchString(raw) {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the service sentinel errors to v11 machine codes and
// HTTP statuses. The sign package's own sentinel (sign_already_signed) takes
// precedence, then the milestone claim sentinels (not_found 404 /
// not_eligible 422); any other error falls back to a generic internal_error —
// the underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := signsvc.Code(err); code != "" {
		a.writeError(c, signHTTPStatus(code), code)
		return
	}
	if code := milestone.NotFoundCode(err); code != "" {
		a.writeError(c, http.StatusNotFound, code)
		return
	}
	if code := milestone.NotEligibleCode(err); code != "" {
		a.writeError(c, http.StatusUnprocessableEntity, code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// signHTTPStatus maps a sign package machine code to its v11 HTTP status. The
// slice currently produces only sign_already_signed (422); the switch is the
// single place to extend when a new sign error with a different status arrives.
func signHTTPStatus(code string) int {
	switch code {
	case signsvc.CodeAlreadySigned:
		return http.StatusUnprocessableEntity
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
	case "not_found":
		return "请求的资源不存在"
	case "sign_already_signed":
		return "今天已经签到过了"
	case "sign_milestone_not_found":
		return "里程碑不存在"
	case "sign_milestone_not_eligible":
		return "连续签到天数尚未达到该里程碑要求"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
