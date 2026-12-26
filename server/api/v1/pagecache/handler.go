// Package pagecache is the HTTP adapter for the D05 page-cache write endpoint
// POST /internal/v1/pages/cache (ai-development-spec.md §6). It binds the
// short-lived licence granted by the resolve endpoint together with the
// rendered result the SSR sends back, and delegates to the cachewrite service,
// which re-checks the tag version, the site, the eligibility and the response
// size on the server — never trusting the caller — before writing.
//
// This adapter intentionally implements no authentication of its own: the
// internal SSR service identity is a separate model from admin (JWT + Casbin)
// and member identities, and it is enforced by the integrator's route group
// (server/router/internalpage), which must mount this handler so the endpoint
// is never reachable from the public group. The adapter is written to sit
// behind that boundary.
//
// A discarded or failed write can never fail the already rendered response:
// a valid request always returns 200 with the generated body and its content
// type (回填失败不影响已生成响应). The write decision (written / discarded /
// failed) is server-side only, for audit and observability. Private pages
// (access-password details, authenticated/member-group-filtered renders,
// theme-designer previews) are never written — the cachewrite service
// re-derives the preview/login bypass and the shared flag from the licence
// rather than trusting the caller's claim.
package pagecache

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
)

// InternalCachePath is the frontend internal page-cache write endpoint path.
// The integrator mounts NewHandler on this path; keeping the path constant
// here lets the HTTP contract test exercise the exact URL the SSR client uses.
const InternalCachePath = "/internal/v1/pages/cache"

// maxRequestBodyBytes bounds the JSON request body accepted by the internal
// endpoint. It must cover the largest render the cachewrite service will store
// (cachewrite.DefaultMaxBodyBytes = 2 MiB) expanded by base64 (~4/3) plus the
// licence envelope. A request larger than this is rejected before decoding.
const maxRequestBodyBytes = 4 << 20 // 4 MiB

// defaultContentType is replayed when the caller sent no content type,
// mirroring the resolve endpoint's contentTypeOr fallback.
const defaultContentType = "text/html; charset=utf-8"

// Request is the wire request for POST /internal/v1/pages/cache. It mirrors
// cachewrite.Request field-for-field (snake_case JSON names) so the SSR client
// can talk to this handler without shared Go imports — the integration
// contract is the JSON encoding itself.
type Request struct {
	License     License `json:"license"`
	Body        []byte  `json:"body"`
	ContentType string  `json:"content_type"`
	Status      int     `json:"status"`
	Cacheable   bool    `json:"cacheable"`
}

// License is the wire form of the short-lived cache permission granted by the
// resolve endpoint and echoed back by the SSR at write time. Every field is
// re-checked by the server before writing; the caller's copy is never trusted.
type License struct {
	Domain       string         `json:"domain"`
	Lang         string         `json:"lang"`
	Route        string         `json:"route"`
	Query        map[string]any `json:"query"`
	AllowedKeys  []string       `json:"allowed_keys"`
	TemplatePack string         `json:"template_pack"`
	HTMLDir      string         `json:"html_dir"`
	AdsVariant   string         `json:"ads_variant"`
	SEOVariant   string         `json:"seo_variant,omitempty"`
	Req          RequestContext `json:"req"`
	Tags         []string       `json:"tags"`
	PageType     string         `json:"page_type"`
	Version      int64          `json:"version"`
	ExpiresAt    time.Time      `json:"expires_at"`
}

// RequestContext is the wire form of cachepolicy.Request: the per-request
// inputs the server re-derives the preview/login bypass from. A preview or
// member-group-filtered request can never publish personalised output into
// the shared cache (私有页面不得写).
type RequestContext struct {
	ThemeDesignPreview bool `json:"theme_design_preview"`
	AjaxTemplate       bool `json:"ajax_template,omitempty"`
	HtmxRequest        bool `json:"htmx_request,omitempty"`
	Authenticated      bool `json:"authenticated"`
	PopedomFilter      bool `json:"popedom_filter"`
}

// toService maps the wire DTO to the cachewrite service request. Nothing here
// interprets or filters a field: the service is the single place that judges
// the licence, and this adapter must pass every field through verbatim so a
// private render (cacheable=false, authenticated, popedom filter, preview)
// cannot be silently turned into a shared-cache write.
func (r Request) toService() cachewrite.Request {
	return cachewrite.Request{
		License: cachewrite.License{
			Domain:       r.License.Domain,
			Lang:         r.License.Lang,
			Route:        r.License.Route,
			Query:        r.License.Query,
			AllowedKeys:  r.License.AllowedKeys,
			TemplatePack: r.License.TemplatePack,
			HTMLDir:      r.License.HTMLDir,
			AdsVariant:   r.License.AdsVariant,
			SEOVariant:   r.License.SEOVariant,
			Req: cachepolicy.Request{
				ThemeDesignPreview: r.License.Req.ThemeDesignPreview,
				AjaxTemplate:       r.License.Req.AjaxTemplate,
				HtmxRequest:        r.License.Req.HtmxRequest,
				Authenticated:      r.License.Req.Authenticated,
				PopedomFilter:      r.License.Req.PopedomFilter,
			},
			Tags:      r.License.Tags,
			PageType:  cachepolicy.PageType(r.License.PageType),
			Version:   cachewrite.Version(r.License.Version),
			ExpiresAt: r.License.ExpiresAt,
		},
		Body:        r.Body,
		ContentType: r.ContentType,
		Status:      r.Status,
		Cacheable:   r.Cacheable,
	}
}

// Handler exposes cachewrite.Service as the JSON POST endpoint defined by
// ai-development-spec.md §6: POST /internal/v1/pages/cache.
type Handler struct {
	svc *cachewrite.Service
}

// NewHandler wraps svc as the internal page-cache write handler. A nil svc is
// a programming error and will panic immediately: the endpoint is never
// usable without the cachewrite service.
func NewHandler(svc *cachewrite.Service) *Handler {
	if svc == nil {
		panic("pagecache: nil cachewrite service")
	}
	return &Handler{svc: svc}
}

// ServeHTTP implements the internal page-cache write endpoint. It is
// POST-only; a valid JSON body is handed to the service and the generated
// response is replayed verbatim (200) regardless of whether the write was
// persisted, discarded or failed — a failed backfill is never surfaced as a
// 5xx to the SSR. Malformed input is a controlled 400 in the same
// {"error": code} envelope the resolve endpoint uses, so the SSR client's
// uniform non-2xx handling covers both internal endpoints.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != "" && r.URL.Path != InternalCachePath {
		http.NotFound(w, r)
		return
	}
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	var req Request
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	out := h.svc.Write(r.Context(), req.toService())
	contentType := out.ContentType
	if contentType == "" {
		contentType = defaultContentType
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Body)
}

// writeError emits the plain-JSON error envelope shared with the internal
// resolve endpoint, so machine code is separate from the HTTP status and the
// SSR client can map every non-2xx uniformly.
func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
