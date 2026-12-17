// Package share is the HTTP adapter for the D11 public share endpoint
// `POST /api/share` (v11 app/api/controller/Share.php:34,
// app/api/route/route.php:387, reference/raw/trace.tsv V32320). It parses and
// validates the request body, resolves the authenticated member identity,
// delegates to the already-implemented service/social/share.Service.Store and
// emits the v11 front-end success/failure semantics.
//
// Request contract (v11 ShareCreateValidate + Share::store):
//
//   - the body white-list is exactly mid / rid / platform — any extra key is
//     422 validation_failed (array_diff_key);
//   - mid is required, an integer, and one of the shareable modules
//     1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga (the same
//     whitelist enforced by service/social/share.IsKnownMid);
//   - rid is required, an integer, strictly positive and within int32 (the
//     share_log.rid column type) — a wrong JSON type, 0, a negative value or
//     an out-of-range number is 422 validation_failed;
//   - platform is required and one of weixin/qq/weibo/douyin/qzone/other
//     (a fixed enum, not free text, so the admin list stays groupable);
//   - a wrong JSON type, a body over maxShareBodyBytes or a trailing second
//     JSON document are 422 validation_failed.
//
// Authentication is required. The UserResolver resolves the member identity;
// an absent/invalid/expired token or a pending/banned member maps to 401
// unauthenticated. A nil resolver denies everything (default deny), so the
// adapter can never succeed without a wired resolver. Rejecting anonymous
// shares is deliberate: share_log's per-day dedup unique key
// uk_user_content_day(user_id, mid, rid, share_date) distinguishes members
// only by user_id, and collapsing every guest to user_id=0 would make the
// first guest of the day claim the dedup bucket for every other guest (the
// unique index would silently drop everyone else's share) — the same login
// requirement v11 applies to danmaku/chatroom/pm/follow/dynamic.
//
// Error mapping (service/social/share.Service.Store):
//
//   - unauthenticated 401 — anonymous share (nil viewer);
//   - validation_failed 422 — unknown mid;
//   - any other error (the persistence upsert or the vod_share_count counter
//     failure, surfaced not swallowed) → 500 internal_error; the underlying
//     error text is never echoed.
//
// On success the handler emits 204 No Content with the X-Trace-Id response
// header and no body (v11 ApiResponse::noContent). The stored ip is the
// connection-level RemoteAddr (c.RemoteIP), never a caller-supplied forwarded
// header — v11 ClientIp::resolve defaults to trusting no reverse proxy, and a
// caller-rotatable X-Forwarded-For must not be stored as the share source.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the
// per-user rate limit (config.share.timespan via SocialRateLimiter → the 429
// too_many_requests status in trace.tsv), the task-progress increment and the
// type=share dynamic record (both v11 ShareService::store side-effects owned
// by other slices), the member-auth UserResolver concrete wiring (member token
// store + auth.Service.ResolveUser), the vod_share_count CounterBuffer
// registration + flusher (16-jobs / vod counter), the casbin share.read /
// share.delete permission points, and the global route registration. This file
// does not register routes into the global router; InitRouter exposes the
// route group for mounting and tests.
package share

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"

	sharesvc "github.com/flipped-aurora/gin-vue-admin/server/service/social/share"
	"github.com/gin-gonic/gin"
)

// SharePath is the frontend share endpoint path (v11 route.php:387).
const SharePath = "/api/share"

// maxShareBodyBytes bounds the JSON request body read by this handler. The
// real payload is three small scalar fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded
// read.
const maxShareBodyBytes = 1 << 20 // 1 MiB

// Service is the minimal slice of share.Service this adapter needs: the
// per-day dedup and counter accumulation of a single share. A concrete
// *share.Service satisfies it; exposing only Store keeps the adapter
// structurally unable to reach the admin list/delete surfaces (those belong to
// a separate cmsadmin adapter).
type Service interface {
	Store(ctx context.Context, viewer *sharesvc.Viewer, ip string, req sharesvc.Request) error
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check, auth.Service.ResolveUser) is wired by the integrator;
// member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// Api is the HTTP adapter for POST /api/share.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoint is
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("share: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts POST /api/share onto the given router group. The caller
// owns the /api group prefix and any upstream middleware (the bearer token
// extraction + member resolution is the integrator's wiring); this adapter
// performs no token parsing of its own. No authentication middleware may be
// added upstream — the endpoint is public and the login requirement is
// enforced here (v11 Share.php carries no UserAuth middleware; the service
// rejects anonymous shares internally).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("share", api.Store)
}

// shareRequest is the strict request DTO. All three fields are pointer-typed
// so an absent key is distinguishable from a present-but-invalid one (both are
// 422, but for different v11 rules: missing → require, wrong type → integer/in).
type shareRequest struct {
	MID      *int64  `json:"mid"`
	RID      *int64  `json:"rid"`
	Platform *string `json:"platform"`
}

