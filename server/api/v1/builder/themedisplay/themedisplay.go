// Package themedisplay is the HTTP adapter for the D06 public theme
// presentation-layer config endpoint `GET /api/theme-display` (v11
// app/api/controller/ThemeDisplay.php::show, reference/raw/trace.tsv V10468,
// reference/raw/routes.tsv line 639). It is the anonymous front-end sibling of
// the admin-only /admin/config-display/theme adapter
// (api/v1/cmsadmin/configdisplay): this package has no authentication boundary
// at all — v11 publishes the whole theme.* tree via get_mctheme() with no
// token, so the endpoint returns the full 34-group config to everyone.
//
// It maps the already-implemented service/builder/themedisplay slice
// (Service.GetPublic) to gin and emits the v11 front-end envelope
// {"status":"ok","data":…,"trace_id":"…"} (docs/contracts/conventions.md §2),
// not the GVA admin code/data/msg envelope. Any service error — cache sequence
// read, cached-payload decode, store read — maps to 500 with the single
// machine code internal_error and a fixed generic message; the underlying
// error text is never echoed, so no internal detail leaks.
//
// The Service is request-scoped: it carries a per-request memo mirroring v11's
// $memo, so this adapter constructs one Service per request from the injected
// Repository (GORM Store) and Cache (Valkey adapter) and must never share a
// Service across concurrent requests.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitThemeDisplayRouter exposes the route for
// mounting and tests. The caller owns the /api group prefix (mounted with no
// auth middleware — this is the public group).
package themedisplay

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"

	themedisplaysvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedisplay"
	"github.com/gin-gonic/gin"
)

// ThemeDisplayPath is the public endpoint path (v11 route.php:68).
const ThemeDisplayPath = "/api/theme-display"

// ThemeDisplayApi is the HTTP adapter for GET /api/theme-display.
type ThemeDisplayApi struct {
	store themedisplaysvc.Repository
	cache themedisplaysvc.Cache
}

// NewThemeDisplayApi builds the adapter. store and cache feed a fresh,
// request-scoped themedisplay.Service on every request; a nil store or cache is
// a programming error (surfaced as 500 on first use).
func NewThemeDisplayApi(store themedisplaysvc.Repository, cache themedisplaysvc.Cache) *ThemeDisplayApi {
	return &ThemeDisplayApi{store: store, cache: cache}
}

// InitThemeDisplayRouter mounts GET /api/theme-display onto the given router
// group. The caller owns the group prefix (normally /api) and must add no
// authentication middleware upstream — v11 exposes this endpoint publicly with
// no token.
func InitThemeDisplayRouter(group *gin.RouterGroup, api *ThemeDisplayApi) {
	group.GET("theme-display", api.Show)
}

// Show handles GET /api/theme-display. It accepts no parameters and returns
// the full 34-group nested config (defaults ⊕ stored values) in the front-end
// envelope. There is no authentication boundary (v11 get_mctheme() is public).
func (a *ThemeDisplayApi) Show(c *gin.Context) {
	values, err := a.service().GetPublic(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeOK(c, values)
}

// service builds a fresh request-scoped themedisplay.Service. The Service
// carries a per-request memo, so it must never be shared across concurrent
// requests (see the themedisplay package doc).
func (a *ThemeDisplayApi) service() *themedisplaysvc.Service {
	return themedisplaysvc.New(a.store, a.cache)
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/ (absolute boundaries — a
// trailing newline must not pass).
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
func (a *ThemeDisplayApi) writeOK(c *gin.Context, data any) {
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
func (a *ThemeDisplayApi) writeError(c *gin.Context, httpStatus int, code string) {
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
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
