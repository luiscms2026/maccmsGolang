// Package follow is the HTTP adapter for the D11 frontend follow endpoints
// (v11 app/api/controller/Follow.php and app/api/controller/UserPublic.php,
// reference/raw/routes.tsv 747–756):
//
//	POST   /api/follow/:id              Follow    (V30982)
//	DELETE /api/follow/:id              Unfollow  (V31042)
//	GET    /api/follow/following        Following (V31085)
//	GET    /api/follow/followers        Followers (V31135)
//	GET    /api/follow/:id/mutual       Mutual    (V30928)
//	GET    /api/follow/:id/status       Status    (V30954)
//	GET    /api/users/:id/following     public    (V30835)
//	GET    /api/users/:id/followers     public    (V30863)
//
// The business rules (the mutual double-entry invariant, the duplicate-follow
// idempotency, the status=1-only lists, the real-time counts) all live in the
// already-implemented service slice server/service/social/follow (Follow/
// Unfollow/Following/Followers/Mutual/Status). This adapter only performs the
// v11 controller-level duties: resolve the authenticated member identity
// (bearerAuth, 401 for a guest), shape-validate the request (route `:id` is
// `\d+` — a non-digit id is a 404 route miss; the `gt:0` relation endpoints
// map a `0` id to 422; the list endpoints reject unknown query keys and
// enforce page 1..1e9 / per_page 1..100), then map the service's sentinel
// errors to the v11 machine codes (validation_failed→422, not_found→404,
// unknown→internal_error→500).
//
// The /api/follow/* endpoints are bearerAuth (v11 route-level UserAuth
// middleware); the /api/users/:id/following|followers endpoints are public
// (no UserAuth, v11 UserPublic.php). The identity is resolved before any
// request parsing on the bearer endpoints, so a guest is rejected 401 without
// ever touching the store — the same ordering the v11 route middleware
// guarantees. The frontend envelope mirrors v11 ApiResponse:
//
//	success   {"status":"ok","data":…,"trace_id":"…"}                        (200)
//	paginated {"status":"ok","data":{"items":[…],"pagination":{…}},"trace_id":"…"} (200)
//	deleted   (empty body)                                                   (204)
//	failure   {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the
// per-action rate limit (v11 follow_action/unfollow_action via
// SocialRateLimiter and config.follow.timespan → too_many_requests 429), the
// follow.created SSE broadcast, the type=follow dynamic record, the new-follower
// notify, the GET /api/users/:id profile endpoint, and the admin follow
// endpoints (adminList/adminBatchDelete/adminSetStatus). This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitRouter exposes the route group for mounting and tests. The
// caller owns the /api group prefix; the /api/follow/* group must carry the
// member-auth middleware upstream (the resolver here still re-checks identity),
// and the /api/users/* group must be public.
package follow

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"net/http"
	"regexp"
	"strconv"

	svcfollow "github.com/flipped-aurora/gin-vue-admin/server/service/social/follow"
	"github.com/gin-gonic/gin"
)

// List pagination bounds (v11 FollowListValidate + UserPublicListValidate +
// Pagination::PAGE_MAX, app/common/validate/Pagination.php). The service
// slice re-checks these as a second line of defense; the adapter validates the
// raw query values strictly (page 1..1e9, per_page 1..100) like v11.
const (
	// pageMax is Pagination::PAGE_MAX (v11 app/common/validate/Pagination.php).
	pageMax = 1000000000
	// perPageMax is the per_page upper bound (v11 `between:1,100`).
	perPageMax = 100
	// defaultPage and defaultPerPage are the v11 service defaults (page=1,
	// per_page=20) applied when the keys are absent.
	defaultPage    = 1
	defaultPerPage = 20
)