// Store handles POST /api/share. It resolves the member identity (401 when
// unauthenticated), binds and validates the body (validation_failed 422 for
// unknown keys, wrong types, or an invalid mid/rid/platform), delegates the
// atomic per-day upsert + counter to the service and maps the service sentinel
// errors to the v11 machine codes. Success is 204 No Content.
func (a *Api) Store(c *gin.Context) {
	var userID int64
	var ok bool
	if a.users != nil {
		userID, ok = a.users.ResolveUser(c)
	}
	// ok=false is an anonymous/banned/pending submitter; userID<=0 is the
	// guest sentinel (share_log.user_id=0). Either must not reach the store,
	// or a user_id=0 row would pollute the per-day dedup unique index — every
	// later guest share of the same content would be silently dropped as a
	// duplicate of the first. Both map to 401 unauthenticated.
	if !ok || userID <= 0 {
		a.writeError(c, http.StatusUnauthorized, sharesvc.CodeUnauthenticated)
		return
	}

	req, err := bindShareRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, sharesvc.CodeValidationFailed)
		return
	}
	if err := validateShareRequest(req); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, sharesvc.CodeValidationFailed)
		return
	}

	err = a.svc.Store(c.Request.Context(), &sharesvc.Viewer{ID: userID}, c.RemoteIP(), sharesvc.Request{
		MID:      int8(*req.MID),
		RID:      int32(*req.RID),
		Platform: *req.Platform,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeNoContent(c)
}

// bindShareRequest decodes the request body strictly: unknown keys, wrong JSON
// types, a body over maxShareBodyBytes and a trailing second JSON document are
// all rejected, matching v11's ShareCreateValidate + array_diff_key collapse
// into validation_failed.
func bindShareRequest(c *gin.Context) (*shareRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxShareBodyBytes)
	var req shareRequest
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage (v11 reads exactly one
	// body object; io.EOF means the body is fully consumed).
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("share: trailing data")
	}
	return &req, nil
}

// validateShareRequest applies the v11 ShareCreateValidate shape rules this
// adapter owns: mid is required and a shareable module, rid is required and a
// positive int32, platform is required and a known platform. The service
// re-checks mid against the same whitelist (defense in depth); this adapter
// must still reject a malformed body before any store access.
func validateShareRequest(req *shareRequest) error {
	if req.MID == nil {
		return errors.New("share: mid is required")
	}
	if !isShareableMID(*req.MID) {
		return errors.New("share: mid not in whitelist")
	}
	if req.RID == nil {
		return errors.New("share: rid is required")
	}
	if *req.RID <= 0 || *req.RID > math.MaxInt32 {
		return errors.New("share: rid must be a positive int32")
	}
	if req.Platform == nil {
		return errors.New("share: platform is required")
	}
	if !isSharePlatform(*req.Platform) {
		return errors.New("share: platform not in whitelist")
	}
	return nil
}

// isShareableMID reports whether mid is one of the shareable modules, mirroring
// v11 ShareService::MID_LIST (1=vod 2=art 3=topic 8=actor 9=role 11=website
// 12=manga). It is the adapter-side copy of sharesvc.IsKnownMid so the int64
// shape check stays in the adapter without narrowing to int8 first.
func isShareableMID(mid int64) bool {
	switch mid {
	case 1, 2, 3, 8, 9, 11, 12:
		return true
	default:
		return false
	}
}

// sharePlatforms is the v11 ShareCreateValidate platform enum. The fixed set
// keeps the admin list groupable (free text would only add noise).
var sharePlatforms = map[string]struct{}{
	"weixin": {}, "qq": {}, "weibo": {}, "douyin": {}, "qzone": {}, "other": {},
}

// isSharePlatform reports whether p is a known share platform.
func isSharePlatform(p string) bool {
	_, ok := sharePlatforms[p]
	return ok
}

// writeServiceError maps the share-service sentinel errors to v11 machine
// codes and HTTP statuses (unauthenticated → 401, validation_failed → 422).
// Any other error (the persistence upsert or the vod_share_count counter
// failure) falls back to a generic internal_error — the underlying error text
// is never echoed, so no internal detail can leak.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := sharesvc.Code(err); code != "" {
		a.writeError(c, httpStatusForCode(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// httpStatusForCode maps a share-service machine code to its v11 HTTP status
// (errors.tsv: unauthenticated 401, validation_failed 422).
func httpStatusForCode(code string) int {
	switch code {
	case sharesvc.CodeUnauthenticated:
		return http.StatusUnauthorized
	case sharesvc.CodeValidationFailed:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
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

// writeNoContent emits 204 No Content with the X-Trace-Id response header and
// no body, mirroring v11 ApiResponse::noContent.
func (a *Api) writeNoContent(c *gin.Context) {
	c.Header("X-Trace-Id", traceID(c))
	c.Status(http.StatusNoContent)
}

// writeError emits the v11 front-end failure envelope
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
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
