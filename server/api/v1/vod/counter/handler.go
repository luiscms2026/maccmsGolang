// Package counter is the HTTP adapter for the D02 「播放计数与顶踩/评分」
// public hit-count endpoint (v11 app/api/controller/Vod.php::hit → POST
// /api/vods/{id}/hit, reference/raw/routes.tsv:647, trace.tsv V15881,
// openapi.tsv:217 apiVodHit). It maps the already-implemented service slice
// server/service/vod/counter (VodCounterService::hit) onto the frontend route:
//
//	POST /api/vods/:id/hit  (无鉴权)
//
// The business rules all live in the reused service slice: only a visible film
// (status==1 AND recycled_at IS NULL) is counted, everything else — a missing
// id, a status=0/2/3/4 film, or a recycled status=1 film — is a single 404
// not_found (v11 does not distinguish "not exists" from "exists but invisible").
// On success the response body carries the four-segment snapshot
// {hits, hits_day, hits_week, hits_month} — the counter.Roll echo computed from
// the persisted snapshot read BEFORE the buffered increment, plus the pending
// buffered increment, plus this hit — with HTTP 200 and a body (the stale "204
// no body" comment is corrected by domains/02-vod.md §G.4 and
// tests/Feature/VodCounterHttpTest.php).
//
// This adapter only performs the v11 controller-level duties: parse the :id
// path parameter (the route pattern is \d+, so a non-digit id is a route miss
// → 404, not 422), call the service, map its sentinel errors to HTTP
// (not_found → 404, any storage failure → 500 internal_error), and render the
// frontend-native envelope {"status":"ok","data":…,"trace_id":"…"} /
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}.
//
// The counter.Service is injected (it carries no DB/Valkey/network state of its
// own); production wiring constructs it over counterstore.GormVisibilityStore +
// counterstore.GormSnapshotStore (the real vod table) plus the 16-domain Valkey
// CounterBuffer, and hands it here. This file does not register routes into the
// global router; InitRouter exposes the route group for mounting and tests.
package counter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"

	svccounter "github.com/flipped-aurora/gin-vue-admin/server/service/vod/counter"
	"github.com/gin-gonic/gin"
)

// HitCounter is the click-count slice this adapter needs. A concrete
// *svccounter.Service satisfies it (Hit is the request path; HitTotal and the
// Flusher are not routed here — the legacy detail_inc_hits entry and the
// buffer-flush are wired elsewhere).
type HitCounter interface {
	Hit(ctx context.Context, id int64) (svccounter.Counts, error)
}

// Api is the HTTP adapter for POST /api/vods/{id}/hit. It carries no
// actor/auth dependency: the endpoint is unauthenticated (v11 api route,
// reference/raw/routes.tsv:647 has no Auth middleware).
type Api struct {
	hit HitCounter
}

// NewApi builds the adapter. hit is required (a nil one is a programming
// error, panicking here exactly like the sibling public adapters do for their
// core service).
func NewApi(hit HitCounter) *Api {
	if hit == nil {
		panic("vod/counter: nil HitCounter")
	}
	return &Api{hit: hit}
}

// InitRouter mounts the public vod hit endpoint onto the given router group.
// The caller owns the /api group prefix and must add no authentication
// middleware upstream.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("vods/:id/hit", api.Hit)
}

// Hit handles POST /api/vods/{id}/hit. A non-numeric id is a route miss
// (v11 \d+ pattern) → 404 not_found; a visible film returns 200 with the
// four-segment snapshot {hits, hits_day, hits_week, hits_month}; an invisible
// or missing film is a single 404 not_found (the service's ErrNotFound). Any
// other service error (a storage failure) is 500 internal_error, never echoing
// the underlying error text.
func (a *Api) Hit(c *gin.Context) {
	tid := traceID(c)
	id, ok := parsePathID(c, tid)
	if !ok {
		return
	}
	counts, err := a.hit.Hit(c.Request.Context(), id)
	if err != nil {
		// counter.Code returns "not_found" for a missing/invisible film and ""
		// for a real storage failure.
		if svccounter.Code(err) == svccounter.CodeNotFound {
			writeError(c, http.StatusNotFound, codeNotFound, tid)
			return
		}
		writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}
	writeOK(c, toHitDTO(counts), tid)
}

// hitDTO is the wire shape of the hit response body — the OpenAPI HitCounts
// schema (hits, hits_day, hits_week, hits_month), snake_case keys, no hits_at.
type hitDTO struct {
	Hits      uint32 `json:"hits"`
	HitsDay   uint32 `json:"hits_day"`
	HitsWeek  uint32 `json:"hits_week"`
	HitsMonth uint32 `json:"hits_month"`
}

// toHitDTO maps the service echo onto the wire shape.
func toHitDTO(c svccounter.Counts) hitDTO {
	return hitDTO{Hits: c.Hits, HitsDay: c.HitsDay, HitsWeek: c.HitsWeek, HitsMonth: c.HitsMonth}
}

// Machine codes for the endpoint (v11 ErrorCode values).
const (
	codeNotFound      = "not_found"
	codeInternalError = "internal_error"
)

// parsePathID parses the :id path parameter. v11 declares the route with
// pattern \d+ (app/api/route/route.php:110), so a non-digit id does not match
// the route at all → 404 not_found (the framework 404, distinct from a missing
// row). A digit-only id is parsed as a positive int64 and handed to the
// service, which 404s when no visible row exists (id=0 included).
func parsePathID(c *gin.Context, tid string) (int64, bool) {
	raw := c.Param("id")
	if raw == "" {
		writeError(c, http.StatusNotFound, codeNotFound, tid)
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			writeError(c, http.StatusNotFound, codeNotFound, tid)
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		writeError(c, http.StatusNotFound, codeNotFound, tid)
		return 0, false
	}
	return n, true
}

// validTraceID reports whether v is exactly 32 lowercase hex chars (the v11
// trace id shape).
func validTraceID(v string) bool {
	if len(v) != 32 {
		return false
	}
	for i := 0; i < len(v); i++ {
		ch := v[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); validTraceID(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id header.
func writeOK(c *gin.Context, data any, tid string) {
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with
// a correct HTTP status and the X-Trace-Id header. The message is fixed and
// generic — the underlying error text is never echoed, so no internal detail
// leaks into the response.
func writeError(c *gin.Context, httpStatus int, code, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  publicMessageForCode(code),
		"trace_id": tid,
	})
}

// publicMessageForCode returns the zh-Hans message for a machine code.
func publicMessageForCode(code string) string {
	switch code {
	case codeNotFound:
		return "请求的资源不存在"
	default:
		return "服务器内部错误，请稍后再试"
	}
}
