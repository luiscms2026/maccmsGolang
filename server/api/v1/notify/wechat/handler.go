// Package wechat is the HTTP adapter for the D12 微信公众号被动回复 public
// endpoints `GET/POST /api/wechat` (v11 app/api/controller/Wechat.php:64
// verify() / :96 receive(), reference/raw/trace.tsv V42741 / V42787). It binds
// the query parameters, resolves the client address, reads the raw push body,
// and delegates to the already-delivered service/notify/wechat.WechatService
// (Verify / Receive).
//
// Both entries are anonymous — 不挂 UserAuth (WeChat's servers have no session
// on this site, the same third-party-callback pattern as trade pay notify /
// OAuth callback). This adapter adds no authentication of its own and must be
// mounted by the integrator on the public (/api) group with no member-auth
// middleware upstream. Route registration stays out of this package;
// InitWechatRouter exposes the mount point.
//
// Failure mapping (v11 设计 §5.5, 不泄露): the service returns a plain-text
// body for every protocol outcome — "closed" (weixin.status=false), "" (GET
// failed signature / rate-limited) or "success" (POST failed signature / stale
// timestamp / parse or dispatch failure) — and an error only when the config
// source itself is unavailable. The adapter replays the body verbatim as 200
// with the service-chosen content type, and maps a config-source failure to an
// empty 500 whose body reveals nothing to an unauthenticated caller.
//
// Out of scope (left to the integrator or the shared observability layer): the
// desensitized Warning log on a failed signature/timestamp (v11 logs only the
// source IP, never the query string or body), the MaintenanceMode 503 gate
// (v11 does not exempt /api/wechat), and the trusted-proxy configuration that
// backs c.ClientIP() (v11 ClientIp::resolve — default no trusted proxy, so the
// connection-level REMOTE_ADDR is used).
package wechat

import (
	"io"
	"net/http"

	wechatsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/wechat"

	"github.com/gin-gonic/gin"
)

// WechatPath is the public WeChat passive-reply endpoint path. The integrator
// mounts InitWechatRouter on the public (/api) group; keeping the path
// constant here lets the HTTP contract test exercise the exact URL WeChat's
// platform configures.
const WechatPath = "/api/wechat"

// maxBodyBytes bounds the raw push body read by the POST handler. WeChat
// message/event pushes are small XML documents (well under this bound); the
// limit only stops an unauthenticated client from forcing an unbounded read.
const maxBodyBytes = 1 << 20 // 1 MiB

// Api is the HTTP adapter for GET/POST /api/wechat.
type Api struct {
	svc *wechatsvc.WechatService
}

// NewApi builds the adapter. svc is required — a nil svc panics immediately,
// because the endpoint is never usable without the WechatService.
func NewApi(svc *wechatsvc.WechatService) *Api {
	if svc == nil {
		panic("notify/wechat: nil service")
	}
	return &Api{svc: svc}
}

// InitWechatRouter mounts the anonymous GET/POST /api/wechat endpoints onto the
// given router group. The caller owns the group prefix (/api) and any upstream
// middleware; this package adds no authentication boundary (公开组, 不挂
// UserAuth).
func InitWechatRouter(group *gin.RouterGroup, api *Api) {
	group.GET("wechat", api.Verify)
	group.POST("wechat", api.Receive)
}

// Verify handles GET /api/wechat (v11 Wechat::verify, the URL handshake). It
// forwards the query parameters and client address to WechatService.Verify and
// replays the result verbatim: a valid signature echoes echostr as-is, a
// disabled weixin scope returns "closed", and a failed signature or a
// rate-limited source returns an empty body — always 200 text/plain. A
// config-source failure is the only error and maps to an empty 500.
func (a *Api) Verify(c *gin.Context) {
	body, err := a.svc.Verify(c.Request.Context(), a.query(c))
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Data(http.StatusOK, wechatsvc.ContentTypeText, []byte(body))
}

// Receive handles POST /api/wechat (v11 Wechat::receive, the message/event
// push). It reads the raw body, forwards it together with the query parameters
// and client address to WechatService.Receive, and replays the result verbatim
// as 200 with the service-chosen content type (application/xml when the reply
// starts with "<xml>", text/plain otherwise). Every protocol failure — failed
// signature, stale timestamp, parse/dispatch failure, rate limit — is returned
// as the opaque plain-text "success" without leaking the reason. A config-source
// failure maps to an empty 500. An unreadable (e.g. oversized) body is likewise
// an opaque "success" no-op: the endpoint must not 500 or hang on a malformed
// push, and the reason is never exposed.
func (a *Api) Receive(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		// The body could not be read (oversized or a broken stream). Replying
		// with the WeChat-legal no-op keeps the endpoint robust and non-leaking;
		// WeChat retries only when it fails to reach us, not on a valid "success".
		c.Data(http.StatusOK, wechatsvc.ContentTypeText, []byte(wechatsvc.BodySuccess))
		return
	}

	content, contentType, err := a.svc.Receive(c.Request.Context(), a.query(c), rawBody)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Data(http.StatusOK, contentType, []byte(content))
}

// query assembles the raw query parameters and the resolved client address
// into the service Query. The client IP is resolved via c.ClientIP() — gin's
// trusted-proxy-aware best-effort (v11 ClientIp::resolve semantics: no trusted
// proxy configured means the connection-level REMOTE_ADDR is used verbatim) —
// and is the rate-limit identity the service uses.
func (a *Api) query(c *gin.Context) wechatsvc.Query {
	return wechatsvc.Query{
		Signature: c.Query("signature"),
		Timestamp: c.Query("timestamp"),
		Nonce:     c.Query("nonce"),
		Echostr:   c.Query("echostr"),
		ClientIP:  c.ClientIP(),
	}
}
