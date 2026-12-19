// Package mail is the HTTP adapter for the D12 邮件通道 HTTP 切片 (v11
// app/api/controller/MailUnsubscribe.php at :28 and app/admin/controller/
// MailLog.php at :43, domain spec domains/12-notify.md, trace.tsv V35189
// GET /api/mail/unsubscribe and V35115 GET /admin/mail-logs). It maps the
// already-delivered service slice server/service/notify/mail onto gin:
//
//	GET /api/mail/unsubscribe  公开退订落地页 (免登录)  — mail.Service.Unsubscribe
//	GET /admin/mail-logs        邮件发送流水只读列表    — mail.Service.AdminListLogs
//
// The business rules all live in the reused service slice: Unsubscribe verifies
// the HMAC-SHA256 token with a 30-day TTL (any missing/tampered/expired token →
// 422 mail_unsubscribe_token_invalid) and sets the member's mail preference
// false; AdminListLogs reads the msg ledger with exact filters and the paired
// from/to window (≤90 days), returning {items, total, page, per_page}.
//
// This adapter only performs the v11 controller-level duties. For the public
// endpoint: hand the raw token query parameter to the service (the service maps
// a missing/empty/malformed token to mail_unsubscribe_token_invalid, matching
// the "两种情况不区分" unified-failure contract), map the sentinel error to
// 422, and render {unsubscribed:true}. For the admin endpoint: enforce the
// mail.read permission point (403 forbidden) before any validation or store
// access, reject an unknown query key and a bad single-field shape (422
// validation_failed), and render the paginated ledger via the GVA envelope.
//
// The response never carries credentials: the ledger row shape (id/user_id/
// type/scene/status/target/content/created_at) excludes msg.code (the sha256
// hash) and any SMTP secret, and neither endpoint calls Mailer.Deliver — real
// outbound mail is zero by construction (Deliver is the only Mailer caller and
// belongs to the 16-jobs domain).
//
// Dependencies are injected (the mail.Service carries no DB/network state of
// its own; production wiring constructs it over the msg/user GORM Store plus
// the config.mail ConfigSource, and the admin actor resolver is the
// JWT+Casbin-backed permissions.Set). This file does not register routes into
// the global router (shared wiring stays with the integrator);
// InitMailRouter exposes the public route group and InitMailAdminRouter the
// admin route group for mounting and tests.
package mail

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"

	mailsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/gin-gonic/gin"
)

// Unsubscriber is the minimal slice of mailsvc.Service this adapter needs. A
// concrete *mailsvc.Service satisfies it; tests inject a fake for the error
// path.
type Unsubscriber interface {
	Unsubscribe(ctx context.Context, token string) error
}

// Deps holds the injected dependencies for the public Api. The service may be
// nil; the handler then fails closed (500 internal_error) on first use.
type Deps struct {
	// Unsubscribe is the public unsubscribe slice (mail.Service.Unsubscribe).
	// nil → 500 on use.
	Unsubscribe Unsubscriber
}

// Api is the HTTP adapter for GET /api/mail/unsubscribe. It carries no
// actor/auth dependency: the endpoint is public (v11 app/api/route/route.php
// 426 has no Auth middleware) — identity comes entirely from the signed token.
type Api struct {
	unsub Unsubscriber
}

// NewApi builds the adapter.
func NewApi(d Deps) *Api {
	return &Api{unsub: d.Unsubscribe}
}

// InitMailRouter mounts the public mail endpoints onto the given router group
// (reference/raw/routes.tsv:788, trace.tsv V35189). The caller owns the /api
// group prefix and must add no authentication middleware upstream.
func InitMailRouter(group *gin.RouterGroup, api *Api) {
	group.GET("mail/unsubscribe", api.Unsubscribe)
}

// Unsubscribe handles GET /api/mail/unsubscribe: hand the raw token query
// parameter to the service (which maps missing/empty/tampered/expired to
// mail_unsubscribe_token_invalid) and render {unsubscribed:true} on success.
func (a *Api) Unsubscribe(c *gin.Context) {
	tid := traceID(c)

	if a.unsub == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", tid)
		return
	}

	// The token is read verbatim (empty when absent): the service's
	// VerifyUnsubscribeToken treats an empty/malformed/tampered/expired token
	// with the single mail_unsubscribe_token_invalid, so a missing token is 422
	// mail_unsubscribe_token_invalid — exactly the "缺失/篡改/过期令牌" contract.
	if err := a.unsub.Unsubscribe(c.Request.Context(), c.Query("token")); err != nil {
		a.writeServiceError(c, err, tid)
		return
	}

	a.writeOK(c, gin.H{"unsubscribed": true}, tid)
}

// writeServiceError maps a mail sentinel error to (status, code) via
// mailsvc.Code/HTTPStatus; an unknown error falls through to 500 internal_error
// with no leak.
func (a *Api) writeServiceError(c *gin.Context, err error, tid string) {
	if code := mailsvc.Code(err); code != "" {
		a.writeError(c, mailsvc.HTTPStatus(err), code, tid)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error", tid)
}

// ——— frontend envelope (v11 ApiResponse) ———

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars (v11
// TraceId::PATTERN).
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

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "mail_not_configured":
		return "未配置邮箱发送服务"
	case "mail_host_blocked":
		return "邮件服务器地址不允许使用"
	case "mail_verify_code_invalid":
		return "验证码错误、已过期或已失效"
	case "mail_unsubscribe_token_invalid":
		return "退订链接无效或已过期"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	default:
		return "服务器内部错误，请稍后再试"
	}
}

func (a *Api) writeOK(c *gin.Context, data any, tid string) {
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

func (a *Api) writeError(c *gin.Context, httpStatus int, code, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}
