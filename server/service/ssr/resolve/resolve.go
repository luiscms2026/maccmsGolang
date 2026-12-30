// Package resolve implements the server side of the frontend internal page
// resolve endpoint POST /internal/v1/pages/resolve (F00 内部页面最小链路 /
// D05 SSR 域).
//
// The SSR process holds no database credentials and renders only what this
// endpoint returns, so this endpoint is the single place where a page request
// is judged — method, site, publish gate, language, route and object
// permission — and turned into one of four verdicts the SSR renderer
// (ssr/internal/ssr) already knows how to replay:
//
//	redirect  -> SSR follows the Location with the given status;
//	hit       -> SSR replays the already-rendered Body byte-for-byte;
//	miss      -> SSR renders the returned Page model with html/template;
//	reject    -> SSR serves a controlled error page with the given status.
//
// The package is split into a pure, stateless core (route matching, language
// splitting, the synthetic-home page model) and a thin Service that wires two
// dependency boundaries: the site state (publish gate, enabled languages) and
// the page content (cache hit, rendered body, page model or rejection). This
// keeps the decision order testable with no database, cache or HTTP server:
// a nil site models "empty database", and a miss with a nil page models "no
// business data" — both of which become the synthetic home page on the home
// route, so the SSR can render a readable first screen without business
// storage (F00 退出条件「SSR 无 DB 权限仍显示合成首页」).
//
// Wire contract: the request/response shapes mirror ssr/internal/pageapi's
// ResolveRequest/ResolveResponse field-for-field (JSON names, omitempty tags,
// and Body as a raw []byte for hit replay). The server and SSR are separate Go
// modules, so these DTOs are intentionally re-declared here rather than shared
// by import; the integration contract is the JSON encoding itself.
//
// The gin route registration and the DB/cache-backed adapters for the two
// provider interfaces are wired by the integrator (initialize/router_biz.go),
// not by this package.
package resolve

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
)

// Kind values carried in Response.Kind.
const (
	KindRedirect = "redirect"
	KindHit      = "hit"
	KindMiss     = "miss"
	KindReject   = "reject"
)

// Request mirrors ssr/internal/pageapi.ResolveRequest.
type Request struct {
	ClientIP           string              `json:"client_ip,omitempty"`
	ContentGrant       string              `json:"content_grant,omitempty"`
	MidnightConsent    bool                `json:"midnight_consent,omitempty"`
	IfNoneMatch        string              `json:"if_none_match,omitempty"`
	PublishEntered     bool                `json:"publish_entered,omitempty"`
	Method             string              `json:"method"`
	Host               string              `json:"host"`
	Path               string              `json:"path"`
	Query              map[string][]string `json:"query,omitempty"`
	Variant            string              `json:"variant,omitempty"`
	HtmxRequest        bool                `json:"htmx_request,omitempty"`
	AjaxTemplate       bool                `json:"ajax_template,omitempty"`
	ThemeDesignPreview bool                `json:"theme_design_preview,omitempty"`
	allowedKeys        []string
	// MemberToken is the browser member bearer token (v11 Authorization:
	// Bearer <token>), forwarded by the SSR. Empty means guest. It is distinct
	// from the SSR's service identity, which authenticates the internal call
	// itself.
	MemberToken string `json:"member_token,omitempty"`
	// VerifyToken is the content-list verification token from the X-Verify-Token
	// header (v11 VerifyWall::token, first source). Empty means absent.
	VerifyToken string `json:"verify_token,omitempty"`
	// VerifyCookie is the content-list verification cookie (v11
	// mac_verify_<type>), forwarded by the SSR.
	VerifyCookie string `json:"verify_cookie,omitempty"`
}

