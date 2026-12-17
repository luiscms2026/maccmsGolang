// Package adminloginbg is the HTTP adapter for the D07 built-in plugin
// `adminloginbg` backend and public endpoints (v11
// app/admin/controller/AdminLoginBgImage.php and
// app/api/controller/AdminLoginBg.php, reference/raw/routes.tsv 568-571 and
// 640).
//
//	GET    /admin/admin-login-bg-images        ListImages    (plugin.read)
//	POST   /admin/admin-login-bg-images        CreateImage   (plugin.update) — annex_id 不存在→404 annex_not_found、非图片 MIME→422 upload_mime_mismatch
//	PUT    /admin/admin-login-bg-images/:id    UpdateImage   (plugin.update)
//	DELETE /admin/admin-login-bg-images/:id    DeleteImage   (plugin.update)
//	GET    /api/admin-login-bg                 Show          (public, fixed-window rate limited)
//
// The plugin.read / plugin.update permission points are enforced BEFORE any
// service call, mirroring v11 AdminPermission: a nil Authorizer denies
// everything (403 forbidden), and an authorizer without the point denies (403
// forbidden) with no side effect.
//
// The public endpoint reuses the single selection strategy already implemented
// in service/cmsplugin/adminloginbg (Service.Present): the enabled gate
// (plugin.status==2), the wallpaper/upload source switch and the empty-image
// fallback all live there, so this adapter never duplicates them. It only adds
// the v11 SocialRateLimiter fixed-window gate (domain `admin_login_bg`, 30
// requests / 60s per client-IP bucket, fail-closed on storage outage) and maps
// the response into the frontend status/error/message/trace_id envelope.
//
// Envelope (raw/gva.md 信封口径): the admin endpoints use the admin-side GVA
// envelope (code/data/msg via response.OkWithData / writeError), while the
// public endpoint keeps the frontend v11-native status/error/message/trace_id
// envelope. The two are never mixed.
//
// Scope honesty (component != whole site): the admin CRUD persistence is NOT
// implemented in the service layer yet — this adapter declares the minimal
// AdminService boundary (list/create/update/delete with the annex existence +
// image-MIME check) and maps its v11 machine codes; the GORM-backed
// implementation (plugin_adminloginbg_image persistence + annex reference
// claim/release) is 待联调, wired by the integrator. The public present path
// uses the existing service/cmsplugin/adminloginbg Service.Present; its
// production GORM/annex capabilities are likewise 待联调. The fixed-window
// limiter is an interface satisfied by the existing
// service/cmsadmin/auth RedisRateLimiter/MemoryRateLimiter (INCR+EXPIRE,
// TTL); production wiring injects the Valkey-backed one.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitAdminRouter and InitPublicRouter expose the
// route groups for mounting and tests.
package adminloginbg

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

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	bg "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/adminloginbg"
	"github.com/gin-gonic/gin"
)

// Permission points used by the admin-login-bg-image routes (v11 routes.tsv
// 568-571: GET uses plugin.read, all writes use plugin.update). There is no
// separate plugin.config / plugin.install point for these routes.
const (
	ActionRead   = "read"
	ActionUpdate = "update"

	PointRead     = "plugin.read"
	PointUpdate   = "plugin.update"
	wildcardPoint = "*"
)

// Public endpoint fixed-window rate limit, mirroring v11
// AdminLoginBgQueryService::presentForPublic (domain admin_login_bg, 30
// requests per 60s per client-IP bucket, via SocialRateLimiter::assert).
const (
	rateLimitDomain = "admin_login_bg"
	rateLimitMax    = 30
	rateLimitWindow = 60 * time.Second
)

// Authorizer is the minimal authorization boundary the admin endpoints need.
// It reports whether the current request may perform action ("read"/"update").
// A nil Authorizer denies everything (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action string) bool
}

// PointAuthorizer implements the v11 permission-point semantics for the
// admin-login-bg routes. "*" grants every action; "read" requires plugin.read;
// "update" requires plugin.update (and only that). It is the dependency-free
// authorizer used by tests and by wiring that has already resolved the current
// admin's point list.
type PointAuthorizer struct {
	points map[string]struct{}
}

