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

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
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
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	for _, name := range []string{"cmsai_user_token", "mac_user_token"} {
		cookie, err := r.Cookie(name)
		if err != nil || len(cookie.Value) != 64 {
			continue
		}
		if strings.Trim(cookie.Value, "0123456789abcdef") == "" {
			return cookie.Value
		}
	}
	return ""
}

// verifyCookieValue returns the content-list verification cookie value (v11
// VerifyWall::COOKIE_PREFIX + type, i.e. mac_verify_show for the show wall).
func verifyCookieValue(r *http.Request) string {
	cookie := "mac_verify_show"
	if strings.HasSuffix(r.URL.Path, "/search") {
		cookie = "mac_verify_search"
	}
	if c, err := r.Cookie(cookie); err == nil {
		return c.Value
	}
	return ""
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

// Only legacy fragment actions carry the ajaxTemplate cache marker. This
// hint never selects a controller or grants access to a template.
func legacyAjaxPath(path string) bool {
	path = strings.TrimLeft(path, "/")
	first, rest, _ := strings.Cut(path, "/")
	if i18n.Supported(first) {
		path = rest
	}
	module, rest, _ := strings.Cut(strings.TrimPrefix(path, "index.php/"), "/")
	action, _, _ := strings.Cut(rest, "/")
	action = strings.TrimSuffix(strings.ToLower(action), ".html")
	switch strings.ToLower(module) {
	case "vod", "art", "actor", "role", "website":
		return action == "ajax_show" || action == "ajax_search" || action == "ajax_detail"
	case "topic", "plot":
		return action == "ajax_search" || action == "ajax_detail"
	}
	return false
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Local dictionaries and channel icons require no internal API request.
	if i18n.ServeAsset(w, r) || serveChannelIcon(w, r) {
		return
	}

	entered, _ := r.Cookie("mac_publish_entered")
	consent, _ := r.Cookie("k_midnight_ok")
	grant, _ := r.Cookie("cmsai_content_grant")
	req := pageapi.ResolveRequest{
		MidnightConsent: consent != nil && consent.Value == "1",
		IfNoneMatch:     r.Header.Get("If-None-Match"),
		PublishEntered:  entered != nil && entered.Value == "1",
		Method:          r.Method,
		Host:            r.Host,
		Path:            r.URL.Path,
		Query:           r.URL.Query(),
		Variant:         r.Header.Get(variantHeader),
		HtmxRequest:     strings.EqualFold(r.Header.Get("HX-Request"), "true"),
		AjaxTemplate:    legacyAjaxPath(r.URL.Path),
		MemberToken:     memberBearerToken(r),
		VerifyToken:     r.Header.Get("X-Verify-Token"),
		VerifyCookie:    verifyCookieValue(r),
	}

	if strings.HasSuffix(req.Path, "/plot/search") {
		req.ClientIP, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	if grant != nil {
		req.ContentGrant = grant.Value
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.apiTimeout)
	defer cancel()

	// Only the error shell needs a path fallback when resolve is unavailable.
	lang, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if !i18n.Supported(lang) {
		lang = i18n.Default
	}
	resp, err := h.api.Resolve(ctx, req)
	if err != nil {
		h.logger.Error("resolve failed", "path", r.URL.Path, "err", err)
		h.controlledError(w, http.StatusBadGateway, lang, "页面暂时无法加载，请稍后重试")
		return
	}

	switch resp.Kind {
	case "redirect":
		h.redirect(w, r, resp, lang)
	case "hit":
		h.replay(w, resp)
	case "miss":
		h.renderMiss(ctx, w, resp, lang)
	case "reject":
		status := resp.Status
		if !validErrorStatus(status) {
			status = http.StatusNotFound
		}
		w.Header().Set("Cache-Control", "private, no-store")
		if status == http.StatusTooManyRequests && resp.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(resp.RetryAfter))
		}
		if status == http.StatusForbidden && resp.PasswordAction != "" {
			var wall bytes.Buffer
			if err := render.PasswordWall(&wall, lang, resp.PasswordAction); err != nil {
				h.controlledError(w, 502, lang, "页面暂时无法加载")
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(wall.Bytes())
			return
		}
		http.Error(w, i18n.T("default", "请求被拒绝", lang), status)
	default:
		h.controlledError(w, http.StatusBadGateway, lang, "页面暂时无法加载，请稍后重试")
	}
}

func (h *Handler) redirect(w http.ResponseWriter, r *http.Request, resp *pageapi.ResolveResponse, lang string) {
	status := resp.Status
	if status < 300 || status > 399 {
		status = http.StatusFound
	}
	if resp.Location == "" {
		h.controlledError(w, http.StatusBadGateway, lang, "页面跳转信息不完整")
		return
	}
	if resp.Logout {
		for _, name := range []string{"cmsai_user_token", "mac_user_token", "cmsai_content_grant"} {
			http.SetCookie(w, &http.Cookie{Name: name, Path: "/", MaxAge: -1, Secure: r.TLS != nil, HttpOnly: true})
		}
		w.Header().Set("Clear-Site-Data", `"storage"`)
	}
	if resp.PublishEnter || resp.SwitchLang != "" {
		w.Header().Set("Cache-Control", "no-store")
		if resp.PublishEnter {
			http.SetCookie(w, &http.Cookie{Name: "mac_publish_entered", Value: "1", Path: "/", MaxAge: 31536000, Secure: r.TLS != nil})
		}
		if i18n.Supported(resp.SwitchLang) {
			http.SetCookie(w, &http.Cookie{Name: "content_lang", Value: resp.SwitchLang, Path: "/", MaxAge: 30 * 86400, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
		}
	}
	if status != http.StatusMovedPermanently {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
	http.Redirect(w, r, resp.Location, status)
}

func (h *Handler) replay(w http.ResponseWriter, resp *pageapi.ResolveResponse) {
	if resp.ETag != "" {
		w.Header().Set("ETag", resp.ETag)
	}
	if resp.CacheControl != "" {
		w.Header().Set("Cache-Control", resp.CacheControl)
	}
	if resp.ServiceWorker {
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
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

func (h *Handler) renderMiss(ctx context.Context, w http.ResponseWriter, resp *pageapi.ResolveResponse, lang string) {
	if resp.Page == nil {
		h.controlledError(w, http.StatusBadGateway, lang, "页面数据不完整")
		return
	}
	if resp.Page.Language != nil {
		lang = resp.Page.Language.Normalize().Lang
	}

	var buf bytes.Buffer
	if err := render.Render(&buf, *resp.Page); err != nil {
		h.logger.Error("render failed", "template", resp.Page.Template, "err", err)
		if errors.Is(err, render.ErrUnknownTemplate) {
			h.controlledError(w, http.StatusBadGateway, lang, "模板不可用")
			return
		}
		h.controlledError(w, http.StatusInternalServerError, lang, "页面渲染失败，请稍后重试")
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if resp.Page.Data.RSSModule != "" {
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	}
	if resp.Page.NoStore || resp.Page.Data.RSSModule != "" {
		// v11 VerifyWall::page: 200 no-store, never browser/CDN cached.
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
	} else if err := h.api.Cache(ctx, resp.License, buf.Bytes()); err != nil {
		h.logger.Warn("page cache write failed")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// controlledError writes a generic error page: no stack, no upstream body, only
// a stable message and a trace id for correlation.
func (h *Handler) controlledError(w http.ResponseWriter, status int, lang, message string) {
	if lang != i18n.Default {
		message = i18n.T("default", "页面暂时无法加载，请稍后重试", lang)
	}
	traceID := newTraceID()
	w.Header().Set("X-Trace-Id", traceID)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = errorTemplate.Execute(w, map[string]string{
		"Status":     strconv.Itoa(status),
		"Lang":       lang,
		"Title":      i18n.T("default", "出错了", lang),
		"TraceLabel": i18n.T("default", "追踪号：", lang),
		"Message":    message,
		"TraceID":    traceID,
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
<html lang="{{.Lang}}">
<head><meta charset="utf-8"><title>{{.Title}}</title></head>
<body><h1>{{.Title}}</h1><p>{{.Message}}</p><p>{{.TraceLabel}}{{.TraceID}}</p></body>
</html>`))
