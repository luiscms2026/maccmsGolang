// Package payconfig is the HTTP adapter for the D09 frontend pay-config
// endpoint `GET /api/trade/pay-config` (v11 app/api/controller/Trade::payConfig,
// reference/raw/trace.tsv V36709). It resolves the optional member identity,
// calls the already-implemented service/trade/payconfig.Service.PublicConfig
// and emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (conventions.md §2).
//
// A02 red line: the response is the strict whitelist
// enabled/is_login/user_points/min/scale/pay_types/card and can never carry a
// secret, merchant number, app id or gateway URL. The adapter only reads — it
// never writes config, never touches payment_order.status and never constructs
// a payment driver. The mask/empty-writeback isolation for the save path (G01)
// is owned by the service layer (service/trade/payconfig, TestD09/G01); this
// adapter cannot reach any write path because its Service dependency exposes
// only PublicConfig.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitPayConfigRouter exposes the route for
// mounting and tests. Authentication is optional and out of scope here: the
// endpoint is public, and the optional member identity is resolved through a
// UserResolver wired by the integrator (member auth is a separate model from
// the admin JWT).
package payconfig

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"

	payconfigsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/payconfig"
	"github.com/gin-gonic/gin"
)

// PayConfigPath is the frontend pay-config endpoint path (v11 route.php:441).
const PayConfigPath = "/api/trade/pay-config"

// Service is the minimal slice of payconfig.Service this adapter needs: the
// public whitelist read. A concrete *payconfig.Service satisfies it; exposing
// only PublicConfig makes the read-only A02 boundary structural — the adapter
// can never reach Get/GetForAdmin/Update.
type Service interface {
	PublicConfig(ctx context.Context, userID *uint) (*payconfigsvc.PublicPayConfig, error)
}

// UserResolver resolves the optional member identity for the request, mirroring
// v11 UserAuthService::resolveRequestUser: a valid Bearer token yields the
// member user id; an absent, malformed or expired token yields nil (guest) and
// must never be surfaced as an error — this is a public endpoint (无 token 或
// token 无效一律按游客，不返回 401). The concrete resolver is wired by the
// integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) *uint
}

// PayConfigApi is the HTTP adapter for GET /api/trade/pay-config.
type PayConfigApi struct {
	svc   Service
	users UserResolver
}

// NewPayConfigApi builds the adapter. users may be nil to treat every request
// as guest (default); a nil svc is a programming error and panics immediately —
// the endpoint is never usable without the service.
func NewPayConfigApi(svc Service, users UserResolver) *PayConfigApi {
	if svc == nil {
		panic("payconfig: nil service")
	}
	return &PayConfigApi{svc: svc, users: users}
}

// InitPayConfigRouter mounts GET /api/trade/pay-config onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware; this adapter performs no authentication of its own (login is
// optional).
func InitPayConfigRouter(group *gin.RouterGroup, api *PayConfigApi) {
	group.GET("trade/pay-config", api.PublicConfig)
}

// PublicConfig handles GET /api/trade/pay-config. It accepts no query
// parameters (any undeclared query key is 422 validation_failed, matching v11
// Trade::payConfig), resolves the optional member identity, and returns the
// strict whitelist in the frontend envelope.
func (a *PayConfigApi) PublicConfig(c *gin.Context) {
	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	var userID *uint
	if a.users != nil {
		userID = a.users.ResolveUser(c)
	}

	cfg, err := a.svc.PublicConfig(c.Request.Context(), userID)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	a.writeOK(c, cfg)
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
func (a *PayConfigApi) writeOK(c *gin.Context, data any) {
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
func (a *PayConfigApi) writeError(c *gin.Context, httpStatus int, code string) {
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
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
