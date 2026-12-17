// Package gbook is the HTTP adapter for the D11 public guestbook (留言板)
// endpoints (v11 app/api/controller/Gbook.php,
// app/common/service/social/GbookService.php, reference/raw/trace.tsv 511–512):
//
//	GET  /api/gbook  list one rid partition (status=1 rows + a member's own
//	                 pending/blocked rows), V32169
//	POST /api/gbook  submit a message (audit switch -> status, rid out-of-range
//	                 -> 0, acquireWindow cooldown then write, release on
//	                 failure), V32235
//
// All business rules live in the already-implemented service slice
// server/service/social/gbook (List/Store plus the Store/List/Config/Viewer/
// Request/Row/DTO/ListItem/ListPage types and the Code() machine-code mapping).
// This adapter only performs the v11 controller-level duties: shape-validate
// the query/body (PHP-numeric integers, per-key ranges, unknown-key rejection),
// resolve the optional authenticated member identity (nil = guest — both
// endpoints are public, no route-level auth), resolve the client IP for the
// cooldown bucket, then map the service's sentinel errors 1:1 to the v11
// machine codes:
//
//	gbook_disabled→403, validation_failed→422, unauthenticated→401,
//	word_filter_rejected→422, too_many_requests→429, captcha_invalid→422,
//	captcha_service_unavailable→503, not_found→404, unknown→internal_error→500.
//
// A 429 too_many_requests response carries the v11 Retry-After header
// (remaining cooldown seconds, max(1, TTL)); the seconds come from the
// injected RetryAfter provider, never fabricated by the adapter.
//
// The frontend envelope mirrors v11 ApiResponse:
//
//	success   {"status":"ok","data":…,"trace_id":"…"}                       (200)
//	paginated {"status":"ok","data":{"items":[…],"pagination":{…}},"trace_id":"…"} (200)
//	failure   {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the admin
// reply/approve/reject/delete/详情 endpoints (V32603/V32674/V32721/V32753/
// V32806/V32852/V32894, owned by the admin slice), the member-centre cross-rid
// "my messages" list, and the legacy api.php/gbook/submit entry. This file does
// not register routes into the global router (shared wiring stays with the
// integrator); InitRouter exposes the route group for mounting and tests. The
// client IP is the connection-level RemoteAddr (c.RemoteIP), never a forwarded
// header — v11 ClientIp::resolve trusts no reverse proxy by default, and
// trusting a caller-supplied X-Forwarded-For would let a guest rotate the
// header to bypass the cooldown bucket.
//
// Two per-request enrichments are injected and default to "leave the snapshot
// unchanged" when not wired (so the component stays testable in isolation, and
// the integrator wires the real adapters before whole-site wiring):
//
//   - RetryAfter: the remaining cooldown seconds for a 429 response (v11
//     SocialRateLimiter::acquireWindow's Retry-After). The Go service's
//     RateLimiter returns only a bare sentinel, so the seconds are injected.
//   - UserNameResolver: re-resolves the *current* display name of member rows
//     on list (v11 GbookService::resolveUserNames), overriding the stored
//     submit-time `name` snapshot; the Go service returns the snapshot.
package gbook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	svcgbook "github.com/flipped-aurora/gin-vue-admin/server/service/social/gbook"
	"github.com/gin-gonic/gin"
)

// GbookPath is the public guestbook endpoint (v11 app/api/route/route.php:385).
const GbookPath = "/api/gbook"

// Pagination and column bounds (v11 GbookListValidate + GbookCreateValidate +
// Pagination). The service owns the runtime content_max_len / pagesize config
// and the escaped column-width checks; these constants are only the HTTP shape
// caps. The length caps are rune counts (v11 `max:` = mb_strlen, not bytes).
const (
	// pageMax is v11 Pagination::PAGE_MAX.
	pageMax = 1000000000
	// perPageMax is v11 per_page upper bound (between:1,100).
	perPageMax = 100
	// contentMaxLen is the static content cap (v11 `content max:1000`, runes).
	contentMaxLen = 1000
	// nameMaxLen is the guest nickname cap (v11 `name max:60`, runes).
	nameMaxLen = 60
	// captchaIDMaxLen / captchaCodeMaxLen are the v11 captcha shape caps
	// (`captcha_id max:64`, `captcha_code max:20`, both mb_strlen).
	captchaIDMaxLen   = 64
	captchaCodeMaxLen = 20
	// maxBodyBytes bounds the JSON request body read by Store. The real payload
	// is a few small scalars, so anything near this bound is already garbage.
	maxBodyBytes = 1 << 20 // 1 MiB
)

