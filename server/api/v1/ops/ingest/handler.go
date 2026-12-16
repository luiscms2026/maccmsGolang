// Package ingest is the HTTP adapter for the D15 anonymous front-end beacon
// endpoints `POST /api/pv`, `POST /api/heartbeat` and `POST /api/events`
// (v11 app/api/controller/Analytics.php, reference/raw/trace.tsv
// V32366/V32458/V32526). It wires the already-delivered
// AnalyticsIngestService (service/ops/ingest) to gin: each handler decodes the
// raw JSON body with the service's DecodePV / DecodeHeartbeat / DecodeEvents,
// calls the matching RecordPV / RecordHeartbeat / RecordEvents, and maps the
// service's machine code (ingest.Code) to the v11 front-end envelope:
//
//	200  {"status":"ok","data":{...},"trace_id":"..."}
//	422  {"status":"error","error":"validation_failed","message":"...","trace_id":"..."}
//	429  {"status":"error","error":"too_many_requests","message":"...","trace_id":"..."}
//
// The three endpoints are public (anonymous): there is no admin JWT / Casbin
// boundary here, exactly like v11 where /api/pv|heartbeat|events live in the
// public api group with no auth. Route registration is left to the integrator
// (shared routing stays out of this package); InitIngestRouter exposes the
// route group for mounting and tests.
//
// The client IP used for rate limiting is the connection-level RemoteAddr
// (c.RemoteIP), never a forwarded header. v11 ClientIp::resolve defaults to
// trusting no reverse proxy (it only consults X-Forwarded-For when REMOTE_ADDR
// matches the trusted-proxy list); trusting a caller-supplied X-Forwarded-For
// here would let an anonymous caller rotate the header and bypass the
// source-IP bucket. The integrator may add proxy-aware IP resolution upstream
// if the deployment configures a trusted-proxy list.
package ingest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	ingestsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/ingest"
	"github.com/gin-gonic/gin"
)

// Beacon paths (v11 api route: /api/pv, /api/heartbeat, /api/events). The
// integrator mounts InitIngestRouter on the public group (router-prefix is "");
// keeping the paths constant here lets the HTTP contract test exercise the
// exact URLs the front-end beacon sends to.
const (
	PvPath        = "/api/pv"
	HeartbeatPath = "/api/heartbeat"
	EventsPath    = "/api/events"
)

// maxRequestBodyBytes bounds the JSON request body accepted by the public
// beacon. It comfortably covers the events batch cap (DefaultConfig
// BatchMaxBytes = 65536) plus the JSON envelope; a larger body is rejected as
// validation_failed before decoding, so a hostile caller cannot force an
// unbounded read.
const maxRequestBodyBytes = 1 << 20 // 1 MiB

// IngestApi is the HTTP adapter for the anonymous beacon endpoints.
type IngestApi struct {
	svc        *ingestsvc.Service
	retryAfter int
}

// NewIngestApi builds the adapter. svc is required (a nil svc panics
// immediately — the endpoints are never usable without the ingest service).
// cfg supplies the rate window used for the 429 Retry-After header and must be
// the same Config the service was built with (the service's guardRate window).
func NewIngestApi(svc *ingestsvc.Service, cfg ingestsvc.Config) *IngestApi {
	if svc == nil {
		panic("ingest: nil AnalyticsIngestService")
	}
	retryAfter := cfg.RateWindowSec
	if retryAfter < 1 {
		retryAfter = 60
	}
	return &IngestApi{svc: svc, retryAfter: retryAfter}
}

// InitIngestRouter mounts the three anonymous beacon endpoints onto the given
// router group. The caller owns the group prefix and any middleware upstream;
// this package adds no authentication boundary (公开组).
func InitIngestRouter(group *gin.RouterGroup, api *IngestApi) {
	group.POST("api/pv", api.PV)
	group.POST("api/heartbeat", api.Heartbeat)
	group.POST("api/events", api.Events)
}

// okEnvelope is the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} (docs/contracts/conventions.md §2).
type okEnvelope struct {
	Status  string `json:"status"`
	Data    any    `json:"data"`
	TraceID string `json:"trace_id"`
}

// errorEnvelope is the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"…","trace_id":"…"}.
type errorEnvelope struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Message string `json:"message"`
	TraceID string `json:"trace_id"`
}

// sessionData is the pv/heartbeat response data (v11 {session_id}).
type sessionData struct {
	SessionID string `json:"session_id"`
}

// eventsData is the events response data (v11 {session_id, accepted}).
type eventsData struct {
	SessionID string `json:"session_id"`
	Accepted  int    `json:"accepted"`
}

