// Package configtest is the HTTP adapter for the D01 admin config channel-test
// endpoints (01-admin.md A10, reference/raw/routes.tsv 370/372):
//
//	POST /admin/config/mail/test  MailTest — mail.Service.TestConnection
//	POST /admin/config/sms/test   SmsTest  — sms.Service.TestConnection
//
// Both endpoints only echo the service's TestResult as {ok, reason}; they never
// echo credentials (host, username, password, access-key, secret, sign name are
// unreachable by construction — the wire view has exactly two fields). The
// connection test is synchronous and writes nothing: it never enqueues a job
// and never writes a msg row.
//
// Authorization is config.update|config_scope.mail (mail) / config.update|
// config_scope.sms (sms), resolved through the injected Authorizer — the same
// cmsadmin.Authorizer boundary as the /admin/config/:scope adapter, so the
// shared PointAuthorizer already implements the coarse-point + scope-point +
// "*" semantics. A nil Authorizer denies everything (default deny) and the
// service is never reached, so a denied request has no side effect.
//
// The admin identity for the per-admin test-connection rate limit is resolved
// through the injected AdminIDResolver (defaulting to the JWT claims set by
// middleware.JWTAuth). This file does not register routes into the global
// router (shared wiring stays with the integrator); InitRouter exposes the
// route group for mounting and tests.
package configtest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
)

// Request-shape bounds mirroring v11 MailAdminTestValidate / SmsAdminTestValidate.
const (
	// mailToMaxLen mirrors MailAdminTestValidate to.max (150 chars).
	mailToMaxLen = 150
	// smsTemplateCodeMaxLen mirrors SmsAdminTestValidate template_code.max (64 chars).
	smsTemplateCodeMaxLen = 64
)

// smsToRe mirrors SmsAdminTestValidate to.regex: 5-20 digits.
var smsToRe = regexp.MustCompile(`^\d{5,20}$`)

// MailTester is the minimal slice of mail.Service this adapter needs: the
// synchronous connection test. A concrete *mail.Service satisfies it; defining
// the interface here keeps the adapter decoupled from the service's full
// surface.
type MailTester interface {
	TestConnection(ctx context.Context, adminID int64, to *string) (*mail.TestResult, error)
}

// SmsTester is the minimal slice of sms.Service this adapter needs.
type SmsTester interface {
	TestConnection(ctx context.Context, adminID int64, to, templateCode string, params map[string]string) (sms.TestResult, error)
}

// AdminIDResolver resolves the current admin's id from the request, used only
// as the per-admin test-connection rate-limit identity. The production wiring
// reads the JWT claims set by middleware.JWTAuth (via utils.GetUserID); tests
// supply a synthetic one.
type AdminIDResolver interface {
	AdminID(c *gin.Context) int64
}

// claimsAdminID is the default AdminIDResolver: the admin id from the JWT
// claims the upstream JWTAuth middleware stored on the request.
type claimsAdminID struct{}

func (claimsAdminID) AdminID(c *gin.Context) int64 { return int64(utils.GetUserID(c)) }

// Api is the HTTP adapter for the two /admin/config/*/test endpoints.
type Api struct {
	mail       MailTester
	sms        SmsTester
	authorizer cmsadmin.Authorizer
	adminID    AdminIDResolver
}

// NewApi builds the adapter. authorizer may be nil to force default deny; adminID
// may be nil to read the JWT claims. A nil mail or sms tester is a programming
// error surfaced as 500 on first use (the endpoint is unusable without its
// service).
func NewApi(mailTester MailTester, smsTester SmsTester, authorizer cmsadmin.Authorizer, adminID AdminIDResolver) *Api {
	if adminID == nil {
		adminID = claimsAdminID{}
	}
	return &Api{mail: mailTester, sms: smsTester, authorizer: authorizer, adminID: adminID}
}

// InitRouter mounts the two channel-test endpoints onto the given router group.
// The caller owns the group prefix (normally /admin) and the upstream
// JWTAuth + identity middleware; this adapter performs the permission check
// through its Authorizer, never by reading claims itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("config/mail/test", api.MailTest)
	group.POST("config/sms/test", api.SmsTest)
}

// testResultView is the wire shape: exactly {ok, reason}, never credentials.
type testResultView struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
}