// Service is the minimal slice of svcgbook.Service this adapter needs. A
// concrete *svcgbook.Service satisfies it.
type Service interface {
	List(ctx context.Context, viewer *svcgbook.Viewer, rid int64, page, perPage int) (*svcgbook.ListPage, error)
	Store(ctx context.Context, viewer *svcgbook.Viewer, ip string, req svcgbook.Request, windowSeconds *int) (*svcgbook.DTO, error)
}

// UserResolver resolves the optional authenticated member identity for a
// request, mirroring v11 UserAuthService::resolveRequestUser. A valid member
// session yields a *gbook.Viewer; an absent/malformed/expired token, a
// pending/banned member, or a store failure all yield nil (guest) — identity
// resolution failure degrades to guest, matching v11's "身份解析失败退化为
// 游客" (the member-only visibility/signature is an optional enrichment; the
// public board must stay usable). The concrete resolver (member token store →
// Viewer) is wired by the integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) *svcgbook.Viewer
}

// RetryAfter resolves the Retry-After value (remaining cooldown seconds) for a
// 429 too_many_requests response, mirroring v11 SocialRateLimiter::
// acquireWindow's Retry-After header (max(1, remaining window TTL)). The
// concrete adapter queries the same Valkey window key the service's
// RateLimiter uses, deriving the identical window identity from the resolved
// member (nil = guest) and the client IP. A nil RetryAfter (or a non-positive
// result) omits the header rather than fabricating a value.
type RetryAfter interface {
	Seconds(ctx context.Context, viewer *svcgbook.Viewer, ip string) int
}

// UserNameResolver re-resolves the *current* display names for member-authored
// gbook rows on list (v11 GbookService::resolveUserNames): given the member
// ids present on one list page, it returns id -> display name (nick_name if
// non-empty, else login name). A nil resolver leaves the stored `name`
// snapshot untouched (the component-level default; the integrator wires the
// real user-table lookup before whole-site wiring). A non-nil error also
// degrades to the snapshot — the list data itself is already correct.
type UserNameResolver interface {
	ResolveNames(ctx context.Context, ids []int64) (map[int64]string, error)
}

// Api is the HTTP adapter for the two public guestbook endpoints. It holds the
// prebuilt service plus the per-request dependencies; a nil service fails both
// endpoints closed (500), and a nil resolver/retry-after/name-resolver treats
// the request as guest / omits the header / keeps the snapshot.
type Api struct {
	svc        Service
	users      UserResolver
	retryAfter RetryAfter
	names      UserNameResolver
}

// NewApi builds the adapter. users, retryAfter and names may each be nil to
// degrade to guest / omit Retry-After / keep the stored name snapshot.
func NewApi(svc Service, users UserResolver, retryAfter RetryAfter, names UserNameResolver) *Api {
	return &Api{svc: svc, users: users, retryAfter: retryAfter, names: names}
}

// InitRouter mounts both endpoints onto the given router group. The caller owns
// the /api group prefix and must add no authentication middleware — both
// endpoints are public (v11 Gbook.php carries no UserAuth middleware; the
// optional member identity is resolved inside this adapter).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("gbook", api.List)
	group.POST("gbook", api.Store)
}

// --- wire views ---

// gbookView is the public representation of one gbook row (v11 GbookService::
// format()/insertRow()). RepliedAt is a pointer so "" (null) and a timestamp
// are distinguishable on the wire.
type gbookView struct {
	ID        int64   `json:"id"`
	RID       uint32  `json:"rid"`
	UserID    int64   `json:"user_id"`
	UserName  string  `json:"user_name"`
	Content   string  `json:"content"`
	Status    int8    `json:"status"`
	Reply     string  `json:"reply"`
	RepliedAt *string `json:"replied_at"`
	CreatedAt string  `json:"created_at"`
}

