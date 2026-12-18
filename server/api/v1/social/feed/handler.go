// Package feed is the HTTP adapter for the D11 frontend dynamic-feed endpoints
// (v11 app/api/controller/Feed.php, reference/raw/routes.tsv 769–770):
//
//	GET /api/feed/me         MyTimeline        (V32003)
//	GET /api/feed/following  FollowingTimeline (V32034)
//
// The cursor pagination, the id<cursor newest-limit fetch and the read-time
// visibility re-check (a taken-down/blocked source disappears from every page,
// including a cursor position the client has already fetched) all live in the
// already-implemented service slice server/service/social/feed (FeedService.
// MyTimeline/FollowingTimeline and DynamicService.IsVisible). This adapter only
// performs the v11 controller-level duties:
//
//   - resolve the authenticated member identity (bearerAuth, 401 for a guest —
//     the v11 route-level UserAuth middleware, mirroring the same ordering so a
//     guest is rejected without touching the store);
//   - shape-validate the query: only cursor/limit are accepted (v11
//     array_diff_key), cursor is integer|gt:0 and limit is integer|between:1,100
//     (v11 FeedListValidate) — an illegal value maps to validation_failed 422;
//   - map the service's sentinel errors (validation_failed → 422, unknown →
//     internal_error → 500) and emit the v11 ApiResponse envelope.
//
// The wire item is v11 FeedService::format exactly (id, user_id, type, mid,
// rid, pid, text, created_at — the service Row's `extra` column is never
// exposed). The issue #1245 decoration (AdminUserDisplay::attach adding
// user_name/user_portrait from the 08-member user table) is out of this
// slice's scope: the feed service Item does not carry those columns and the
// decoration needs a member user-table read the integrator wires separately
// (recorded as an unwired item, component ≠ whole site).
//
// Out of scope here (recorded, not wired): the public GET /api/users/{id}/feed
// user-profile feed (V30891, app/api/controller/UserPublic.php:51 — a separate
// endpoint, not part of /api/feed/*), the admin GET/DELETE /admin/feed
// endpoints (V32067/V32122, social.read/social.delete casbin points), and the
// dynamics fanout enqueue (16-jobs / socialws gate).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitFeedRouter exposes the route group for
// mounting and tests. The caller owns the /api group prefix and must attach the
// member-auth middleware upstream; the adapter still re-checks identity through
// the injected UserResolver, so a guest is 401 regardless of upstream wiring.
package feed

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	svcfeed "github.com/flipped-aurora/gin-vue-admin/server/service/social/feed"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:379-380).
const (
	// MePath is the current user's own timeline endpoint.
	MePath = "/api/feed/me"
	// FollowingPath is the timeline of the accounts the current user follows.
	FollowingPath = "/api/feed/following"
)