// Response mirrors ssr/internal/pageapi.ResolveResponse.
type Response struct {
	RetryAfter     int    `json:"retry_after,omitempty"`
	Logout         bool   `json:"logout,omitempty"`
	PasswordAction string `json:"password_action,omitempty"`
	ETag           string `json:"etag,omitempty"`
	CacheControl   string `json:"cache_control,omitempty"`
	ServiceWorker  bool   `json:"service_worker,omitempty"`
	PublishEnter   bool   `json:"publish_enter,omitempty"`
	SwitchLang     string `json:"switch_lang,omitempty"`
	Kind           string `json:"kind"`
	Status         int    `json:"status,omitempty"`
	Location       string `json:"location,omitempty"`
	ContentType    string `json:"content_type,omitempty"`
	Body           []byte `json:"body,omitempty"`
	Page           *Page  `json:"page,omitempty"`
	// License is the optional short-lived cache licence granted with a miss
	// (F00 不发放缓存许可；production 授权后随 miss 回传)。The SSR echoes it
	// verbatim to POST /internal/v1/pages/cache; the cachewrite service then
	// re-checks every field before writing.
	License *cachewrite.License `json:"license,omitempty"`
}

// Page mirrors ssr/internal/page.Model.
type Page struct {
	DocumentTitle string    `json:"document_title,omitempty"`
	Social        string    `json:"social_meta,omitempty"`
	Language      *Language `json:"language,omitempty"`
	Template      string    `json:"template"`
	Title         string    `json:"title"`
	Description   string    `json:"description,omitempty"`
	Keywords      string    `json:"keywords,omitempty"`
	Canonical     string    `json:"canonical,omitempty"`
	Robots        string    `json:"robots,omitempty"`
	// NoStore marks a page that must be served with Cache-Control: no-store
	// (v11 VerifyWall::page). It is separate from the licence skip on
	// resolve.Result so the SSR can emit the HTTP header.
	NoStore bool     `json:"no_store,omitempty"`
	Data    PageData `json:"data"`
}

// PageData mirrors ssr/internal/page.Data.
type Member struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	NickName string `json:"nick_name,omitempty"`
	Points   int64  `json:"points"`
}

type Discussion struct {
	Mid      int       `json:"mid,omitempty"`
	Rid      int       `json:"rid"`
	Messages []Message `json:"messages,omitempty"`
	Login    bool      `json:"login,omitempty"`
	Verify   bool      `json:"verify,omitempty"`
	Audit    bool      `json:"audit,omitempty"`
	MaxLen   int       `json:"max_len,omitempty"`
	Timespan int       `json:"timespan,omitempty"`
}