func viewFromListItem(it svcgbook.ListItem) gbookView {
	return gbookView{
		ID:        it.ID,
		RID:       it.RID,
		UserID:    it.UserID,
		UserName:  it.UserName,
		Content:   it.Content,
		Status:    it.Status,
		Reply:     it.Reply,
		RepliedAt: optionalString(it.RepliedAt),
		CreatedAt: it.CreatedAt,
	}
}

func viewFromDTO(d svcgbook.DTO) gbookView {
	return gbookView{
		ID:        d.ID,
		RID:       d.RID,
		UserID:    d.UserID,
		UserName:  d.UserName,
		Content:   d.Content,
		Status:    d.Status,
		Reply:     d.Reply,
		RepliedAt: optionalString(d.RepliedAt),
		CreatedAt: d.CreatedAt,
	}
}

// optionalString maps "" (the service's null representation) to nil so the
// JSON output is `null` rather than `""` (v11 emits null).
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// --- GET /api/gbook ---

func (a *Api) List(c *gin.Context) {
	if !a.rejectUnknownQueryKeys(c, "rid", "page", "per_page") {
		return
	}

	rid, _, ridOK := a.intQuery(c, "rid", 0, math.MaxInt64)
	if !ridOK {
		return
	}
	page, _, pageOK := a.intQuery(c, "page", 1, pageMax)
	if !pageOK {
		return
	}
	perPage, perPresent, perOK := a.intQuery(c, "per_page", 1, perPageMax)
	if !perOK {
		return
	}

	// per_page absent -> 0, so the service applies config.gbook.pagesize
	// (DefaultPageSize 20 when unset), mirroring v11 list()'s per-page default.
	if !perPresent {
		perPage = 0
	}

	viewer := a.resolveUser(c)

	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	result, err := a.svc.List(c.Request.Context(), viewer, rid, int(page), int(perPage))
	if err != nil {
		a.writeServiceError(c, err, 0)
		return
	}

	items := make([]gbookView, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, viewFromListItem(it))
	}
	// v11 resolveUserNames: member rows show the *current* display name, not
	// the submit-time snapshot. Best-effort; degrades to the snapshot.
	a.applyMemberNames(c, result.Items, items)

	totalPages := int64(0)
	if result.PerPage > 0 {
		totalPages = (int64(result.Total) + int64(result.PerPage) - 1) / int64(result.PerPage)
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

// applyMemberNames overrides UserName on member-authored rows with the current
// display names returned by the injected resolver. It is a best-effort
// enrichment: a nil resolver or a resolver error leaves the stored snapshot.
func (a *Api) applyMemberNames(c *gin.Context, listItems []svcgbook.ListItem, views []gbookView) {
	if a.names == nil {
		return
	}
	ids := make([]int64, 0, len(listItems))
	for _, it := range listItems {
		if it.UserID > 0 {
			ids = append(ids, it.UserID)
		}
	}
	if len(ids) == 0 {
		return
	}
	names, err := a.names.ResolveNames(c.Request.Context(), ids)
	if err != nil {
		return
	}
	for i, it := range listItems {
		if it.UserID <= 0 {
			continue
		}
		if n, ok := names[it.UserID]; ok && n != "" {
			views[i].UserName = n
		}
	}
}

// --- POST /api/gbook ---

func (a *Api) Store(c *gin.Context) {
	req, ok := a.bindStoreBody(c)
	if !ok {
		return
	}

	viewer := a.resolveUser(c)

	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	dto, err := a.svc.Store(c.Request.Context(), viewer, c.RemoteIP(), *req, nil)
	if err != nil {
		retryAfter := 0
		if svcgbook.Code(err) == svcgbook.CodeTooManyRequests && a.retryAfter != nil {
			retryAfter = a.retryAfter.Seconds(c.Request.Context(), viewer, c.RemoteIP())
		}
		a.writeServiceError(c, err, retryAfter)
		return
	}

	a.writeOK(c, viewFromDTO(*dto))
}

// bindStoreBody reads the body once (bounded), rejects a non-object body and
// any unknown key (v11 array_diff_key), then validates each known field to the
// v11 GbookCreateValidate shape: content required string ≤1000 runes; name
// optional string ≤60 runes; rid optional PHP-numeric non-negative integer
// (null skips the rule and is cast to 0 by the service, mirroring v11
// (int)null; an out-of-range positive value is normalized to 0 downstream by
// the service, not here); captcha_id/captcha_code optional strings ≤64/≤20
// runes. A null name/captcha degrades to "not provided" (v11 (string)null /
// isset semantics). The runtime checks (trim-empty content, content_max_len,
// escaped column width, guest-name guard) stay in the service.
func (a *Api) bindStoreBody(c *gin.Context) (*svcgbook.Request, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.validationFailed(c)
		return nil, false
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.validationFailed(c)
		return nil, false
	}
	for k := range raw {
		if !isStoreKey(k) {
			a.validationFailed(c)
			return nil, false
		}
	}

	req := &svcgbook.Request{}

	if v, present := raw["rid"]; present {
		n, ok := parseRID(v)
		if !ok {
			a.validationFailed(c)
			return nil, false
		}
		req.RID = n
	}

	v, present := raw["content"]
	if !present || isJSONNull(v) {
		a.validationFailed(c)
		return nil, false
	}
	content, ok := stringField(v)
	if !ok || utf8.RuneCountInString(content) > contentMaxLen {
		a.validationFailed(c)
		return nil, false
	}
	req.Content = content

	if v, present := raw["name"]; present && !isJSONNull(v) {
		name, ok := stringField(v)
		if !ok || utf8.RuneCountInString(name) > nameMaxLen {
			a.validationFailed(c)
			return nil, false
		}
		req.Name = name
	}

	if v, present := raw["captcha_id"]; present && !isJSONNull(v) {
		s, ok := stringField(v)
		if !ok || utf8.RuneCountInString(s) > captchaIDMaxLen {
			a.validationFailed(c)
			return nil, false
		}
		req.CaptchaID = s
	}
	if v, present := raw["captcha_code"]; present && !isJSONNull(v) {
		s, ok := stringField(v)
		if !ok || utf8.RuneCountInString(s) > captchaCodeMaxLen {
			a.validationFailed(c)
			return nil, false
		}
		req.CaptchaCode = s
	}

	return req, true
}

