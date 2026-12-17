// Package comment is the HTTP adapter for the D11 public comment endpoints:
//
//	GET  /api/comments  — paginated public list (status=1 top-level + 楼中楼 replies)
//	POST /api/comments  — submit a comment or a reply
//
// It maps the already-implemented server/service/social/comment slice (the
// parent/child hierarchy and the two-state audit status) to HTTP. The adapter
// only performs the v11 controller-level and comment-service wrap duties that
// the service package deliberately left out
// (app/api/controller/Comment.php, app/common/service/social/CommentService.php):
//
//   - parse/validate the query (GET) and JSON body (POST) shapes, including the
//     extra-key whitelist (v11 array_diff_key -> validation_failed);
//   - resolve the `comment` config scope per request (status/login/audit/
//     pagesize/timespan) and map status=false to comment_disabled (403);
//   - resolve the authenticated member from the `Authorization: Bearer` token
//     (nil = guest) and enforce the `comment.login` guest gate
//     (unauthenticated 401);
//   - default the guest nickname to 「游客」 when absent and validate it
//     (length and format characters, validation_failed 422);
//   - enforce the per-IP comment-post cooldown (timespan) via the shared social
//     rate limiter (too_many_requests 429 + Retry-After, fail-closed);
//   - run the word filter over content and the guest name
//     (word_filter_rejected 422);
//   - hand the rest to service.List/Create, which owns the mid whitelist, the
//     parent rule (pid>0 must reference a status=1 top-level comment of the same
//     mid/rid, else comment_parent_invalid 422) and the initial audit status
//     (audit=true -> status=0, else status=1).
//
// Known ordering difference (declared, non-blocking): v11 CommentService::create
// checks the parent rule *before* the word filter, so a reply that both points
// at an invalid parent and contains a blocked word fails as
// comment_parent_invalid; here the parent rule lives inside service.Create, so
// the word filter (an adapter concern) runs first and the same request fails as
// word_filter_rejected. The service package owns the parent rule as its single
// source of truth (repository FindParent is not exposed through Service), and
// reordering would require editing server/service/social/comment, outside this
// slice's write scope. The parent rule itself is unchanged and covered by
// service tests plus the handler parent_pending_422 case.
//
// The vote/report endpoints (POST /api/comments/{id}/vote|report) are NOT part
// of this slice — they are the separate T52 task.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests. The caller owns the /api group prefix and must add no
// authentication middleware — both endpoints are public (v11 Comment.php
// carries no UserAuth middleware; the login gate is enforced inside this
// adapter). The concrete config-scope read, member-token resolution, word
// filter and rate limiter are injected here as small interfaces so the slice is
// testable with httptest + synthetic implementations and the production
// adapters can be wired by the integrator without touching this package.
package comment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	svccomment "github.com/flipped-aurora/gin-vue-admin/server/service/social/comment"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:319-320).
const (
	// ListPath is the public comment list endpoint.
	ListPath = "/api/comments"
	// CreatePath is the public comment submit endpoint.
	CreatePath = "/api/comments"
	// GuestDefaultName is the default guest nickname (v11 lang social.visitor).
	GuestDefaultName = "游客"
)

// Machine codes returned by this adapter, mirroring v11 ErrorCode strings.
const (
	codeCommentDisabled       = "comment_disabled"
	codeUnauthenticated       = "unauthenticated"
	codeValidationFailed      = "validation_failed"
	codeWordFilterRejected    = "word_filter_rejected"
	codeTooManyRequests       = "too_many_requests"
	codeCommentParentInvalid  = "comment_parent_invalid"
	codeDependencyUnavailable = "dependency_unavailable"
	codeInternalError         = "internal_error"
)

// Shape limits mirror v11 CommentListValidate / CommentCreateValidate.
const (
	// maxContentRunes is content.max (1000).
	maxContentRunes = 1000
	// maxNameRunes is name.max (60).
	maxNameRunes = 60
	// pageMax is Pagination::PAGE_MAX.
	pageMax = 1_000_000_000
	// perPageMax is per_page.between upper bound (100).
	perPageMax = 100
)