// PV handles POST /api/pv. It decodes the body (whitelist
// session_id/route/content_ref/source), records one pageview and returns
// {session_id} on 200.
func (a *IngestApi) PV(c *gin.Context) {
	raw, ok := a.readBody(c)
	if !ok {
		return
	}
	req, err := ingestsvc.DecodePV(json.RawMessage(raw))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	res, err := a.svc.RecordPV(c.Request.Context(), c.RemoteIP(), c.Request.UserAgent(), req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, sessionData{SessionID: res.SessionID})
}

// Heartbeat handles POST /api/heartbeat. It decodes the body (whitelist
// session_id/route), records one ordinary pageview (v11 recordHeartbeat) and
// returns {session_id} on 200.
func (a *IngestApi) Heartbeat(c *gin.Context) {
	raw, ok := a.readBody(c)
	if !ok {
		return
	}
	req, err := ingestsvc.DecodeHeartbeat(json.RawMessage(raw))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	res, err := a.svc.RecordHeartbeat(c.Request.Context(), c.RemoteIP(), c.Request.UserAgent(), req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, sessionData{SessionID: res.SessionID})
}

// Events handles POST /api/events. It decodes the body (whitelist
// session_id/events), validates and records the batch and returns
// {session_id, accepted} on 200.
func (a *IngestApi) Events(c *gin.Context) {
	raw, ok := a.readBody(c)
	if !ok {
		return
	}
	req, err := ingestsvc.DecodeEvents(json.RawMessage(raw))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	res, err := a.svc.RecordEvents(c.Request.Context(), c.RemoteIP(), c.Request.UserAgent(), req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, eventsData{SessionID: res.SessionID, Accepted: res.Accepted})
}

// readBody reads the raw request body once, capping it at maxRequestBodyBytes.
// An empty body or a body over the cap is rejected as validation_failed (the
// v11 controllers reject every malformed body with the single machine code).
// It returns ok=false after writing the failure response.
func (a *IngestApi) readBody(c *gin.Context) ([]byte, bool) {
	// LimitReader with a one-past-the-cap limit lets us distinguish "over cap"
	// from a normal read without the double-write http.MaxBytesReader causes.
	data, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRequestBodyBytes+1))
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	if len(data) > maxRequestBodyBytes {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return data, true
}

// writeServiceError maps the ingest service's machine code to the v11 HTTP
// status and failure envelope. The message is a fixed localized string — the
// underlying error text is never echoed, so no internal detail leaks.
func (a *IngestApi) writeServiceError(c *gin.Context, err error) {
	switch ingestsvc.Code(err) {
	case ingestsvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case ingestsvc.CodeTooManyRequests:
		c.Header("Retry-After", strconv.Itoa(a.retryAfter))
		a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁，请稍后再试")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeOK emits the v11 front-end success envelope with a 200 status.
func (a *IngestApi) writeOK(c *gin.Context, data any) {
	traceID := resolveTraceID(c)
	c.Header("X-Trace-Id", traceID)
	c.JSON(http.StatusOK, okEnvelope{Status: "ok", Data: data, TraceID: traceID})
}

// writeError emits the v11 front-end failure envelope with the given HTTP
// status and machine code.
func (a *IngestApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	traceID := resolveTraceID(c)
	c.Header("X-Trace-Id", traceID)
	c.AbortWithStatusJSON(httpStatus, errorEnvelope{
		Status:  "error",
		Error:   code,
		Message: msg,
		TraceID: traceID,
	})
}

// traceIDPatternLength is the fixed length of a v11 trace id (32 lowercase hex
// chars, conventions.md §2).
const traceIDPatternLength = 32

// resolveTraceID mirrors v11 TraceId::resolve: reuse the request header
// X-Trace-Id when it is exactly 32 lowercase hex chars, otherwise generate a
// fresh one. It is called once per handler (in writeOK/writeError), so the
// header and the envelope body always agree.
func resolveTraceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); isValidTraceID(v) {
		return v
	}
	return generateTraceID()
}

// isValidTraceID reports whether s matches the v11 pattern \A[0-9a-f]{32}\z
// (strict: 32 lowercase hex chars, no trailing newline).
func isValidTraceID(s string) bool {
	if len(s) != traceIDPatternLength {
		return false
	}
	for i := 0; i < traceIDPatternLength; i++ {
		ch := s[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// generateTraceID returns a random 32-char lowercase-hex trace id (v11
// bin2hex(random_bytes(16))). crypto/rand failure is unrecoverable here.
func generateTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("ingest: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}
