// Package inbox is the HTTP adapter for the D12 前台会员通知 slice
// (v11 app/api/controller/Notification.php:30-63,
// reference/raw/routes.tsv 784-787). It maps the already-implemented inbox and
// readstate services to the /api/notifications route family:
//
//	GET  /api/notifications             List        — inbox.List (merged targeted ∪ broadcast timeline)
//	GET  /api/notifications/unread-count UnreadCount — readstate.UnreadCount
//	POST /api/notifications/:id/read    MarkRead    — readstate.MarkRead (404 not_found, idempotent)
//	POST /api/notifications/read-all    MarkAllRead — readstate.MarkAllRead
//
// The adapter owns only the controller-level duties the service slices
// deliberately left out (see service/notify/inbox and service/notify/readstate
// package docs): the member identity (bearerAuth 401), the
// config.notify.enabled gate (403 notify_disabled), the notify_mark_read /
// notify_read_all fixed-window rate limits (429 too_many_requests), the query
// shape validation (422 validation_failed for a key outside
// page/per_page/unread/type, a bad page, a bad per_page or a bad unread) and
// the service error mapping (readstate not_found → 404). The merged timeline
// (inbox.List) already pushes the ?unread=1 filter down to the Store — the
// adapter never post-filters a created_at window, so genuinely-unread
// broadcasts outside the window still surface.
//
// Mapping note: the unread-count Valkey cache and its precise mark-read
// invalidation live in inbox.Service (UnreadCount/MarkRead/MarkAllRead wrap
// readstate + cache). Per this slice's contract the adapter maps
// UnreadCount/MarkRead/MarkAllRead straight to readstate (uncached), so the
// Valkey cache is an integrator concern, not this adapter's.
//
// Every endpoint is bearerAuth (v11 route-level UserAuth middleware). The
// identity is resolved through the injected UserResolver before anything else,
// so a guest is rejected 401 without touching the store or config.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the
// ?type= alias resolution against NotifyTypeRegistry::LIST_ALIASES and the
// unregistered-type 422 (the Go message registry only ports the write-side
// types; the list-side alias table is not yet in Go, so the raw type string is
// matched verbatim, mirroring v11's legacy-type fallback), the Valkey unread
// cache and its mark-read invalidation, the production GORM/Valkey/social
// rate-limiter adapters, and the route + UserAuth middleware mounting.
package inbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	inboxsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/inbox"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
	"github.com/gin-gonic/gin"
)

// Query validation bounds mirror v11 NotifyListValidate + Pagination::PAGE_MAX.
const (
	pageMax    = 1000000000 // v11 Pagination::PAGE_MAX (page upper bound)
	perPageMax = 100        // v11 NotifyListValidate per_page between 1,100
)

// Rate-limit domains (v11 NotifyService::markRead/markAllRead). Both domains
// share the same config.notify.mark_read_rate_max / mark_read_rate_window
// thresholds and the per-member identity `user:<uid>`; their quotas are
// independent (v11 ConfigService.php:1506-1510).
const (
	domainMarkRead = "notify_mark_read"
	domainReadAll  = "notify_read_all"
)

// Config carries the config.notify values this adapter reads per request
// (v11 ConfigService scope 'notify':1513-1522). The integrator's config source
// applies the documented defaults; the adapter additionally guards PageSize.
type Config struct {
	// Enabled is config.notify.enabled: when false every member-facing endpoint
	// is rejected 403 notify_disabled (admin send/manage is unaffected).
	Enabled bool
	// PageSize is config.notify.pagesize (default 20, cap 100): the per_page
	// default when the query omits it.
	PageSize int
	// MarkReadRateMax / MarkReadRateWindow are config.notify.mark_read_rate_max
	// / mark_read_rate_window (default 30 / 60). Both the notify_mark_read and
	// notify_read_all domains use these thresholds; <=0 on either disables the
	// limit (v11 SocialRateLimiter::assert semantics).
	MarkReadRateMax    int
	MarkReadRateWindow int
}

// ConfigSource reads the config.notify scope. The adapter consults it on every
// request (v11 reads the scope fresh per call, never caching on a singleton).
// An error here is an infrastructure failure and maps to 500 internal_error
// (fail closed), never to notify_disabled.
type ConfigSource interface {
	Notify(ctx context.Context) (Config, error)
}

