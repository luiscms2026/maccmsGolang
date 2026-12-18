// Package asr is the HTTP adapter for the D14 member voice-transcription
// endpoint (v11 app/api/controller/MemberAi.php:91 transcribe(),
// app/api/route/route.php:245, reference/raw/trace.tsv V30501):
//
//	POST /api/ai/voice/transcriptions   (multipart: `file` / `language?` / `duration?`)
//
// It wires the already-delivered service slice server/service/ai/memberasr
// (Service.Transcribe, S1406 — the v11 MemberAsrService::transcribe
// equivalent) to gin. The adapter only performs the v11 controller-level
// duties: require the authenticated member identity (bearerAuth, 401 for a
// guest), shape-validate the multipart form (only `language`/`duration` form
// fields are allowed; `language` must be a single string; `duration` must be a
// decimal numeric string — rejecting "NaN"/"Inf"/hex-float — and the `file`
// part must appear at most once; an unknown/repeated field or a bad shape →
// 422 validation_failed), read the multipart `file` part once, delegate to the
// service, and emit the v11 front-end envelope.
//
// Every business rule lives in the service and is mapped here 1:1 by its
// machine code (memberasr.Code):
//
//	validation_failed         422  (empty/oversized audio, disallowed MIME, bad
//	                                language, bad duration — all reject-style,
//	                                no upstream call)
//	ai_asr_unavailable        503  (config.ai asr_endpoint/asr_secret unset)
//	ai_asr_busy               429  (in-flight above asr_concurrency)
//	ai_asr_failed             502  (upstream failed; quota refunded, no spend)
//	ai_daily_quota_exceeded   429  (site spend / daily-call budget exhausted)
//	ai_member_quota_exceeded  429  (member daily quota exhausted)
//	dependency_unavailable    503  (Valkey / budget read failure, fail closed)
//	unauthenticated           401  (adapter auth gate)
//	internal_error            500  (unrecognised dependency failure)
//
// Authentication: the endpoint requires login (v11 route-level UserAuth). The
// adapter never parses the token: the integrator injects a UserResolver and
// mounts InitRouter on the /api group with the member-auth middleware upstream.
// A nil resolver denies every request (401).
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the MemberWriteRateLimit middleware (v11 mounts it on the
// same route right after UserAuth — 429 ai_rate_limited — and it is the
// integrator's wiring, not this adapter's), the concrete member-auth
// UserResolver, and the production adapters for the `ai` config scope, the
// budget.Service, the member-quota adapter, the ASR client and the
// Valkey-backed gate — all injected by the integrator. InitRouter exposes the
// route group for mounting and tests; this file does not register routes into
// the global router (shared wiring stays with the integrator).
package asr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"

	memberasr "github.com/flipped-aurora/gin-vue-admin/server/service/ai/memberasr"
	"github.com/gin-gonic/gin"
)

// AsrPath is the endpoint path (v11 app/api/route/route.php:245).
const AsrPath = "/api/ai/voice/transcriptions"

// maxMultipartMemory is the gin multipart memory threshold (bytes above spill
// to a temp buffer; the file size itself is enforced by the service as
// validation_failed via asr_max_bytes). The value matches the sibling
// member/portrait adapter.
const maxMultipartMemory = 32 << 20

// Machine codes this adapter emits directly (shape/auth/internal). The ASR
// domain codes (validation_failed / ai_asr_unavailable / ai_asr_busy /
// ai_asr_failed / ai_daily_quota_exceeded / ai_member_quota_exceeded /
// dependency_unavailable) are owned by the service and mapped through
// memberasr.Code.
const (
	codeValidationFailed = "validation_failed"
	codeUnauthenticated  = "unauthenticated"
	codeInternalError    = "internal_error"
)

// numericDurationRe matches a decimal numeric string the way v11
// is_numeric($duration) does for the duration field, but narrowed to decimal
// notation only: an optional sign, digits with an optional single decimal
// point, and an optional exponent. It deliberately does NOT match "NaN",
// "Inf"/"Infinity" or hexadecimal/binary/octal literals ("0x1p2", "0x1A",
// "0b101", "0o17"). Go's strconv.ParseFloat would otherwise silently accept
// "NaN"/"Inf"/hex-float strings, and a NaN would slip through the service's
// `duration <= 0 || duration > max` range check (both comparisons are false
// for NaN), reaching the quota/upstream path unvalidated. Rejecting them at the
// controller keeps the reject-style 422 contract fail-closed.
var numericDurationRe = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// Service is the minimal slice of memberasr.MemberAsrService this adapter
// needs. A concrete *memberasr.Service satisfies it; exposing only Transcribe
// keeps the adapter structurally unable to reach anything beyond the
// voice-transcription surface.
type Service interface {
	Transcribe(ctx context.Context, userID int64, audio []byte, language *string, duration *float64) (memberasr.AsrResult, error)
}

// UserResolver resolves the authenticated member identity for a bearer-auth
// request, mirroring v11 UserAuthService::resolveRequestUser. A valid member
// session yields (userID, true); an absent, malformed or expired token, or a
// pending/banned member, yields (0, false) → 401. The concrete resolver is
// wired by the integrator. A nil resolver denies every request (401).
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// Api is the HTTP adapter for POST /api/ai/voice/transcriptions.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoint is
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("asr: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the endpoint onto the given router group. The caller owns
// the group prefix (normally /api) and any upstream middleware (the bearer
// token extraction + member resolution, and the MemberWriteRateLimit
// middleware, are the integrator's wiring); this adapter performs no token
// parsing of its own — it resolves identity through its UserResolver.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai/voice/transcriptions", api.Transcribe)
}