// --- shared helpers ---

// resolveUser resolves the optional member identity; nil = guest. A nil
// resolver treats every request as a guest (the public board stays usable).
func (a *Api) resolveUser(c *gin.Context) *svcgbook.Viewer {
	if a.users == nil {
		return nil
	}
	return a.users.ResolveUser(c)
}

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// assertNoUnknownKeys on list). It returns false after writing the 422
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
			a.validationFailed(c)
			return false
		}
	}
	return true
}

// intQuery reads an optional integer query parameter. present reports whether
// the key was supplied; ok is false after writing the 422 response for a
// non-numeric or out-of-range value (v11 think-validate `integer` + range).
func (a *Api) intQuery(c *gin.Context, name string, min, max int64) (value int64, present, ok bool) {
	v, present := c.GetQuery(name)
	if !present {
		return 0, false, true
	}
	n, okNum := parseNumericInt(v)
	if !okNum || n < min || n > max {
		a.validationFailed(c)
		return 0, true, false
	}
	return n, true, true
}

// isStoreKey reports whether k is one of the POST /api/gbook body keys (v11
// GbookCreateValidate + the controller's array_diff_key whitelist).
func isStoreKey(k string) bool {
	switch k {
	case "rid", "content", "name", "captcha_id", "captcha_code":
		return true
	default:
		return false
	}
}