// rateLimitDomain mirrors v11 CommentService::create's rate-limit domain
// ("comment_post", 1 per timespan seconds per IP bucket).
const rateLimitDomain = "comment_post"

// listAllowedKeys / createAllowedKeys mirror v11's array_diff_key whitelists
// (app/api/controller/Comment.php). captcha_id/captcha_code are intentionally
// not in the create whitelist: the captcha gate is out of this slice's scope
// and no captcha service is wired, so a captcha-shaped body is rejected as
// validation_failed rather than silently accepted.
var (
	listAllowedKeys = map[string]struct{}{
		"mid": {}, "rid": {}, "page": {}, "per_page": {},
	}
	createAllowedKeys = map[string]struct{}{
		"mid": {}, "rid": {}, "pid": {}, "content": {}, "name": {},
	}
)

// Config is the `comment` config scope the adapter needs (v11
// ConfigService::get('comment')). The production reader is wired by the
// integrator.
type Config struct {
	// Enabled mirrors config.comment.status: false -> comment_disabled (403).
	Enabled bool
	// Login mirrors config.comment.login: true -> guests are rejected
	// unauthenticated (401).
	Login bool
	// Audit mirrors config.comment.audit: true -> new comments stored
	// status=0 (待审), false -> status=1 (直接通过).
	Audit bool
	// PageSize mirrors config.comment.pagesize: default per_page when absent.
	PageSize int
	// Timespan mirrors config.comment.timespan: per-IP comment-post cooldown
	// in seconds; <=0 means no limit.
	Timespan int
}

// ConfigProvider resolves the `comment` config scope per request. A non-nil
// error is a dependency failure mapped to 503 dependency_unavailable.
type ConfigProvider interface {
	Config(ctx context.Context) (Config, error)
}

// User is the authenticated member view the create path needs: the id stored
// on the row (0 for guests) and the display name stored as the comment name
// (nick_name falling back to login name, v11 memberName).
type User struct {
	ID   int64
	Name string
}

// UserResolver resolves the authenticated member from the Bearer token
// (v11 UserAuthService::findUserByToken). nil means guest (absent, invalid or
// expired token, or a pending/banned account); only a store failure returns a
// non-nil error (mapped to 503 dependency_unavailable).
type UserResolver interface {
	Resolve(ctx context.Context, token string) (*User, error)
}

// WordFilter mirrors v11 WordFilterService for the create path. A non-nil
// error is a dependency failure (503); a false allowed flag is a rejection
// (word_filter_rejected 422). The filtered text (the possibly rewritten
// output) is what gets stored.
type WordFilter interface {
	Filter(ctx context.Context, text string) (allowed bool, filtered string, err error)
	FilterGuestName(ctx context.Context, name string) (allowed bool, filtered string, err error)
}

// RateLimiter is the shared social rate limiter (v11 SocialRateLimiter::assert).
// A non-nil error means the identity exceeded the window or Valkey was
// unavailable (fail-closed), both mapped to too_many_requests (429). The
// concrete *ratelimit.SocialRateLimiter satisfies this interface directly.
type RateLimiter interface {
	Assert(domain, identity string, max, windowSec int) error
}

// Api is the HTTP adapter for the two public comment endpoints. It holds the
// prebuilt *svccomment.Service plus the per-request dependencies; a missing
// dependency fails closed (503) instead of guessing.
type Api struct {
	svc     *svccomment.Service
	config  ConfigProvider
	users   UserResolver
	words   WordFilter
	limiter RateLimiter
}

// NewApi builds the adapter. svc and config are required; users, words and
// limiter are used by the create path only. A nil dependency is fail-closed at
// request time (503 dependency_unavailable), never a placeholder success.
func NewApi(svc *svccomment.Service, config ConfigProvider, users UserResolver, words WordFilter, limiter RateLimiter) *Api {
	return &Api{svc: svc, config: config, users: users, words: words, limiter: limiter}
}

