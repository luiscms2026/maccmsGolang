// Package portrait is the HTTP adapter for the D08 frontend member portrait
// endpoints (v11 app/api/controller/User.php uploadPortrait/removePortrait,
// app/api/route/route.php:270-271, reference/raw/trace.tsv V07601/V07684):
//
//	POST   /api/user/portrait   Upload (V07601, multipart `file`)
//	DELETE /api/user/portrait   Remove (V07684, idempotent)
//
// The business rules all live in the already-implemented service slice
// server/service/member/portrait (Service.Upload / Service.Delete, the v11
// UserPortraitService::upload / ::remove equivalent). This adapter only
// performs the v11 controller-level duties: resolve the authenticated member
// identity (bearerAuth, 401 for a guest), read the multipart `file` part once
// (a missing file part is validation_failed 422, mirroring the controller's
// `if (!$file instanceof UploadedFile) throw ValidationFailed`), delegate to
// the service, and emit the v11 front-end envelope.
//
// Error mapping (reference/raw/errors.tsv):
//
//	portrait_disabled       403   (user.portrait_status switch off)
//	upload_ext_forbidden    422
//	upload_too_large        422
//	upload_mime_mismatch    422
//	validation_failed       422
//	unauthenticated         401   (adapter auth gate)
//	internal_error          500   (unrecognised dependency failure)
//
// The frontend envelope mirrors v11 ApiResponse:
//
//	success {"status":"ok","data":{"portrait":"…","portrait_thumb":"…"},"trace_id":"…"} (200)
//	failure {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// The service slice owns the switch gate ordering (portrait_disabled before any
// file validation or write), the claimed-extension whitelist, the declared-size
// gate, the real-MIME sniff, the recode, the content-addressed annex write and
// the write-then-switch reference ordering, and the idempotent remove (which
// never reads the switch). The adapter never performs any of those checks
// itself and never touches the store, the annex ledger or the bucket.
//
// Authentication: the endpoint is bearerAuth (v11 route-level UserAuth
// middleware). The adapter never parses the token itself: the integrator
// injects a UserResolver (member token store + three-state re-check) and mounts
// InitRouter on the /api group with the member-auth middleware upstream. A nil
// resolver denies every request (401).
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the concrete member-auth UserResolver wiring (member
// token store + auth.Service.ResolveUser mapped to portrait.User), the
// production GORM user-table + annex-ledger Store adapter, the RustFS object
// bucket adapter, the real GD recoder (ImageRecoder) and the disk public-URL
// prefix (WithDiskURL) — all injected by the integrator. InitRouter exposes the
// route group for mounting and tests; this file does not register routes into
// the global router (shared wiring stays with the integrator).
package portrait

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"

	svcportrait "github.com/flipped-aurora/gin-vue-admin/server/service/member/portrait"
	"github.com/gin-gonic/gin"
)

// Endpoint path (v11 app/api/route/route.php:270-271).
const PortraitPath = "/api/user/portrait"

// maxMultipartMemory is the gin multipart memory threshold (bytes above spill
// to a temp buffer; the file size itself is enforced by the service as
// upload_too_large). The value matches the sibling jobs/upload adapter.
const maxMultipartMemory = 32 << 20

// Machine codes this adapter emits directly (shape/auth/internal). The
// portrait service error codes (portrait_disabled / upload_ext_forbidden /
// upload_too_large / upload_mime_mismatch / validation_failed) are owned by the
// service and mapped through svcportrait.Code.
const (
	codeValidationFailed = "validation_failed"
	codeUnauthenticated  = "unauthenticated"
	codeInternalError    = "internal_error"
)

// Service is the minimal slice of svcportrait.Service this adapter needs. A
// concrete *svcportrait.Service satisfies it; exposing only Upload and Delete
// keeps the adapter structurally unable to reach anything beyond the front-end
// portrait surface.
type Service interface {
	Upload(ctx context.Context, user svcportrait.User, file *svcportrait.File) (svcportrait.Out, error)
	Delete(ctx context.Context, user svcportrait.User) (svcportrait.Out, error)
}

