package shortdrama

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// UserResolver resolves the optional member identity for the public feed and
// like-counts endpoints, mirroring v11 UserAuthService::resolveRequestUser on a
// route without the UserAuth middleware. A logged-in member yields their id; a
// guest yields 0. The concrete resolver (member token store) is wired by the
// integrator; a nil resolver treats every request as a guest.
type UserResolver interface {
	ResolveUser(c *gin.Context) int64
}

// IdentityResolver resolves the v11 ClientIdentity string for the request:
// "u:<id>" for a member, "ip:<bucket>" for a guest (ClientIdentity::resolve).
// It is used only for the best-effort viewer-vote lookup. The concrete resolver
// is wired by the integrator; a nil resolver yields the empty identity (so a
// guest's like state stays empty, 游客 like 态为空).
type IdentityResolver interface {
	Resolve(c *gin.Context, userID int64) string
}

// Api is the HTTP adapter for the two lulutheme short-drama public endpoints.
// It does not register routes or touch shared wiring; mounting stays with the
// integrator via InitPublicRouter.
type Api struct {
	svc      *Service
	users    UserResolver
	identity IdentityResolver
}

// NewApi builds the adapter. svc must not be nil (a nil service is a
// programming error and panics immediately); users/identity may be nil to treat
// every request as a guest with no identity.
func NewApi(svc *Service, users UserResolver, identity IdentityResolver) *Api {
	if svc == nil {
		panic("shortdrama: nil service")
	}
	return &Api{svc: svc, users: users, identity: identity}
}

// InitPublicRouter mounts GET /api/plugins/lulutheme/short-drama/feed and
// GET /api/plugins/lulutheme/short-drama/like-counts onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware; these endpoints are public (no auth middleware).
func InitPublicRouter(group *gin.RouterGroup, api *Api) {
	group.GET("plugins/lulutheme/short-drama/feed", api.Feed)
	group.GET("plugins/lulutheme/short-drama/like-counts", api.LikeCounts)
}

// resolve returns the optional member id and the ClientIdentity string for the
// current request, both defaulting to guest/empty when no resolver is wired.
func (a *Api) resolve(c *gin.Context) (int64, string) {
	userID := int64(0)
	if a.users != nil {
		userID = a.users.ResolveUser(c)
	}
	identity := ""
	if a.identity != nil {
		identity = a.identity.Resolve(c, userID)
	}
	return userID, identity
}

// Feed handles GET /api/plugins/lulutheme/short-drama/feed. limit defaults to
// 12 and is clamped to [1, 50] by the service; an invalid limit parses to 0 and
// clamps to 1, mirroring v11 (int) cast then max(1, min(50, ...)).
func (a *Api) Feed(c *gin.Context) {
	userID, identity := a.resolve(c)
	limit := a.feedLimit(c)
	feed, err := a.svc.Feed(c.Request.Context(), limit, c.Query("cursor"), userID, identity)
	if err != nil {
		a.writeStatusError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeOK(c, feed)
}

// LikeCounts handles GET /api/plugins/lulutheme/short-drama/like-counts. ids is
// a comma-separated list of vod ids; non-digit parts are dropped and duplicates
// removed (v11 PluginLulutheme::shortDramaLikeCounts). The service further
// filters to positive ids.
func (a *Api) LikeCounts(c *gin.Context) {
	userID, identity := a.resolve(c)
	states := a.svc.LikeStates(c.Request.Context(), parseIDs(c.Query("ids")), userID, identity)
	a.writeOK(c, states)
}

// feedLimit parses the limit query param. Absent -> DefaultLimit; a value that
// is not a canonical integer -> 0 (v11 (int) cast of garbage), which the
// service clamps to 1.
func (a *Api) feedLimit(c *gin.Context) int {
	raw := c.Query("limit")
	if raw == "" {
		return DefaultLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}

// parseIDs splits a comma-separated id string and keeps only the canonical
// decimal-digit parts, casting each to int64 and deduplicating in first-seen
// order (v11 preg_split on \s*,\s*, ctype_digit filter, array_unique). "0" is
// kept by the controller and dropped later by the service's >0 filter.
func parseIDs(raw string) []int64 {
	seen := make(map[int64]bool)
	var ids []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" || !isASCIIDigits(part) {
			continue
		}
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			continue
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		ids = append(ids, n)
	}
	return ids
}

// isASCIIDigits reports whether s is non-empty and every byte is an ASCII
// digit (PHP ctype_digit semantics: 0-9 only, no sign, no whitespace).
func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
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

// messageFor returns the zh-Hans message for a machine code. The full i18n
// layer is out of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