type Message struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Reply     string `json:"reply,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type Chat struct {
	APIURL     string `json:"api_url"`
	CaptchaURL string `json:"captcha_url"`
	VerifyURL  string `json:"verify_url"`
	LoginURL   string `json:"login_url"`
	SearchURL  string `json:"search_url"`
	MaxChars   int    `json:"max_chars"`
}

type Arts struct {
	Hot    []PageItem `json:"hot_items,omitempty"`
	Author string     `json:"author,omitempty"`
}

type Roles struct {
	ActorName string `json:"actor_name,omitempty"`
	ActorURL  string `json:"actor_url,omitempty"`
}

type PluginPage struct {
	Owner      bool       `json:"owner,omitempty"`
	SignedIn   bool       `json:"signed_in,omitempty"`
	Visibility int        `json:"visibility,omitempty"`
	Favorites  int        `json:"favorites,omitempty"`
	Android    string     `json:"android,omitempty"`
	IOS        string     `json:"ios,omitempty"`
	Newest     []PageItem `json:"newest,omitempty"`
	Cases      []Showcase `json:"cases,omitempty"`
}

type Showcase struct {
	Title    string `json:"title"`
	Prompt   string `json:"prompt"`
	Original string `json:"original"`
	Result   string `json:"result"`
	Thumb    string `json:"thumb"`
}

type PageData struct {
	TrialSeconds      int              `json:"trial_seconds,omitempty"`
	PlayerFrame       bool             `json:"player_frame,omitempty"`
	PurchaseDimension string           `json:"purchase_dimension,omitempty"`
	MemberAction      string           `json:"member_action,omitempty"`
	Plugin            *PluginPage      `json:"plugin,omitempty"`
	MediaHref         string           `json:"media_href,omitempty"`
	MediaKind         string           `json:"media_kind,omitempty"`
	MediaURL          string           `json:"media_url,omitempty"`
	Arts              *Arts            `json:"arts,omitempty"`
	Roles             *Roles           `json:"roles,omitempty"`
	Alternates        []ActorAlternate `json:"alternates,omitempty"`
	Notice            string           `json:"notice,omitempty"`
	NoticeURL         string           `json:"notice_url,omitempty"`
	RSSModule         string           `json:"rss_module,omitempty"`
	Generator         string           `json:"generator,omitempty"`
	Webmaster         string           `json:"webmaster,omitempty"`
	GateState         string           `json:"gate_state,omitempty"`
	GateReason        string           `json:"gate_reason,omitempty"`
	GatePoints        int              `json:"gate_points,omitempty"`
	Member            *Member          `json:"member,omitempty"`
	Discussion        *Discussion      `json:"discussion,omitempty"`
	Chat              *Chat            `json:"chat,omitempty"`
	ID                int64            `json:"id,omitempty"`
	SID               int              `json:"sid,omitempty"`
	NID               int              `json:"nid,omitempty"`
	Total             int64            `json:"total,omitempty"`
	Blurb             string           `json:"blurb,omitempty"`
	Name              string           `json:"name,omitempty"`
	SiteName          string           `json:"site_name,omitempty"`
	Page              int              `json:"page,omitempty"`
	TotalPages        int              `json:"total_pages,omitempty"`
	Query             string           `json:"query,omitempty"`
	Links             []PageItem       `json:"links,omitempty"`
	Cover             string           `json:"cover,omitempty"`
	BodyHTML          string           `json:"body_html,omitempty"`
	Actors            *ActorData       `json:"actors,omitempty"`
	Items             []PageItem       `json:"items,omitempty"`
	Prev              string           `json:"prev,omitempty"`
	Next              string           `json:"next,omitempty"`
	// Verify is the verification-wall page model (v11 VerifyWall::page). It
	// is non-nil only for the content-list verify wall miss.
	Verify *VerifyData `json:"verify,omitempty"`
	// ChannelNav is the pre-rendered channel_strip HTML (site chrome nav)
	// produced by the ChannelNavRenderer. It is empty when no renderer is
	// wired (F00 no-wiring state) or the route carries no channel region.
	ChannelNav string `json:"channel_nav,omitempty"`
}

// VerifyData mirrors ssr/internal/page.VerifyData: the theme verify-wall page
// model (v11 VerifyWall::page: site.name, lang, verify.type, verify.cookie).
type VerifyData struct {
	SiteName     string `json:"site_name,omitempty"`
	Lang         string `json:"lang,omitempty"`
	VerifyType   string `json:"verify_type,omitempty"`
	VerifyCookie string `json:"verify_cookie,omitempty"`
	Title        string `json:"title,omitempty"`
}

// PageItem mirrors ssr/internal/page.Item.
type PageItem struct {
	ID    int64  `json:"id,omitempty"`
	Pic   string `json:"pic,omitempty"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// Site is the publish-gated site context resolved from a request Host. A nil
// *Site means "no site configured" (empty database): the endpoint then serves
// the synthetic home instead of erroring, matching v11's rule that a domain
// fallback is never a rejection.
type Site struct {
	SiteID      *int64
	Mobile      bool
	DefaultLang string
	// Domain is the normalized canonical domain ("" when site.url is unset).
	Domain string
	// Published is the site publish gate (v11 site-publish). false -> reject.
	Published       bool
	Template        string
	HTMLDir, AdsDir string
	// Langs are the enabled language tags. Empty means the single default
	// language zh-Hans.
	Langs []string
	// Keywords / Description are the site-level SEO defaults (v11 site row
	// keywords/description), used by listing pages that have no per-object
	// SEO of their own.
	Keywords    string
	Description string
}

// SiteResolver resolves a normalized domain to its Site. It is the dependency
// boundary for the site table + ConfigService (publish state, enabled
// languages, template pack). Returning (nil, nil) means "no site configured"
// (empty database); a non-nil error is surfaced, never silently degraded.
type SiteResolver interface {
	Resolve(ctx context.Context, domain string) (*Site, error)
}