// NewPointAuthorizer builds a PointAuthorizer from the given permission points.
// Empty strings are ignored; the "*" wildcard authorizes every action.
func NewPointAuthorizer(points ...string) *PointAuthorizer {
	p := &PointAuthorizer{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		if pt == "" {
			continue
		}
		p.points[pt] = struct{}{}
	}
	return p
}

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.points[wildcardPoint]; ok {
		return true
	}
	switch action {
	case ActionRead:
		_, ok := p.points[PointRead]
		return ok
	case ActionUpdate:
		_, ok := p.points[PointUpdate]
		return ok
	default:
		return false
	}
}

// ServiceError is the structured failure the admin service returns. Code is the
// v11 machine string so the adapter maps it 1:1 (annex_not_found → 404,
// upload_mime_mismatch/validation_failed → 422, not_found → 404).
type ServiceError struct{ Code string }

func (e *ServiceError) Error() string { return e.Code }

// Sentinel errors the admin service returns. The future GORM-backed
// implementation must return these (or errors carrying the same machine codes)
// so the adapter's mapping stays 1:1 with v11 ErrorCode.
var (
	ErrImageNotFound = &ServiceError{Code: "not_found"}            // show/update/delete on a missing row
	ErrAnnexNotFound = &ServiceError{Code: "annex_not_found"}      // annex_id does not exist
	ErrMimeMismatch  = &ServiceError{Code: "upload_mime_mismatch"} // annex is not an image
	ErrValidation    = &ServiceError{Code: "validation_failed"}    // duplicate annex_id / invalid field
)