// RateLimiter is the fixed-window rate limit the mark-read and read-all paths
// depend on (v11 SocialRateLimiter::assert, a D11 concern). Assert increments
// the (domain, identity) counter and returns a non-nil error over the limit;
// the adapter maps any such error to 429 too_many_requests (v11 fail-closed: a
// backing-store failure is also too_many_requests). max <= 0 or windowSeconds
// <= 0 disables the limit.
type RateLimiter interface {
	Assert(ctx context.Context, domain, identity string, max, windowSeconds int) error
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

// Api is the HTTP adapter for the /api/notifications route family. It holds
// the config source (enabled gate + rate thresholds), the rate limiter (429
// windows), the timeline service (inbox.List) and the read-state service
// (readstate.MarkRead/MarkAllRead/UnreadCount), both built over the single
// injected Store, plus the identity resolver.
type Api struct {
	cfg     ConfigSource
	limiter RateLimiter
	list    *inboxsvc.Service
	reads   *readstate.Service
	users   UserResolver
}

// NewApi builds the adapter. cfg may be nil to fail every request closed
// (500); limiter may be nil to disable rate limiting; store may be nil to fail
// the data endpoints closed (500); users may be nil to deny every request
// (401). A nil store leaves list/reads nil and their endpoints 500 rather than
// silently succeeding.
func NewApi(cfg ConfigSource, limiter RateLimiter, store inboxsvc.Store, users UserResolver) *Api {
	a := &Api{cfg: cfg, limiter: limiter, users: users}
	if store != nil {
		// The inbox timeline service is used for List only (which never touches
		// the cache), so a nil cache is safe here; the read-state operations are
		// served by the uncached readstate.Service below.
		a.list = inboxsvc.New(store, nil, inboxsvc.Config{})
		a.reads = readstate.New(store)
	}
	return a
}

// InitRouter mounts the /api/notifications route family
// (reference/raw/routes.tsv 784-787) onto the given router group. The caller
// owns the group prefix (/api) and the upstream UserAuth middleware; this
// adapter performs the identity resolution through its UserResolver, never by
// parsing the Authorization header itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("notifications", api.List)
	group.GET("notifications/unread-count", api.UnreadCount)
	group.POST("notifications/:id/read", api.MarkRead)
	group.POST("notifications/read-all", api.MarkAllRead)
}

// itemView is the member-facing wire shape of one timeline row (v11
// NotifyService::formatItem: id/type/title/content/link/is_read/is_broadcast/
// created_at).
type itemView struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	Link        string `json:"link"`
	IsRead      bool   `json:"is_read"`
	IsBroadcast bool   `json:"is_broadcast"`
	CreatedAt   string `json:"created_at"`
}

func toItemView(it inboxsvc.Item) itemView {
	return itemView{
		ID:          it.ID,
		Type:        it.Type,
		Title:       it.Title,
		Content:     it.Content,
		Link:        it.Link,
		IsRead:      it.IsRead,
		IsBroadcast: it.IsBroadcast,
		CreatedAt:   it.CreatedAt,
	}
}

// List handles GET /api/notifications: the merged targeted ∪ broadcast
// timeline, paginated (created_at DESC, id DESC), with {items, pagination:
// {page, per_page, total, total_pages}} (v11 ApiResponse::paginated). Query
// validation precedes the enabled gate (v11 controller order: shape 422 before
// notify_disabled 403).
func (a *Api) List(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	page, perPage, unreadOnly, typeFilter, ok := a.listQuery(c)
	if !ok {
		return
	}
	cfg, ok := a.notifyConfig(c)
	if !ok {
		return
	}
	if perPage == 0 {
		perPage = cfg.PageSize
		if perPage <= 0 {
			perPage = inboxsvc.DefaultPageSize
		}
		if perPage > inboxsvc.MaxPageSize {
			perPage = inboxsvc.MaxPageSize
		}
	}
	if a.list == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	res, err := a.list.List(c.Request.Context(), userID, inboxsvc.ListQuery{
		Page:       page,
		PerPage:    perPage,
		UnreadOnly: unreadOnly,
		Type:       typeFilter,
	})
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	items := make([]itemView, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toItemView(it))
	}
	totalPages := int64(0)
	if res.PerPage > 0 {
		totalPages = (int64(res.Total) + int64(res.PerPage) - 1) / int64(res.PerPage)
	}
	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        res.Page,
			"per_page":    res.PerPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
	})
}

// UnreadCount handles GET /api/notifications/unread-count: the member's unread
// total in {unread: count} (v11 ApiResponse::ok(['unread' => $count])).
func (a *Api) UnreadCount(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if _, ok := a.notifyConfig(c); !ok {
		return
	}
	if a.reads == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	n, err := a.reads.UnreadCount(c.Request.Context(), userID)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeOK(c, gin.H{"unread": n})
}