// UserResolver resolves the authenticated member identity for a bearer-auth
// request, mirroring v11 UserAuthService::resolveRequestUser. A valid member
// session yields (userID, true) with userID > 0; an absent, malformed or
// expired token, or a pending/banned member, yields (0, false) — which this
// adapter maps to 401 unauthenticated. The concrete resolver (member token
// store + three-state re-check) is wired by the integrator; member auth is a
// separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// Api is the HTTP adapter for the eight follow endpoints. It holds the follow
// service (all eight endpoints) and the identity resolver (bearer endpoints
// only); a nil resolver denies every bearer request (401) and a nil service
// fails its endpoints closed (500) instead of silently succeeding.
type Api struct {
	svc   *svcfollow.Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every bearer request
// (401); svc may be nil to fail-closed (500).
func NewApi(svc *svcfollow.Service, users UserResolver) *Api {
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the eight endpoints onto the given router group. The caller
// owns the /api group prefix; the `follow` subgroup is bearerAuth (the caller
// must attach the member-auth middleware upstream — this adapter still resolves
// identity through UserResolver) and the `users` subgroup is public.
func InitRouter(group *gin.RouterGroup, api *Api) {
	follow := group.Group("follow")
	follow.POST(":id", api.Follow)
	follow.DELETE(":id", api.Unfollow)
	follow.GET("following", api.Following)
	follow.GET("followers", api.Followers)
	follow.GET(":id/mutual", api.Mutual)
	follow.GET(":id/status", api.Status)

	users := group.Group("users")
	users.GET(":id/following", api.UserFollowing)
	users.GET(":id/followers", api.UserFollowers)
}

// --- wire views ---

// followItemView is the wire shape of one following/followers list item,
// mirroring v11 FollowService::list()'s item (u.id/name/nick_name/portrait +
// f.mutual + f.created_at). It is shared by the /api/follow/* and
// /api/users/* list endpoints, reusing the service FollowListItem's
// nickname/portrait/mutual columns (v11 both controllers emit the same shape).
type followItemView struct {
	UserID    int64  `json:"user_id"`
	Name      string `json:"name"`
	NickName  string `json:"nick_name"`
	Portrait  string `json:"portrait"`
	Mutual    bool   `json:"mutual"`
	CreatedAt string `json:"created_at"`
}

func followItemViewFrom(it svcfollow.FollowListItem) followItemView {
	return followItemView{
		UserID:    it.UserID,
		Name:      it.Name,
		NickName:  it.NickName,
		Portrait:  it.Portrait,
		Mutual:    it.Mutual,
		CreatedAt: it.CreatedAt,
	}
}

// --- POST /api/follow/:id (V30982) ---

// Follow handles POST /api/follow/:id. It resolves the member (401 when a
// guest), parses the route id (non-digit → 404 route miss), then delegates to
// the service, which maps self-follow to 422 validation_failed and a missing
// target to 404 not_found, and is idempotent on a duplicate follow. The 200
// body is v11's {"mutual": bool}.
func (a *Api) Follow(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	targetID, ok := a.parseTargetID(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	res, err := a.svc.Follow(c.Request.Context(), userID, targetID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"mutual": res.Mutual})
}

// --- DELETE /api/follow/:id (V31042) ---

// Unfollow handles DELETE /api/follow/:id. v11 returns 204 No Content
// regardless of whether a real active→cancelled transition happened (an
// already-cancelled/absent follow is idempotent success); the service's error
// codes (self → 422, missing target → 404) still map through.
func (a *Api) Unfollow(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	targetID, ok := a.parseTargetID(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if _, err := a.svc.Unfollow(c.Request.Context(), userID, targetID); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeNoContent(c)
}

// --- GET /api/follow/following (V31085) / followers (V31135) ---

// Following handles GET /api/follow/following: the target user defaults to the
// authenticated member, overridable with ?user_id= (positive integer). Only
// user_id/page/per_page are accepted (unknown keys → 422).
func (a *Api) Following(c *gin.Context) {
	a.followList(c, true)
}

// Followers handles GET /api/follow/followers (mirror of Following).
func (a *Api) Followers(c *gin.Context) {
	a.followList(c, false)
}

// followList is the shared implementation of the two bearer list endpoints.
func (a *Api) followList(c *gin.Context, following bool) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "user_id", "page", "per_page") {
		return
	}

	targetID := userID
	if v, present, ok := a.intQuery(c, "user_id", 1, math.MaxInt64); !ok {
		return
	} else if present {
		targetID = v
	}

	page, perPage, ok := a.parsePageParams(c)
	if !ok {
		return
	}

	a.writeFollowPage(c, targetID, following, page, perPage)
}

// --- GET /api/follow/:id/mutual (V30928) / status (V30954) ---

// Mutual handles GET /api/follow/:id/mutual: the viewer's mutual flag toward
// target (false — not an error — for a self/non-positive/missing relation,
// mirroring UserPublicService::canCheckRelation). Any query key → 422.
func (a *Api) Mutual(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	targetID, ok := a.parseRelationID(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c) {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	mutual, err := a.svc.Mutual(c.Request.Context(), userID, targetID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"mutual": mutual})
}

// Status handles GET /api/follow/:id/status: the viewer's relationship with
// target (following/mutual) plus the viewer's own real-time counts. Any query
// key → 422.
func (a *Api) Status(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	targetID, ok := a.parseRelationID(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c) {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	rel, err := a.svc.Status(c.Request.Context(), userID, targetID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{
		"following":       rel.Following,
		"mutual":          rel.Mutual,
		"following_count": rel.FollowingCount,
		"fans_count":      rel.FansCount,
	})
}

// --- GET /api/users/:id/following (V30835) / followers (V30863) ---

// UserFollowing handles the public GET /api/users/:id/following (v11
// UserPublic::following): no auth, the target is the route id (gt:0), and only
// page/per_page are accepted.
func (a *Api) UserFollowing(c *gin.Context) {
	a.userFollowList(c, true)
}

// UserFollowers handles the public GET /api/users/:id/followers.
func (a *Api) UserFollowers(c *gin.Context) {
	a.userFollowList(c, false)
}

// userFollowList is the shared implementation of the two public list endpoints.
func (a *Api) userFollowList(c *gin.Context, following bool) {
	targetID, ok := a.parseRelationID(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "page", "per_page") {
		return
	}
	page, perPage, ok := a.parsePageParams(c)
	if !ok {
		return
	}
	a.writeFollowPage(c, targetID, following, page, perPage)
}

// writeFollowPage runs the list query and emits the v11 paginated envelope.
func (a *Api) writeFollowPage(c *gin.Context, targetID int64, following bool, page, perPage int) {
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	var result *svcfollow.FollowPage
	var err error
	if following {
		result, err = a.svc.Following(c.Request.Context(), targetID, page, perPage)
	} else {
		result, err = a.svc.Followers(c.Request.Context(), targetID, page, perPage)
	}
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]followItemView, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, followItemViewFrom(it))
	}
	totalPages := 0
	if result.PerPage > 0 {
		totalPages = (result.Total + result.PerPage - 1) / result.PerPage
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

// parseTargetID parses the {id} path segment for follow/unfollow. v11 routes
// `:id` as `\d+` (route.php:333-334), so a non-digit segment is a 404 route
// miss; the parsed value is handed to the service unchanged, which maps a
// self-relation to 422 and a missing target (including id=0) to 404.
func (a *Api) parseTargetID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if !allDigits(raw) {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	return id, true
}

// parseRelationID parses the {id} path segment for mutual/status and the public
// users lists. It mirrors v11 `validateRelationInput`/`validateInput`: the
// route is `\d+` (a non-digit → 404 route miss), then `integer|gt:0` (id=0 →
// 422 validation_failed).
func (a *Api) parseRelationID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if !allDigits(raw) {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	if id <= 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, false
	}
	return id, true
}