// Query shape bounds mirroring v11 FeedListValidate.
const (
	// minCursor/maxLimit mirror cursor.integer|gt:0 and limit.between:1,100.
	minCursor = 1
	maxLimit  = svcfeed.MaxLimit // 100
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

// Api is the HTTP adapter for the two feed endpoints. It holds the feed
// service and the identity resolver; a nil resolver denies every request (401)
// and a nil service fails closed (500) instead of silently succeeding.
type Api struct {
	svc   *svcfeed.FeedService
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401);
// svc may be nil to fail-closed (500).
func NewApi(svc *svcfeed.FeedService, users UserResolver) *Api {
	return &Api{svc: svc, users: users}
}

// InitFeedRouter mounts the two endpoints onto the given router group. The
// caller owns the /api group prefix; the `feed` subgroup is bearerAuth (the
// caller must attach the member-auth middleware upstream — this adapter still
// resolves identity through UserResolver).
func InitFeedRouter(group *gin.RouterGroup, api *Api) {
	feed := group.Group("feed")
	feed.GET("me", api.Me)
	feed.GET("following", api.Following)
}

// --- wire views ---

// feedItemView is the wire shape of one timeline item, mirroring v11
// FeedService::format exactly (extra is never exposed).
type feedItemView struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Type      string `json:"type"`
	MID       int64  `json:"mid"`
	RID       int64  `json:"rid"`
	PID       int64  `json:"pid"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

func feedItemViewFrom(it svcfeed.Item) feedItemView {
	return feedItemView{
		ID:        it.ID,
		UserID:    it.UserID,
		Type:      string(it.Type),
		MID:       it.MID,
		RID:       it.RID,
		PID:       it.PID,
		Text:      it.Text,
		CreatedAt: it.CreatedAt,
	}
}

// --- GET /api/feed/me (V32003) ---

// Me handles GET /api/feed/me: the current member's own dynamics, cursor
// paginated. A guest is 401, an illegal cursor/limit or an unknown query key is
// 422, and the service's visibility re-check hides taken-down/blocked sources.
func (a *Api) Me(c *gin.Context) {
	a.timeline(c, true)
}

// --- GET /api/feed/following (V32034) ---

// Following handles GET /api/feed/following: the dynamics of the accounts the
// current member currently follows, cursor paginated. The candidate set is the
// real-time user_follow.status=1 rows, so unfollowing removes a user's history
// from this timeline immediately (no cleanup write).
func (a *Api) Following(c *gin.Context) {
	a.timeline(c, false)
}

// timeline is the shared implementation of the two endpoints.
func (a *Api) timeline(c *gin.Context, mine bool) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	cursor, limit, ok := a.parseQuery(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	var (
		page *svcfeed.Page
		err  error
	)
	if mine {
		page, err = a.svc.MyTimeline(c.Request.Context(), userID, cursor, limit)
	} else {
		page, err = a.svc.FollowingTimeline(c.Request.Context(), userID, cursor, limit)
	}
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writePage(c, page)
}

// writePage emits the v11 success envelope for a feed page:
//
//	{"status":"ok","data":{"items":[…],"next_cursor":<int|null>},"trace_id":"…"}
//
// next_cursor is the page's raw last row id (nil → JSON null = end of stream).
// items is always a JSON array (never null), even for an empty page.
func (a *Api) writePage(c *gin.Context, page *svcfeed.Page) {
	items := make([]feedItemView, 0, len(page.Items))
	for _, it := range page.Items {
		items = append(items, feedItemViewFrom(it))
	}
	a.writeOK(c, gin.H{
		"items":       items,
		"next_cursor": page.NextCursor,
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

// parseQuery parses and validates the cursor/limit query parameters, mirroring
// v11 FeedListValidate (cursor integer|gt:0, limit integer|between:1,100) plus
// the array_diff_key whitelist (only cursor/limit are accepted). It returns
// (nil, nil) with a 422 already written when the shape is invalid.
func (a *Api) parseQuery(c *gin.Context) (cursor *int64, limit *int, ok bool) {
	if !a.rejectUnknownQueryKeys(c, "cursor", "limit") {
		return nil, nil, false
	}
	if v, present, ok := a.cursorQuery(c); !ok {
		return nil, nil, false
	} else if present {
		cursor = &v
	}
	if v, present, ok := a.limitQuery(c); !ok {
		return nil, nil, false
	} else if present {
		limit = &v
	}
	return cursor, limit, true
}

// cursorQuery reads the optional cursor query param (v11 cursor.integer|gt:0).
// An absent key yields present=false; a non-integer or non-positive value writes
// 422 and returns ok=false.
func (a *Api) cursorQuery(c *gin.Context) (value int64, present, ok bool) {
	v, present := c.GetQuery("cursor")
	if !present {
		return 0, false, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < minCursor {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, true, false
	}
	return n, true, true
}

// limitQuery reads the optional limit query param (v11 limit.integer|between:1,100).
// An absent key yields present=false; a non-integer or out-of-range value writes
// 422 and returns ok=false. The service re-checks the same range as a second
// line of defense (normalizeLimit → ErrValidationFailed).
func (a *Api) limitQuery(c *gin.Context) (value int, present, ok bool) {
	v, present := c.GetQuery("limit")
	if !present {
		return 0, false, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxLimit {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, true, false
	}
	return n, true, true
}

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// array_diff_key). It returns false after writing the 422 response.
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

// writeServiceError maps the feed service sentinel errors to v11 machine codes
// and HTTP statuses. The underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := svcfeed.Code(err); code != "" {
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