// MarkRead handles POST /api/notifications/:id/read: mark one notification
// (targeted or broadcast, shared notify.id namespace) read and return 204
// (v11 ApiResponse::noContent). The order mirrors v11 markRead(): enabled gate
// (403) → rate limit (429) → ownership/404 → write. A broadcast id is recorded
// as an idempotent notify_read upsert; a targeted id sets is_read=1. An id that
// does not exist or is neither the member's own targeted row nor a broadcast is
// 404 not_found.
func (a *Api) MarkRead(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	cfg, ok := a.notifyConfig(c)
	if !ok {
		return
	}
	if !a.allow(c, domainMarkRead, userID, cfg) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if a.reads == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := a.reads.MarkRead(c.Request.Context(), userID, id); err != nil {
		a.writeReadError(c, err)
		return
	}
	a.writeNoContent(c)
}

// MarkAllRead handles POST /api/notifications/read-all: mark every unread
// notification read and return 204 (v11 ApiResponse::noContent). Repeated calls
// are idempotent under the notify_read composite primary key. The order mirrors
// v11 markAllRead(): enabled gate (403) → rate limit (429) → write.
func (a *Api) MarkAllRead(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	cfg, ok := a.notifyConfig(c)
	if !ok {
		return
	}
	if !a.allow(c, domainReadAll, userID, cfg) {
		return
	}
	if a.reads == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := a.reads.MarkAllRead(c.Request.Context(), userID); err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeNoContent(c)
}

// resolveUser resolves the member identity and enforces bearerAuth. It returns
// false after writing the 401 response for a guest (absent/invalid/expired
// token or a pending/banned member) or a nil resolver (default deny).
func (a *Api) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok || userID == 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	return userID, true
}

// notifyConfig reads the config.notify scope and applies the enabled gate.
// It returns false after writing the 403 notify_disabled (disabled) or 500
// internal_error (nil source or read failure) response.
func (a *Api) notifyConfig(c *gin.Context) (Config, bool) {
	if a.cfg == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return Config{}, false
	}
	cfg, err := a.cfg.Notify(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return Config{}, false
	}
	if !cfg.Enabled {
		a.writeError(c, http.StatusForbidden, "notify_disabled")
		return Config{}, false
	}
	return cfg, true
}

// allow runs the fixed-window rate limit for the given domain and returns false
// after writing the 429 too_many_requests response when the limit is exceeded.
// A nil limiter disables rate limiting (the integrator wires the shared social
// rate limiter; without it the endpoint is unthrottled — see package doc).
func (a *Api) allow(c *gin.Context, domain string, userID int64, cfg Config) bool {
	if a.limiter == nil {
		return true
	}
	if err := a.limiter.Assert(c.Request.Context(), domain, userIdentity(userID), cfg.MarkReadRateMax, cfg.MarkReadRateWindow); err != nil {
		a.writeError(c, http.StatusTooManyRequests, "too_many_requests")
		return false
	}
	return true
}

// listQuery parses and validates the whitelisted query keys (v11
// NotifyListValidate + the array_diff_key unknown-key rejection): only
// page/per_page/unread/type are allowed; page in [1, pageMax]; per_page in
// [1,100]; unread in {0,1}; type is a raw string (empty after trim = no
// filter). perPage=0 means "omitted" — the List handler resolves the
// config.notify.pagesize default. ok is false after writing the 422 response.
func (a *Api) listQuery(c *gin.Context) (page, perPage int, unreadOnly bool, typeFilter string, ok bool) {
	values := c.Request.URL.Query()
	allowed := map[string]bool{"page": true, "per_page": true, "unread": true, "type": true}
	for k := range values {
		if !allowed[k] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false, "", false
		}
	}

	page = 1
	if v := values.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false, "", false
		}
		page = n
	}

	perPage = 0 // omitted marker; resolved to config.notify.pagesize by List
	if v := values.Get("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false, "", false
		}
		perPage = n
	}

	unreadOnly = false
	if v := values.Get("unread"); v != "" {
		if v != "0" && v != "1" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false, "", false
		}
		unreadOnly = v == "1"
	}

	if v := values.Get("type"); v != "" {
		typeFilter = strings.TrimSpace(v)
	}

	return page, perPage, unreadOnly, typeFilter, true
}

// pathID parses the :id path parameter (strict positive integer). A non-numeric
// or non-positive id does not address any notification and maps to 404
// not_found, matching v11's typed int route parameter and the markRead 404
// semantics.
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	return n, true
}

// writeReadError maps the readstate sentinel errors to v11 machine codes and
// HTTP statuses (404 not_found / 500 internal_error). The underlying error text
// is never echoed.
func (a *Api) writeReadError(c *gin.Context, err error) {
	if readstate.Code(err) == readstate.CodeNotFound {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// userIdentity builds the per-member rate-limit identity `user:<id>`.
func userIdentity(userID int64) string {
	return "user:" + strconv.FormatInt(userID, 10)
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
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "notify_disabled":
		return "站长已关闭通知功能"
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