// InitRouter mounts both endpoints onto the given router group. The caller
// owns the /api group prefix and must add no authentication middleware upstream
// (公开组).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("comments", api.List)
	group.POST("comments", api.Create)
}

// List handles GET /api/comments: shape-validate the query (before any config
// access, mirroring the controller validate), resolve the comment scope,
// enforce comment_disabled, then delegate to service.List and render the
// paginated 楼中楼 envelope.
func (a *Api) List(c *gin.Context) {
	tid := traceID(c)

	q := c.Request.URL.Query()
	for k := range q {
		if _, ok := listAllowedKeys[k]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
	}

	mid, ok := parseMid(q.Get("mid"))
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	rid, ok := parseRid(q.Get("rid"))
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	page, ok := parsePage(q.Get("page"))
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	perPage, ok := parsePerPage(q.Get("per_page"), 0) // 0 sentinel: defer to config
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}

	cfg, ok := a.loadConfig(c, tid)
	if !ok {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}
	if !cfg.Enabled {
		a.writeError(c, http.StatusForbidden, codeCommentDisabled, tid)
		return
	}
	if perPage == 0 {
		perPage = cfg.PageSize
		if perPage < 1 {
			perPage = 1
		}
	}

	if a.svc == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}

	pageResult, err := a.svc.List(c.Request.Context(), mid, rid, (page-1)*perPage, perPage)
	if err != nil {
		a.writeError(c, statusFor(mapServiceError(err)), mapServiceError(err), tid)
		return
	}

	items := make([]itemDTO, 0, len(pageResult.Items))
	for _, it := range pageResult.Items {
		items = append(items, toItemDTO(it, true))
	}
	totalPages := 0
	if perPage > 0 && pageResult.Total > 0 {
		totalPages = (pageResult.Total + perPage - 1) / perPage
	}

	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       pageResult.Total,
			"total_pages": totalPages,
		},
	}, tid)
}

