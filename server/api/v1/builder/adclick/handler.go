// Package adclick is the HTTP adapter for the D06 public ad-click redirect
// endpoint `GET /ad/click?t=<token>` (v11 app/web/controller/Ad.php:32,
// reference/raw/trace.tsv V25072). It binds the query token, forwards the
// request context (client ip, user agent and the analytics session/visitor
// cookies) to the already-delivered builder/adclick service, and emits the 302
// redirect. A valid token whose config row has a link redirects to that link;
// every other outcome — an unparseable token, an unknown slot, a missing row or
// an empty link — redirects to "/" (the service's Fallback).
//
// Cache-Control: no-store is set on every redirect, so no browser or
// intermediate cache can serve a stale 302: each click must reach server-side
// stat_event counting (v11 Ad::click sets it unconditionally).
//
// This adapter adds no authentication of its own: /ad/click is an anonymous
// public endpoint (v11 web route, no auth). Member identity resolution
// (v11 UserAuthService::resolvePageUser) is out of scope here — the adapter
// records the click as guest (user id 0), matching v11's "身份解析失败退化为
// 游客" degradation; the integrator may enrich the user id upstream. Route
// registration stays out of this package; InitAdClickRouter exposes the mount
// point for the integrator's public group.
package adclick

import (
	"net/http"

	"github.com/gin-gonic/gin"

	adclicksvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/adclick"
)

// ClickPath is the public ad-click redirect endpoint path. The integrator
// mounts InitAdClickRouter on the public (empty-prefix) group; keeping the
// path constant here lets the HTTP contract test exercise the exact URL the
// rendered ad slot points at.
const ClickPath = "/ad/click"

// Analytics cookie names the ad-click request may carry (v11
// ServerPageviewTrack::COOKIE and AnalyticsVisitor::COOKIE). They are only
// forwarded into the stat_event event ext; an absent cookie degrades to nil
// and never affects the redirect.
const (
	sessionCookie = "mac_ana_sid"
	visitorCookie = "mac_ana_vid"
)

// AdClickApi is the HTTP adapter for the anonymous ad-click redirect endpoint.
type AdClickApi struct {
	svc *adclicksvc.Service
}

// NewAdClickApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the adclick
// service (secret + link resolver + stat_event writer).
func NewAdClickApi(svc *adclicksvc.Service) *AdClickApi {
	if svc == nil {
		panic("adclick: nil service")
	}
	return &AdClickApi{svc: svc}
}

// InitAdClickRouter mounts the anonymous GET /ad/click endpoint onto the given
// router group. The caller owns the group prefix and any middleware upstream;
// this package adds no authentication boundary (公开组).
func InitAdClickRouter(group *gin.RouterGroup, api *AdClickApi) {
	group.GET("ad/click", api.Click)
}

// Click handles GET /ad/click?t=<token>. It forwards the token and request
// context to adclick.Service.Handle and 302-redirects to the resolved target —
// or to "/" when the service falls back. The service never fails: an invalid
// token, an unknown slot, a missing row, an empty link or a stat_event write
// failure all keep the redirect working (a write failure is only logged).
func (a *AdClickApi) Click(c *gin.Context) {
	target := a.svc.Handle(
		c.Request.Context(),
		c.Query("t"),
		c.RemoteIP(),
		c.Request.UserAgent(),
		cookieValue(c, sessionCookie),
		cookieValue(c, visitorCookie),
		0, // guest: member identity resolution is out of scope (see package doc)
	)

	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, target)
}

// cookieValue returns a pointer to the named cookie, or nil when it is absent.
// The service treats nil as "not provided" (v11 passes null), so a missing
// analytics cookie never affects the redirect.
func cookieValue(c *gin.Context, name string) *string {
	v, err := c.Cookie(name)
	if err != nil {
		return nil
	}
	return &v
}