// isJSONNull reports whether raw is the JSON literal null.
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// stringField decodes raw as a JSON string; ok is false for any non-string
// (number, bool, null, object, array).
func stringField(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// parseRID parses the POST `rid` field, mirroring v11 GbookCreateValidate
// (`integer|egt:0`) plus the service's (int) cast: null skips the rule and is
// cast to 0; any PHP-numeric value (integer, float or numeric string) is
// accepted and truncated toward zero; a negative value fails `egt:0` and is
// rejected (422). Out-of-range positive values (rid > RidMax) pass through
// here and are normalized to 0 by the service's normalizeRID — not here.
func parseRID(raw json.RawMessage) (int64, bool) {
	t := bytes.TrimSpace(raw)
	if bytes.Equal(t, []byte("null")) {
		return 0, true
	}
	// JSON number (integer or float): unmarshal to float64 then truncate, which
	// also accepts `1.0`/`1.5` the way PHP (int) does. A leading `-` yields a
	// negative and is rejected below.
	if len(t) > 0 && (t[0] == '-' || (t[0] >= '0' && t[0] <= '9')) {
		var f float64
		if err := json.Unmarshal(t, &f); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			n, ok := floatToInt64(f)
			if ok && n < 0 {
				return 0, false
			}
			return n, ok
		}
	}
	// JSON string: accept a PHP-numeric string (v11 `integer` = is_numeric).
	var s string
	if err := json.Unmarshal(t, &s); err == nil {
		n, ok := parseNumericInt(s)
		if !ok || n < 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// phpNumericRe matches a PHP-numeric string as is_numeric accepts in PHP 7+
// (optional leading/trailing whitespace, optional sign, a decimal number with
// optional fraction and exponent). Hex, binary, Inf and NaN are not numeric.
var phpNumericRe = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// parseNumericInt mirrors v11 think-validate's `integer` rule (is_numeric) plus
// the subsequent (int) cast: any PHP-numeric value (integer, float or numeric
// string — including leading zeros, decimals and exponents) truncates toward
// zero to an int64. ok is false for a non-numeric value, Inf/NaN, or a value
// that overflows int64.
func parseNumericInt(s string) (int64, bool) {
	if !phpNumericRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.Trim(s, numericSpaceChars), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return floatToInt64(f)
}

// floatToInt64 truncates f toward zero and reports whether it fits an int64
// (so a huge `rid:1e30` is a clean 422 rather than an implementation-defined
// conversion).
func floatToInt64(f float64) (int64, bool) {
	const overflowBound = 9.223372036854775808e18 // 2^63
	if f >= overflowBound || f <= -overflowBound {
		return 0, false
	}
	return int64(f), true
}

// numericSpaceChars is the whitespace PHP is_numeric tolerates around a
// numeric string (space, tab, newline, CR, vertical tab, form feed); it must
// stay in sync with phpNumericRe's surrounding-whitespace class.
const numericSpaceChars = " \t\n\r\v\f"

// writeServiceError maps the service sentinel errors to v11 machine codes and
// HTTP statuses. On 429 it sets the Retry-After header from retryAfter (when
// positive). The underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error, retryAfter int) {
	code := svcgbook.Code(err)
	if code == "" {
		code = "internal_error"
	}
	status := statusFor(code)
	if code == svcgbook.CodeTooManyRequests && retryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(retryAfter))
	}
	a.writeError(c, status, code)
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
	case svcgbook.CodeGbookDisabled:
		return http.StatusForbidden
	case svcgbook.CodeUnauthenticated:
		return http.StatusUnauthorized
	case svcgbook.CodeNotFound:
		return http.StatusNotFound
	case svcgbook.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case svcgbook.CodeCaptchaServiceUnavailable:
		return http.StatusServiceUnavailable
	case svcgbook.CodeValidationFailed, svcgbook.CodeWordFilterRejected, svcgbook.CodeCaptchaInvalid:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case svcgbook.CodeValidationFailed:
		return "参数校验失败"
	case svcgbook.CodeUnauthenticated:
		return "请先登录"
	case svcgbook.CodeNotFound:
		return "请求的资源不存在"
	case svcgbook.CodeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case svcgbook.CodeWordFilterRejected:
		return "内容包含敏感词，已被拒绝"
	case svcgbook.CodeGbookDisabled:
		return "站长已关闭留言板功能"
	case svcgbook.CodeCaptchaInvalid:
		return "图形验证码错误或已过期"
	case svcgbook.CodeCaptchaServiceUnavailable:
		return "图形验证码服务当前不可用，请稍后再试"
	default:
		return "服务器内部错误，请稍后再试"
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

// validationFailed emits the 422 validation_failed envelope (the common shape
// failure for both endpoints).
func (a *Api) validationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, svcgbook.CodeValidationFailed)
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