// Create handles POST /api/comments: shape-validate the body (before any config
// access), then enforce, in v11 order: comment_disabled, the login gate, the
// guest-name default/validation, the per-IP cooldown, the word filter, and
// finally service.Create (mid whitelist, parent rule, audit status).
func (a *Api) Create(c *gin.Context) {
	tid := traceID(c)

	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		// Malformed/empty JSON body: v11 validate fails on the missing required
		// fields, so this is validation_failed, not a 400.
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	for k := range raw {
		if _, ok := createAllowedKeys[k]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
	}

	var body createBody
	if err := json.Unmarshal(bodyBytes, &body); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}

	mid, rid, pid, content, name, ok := body.validate()
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
		return
	}
	// Whether the `name` key was present in the raw JSON body (v11
	// array_key_exists('name', $data)): the guest-name default only applies when
	// the field was not submitted, never when it was submitted empty/whitespace.
	_, nameSubmitted := raw["name"]

	cfg, ok := a.loadConfig(c, tid)
	if !ok {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}
	if !cfg.Enabled {
		a.writeError(c, http.StatusForbidden, codeCommentDisabled, tid)
		return
	}

	// Resolve the optional member identity from the Bearer token (nil = guest).
	var user *User
	if token := bearerToken(c); token != "" {
		if a.users == nil {
			a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
			return
		}
		u, err := a.users.Resolve(c.Request.Context(), token)
		if err != nil {
			a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
			return
		}
		user = u
	}

	// comment.login guest gate (v11: checked before the guest name default).
	if user == nil && cfg.Login {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated, tid)
		return
	}

	// Guest nickname: v11 U6 defaults to 「游客」 only when the `name` field was
	// not submitted; a submitted name (including an empty or whitespace string)
	// is trimmed and used verbatim (PHP `array_key_exists('name', $data)` then
	// `trim((string)$data['name'])`). Never rewrite an explicitly empty guest
	// name to the default — that would change the stored data semantics.
	displayName := name
	if user == nil {
		if nameSubmitted {
			displayName = strings.Trim(name, phpTrimChars)
		} else {
			displayName = GuestDefaultName
		}
		if !validGuestName(displayName) {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
	} else {
		displayName = user.Name
	}

	// Per-IP comment-post cooldown (v11: identity is always the source IP
	// bucket, regardless of login state; max=1 per timespan window).
	if cfg.Timespan > 0 {
		if a.limiter == nil {
			a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
			return
		}
		if err := a.limiter.Assert(rateLimitDomain, "ip:"+rateLimitBucket(clientIP(c)), 1, cfg.Timespan); err != nil {
			if ra, ok := retryAfterFrom(err); ok && ra > 0 {
				c.Writer.Header().Set("Retry-After", strconv.Itoa(ra))
			}
			a.writeError(c, http.StatusTooManyRequests, codeTooManyRequests, tid)
			return
		}
	}

	// Word filter over content and (for guests) the display name.
	if a.words == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}
	allowed, filteredContent, err := a.words.Filter(c.Request.Context(), content)
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}
	if !allowed {
		a.writeError(c, http.StatusUnprocessableEntity, codeWordFilterRejected, tid)
		return
	}
	if user == nil {
		allowed, filteredName, err := a.words.FilterGuestName(c.Request.Context(), displayName)
		if err != nil {
			a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
			return
		}
		if !allowed {
			a.writeError(c, http.StatusUnprocessableEntity, codeWordFilterRejected, tid)
			return
		}
		displayName = filteredName
	}

	if a.svc == nil {
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable, tid)
		return
	}

	userID := int64(0)
	if user != nil {
		userID = user.ID
	}
	stored, err := a.svc.Create(c.Request.Context(), svccomment.CreateRequest{
		Mid:     mid,
		Rid:     rid,
		PID:     pid,
		UserID:  userID,
		Name:    displayName,
		Content: filteredContent,
		Audit:   cfg.Audit,
	})
	if err != nil {
		code := mapServiceError(err)
		a.writeError(c, statusFor(code), code, tid)
		return
	}

	a.writeOK(c, createDTO{
		ID:         stored.ID,
		Mid:        stored.Mid,
		Rid:        stored.Rid,
		PID:        stored.PID,
		UserID:     stored.UserID,
		UserName:   displayName,
		Content:    stored.Content,
		Status:     int8(stored.Status),
		Up:         stored.Up,
		Down:       stored.Down,
		ReplyCount: stored.ReplyCount,
		CreatedAt:  formatTime(stored.CreatedAt),
	}, tid)
}

// loadConfig resolves the comment scope, returning ok=false when the provider
// is missing or failed (the caller maps both to 503 dependency_unavailable).
func (a *Api) loadConfig(c *gin.Context, tid string) (Config, bool) {
	if a.config == nil {
		return Config{}, false
	}
	cfg, err := a.config.Config(c.Request.Context())
	if err != nil {
		return Config{}, false
	}
	return cfg, true
}

// createBody is the wire shape for POST /api/comments. Pointers distinguish
// "absent" from "zero value" for the required fields.
type createBody struct {
	Mid     *int8   `json:"mid"`
	Rid     *int32  `json:"rid"`
	PID     *int64  `json:"pid"`
	Content *string `json:"content"`
	Name    *string `json:"name"`
}

// validate shape-checks the body against v11 CommentCreateValidate (mid
// require+integer+whitelist, rid require+integer+gt:0, pid integer+egt:0,
// content require+max:1000, name max:60). It returns the parsed scalar values
// and ok=false on any violation.
func (b createBody) validate() (mid int8, rid int32, pid int64, content, name string, ok bool) {
	if b.Mid == nil || !svccomment.IsKnownMid(*b.Mid) {
		return
	}
	if b.Rid == nil || *b.Rid <= 0 {
		return
	}
	pid = 0
	if b.PID != nil {
		if *b.PID < 0 {
			return
		}
		pid = *b.PID
	}
	if b.Content == nil || *b.Content == "" || utf8.RuneCountInString(*b.Content) > maxContentRunes {
		return
	}
	content = *b.Content
	if b.Name != nil {
		if utf8.RuneCountInString(*b.Name) > maxNameRunes {
			return
		}
		name = *b.Name
	}
	return *b.Mid, *b.Rid, pid, content, name, true
}