// Result is the content-level verdict returned by ContentResolver after the
// service's site/publish/language/route gates have all passed.
type Result struct {
	RetryAfter         int
	Logout             bool
	PasswordAction     string
	ETag, CacheControl string
	ServiceWorker      bool
	PublishEnter       bool
	SwitchLang         string
	// SEO is an authorized, localized projection. Never serialized to SSR.
	SEO         *metadata.Theme
	Kind        string
	Status      int
	Location    string
	ContentType string
	Body        []byte
	Page        *Page
	// NoStore marks a miss that must never be written to (or replayed from)
	// the shared page cache — e.g. the content-list verification wall page,
	// which v11 VerifyWall::page returns as 200 no-store before
	// PageCacheGate::remember. When true, no licence is granted.
	NoStore bool
	// PageType selects the cache TTL and Tags are the content tags granted
	// for a miss (cache.md §5, e.g. home, content:vod:42). They are used only
	// by the licence issuer; a zero PageType falls back to cachepolicy.PageDetail.
	// AllowedKeys belongs to this action, not the entire site.
	AllowedKeys []string
	PageType    cachepolicy.PageType
	Tags        []string
}

// ContentResolver resolves a matched, permitted route to its content: a cache
// hit (Kind=hit + Body), a page model (Kind=miss + Page), a redirect
// (Kind=redirect + Location) or a rejection (Kind=reject + Status, e.g. a
// password-protected object). A miss with a nil Page means "no business data";
// the service turns that into the synthetic home on the home route or a 404
// reject on any other route.
type ContentResolver interface {
	Resolve(ctx context.Context, site *Site, r Route, req Request) (Result, error)
}

// Service is the resolve endpoint. It owns the decision order
// (method -> site -> publish -> language -> route -> permission/content) and
// the synthetic-home fallback; the site and content reads stay behind the two
// provider boundaries so the whole order is testable without a database.
type Service struct {
	routes          func(context.Context, string) (Route, bool, error)
	preview         func(context.Context, string, string) bool
	visibility      func(context.Context, Request) (*visibility.Scope, error)
	seo             func(context.Context, *Site, *Page, metadata.Theme) (string, error)
	sites           SiteResolver
	content         ContentResolver
	chrome          ChannelNavRenderer
	licenses        *LicenseIssuer
	registerLicense func(context.Context, cachewrite.License) error
	gate            *cachegate.Gate
	customRoute     func(ctx context.Context, path string) (Route, bool, error)
}

// New returns a Service. A nil provider is treated as its safe default: a nil
// SiteResolver means "no site configured" (empty database), and a nil
// ContentResolver means "no business data" — both resolve to the synthetic
// home on the home route, never a panic or a hard error.
func New(sites SiteResolver, content ContentResolver) *Service {
	return &Service{sites: sites, content: content}
}

// WithVisibility resolves one identity and taxonomy snapshot for content,
// category navigation and cache lookup after the structural gates.
func (s *Service) WithVisibility(fn func(context.Context, Request) (*visibility.Scope, error)) *Service {
	s.visibility = fn
	return s
}

// WithSEO projects only public misses, before the shared cache lookup.
func (s *Service) WithSEO(fn func(context.Context, *Site, *Page, metadata.Theme) (string, error)) *Service {
	s.seo = fn
	return s
}

func (s *Service) WithLicenseRegistration(register func(context.Context, cachewrite.License) error) *Service {
	s.registerLicense = register
	return s
}

// WithLicenses attaches the optional cache-licence issuer. Without it the
// service never grants a licence (F00 behaviour); with it, a rendered miss of
// real content carries the short-lived cache licence that the SSR echoes back
// to the cache write endpoint.
func (s *Service) WithLicenses(l *LicenseIssuer) *Service {
	s.licenses = l
	return s
}

// WithGate attaches the optional page-cache read gate. With it, a cacheable
// miss is first checked against the cache reader: a hit is replayed as
// Kind=hit without reaching the SSR renderer; a miss falls through to the
// page model + licence. Without it every request renders (the F00 behaviour).
func (s *Service) WithGate(g *cachegate.Gate) *Service {
	s.gate = g
	return s
}