// MailTest handles POST /admin/config/mail/test. Order mirrors v11 Config::
// testMail: permission (403) -> shape (422) -> mail.Service.TestConnection
// (which does the per-admin rate limit, driver-not-configured, SSRF and send).
// The response data is only {ok, reason}.
func (a *Api) MailTest(c *gin.Context) {
	if !a.allowed(c, "mail") {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	to, ok := a.bindMailBody(c)
	if !ok {
		return
	}
	if a.mail == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.mail.TestConnection(c.Request.Context(), a.adminID.AdminID(c), to)
	if err != nil {
		a.writeMailError(c, err)
		return
	}
	response.OkWithData(testResultView{OK: res.OK, Reason: res.Reason}, c)
}

// SmsTest handles POST /admin/config/sms/test. Order mirrors v11 Config::
// testSms: permission (403) -> shape incl. unknown-key rejection (422) ->
// sms.Service.TestConnection (rate limit, driver resolution, send). The
// response data is only {ok, reason}.
func (a *Api) SmsTest(c *gin.Context) {
	if !a.allowed(c, "sms") {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	to, templateCode, params, ok := a.bindSmsBody(c)
	if !ok {
		return
	}
	if a.sms == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.sms.TestConnection(c.Request.Context(), a.adminID.AdminID(c), to, templateCode, params)
	if err != nil {
		a.writeSmsError(c, err)
		return
	}
	response.OkWithData(testResultView{OK: res.OK, Reason: res.Reason}, c)
}

// allowed resolves the authorization boundary, defaulting to deny when no
// authorizer is wired. scope is "mail" or "sms", so the authorizer checks
// config.update (coarse) or config_scope.<scope> (scope point), plus "*".
func (a *Api) allowed(c *gin.Context, scope string) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, cmsadmin.ActionUpdate, scope)
}

// bindMailBody parses the optional mail-test body. v11 testMail treats an
// absent or empty `to` as "use config.mail.test_to" (nil here), and a
// non-empty `to` must be at most 150 chars (email format is validated by the
// service, which does so before the rate limit). ok=false after a 422.
func (a *Api) bindMailBody(c *gin.Context) (*string, bool) {
	body, ok := a.readBody(c)
	if !ok {
		return nil, false
	}
	var raw struct {
		To *string `json:"to"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &raw); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
	}
	if raw.To == nil || *raw.To == "" {
		return nil, true
	}
	if utf8.RuneCountInString(*raw.To) > mailToMaxLen {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return raw.To, true
}

// bindSmsBody parses and validates the sms-test body (v11 SmsAdminTestValidate
// + the controller's array_diff_key unknown-key rejection): only to/
// template_code/params are allowed; to is 5-20 digits; template_code is
// non-empty and <=64 chars; params is an optional string->string object.
// ok=false after a 422.
func (a *Api) bindSmsBody(c *gin.Context) (to, templateCode string, params map[string]string, ok bool) {
	body, readOK := a.readBody(c)
	if !readOK {
		return "", "", nil, false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", "", nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", "", nil, false
	}
	for k := range raw {
		switch k {
		case "to", "template_code", "params":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", "", nil, false
		}
	}
	if v, exists := raw["to"]; exists {
		if err := json.Unmarshal(v, &to); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", "", nil, false
		}
	}
	if v, exists := raw["template_code"]; exists {
		if err := json.Unmarshal(v, &templateCode); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", "", nil, false
		}
	}
	if v, exists := raw["params"]; exists {
		if err := json.Unmarshal(v, &params); err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", "", nil, false
		}
	}
	if !smsToRe.MatchString(to) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", "", nil, false
	}
	if templateCode == "" || utf8.RuneCountInString(templateCode) > smsTemplateCodeMaxLen {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", "", nil, false
	}
	return to, templateCode, params, true
}

// readBody reads the request body once and returns it; an empty body yields
// a nil slice (so binders can treat "no body" as "no fields"). ok=false after
// a 422 for a read failure.
func (a *Api) readBody(c *gin.Context) ([]byte, bool) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, true
	}
	return body, true
}

// writeMailError maps the mail.Service TestConnection errors to v11 machine
// codes and HTTP statuses. TestConnection only surfaces validation_failed,
// too_many_requests and infrastructure errors (config read / guard fallthrough)
// as errors; not_configured / host_blocked / timeout / client_error /
// server_error / connection_failed / test_environment_blocked are already
// folded into TestResult by the service.
func (a *Api) writeMailError(c *gin.Context, err error) {
	switch mail.Code(err) {
	case mail.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case mail.CodeTooManyRequests:
		a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁，请稍后再试")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeSmsError maps the sms.Service TestConnection errors. TestConnection
// only surfaces too_many_requests and infrastructure errors (config read) as
// errors; not_configured / driver_invalid / host_blocked / timeout /
// client_error / server_error / connection_failed are already folded into
// TestResult by the service.
func (a *Api) writeSmsError(c *gin.Context, err error) {
	switch sms.Code(err) {
	case sms.CodeTooManyRequests:
		a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁，请稍后再试")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, mirroring
// ConfigApi.writeError.
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