// itemDTO is the public list item: the row display fields plus, for top-level
// items only, the reply_count and the in-thread replies. The member-enrichment
// fields v11 adds (user_portrait/group_id/is_vip/viewer_vote) are out of this
// slice's scope (08-member + vote domains) and intentionally absent here.
type itemDTO struct {
	ID         int64     `json:"id"`
	Mid        int8      `json:"mid"`
	Rid        int32     `json:"rid"`
	PID        int64     `json:"pid"`
	UserID     int64     `json:"user_id"`
	UserName   string    `json:"user_name"`
	Content    string    `json:"content"`
	Up         int32     `json:"up"`
	Down       int32     `json:"down"`
	ReplyCount int32     `json:"reply_count"`
	CreatedAt  string    `json:"created_at"`
	Replies    []itemDTO `json:"replies"`
}

// toItemDTO converts a service CommentItem to its public DTO. Top-level items
// carry reply_count and replies; reply items never do (v11 formatTopLevel).
func toItemDTO(item svccomment.CommentItem, top bool) itemDTO {
	d := itemDTO{
		ID:        item.ID,
		Mid:       item.Mid,
		Rid:       item.Rid,
		PID:       item.PID,
		UserID:    item.UserID,
		UserName:  item.Name,
		Content:   item.Content,
		Up:        item.Up,
		Down:      item.Down,
		CreatedAt: formatTime(item.CreatedAt),
	}
	if top {
		d.ReplyCount = item.ReplyCount
		d.Replies = make([]itemDTO, 0, len(item.Replies))
		for _, r := range item.Replies {
			d.Replies = append(d.Replies, toItemDTO(r, false))
		}
	}
	return d
}

// createDTO is the public create response (v11 CommentService::create return).
type createDTO struct {
	ID         int64  `json:"id"`
	Mid        int8   `json:"mid"`
	Rid        int32  `json:"rid"`
	PID        int64  `json:"pid"`
	UserID     int64  `json:"user_id"`
	UserName   string `json:"user_name"`
	Content    string `json:"content"`
	Status     int8   `json:"status"`
	Up         int32  `json:"up"`
	Down       int32  `json:"down"`
	ReplyCount int32  `json:"reply_count"`
	CreatedAt  string `json:"created_at"`
}

// formatTime renders a comment created-at as the v11 MySQL datetime string
// ("2006-01-02 15:04:05").
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

// parseMid parses a required mid in the v11 whitelist.
func parseMid(s string) (int8, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 8)
	if err != nil {
		return 0, false
	}
	m := int8(n)
	if !svccomment.IsKnownMid(m) {
		return 0, false
	}
	return m, true
}

// parseRid parses a required rid > 0.
func parseRid(s string) (int32, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil || n <= 0 {
		return 0, false
	}
	return int32(n), true
}