// Transcribe handles POST /api/ai/voice/transcriptions (V30501): authenticate
// (401 for a guest), shape-validate the multipart form and read the `file`
// part (422 for a bad shape), delegate to the service, and return
// {"text":"…"} on success.
func (a *Api) Transcribe(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	audio, language, duration, ok := a.bind(c)
	if !ok {
		return
	}

	out, err := a.svc.Transcribe(c.Request.Context(), userID, audio, language, duration)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, out)
}

// resolveUser resolves the member identity and enforces bearerAuth, returning
// false after writing the 401 failure response for a guest or a nil resolver
// (default deny).
func (a *Api) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return 0, false
	}
	uid, ok := a.users.ResolveUser(c)
	if !ok || uid == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return 0, false
	}
	return int64(uid), true
}

// bind parses and shape-validates the multipart request, mirroring v11
// MemberAi::transcribe's controller-level checks, and returns the raw audio
// bytes plus the optional language/duration pointers. It returns false after
// writing a 422 response.
//
// The controller rejects any POST form field other than `language`/`duration`
// (v11 `array_diff_key($post, ['language'=>true,'duration'=>true])`), a
// repeated field (not a single string), a non-string language, and a duration
// that is not a decimal numeric string (v11 `is_numeric($duration)`, narrowed
// to reject NaN/Inf/hex-float which Go's ParseFloat would accept). A repeated
// `file` part is likewise rejected (v11 `request->file('file')` returns an
// array for a repeated field, and `instanceof UploadedFile` is false → 422).
// The service then owns the real domain validation (size / MIME / language
// shape / duration range).
func (a *Api) bind(c *gin.Context) (audio []byte, language *string, duration *float64, ok bool) {
	if err := c.Request.ParseMultipartForm(maxMultipartMemory); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, nil, nil, false
	}
	form := c.Request.MultipartForm
	if form == nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, nil, nil, false
	}

	// Only the two optional form fields are allowed; a repeated field is not a
	// single string (v11 `!is_string`) → 422.
	for key, vals := range form.Value {
		if key != "language" && key != "duration" {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return nil, nil, nil, false
		}
		if len(vals) != 1 {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return nil, nil, nil, false
		}
	}

	if vals, present := form.Value["language"]; present {
		lang := vals[0]
		language = &lang
	}
	if vals, present := form.Value["duration"]; present {
		// v11 `is_numeric($duration)` then `(float)$duration`. Reject anything
		// that is not a finite decimal numeric string — "NaN"/"Inf"/"Infinity"
		// and hex/binary/octal literals — so a NaN can never reach the
		// service's range check (both `<= 0` and `> max` are false for NaN).
		// The range itself (0 < duration ≤ asr_max_seconds) is the service's job.
		raw := vals[0]
		if !numericDurationRe.MatchString(raw) {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return nil, nil, nil, false
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return nil, nil, nil, false
		}
		duration = &f
	}

	// Read the `file` part once. A repeated `file` part is 422 (v11 array →
	// not an UploadedFile); a missing `file` part yields nil audio, which the
	// service rejects as validation_failed (v11 `$file === null` → 422).
	files := form.File["file"]
	if len(files) > 1 {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, nil, nil, false
	}
	if len(files) == 0 {
		return nil, language, duration, true
	}
	data, err := readFileHeader(files[0])
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, nil, nil, false
	}
	return data, language, duration, true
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

// writeServiceError maps the memberasr service sentinel codes to v11 machine
// codes and HTTP statuses. validation_failed is 422; ai_asr_unavailable and
// dependency_unavailable are 503; ai_asr_busy, ai_daily_quota_exceeded and
// ai_member_quota_exceeded are 429; ai_asr_failed is 502; anything
// unrecognised (a programming error or an unwrapped store failure) is
// internal_error 500 and the underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch memberasr.Code(err) {
	case memberasr.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, memberasr.CodeValidationFailed)
	case memberasr.CodeUnavailable:
		a.writeError(c, http.StatusServiceUnavailable, memberasr.CodeUnavailable)
	case memberasr.CodeBusy:
		a.writeError(c, http.StatusTooManyRequests, memberasr.CodeBusy)
	case memberasr.CodeFailed:
		a.writeError(c, http.StatusBadGateway, memberasr.CodeFailed)
	case memberasr.CodeDailyQuotaExceeded:
		a.writeError(c, http.StatusTooManyRequests, memberasr.CodeDailyQuotaExceeded)
	case memberasr.CodeMemberQuotaExceeded:
		a.writeError(c, http.StatusTooManyRequests, memberasr.CodeMemberQuotaExceeded)
	case memberasr.CodeDependencyUnavailable:
		a.writeError(c, http.StatusServiceUnavailable, memberasr.CodeDependencyUnavailable)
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
	case memberasr.CodeUnavailable:
		return "语音转写暂不可用"
	case memberasr.CodeBusy:
		return "语音转写并发已达上限，请稍后再试"
	case memberasr.CodeFailed:
		return "语音转写失败，请稍后再试"
	case memberasr.CodeDailyQuotaExceeded:
		return "该 AI 功能今日调用次数已达配额上限，请明天再试或联系管理员提高配额"
	case memberasr.CodeMemberQuotaExceeded:
		return "今日 AI 用量已用完，请明天再试"
	case memberasr.CodeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "内部错误"
	}
}
