// Package ssr wires the internal page API client to the html/template renderer
// and exposes an http.Handler. It is the only runtime path of the SSR process:
// resolve via the internal API, then redirect / replay / render.
package ssr

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/pageapi"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/render"
)

// variantHeader optionally selects a request variant (theme/mobile directory).
const variantHeader = "X-SSR-Variant"

// memberBearerToken extracts the browser member bearer token from the request's
// Authorization header (v11 UserAuthService::bearerToken), or "" for a guest.
func memberBearerToken(r *http.Request) string {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

// verifyCookieValue returns the content-list verification cookie value (v11
// VerifyWall::COOKIE_PREFIX + type, i.e. mac_verify_show for the show wall).
func verifyCookieValue(r *http.Request) string {
	if c, err := r.Cookie("mac_verify_show"); err == nil {
		return c.Value
	}
	return ""
}

// clientIP returns the client remote address (X-Forwarded-For first value, else
// RemoteAddr), forwarded to the internal page API for guest identity keying.
// clientIP returns the client remote address for guest identity keying. v11
// ClientIp::resolve defaults to NOT trusting any proxy: X-Forwarded-For is
// ignored unless REMOTE_ADDR matches a configured trusted proxy (none here), so
// a forged XFF cannot spoof the rate-limit key or the guest unlock identity.
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// Handler renders pages through the frontend internal page API.
type Handler struct {
	api        *pageapi.Client
	logger     *slog.Logger
	apiTimeout time.Duration
}

// NewHandler returns a Handler using api for resolve and logger for diagnostics.
func NewHandler(api *pageapi.Client, logger *slog.Logger, apiTimeout time.Duration) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	if apiTimeout <= 0 {
		apiTimeout = pageapi.DefaultTimeout
	}
	return &Handler{api: api, logger: logger, apiTimeout: apiTimeout}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Static channel-icon assets (the five desktop <img src> the channel nav
	// references) are served before any page resolve, so the first screen's
	// icons resolve without a round-trip to the internal page API.
	if serveChannelIcon(w, r) {
		return
	}

	req := pageapi.ResolveRequest{
		Method:       r.Method,
		Host:         r.Host,
		Path:         r.URL.Path,
		Query:        r.URL.Query(),
		Variant:      r.Header.Get(variantHeader),
		MemberToken:  memberBearerToken(r),
		VerifyToken:  r.Header.Get("X-Verify-Token"),
		VerifyCookie: verifyCookieValue(r),
		ClientIP:     clientIP(r),
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.apiTimeout)
	defer cancel()

	resp, err := h.api.Resolve(ctx, req)
	if err != nil {
		h.logger.Error("resolve failed", "path", r.URL.Path, "err", err)
		h.controlledError(w, http.StatusBadGateway, "页面暂时无法加载，请稍后重试")
		return
	}

	switch resp.Kind {
	case "redirect":
		h.redirect(w, r, resp)
	case "hit":
		h.replay(w, resp)
	case "miss":
		h.renderMiss(ctx, w, resp)
	case "reject":
		status := resp.Status
		if !validErrorStatus(status) {
			status = http.StatusNotFound
		}
		http.Error(w, "请求被拒绝", status)
	default:
		h.controlledError(w, http.StatusBadGateway, "页面暂时无法加载，请稍后重试")
	}
}

func (h *Handler) redirect(w http.ResponseWriter, r *http.Request, resp *pageapi.ResolveResponse) {
	status := resp.Status
	if status < 300 || status > 399 {
		status = http.StatusFound
	}
	if resp.Location == "" {
		h.controlledError(w, http.StatusBadGateway, "页面跳转信息不完整")
		return
	}
	http.Redirect(w, r, resp.Location, status)
}

func (h *Handler) replay(w http.ResponseWriter, resp *pageapi.ResolveResponse) {
	contentType := resp.ContentType
	if contentType == "" {
		contentType = "text/html; charset=utf-8"
	}
	status := resp.Status
	if !validHTTPStatus(status) {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(resp.Body)
}

// validHTTPStatus reports whether code is a legal final HTTP response status
// (2xx–5xx). 1xx are interim responses that cannot be replayed as a final
// response, and codes outside 100–599 are not valid HTTP status codes.
func validHTTPStatus(code int) bool {
	return code >= 200 && code <= 599
}

// validErrorStatus reports whether code is a valid 4xx/5xx rejection status.
func validErrorStatus(code int) bool {
	return code >= 400 && code <= 599
}

func (h *Handler) renderMiss(ctx context.Context, w http.ResponseWriter, resp *pageapi.ResolveResponse) {
	if resp.Page == nil {
		h.controlledError(w, http.StatusBadGateway, "页面数据不完整")
		return
	}

	var buf bytes.Buffer
	if err := render.Render(&buf, *resp.Page); err != nil {
		h.logger.Error("render failed", "template", resp.Page.Template, "err", err)
		if errors.Is(err, render.ErrUnknownTemplate) {
			h.controlledError(w, http.StatusBadGateway, "模板不可用")
			return
		}
		h.controlledError(w, http.StatusInternalServerError, "页面渲染失败，请稍后重试")
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if resp.Page.NoStore {
		// v11 VerifyWall::page: 200 no-store, never browser/CDN cached.
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
	}
	if err := h.api.Cache(ctx, resp.License, buf.Bytes()); err != nil {
		h.logger.Warn("page cache write failed")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// controlledError writes a generic error page: no stack, no upstream body, only
// a stable message and a trace id for correlation.
func (h *Handler) controlledError(w http.ResponseWriter, status int, message string) {
	traceID := newTraceID()
	w.Header().Set("X-Trace-Id", traceID)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = errorTemplate.Execute(w, map[string]string{
		"Status":  strconv.Itoa(status),
		"Message": message,
		"TraceID": traceID,
	})
}

func newTraceID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "0000000000000000"
	}
	return hex.EncodeToString(b[:])
}

var errorTemplate = template.Must(template.New("error").Parse(`<!DOCTYPE html>
<html lang="zh-Hans">
<head><meta charset="utf-8"><title>出错了</title></head>
<body><h1>出错了</h1><p>{{.Message}}</p><p>追踪号：{{.TraceID}}</p></body>
</html>`))