// parsePage parses the optional 1-based page (default 1, upper bound pageMax).
func parsePage(s string) (int, bool) {
	if s == "" {
		return 1, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > pageMax {
		return 0, false
	}
	return n, true
}

// parsePerPage parses the optional per_page (1..100). def is returned when the
// parameter is absent; a 0 def means "caller defers to config".
func parsePerPage(s string, def int) (int, bool) {
	if s == "" {
		return def, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > perPageMax {
		return 0, false
	}
	return n, true
}

// validGuestName reports whether a guest display name passes the v11 length and
// format-character rules (CommentService::create: mb_strlen<=60 and
// FormatCharGuard::hasDisallowedChar).
func validGuestName(name string) bool {
	if utf8.RuneCountInString(name) > maxNameRunes {
		return false
	}
	for _, r := range name {
		if hasDisallowedChar(r) {
			return false
		}
	}
	return true
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar: ASCII
// control chars (incl. NUL/tab/newline/CR) and DEL, U+2028/U+2029, and the
// Unicode Cf (Format) category except the three explicitly allowed code points
// (ZWNJ U+200C, ZWJ U+200D, SHY U+00AD).
func hasDisallowedChar(r rune) bool {
	if r < 0x20 || r == 0x7F {
		return true
	}
	if r == 0x2028 || r == 0x2029 {
		return true
	}
	if unicode.Is(unicode.Cf, r) && r != 0x200C && r != 0x200D && r != 0x00AD {
		return true
	}
	return false
}

// clientIP returns the connection-level remote address (c.RemoteIP, the
// REMOTE_ADDR host portion), never a forwarded header. v11 ClientIp::resolve
// defaults to trusting no reverse proxy (it only consults X-Forwarded-For when
// REMOTE_ADDR matches a trusted-proxy list); trusting a caller-supplied
// X-Forwarded-For/X-Real-IP here would let an anonymous caller rotate the
// header and bypass the per-IP comment-post cooldown. This matches the
// existing server/api/v1/ops/ingest adapter, which also uses c.RemoteIP.
func clientIP(c *gin.Context) string {
	return c.RemoteIP()
}

// rateLimitBucket mirrors v11 ClientIp::rateLimitBucket: IPv4 (and IPv4-mapped
// IPv6) is not aggregated; a real IPv6 is aggregated to its /64 prefix.
func rateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is6() {
		return ip // invalid or IPv4: return as-is
	}
	if addr.Is4In6() {
		return addr.Unmap().String()
	}
	a := addr.As16()
	return hex.EncodeToString(a[:8]) + "::/64"
}

// mapServiceError maps a service-level machine code to the adapter's code.
// Unknown codes (e.g. a raw repository error) become internal_error (500).
func mapServiceError(err error) string {
	switch svccomment.Code(err) {
	case svccomment.CodeValidationFailed:
		return codeValidationFailed
	case svccomment.CodeCommentParentInvalid:
		return codeCommentParentInvalid
	default:
		return codeInternalError
	}
}

// statusFor maps an adapter machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case codeCommentDisabled:
		return http.StatusForbidden
	case codeUnauthenticated:
		return http.StatusUnauthorized
	case codeValidationFailed, codeWordFilterRejected, codeCommentParentInvalid:
		return http.StatusUnprocessableEntity
	case codeTooManyRequests:
		return http.StatusTooManyRequests
	case codeDependencyUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case codeCommentDisabled:
		return "站长已关闭评论功能"
	case codeUnauthenticated:
		return "请先登录"
	case codeValidationFailed:
		return "参数校验失败"
	case codeWordFilterRejected:
		return "内容包含敏感词，已被拒绝"
	case codeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case codeCommentParentInvalid:
		return "回复的评论不存在、不可见，或不是一条顶层评论"
	case codeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "内部错误"
	}
}

// retryAfterFrom extracts the Retry-After seconds from a rate-limit error that
// exposes RetryAfterSeconds (ratelimit.Error does), so the 429 carries the v11
// Retry-After header without importing the ratelimit package.
func retryAfterFrom(err error) (int, bool) {
	var carrier interface{ RetryAfterSeconds() int }
	if errors.As(err, &carrier) {
		return carrier.RetryAfterSeconds(), true
	}
	return 0, false
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, data any, tid string) {
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// bearerTokenRe matches v11 UserAuthService::bearerToken
// (/^Bearer\s+(.+)$/i).
var bearerTokenRe = regexp.MustCompile(`(?i)^Bearer[ \t\n\r\f\v]+(.+)$`)

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// bearerToken extracts the trimmed token from the Authorization header, or ""
// when the header is absent or does not match the Bearer shape.
func bearerToken(c *gin.Context) string {
	m := bearerTokenRe.FindStringSubmatch(c.GetHeader("Authorization"))
	if m == nil {
		return ""
	}
	return strings.Trim(m[1], phpTrimChars)
}

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars.
var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