func (s *Service) WithRoutes(routes func(context.Context, string) (Route, bool, error)) *Service {
	s.routes = routes
	return s
}

// WithCustomRoute attaches the optional url_rule-aware route fallback (v11
// Route::miss → UrlRuleDispatch::parseAny). When matchRoute returns unknown,
// this hook reverse-resolves the path (e.g. a custom url_rule.actor template
// like /star/{id}.html) into a detail Route so the content resolver can serve
// it instead of 404ing.
func (s *Service) WithCustomRoute(fn func(ctx context.Context, path string) (Route, bool, error)) *Service {
	s.customRoute = fn
	return s
}

// WithChannelNav attaches the optional channel-nav (channel_strip) renderer.
// Without it a miss page carries no channel nav (F00 no-wiring state); with it,
// every miss page gets the pre-rendered channel nav HTML in Page.Data.ChannelNav.
func (s *Service) WithChannelNav(r ChannelNavRenderer) *Service {
	s.chrome = r
	return s
}

// Resolve judges one page request and returns the verdict. It never returns a
// 5xx for a bad input: every input-shaped problem is a reject (4xx), and only
// a provider error is returned as a real error for the caller to map to a
// controlled 502/503 at the HTTP boundary.
func (s *Service) Resolve(ctx context.Context, req Request) (Response, error) {
	// 1. method gate: the resolve endpoint serves page GETs/HEADs only.
	if !isPageMethod(req.Method) {
		return Response{Kind: KindReject, Status: http.StatusMethodNotAllowed}, nil
	}

	// 2. site gate: normalize the raw Host once and resolve the site state.
	// An illegal/absent host normalizes to "" (the v11 fallback), which the
	// site resolver may map to the default site or to "no site configured".
	var site *Site
	if s.sites != nil {
		domain := normalizeHost(req.Host)
		var err error
		site, err = s.sites.Resolve(ctx, domain)
		if err != nil {
			return Response{}, err
		}
	}

	// 3. publish gate (skipped when no site is configured = empty database).
	if site != nil && !site.Published {
		return Response{Kind: KindReject, Status: http.StatusNotFound}, nil
	}

	// 4. language gate: a leading language prefix that is not enabled is a
	// route that does not exist -> 404, never a silent fallback.
	lang, rest, hasPrefix := splitLang(req.Path)
	if hasPrefix && !langEnabled(site, lang) {
		return Response{Kind: KindReject, Status: http.StatusNotFound}, nil
	}

	var r Route
	var ok bool
	var redirect string
	if s.routes != nil && rest != "/" {
		var err error
		r, ok, err = s.routes(ctx, rest)
		if err != nil {
			return Response{}, err
		}
	} else {
		r, redirect, ok = matchRoute(rest)
		if !ok && s.customRoute != nil {
			var err error
			r, ok, err = s.customRoute(ctx, rest)
			if err != nil {
				return Response{}, err
			}
		}
	}
	if !ok {
		return Response{Kind: KindReject, Status: http.StatusNotFound}, nil
	}
	if redirect != "" {
		// Re-prepend the language prefix that splitLang stripped, so
		// /en/actor/42 redirects to /en/actor/42.html (never drops the lang).
		if hasPrefix {
			redirect = "/" + lang + redirect
		}
		return Response{Kind: KindRedirect, Status: http.StatusMovedPermanently, Location: redirect}, nil
	}

	// 6. permission + content: the content resolver is reached only after the
	// structural gates pass; it may still reject (permission), redirect, hit
	// or miss.
	if s.content == nil {
		return s.missOrSynthetic(ctx, site, r, req, nil, lang)
	}
	r.Lang = languageFor(site, lang).Lang
	site = s.preparePreview(ctx, site, &req)
	var private bool
	if s.visibility != nil {
		scope, err := s.visibility(ctx, req)
		if err != nil {
			return Response{}, err
		}
		ctx = visibility.WithScope(ctx, scope)
		private = req.MemberToken != "" && (scope.UserID == 0 || scope.PopedomFilter)
	}
	res, err := s.content.Resolve(ctx, site, r, req)
	if err != nil {
		return Response{}, err
	}

	switch res.Kind {
	case KindRedirect:
		return Response{Kind: KindRedirect, Status: statusOr(res.Status, http.StatusFound), Location: res.Location, Logout: res.Logout, PublishEnter: res.PublishEnter, SwitchLang: res.SwitchLang}, nil
	case KindHit:
		return Response{
			Kind:        KindHit,
			Status:      statusOr(res.Status, http.StatusOK),
			ContentType: contentTypeOr(res.ContentType), ETag: res.ETag, CacheControl: res.CacheControl, ServiceWorker: res.ServiceWorker,
			Body: res.Body,
		}, nil
	case KindReject:
		return Response{Kind: KindReject, Status: statusOr(res.Status, http.StatusNotFound), PasswordAction: res.PasswordAction, RetryAfter: res.RetryAfter}, nil
	case KindMiss:
		resp, err := s.missOrSynthetic(ctx, site, r, req, res.Page, lang)
		if err != nil {
			return Response{}, err
		}
		var variant string
		if s.seo != nil && res.SEO != nil && res.Page != nil && !res.Page.NoStore {
			variant, err = s.seo(ctx, site, resp.Page, *res.SEO)
			if err != nil {
				return Response{}, err
			}
		}
		if resp.Page != nil && (req.ContentGrant != "" || res.NoStore || private || req.HtmxRequest || req.AjaxTemplate || req.ThemeDesignPreview) {
			resp.Page.NoStore = true
		}
		// A licence is granted only for a real content miss (res.Page != nil),
		// never for the synthetic home or a no-store page (the verification wall),
		// and only when the issuer is configured.
		if !private && res.Page != nil && !res.NoStore && !res.Page.NoStore && s.licenses != nil {
			req.allowedKeys = res.AllowedKeys
			lic := s.licenses.Issue(ctx, site, resp.Page.Language.Lang, rest, req, res.PageType, res.Tags)
			if lic != nil {
				lic.SEOVariant = variant
				// Read path (v11 PageCacheGate::remember read half): a cache
				// hit replays the stored bytes without reaching the SSR render.
				if s.gate != nil {
					if body, ct, hit := s.gate.Read(ctx, *lic); hit {
						return Response{
							Kind:        KindHit,
							Status:      http.StatusOK,
							ContentType: ct,
							Body:        body,
						}, nil
					}
				}
				if s.registerLicense == nil || s.registerLicense(ctx, *lic) == nil {
					resp.License = lic
				}
			}
		}
		return resp, nil
	default:
		return Response{Kind: KindReject, Status: http.StatusNotFound}, nil
	}
}