// parsePageParams reads the optional page/per_page query params and applies the
// v11 defaults (page=1, per_page=20) when absent. A present value outside the
// v11 bounds (page 1..1e9, per_page 1..100) is 422.
func (a *Api) parsePageParams(c *gin.Context) (page, perPage int, ok bool) {
	page = defaultPage
	if v, present, ok := a.intQuery(c, "page", 1, pageMax); !ok {
		return 0, 0, false
	} else if present {
		page = int(v)
	}
	perPage = defaultPerPage
	if v, present, ok := a.intQuery(c, "per_page", 1, perPageMax); !ok {
		return 0, 0, false
	} else if present {
		perPage = int(v)
	}
	return page, perPage, true
}

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// assertNoUnknownKeys / array_diff_key). It returns false after writing the
// 422 response.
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

// allDigits reports whether s is non-empty and every byte is an ASCII digit
// (v11 ctype_digit, the `\d+` route pattern).
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// writeServiceError maps the follow service sentinel errors to v11 machine
// codes and HTTP statuses. The underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := svcfollow.Code(err); code != "" {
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
	case "not_found":
		return http.StatusNotFound
	case "forbidden":
		return http.StatusForbidden
	case "too_many_requests":
		return http.StatusTooManyRequests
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
	case "forbidden":
		return "没有权限执行此操作"
	case "not_found":
		return "请求的资源不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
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

// writeNoContent emits a 204 No Content response (no body, per v11
// ApiResponse::noContent) with the X-Trace-Id response header.
func (a *Api) writeNoContent(c *gin.Context) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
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