// UserResolver resolves the authenticated member identity for a bearer-auth
// request, mirroring v11 UserAuthService::resolveRequestUser. A valid member
// session yields (user, true); an absent, malformed or expired token, or a
// pending/banned member, yields (zero, false) → 401. The concrete resolver
// (member token store + three-state re-check) is wired by the integrator. A
// nil resolver denies every request (401).
type UserResolver interface {
	ResolveUser(c *gin.Context) (u svcportrait.User, ok bool)
}

// Api is the HTTP adapter for POST/DELETE /api/user/portrait.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoints are
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("portrait: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the two endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware (the bearer
// token extraction + member resolution is the integrator's wiring); this
// adapter performs no token parsing of its own — it resolves identity through
// its UserResolver.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("user/portrait", api.Upload)
	group.DELETE("user/portrait", api.Delete)
}

// Upload handles POST /api/user/portrait (V07601): authenticate (401 for a
// guest), read the multipart `file` part (422 when absent), delegate to the
// service, and return {"portrait","portrait_thumb"} on success.
func (a *Api) Upload(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}
	file, ok := a.bindPortraitFile(c)
	if !ok {
		return
	}

	out, err := a.svc.Upload(c.Request.Context(), u, file)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"portrait": out.Portrait, "portrait_thumb": out.PortraitThumb})
}

// Delete handles DELETE /api/user/portrait (V07684): authenticate (401 for a
// guest) and delegate to the idempotent service remove. Success always returns
// {"portrait":"","portrait_thumb":""} (v11 ApiResponse::ok of the emptied
// pair), never 204.
func (a *Api) Delete(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}

	out, err := a.svc.Delete(c.Request.Context(), u)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"portrait": out.Portrait, "portrait_thumb": out.PortraitThumb})
}

// bindPortraitFile reads the multipart `file` part once and returns the
// svcportrait.File view (claimed filename, declared part size and raw bytes).
// A non-multipart body, a missing `file` part (including a plain form field of
// the same name, which PHP's request->file() would also return null for) or a
// read failure is validation_failed 422 — mirroring the controller's
// `if (!$file instanceof UploadedFile) throw ValidationFailed`. Any extra form
// fields are ignored (v11 uploadPortrait reads only `file`).
func (a *Api) bindPortraitFile(c *gin.Context) (*svcportrait.File, bool) {
	if err := c.Request.ParseMultipartForm(maxMultipartMemory); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, false
	}
	if c.Request.MultipartForm == nil || len(c.Request.MultipartForm.File["file"]) == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, false
	}
	fh := c.Request.MultipartForm.File["file"][0]
	data, err := readFileHeader(fh)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, false
	}
	return &svcportrait.File{Name: fh.Filename, Size: fh.Size, Data: data}, true
}

// readFileHeader reads the multipart file bytes once and releases the part.
func readFileHeader(fh *multipart.FileHeader) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// resolveUser resolves the member identity and enforces bearerAuth, returning
// false after writing the 401 failure response for a guest or a nil resolver
// (default deny).
func (a *Api) resolveUser(c *gin.Context) (svcportrait.User, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return svcportrait.User{}, false
	}
	u, ok := a.users.ResolveUser(c)
	if !ok || u.ID == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return svcportrait.User{}, false
	}
	return u, true
}

// writeServiceError maps the portrait service sentinel errors to v11 machine
// codes and HTTP statuses. portrait_disabled is 403 (the switch gate); every
// other known code is 422; anything unrecognised (a store/annex/bucket failure)
// is internal_error 500 and the underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := svcportrait.Code(err)
	switch code {
	case svcportrait.CodePortraitDisabled:
		a.writeError(c, http.StatusForbidden, code)
	case svcportrait.CodeUploadExtForbidden,
		svcportrait.CodeUploadTooLarge,
		svcportrait.CodeUploadMimeMismatch,
		svcportrait.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, code)
	default:
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
	}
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

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case codeValidationFailed:
		return "参数校验失败"
	case codeUnauthenticated:
		return "请先登录"
	case codeInternalError:
		return "服务器内部错误，请稍后再试"
	case svcportrait.CodePortraitDisabled:
		return "头像上传功能当前已关闭"
	case svcportrait.CodeUploadExtForbidden:
		return "该文件扩展名不在允许范围内"
	case svcportrait.CodeUploadMimeMismatch:
		return "文件内容与扩展名不符"
	case svcportrait.CodeUploadTooLarge:
		return "文件大小超过允许上限"
	default:
		return "内部错误"
	}
}