// missOrSynthetic turns a miss into the final response: a miss with a page
// model is returned as-is; a miss with no data becomes the synthetic home on
// the home route or a 404 reject anywhere else (no fabricated content for a
// route that has no data). When a channel-nav renderer is wired, the resolved
// page gets its channel nav HTML attached; a renderer error is surfaced (never
// silently dropped) so the caller maps it to a controlled 502.
func (s *Service) missOrSynthetic(ctx context.Context, site *Site, r Route, req Request, p *Page, lang string) (Response, error) {
	var page *Page
	if p != nil {
		page = p
	} else if r.Kind == RouteHome {
		page = SyntheticHome(req.Path, pageFromQuery(req))
	} else {
		return Response{Kind: KindReject, Status: http.StatusNotFound}, nil
	}
	page.Language = languageFor(site, lang)
	if s.chrome != nil {
		nav, err := s.chrome.RenderChannelNav(ctx, site, r)
		if err != nil {
			return Response{}, err
		}
		page.Data.ChannelNav = nav
	}
	return Response{Kind: KindMiss, Page: page}, nil
}

func statusOr(status, fallback int) int {
	if status == 0 {
		return fallback
	}
	return status
}

func contentTypeOr(ct string) string {
	if ct == "" {
		return "text/html; charset=utf-8"
	}
	return ct
}