// adminCode returns the v11 machine code of an admin-service error, or "".
func adminCode(err error) string {
	var e *ServiceError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// ImageView is the wire shape of a plugin_adminloginbg_image row (v11
// AdminLoginBgImageService::format). url is the annex's public absolute URL
// resolved at read time; it leaks nothing internal (no disk/path).
type ImageView struct {
	ID        int64  `json:"id"`
	AnnexID   int64  `json:"annex_id"`
	URL       string `json:"url"`
	Copyright string `json:"copyright"`
	Sort      int32  `json:"sort"`
	Status    int8   `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// ImagePage is the paginated image list result.
type ImagePage struct {
	Items []ImageView
	Total int64
}

// AdminService is the minimal admin slice this adapter needs for the image
// CRUD. The annex existence + image-MIME check is the service's contract
// (mirroring v11 resolveImageAnnex); the production GORM-backed implementation
// is 待联调; tests supply an in-memory fake.
type AdminService interface {
	ListImages(ctx context.Context, page, perPage int) (ImagePage, error)
	CreateImage(ctx context.Context, annexID int64, copyright string, sort int32, status int8) (ImageView, error)
	UpdateImage(ctx context.Context, id int64, annexID *int64, copyright *string, sort *int32, status *int8) (ImageView, error)
	DeleteImage(ctx context.Context, id int64) error
}

// PresentService is the minimal public slice this adapter needs; the concrete
// *service/cmsplugin/adminloginbg.Service satisfies it. Only Present is
// exposed, so the adapter cannot reach the selection internals or duplicate
// them.
type PresentService interface {
	Present(ctx context.Context) (bg.Result, error)
}

// RateLimiter is the fixed-window rate-limit boundary for the public endpoint.
// The concrete *service/cmsadmin/auth.RedisRateLimiter and *MemoryRateLimiter
// satisfy it (INCR + first-EXPIRE, TTL); the adapter treats a storage error as
// fail-closed (429), mirroring v11 SocialRateLimiter 阶段19V-3.
type RateLimiter interface {
	IncrFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error)
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// IPResolver resolves the client address used for the rate-limit bucket. The
// zero value (nil) falls back to c.ClientIP(); production wiring may replace it
// with the trusted-proxy-aware resolver.
type IPResolver interface {
	ClientIP(c *gin.Context) string
}

// Api is the HTTP adapter for the admin-login-bg route family.
type Api struct {
	admin   AdminService
	public  PresentService
	auth    Authorizer
	limiter RateLimiter
	ips     IPResolver
}

// NewApi builds the adapter. auth may be nil to force default deny (403) on the
// admin routes; ips may be nil to use c.ClientIP(); a nil limiter makes the
// public endpoint fail-closed (429). nil admin/public services are programming
// errors and panic immediately — the endpoints are never usable without them.
func NewApi(admin AdminService, public PresentService, auth Authorizer, limiter RateLimiter, ips IPResolver) *Api {
	if admin == nil {
		panic("adminloginbg: nil admin service")
	}
	if public == nil {
		panic("adminloginbg: nil public service")
	}
	return &Api{admin: admin, public: public, auth: auth, limiter: limiter, ips: ips}
}

// InitAdminRouter mounts the /admin/admin-login-bg-images route family
// (reference/raw/routes.tsv 568-571) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitAdminRouter(group *gin.RouterGroup, api *Api) {
	group.GET("admin-login-bg-images", api.ListImages)
	group.POST("admin-login-bg-images", api.CreateImage)
	group.PUT("admin-login-bg-images/:id", api.UpdateImage)
	group.DELETE("admin-login-bg-images/:id", api.DeleteImage)
}

// InitPublicRouter mounts GET /api/admin-login-bg (reference/raw/routes.tsv
// 640) onto the given router group. The caller owns the group prefix (/api);
// this endpoint is public (no auth middleware).
func InitPublicRouter(group *gin.RouterGroup, api *Api) {
	group.GET("admin-login-bg", api.Show)
}

// maxBodyBytes bounds the JSON request body read by the handlers. The real
// payloads are a handful of small scalar fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded read.
const maxBodyBytes = 1 << 20 // 1 MiB

// allowed applies the coarse permission-point check for an admin action,
// defaulting to deny when no authorizer is wired.
func (a *Api) allowed(c *gin.Context, action string) bool {
	if a.auth == nil {
		return false
	}
	return a.auth.Authorize(c, action)
}

// ---- admin handlers ----

// ListImages handles GET /admin/admin-login-bg-images. Coarse point:
// plugin.read. Query keys page/per_page are bounded (page 1..1e9, per_page
// 1..100), matching v11 Pagination; other query keys are ignored (v11
// Pagination does not reject unknown keys here).
func (a *Api) ListImages(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	res, err := a.admin.ListImages(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	a.writePaginated(c, res.Items, page, perPage, res.Total)
}

// CreateImage handles POST /admin/admin-login-bg-images. Coarse point:
// plugin.update. The body whitelist is exactly annex_id/copyright/sort/status
// (unknown key or null value 422, v11 buildAttributes); annex_id is required
// and strictly positive, copyright is trimmed and length/character-checked,
// sort/status default to 0/1.
func (a *Api) CreateImage(c *gin.Context) {
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	raw, ok := a.decodeBody(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	annexID, copyright, sort, status, ok := a.createAttributes(c, raw)
	if !ok {
		return
	}
	view, err := a.admin.CreateImage(c.Request.Context(), annexID, copyright, sort, status)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(view, c)
}

// UpdateImage handles PUT /admin/admin-login-bg-images/:id. Coarse point:
// plugin.update. Only annex_id/copyright/sort/status are writable and all are
// optional (absent means keep the stored value); a submitted null is 422, and a
// submitted annex_id is re-validated for existence + image MIME.
func (a *Api) UpdateImage(c *gin.Context) {
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	raw, ok := a.decodeBody(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	annexID, copyright, sort, status, ok := a.updateAttributes(c, raw)
	if !ok {
		return
	}
	view, err := a.admin.UpdateImage(c.Request.Context(), id, annexID, copyright, sort, status)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(view, c)
}

// DeleteImage handles DELETE /admin/admin-login-bg-images/:id. Coarse point:
// plugin.update. Deleting a missing row is 404 not_found.
func (a *Api) DeleteImage(c *gin.Context) {
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.admin.DeleteImage(c.Request.Context(), id); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// ---- public handler ----

// Show handles GET /api/admin-login-bg. It applies the fixed-window rate limit
// (429 too_many_requests + Retry-After on exceed, fail-closed on storage
// outage) and then delegates to Service.Present, so the enabled gate, the
// wallpaper/upload switch, the dangling-annex skip and the empty fallback are
// exactly the service's — never duplicated here.
func (a *Api) Show(c *gin.Context) {
	if a.limiter == nil {
		a.writeRateLimited(c, rateLimitWindow)
		return
	}
	key := rateLimitKey(a.clientIP(c))
	count, err := a.limiter.IncrFixedWindow(c.Request.Context(), key, rateLimitWindow)
	if err != nil {
		// fail-closed: Valkey outage → over-limit, never a 500.
		a.writeRateLimited(c, rateLimitWindow)
		return
	}
	if count > rateLimitMax {
		retryAfter := rateLimitWindow
		if ttl, ttlErr := a.limiter.TTL(c.Request.Context(), key); ttlErr == nil && ttl > 0 {
			retryAfter = ttl
		}
		a.writeRateLimited(c, retryAfter)
		return
	}

	res, err := a.public.Present(c.Request.Context())
	if err != nil {
		a.writeStatusError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeOK(c, res)
}

func (a *Api) clientIP(c *gin.Context) string {
	if a.ips == nil {
		return c.ClientIP()
	}
	return a.ips.ClientIP(c)
}

// rateLimitKey mirrors v11 SocialRateLimiter::key('admin_login_bg', 'ip:'.
// bucket): ratelimit:<domain>:ip:<bucket>.
func rateLimitKey(ip string) string {
	return "ratelimit:" + rateLimitDomain + ":ip:" + rateLimitBucket(ip)
}

// rateLimitBucket mirrors v11 ClientIp::rateLimitBucket: IPv4 as-is, an
// IPv4-mapped IPv6 is unmapped to its IPv4 form, and any other IPv6 aggregates
// to its /64 prefix (the first 8 bytes hex + "::/64", the same bucket id the
// PHP produces). Invalid input is returned unchanged.
func rateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr.Is4() {
		return ip
	}
	if addr.Is4In6() {
		return addr.Unmap().String()
	}
	var b [8]byte
	a16 := addr.As16()
	copy(b[:], a16[:8])
	return hex.EncodeToString(b[:]) + "::/64"
}

// ---- body / query parsing ----

// imageFields is the v11 AdminLoginBgImageService::ALLOWED_KEYS whitelist.
var imageFields = map[string]bool{"annex_id": true, "copyright": true, "sort": true, "status": true}

// decodeBody decodes a JSON object body with numbers preserved as json.Number
// and a trailing second-document check. ok=false means the body was not a
// single JSON object (caller emits 422).
func (a *Api) decodeBody(c *gin.Context) (map[string]any, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, false
	}
	return raw, true
}

// checkFields rejects unknown keys and null values (v11 buildAttributes loops
// array_keys and throws ValidationFailed for both). ok=false means the caller
// has already emitted 422.
func (a *Api) checkFields(c *gin.Context, raw map[string]any) bool {
	for k, v := range raw {
		if !imageFields[k] || v == nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return false
		}
	}
	return true
}

// createAttributes parses and validates the create body. annex_id is required;
// copyright/sort/status fall back to the empty string / 0 / 1.
func (a *Api) createAttributes(c *gin.Context, raw map[string]any) (int64, string, int32, int8, bool) {
	if !a.checkFields(c, raw) {
		return 0, "", 0, 0, false
	}
	av, present := raw["annex_id"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, "", 0, 0, false
	}
	annexID, ok := parseAnnexID(av)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, "", 0, 0, false
	}
	copyright := ""
	if cv, present := raw["copyright"]; present {
		var ok bool
		if copyright, ok = parseCopyright(cv); !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, "", 0, 0, false
		}
	}
	sort := int32(0)
	if sv, present := raw["sort"]; present {
		var ok bool
		if sort, ok = parseSort(sv); !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, "", 0, 0, false
		}
	}
	status := int8(1)
	if stv, present := raw["status"]; present {
		var ok bool
		if status, ok = parseStatus(stv); !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, "", 0, 0, false
		}
	}
	return annexID, copyright, sort, status, true
}

// updateAttributes parses and validates the update body; every field is
// optional and reported via a pointer (nil = keep stored value).
func (a *Api) updateAttributes(c *gin.Context, raw map[string]any) (*int64, *string, *int32, *int8, bool) {
	if !a.checkFields(c, raw) {
		return nil, nil, nil, nil, false
	}
	var annexID *int64
	if av, present := raw["annex_id"]; present {
		n, ok := parseAnnexID(av)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, nil, nil, nil, false
		}
		annexID = &n
	}
	var copyright *string
	if cv, present := raw["copyright"]; present {
		s, ok := parseCopyright(cv)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, nil, nil, nil, false
		}
		copyright = &s
	}
	var sort *int32
	if sv, present := raw["sort"]; present {
		n, ok := parseSort(sv)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, nil, nil, nil, false
		}
		sort = &n
	}
	var status *int8
	if stv, present := raw["status"]; present {
		n, ok := parseStatus(stv)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, nil, nil, nil, false
		}
		status = &n
	}
	return annexID, copyright, sort, status, true
}

// parseAnnexID accepts a JSON integer or a strict positive digit string
// (v11 strictPosInt: no leading zero, > 0).
func parseAnnexID(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := strconv.ParseInt(string(t), 10, 64)
		return n, err == nil && n > 0
	case string:
		n, ok := strictUintString(t)
		return n, ok && n > 0
	default:
		return 0, false
	}
}

// parseSort accepts a JSON integer or an int-string matching v11 assertSort
// (`^-?(0|[1-9]\d*)$`) within int32 (the signed INT column width).
func parseSort(v any) (int32, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := strconv.ParseInt(string(t), 10, 64)
		if err != nil || n < -2147483648 || n > 2147483647 {
			return 0, false
		}
		return int32(n), true
	case string:
		n, ok := strictIntString(t)
		if !ok || n < -2147483648 || n > 2147483647 {
			return 0, false
		}
		return int32(n), true
	default:
		return 0, false
	}
}

// parseStatus accepts a JSON integer 0/1 or a strict uint string 0/1
// (v11 assertEnumInt over [0,1]).
func parseStatus(v any) (int8, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := strconv.ParseInt(string(t), 10, 64)
		if err != nil || n < 0 || n > 1 {
			return 0, false
		}
		return int8(n), true
	case string:
		n, ok := strictUintString(t)
		if !ok || n > 1 {
			return 0, false
		}
		return int8(n), true
	default:
		return 0, false
	}
}

// parseCopyright accepts a JSON string, trims it, and enforces the v11
// COPYRIGHT_MAX_LENGTH (255 chars) and FormatCharGuard single-line rule.
func parseCopyright(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 255 {
		return "", false
	}
	if hasDisallowedChar(s) {
		return "", false
	}
	return s, true
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// strictIntString accepts a canonical integer string (`^-?(0|[1-9]\d*)$`) and
// returns its int64 value. Rejects empty, leading-zero, fractional, exponent
// and non-numeric forms.
func strictIntString(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	start := 0
	if s[0] == '-' {
		start = 1
		if len(s) == 1 {
			return 0, false
		}
	}
	digits := s[start:]
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, false
		}
	}
	if len(digits) > 1 && digits[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// strictUintString is strictIntString restricted to non-negative values
// (v11 strictUint).
func strictUintString(s string) (int64, bool) {
	n, ok := strictIntString(s)
	if !ok || n < 0 {
		return 0, false
	}
	return n, true
}

// pageParams reads the optional page/per_page query params (defaults 1/20)
// with the v11 Pagination bounds (page 1..1e9, per_page 1..100). Out-of-bounds
// values are a hard 422, not silently clamped.
func (a *Api) pageParams(c *gin.Context) (page, perPage int, ok bool) {
	page, perPage = 1, 20
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000000000 {
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// pathID parses and validates the :id path parameter (strictly positive
// integer), mapping a malformed value to 422 validation_failed.
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// ---- envelopes ----

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope (admin-side).
func (a *Api) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
	response.OkWithData(gin.H{
		"items":      items,
		"pagination": pagination(page, perPage, total),
	}, c)
}

// pagination is the v11 ApiResponse::paginated pagination object.
type paginationView struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

func pagination(page, perPage int, total int64) paginationView {
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	return paginationView{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages}
}

// writeAdminError maps the admin-service machine codes to HTTP statuses and
// emits the GVA code/data/msg envelope.
func (a *Api) writeAdminError(c *gin.Context, err error) {
	switch adminCode(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "请求的资源不存在")
	case "annex_not_found":
		a.writeError(c, http.StatusNotFound, "annex_not_found", "该附件不存在")
	case "upload_mime_mismatch":
		a.writeError(c, http.StatusUnprocessableEntity, "upload_mime_mismatch", "文件内容与扩展名不符")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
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
func (a *Api) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeStatusError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *Api) writeStatusError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// writeRateLimited emits 429 too_many_requests with a Retry-After header of at
// least one second.
func (a *Api) writeRateLimited(c *gin.Context, retryAfter time.Duration) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	a.writeStatusError(c, http.StatusTooManyRequests, "too_many_requests")
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
