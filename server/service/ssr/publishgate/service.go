package publishgate

import (
	"net/http"
	"strings"
)

// SiteConfig is the site + lang configuration the gate routes read. It mirrors
// the v11 ConfigService `site` scope keys consumed by Index::index/enter/
// switchLang/publishGroup and the `lang` scope consumed by
// HomePageLanguageService — expressed as plain data so this package stays free
// of any config store.
type SiteConfig struct {
	// Name is site.name (the site identity surfaced by V10405).
	Name string
	// PublishStatus is site.publish_status: true enables the gate.
	PublishStatus bool
	// PublishGroups is site.publish_groups (the domain-group JSON).
	PublishGroups string
	// PublishLinks is site.publish_links (the legacy "name|url" text).
	PublishLinks string
	// PublishPermanentText / PublishPermanentURL are the permanent-address
	// display fields shown on the gate/group pages.
	PublishPermanentText string
	PublishPermanentURL  string

	// Langs is the lang scope (default + enabled languages).
	Langs LanguageConfig
}

// SiteInfo is the public site info (V10405 GET /api/site): the site identity
// plus the enabled languages. It mirrors the site scope's public fields plus
// the lang scope's default_lang / enabled_langs that
// ConfigService::publicSite() appends.
type SiteInfo struct {
	Name         string
	DefaultLang  string
	EnabledLangs []string
}

// Cookie is one Set-Cookie directive the integrator must emit. Secure is false
// by default; the switchLang content_lang cookie is marked Secure only when
// the request is HTTPS (v11 request->isSsl()), which is the integrator's HTTP
// boundary, not a pure-service concern.
type Cookie struct {
	Name     string
	Value    string
	MaxAge   int
	Path     string
	HTTPOnly bool
	SameSite string
	Secure   bool
}

// Verdict is the outcome of a gate route: a redirect (enter/switchLang carry a
// Location and the optional no-store headers) or, for the group page, a miss
// with the GroupPage model. Status 0 means the integrator's default (302 for a
// redirect).
type Verdict struct {
	Status   int
	Location string
	Headers  map[string]string
	Cookies  []Cookie
	Page     *GroupPage
}

// Service wires a SiteConfig into the gate routes and the home language
// routing.
type Service struct {
	cfg SiteConfig
}

// New returns a Service over cfg.
func New(cfg SiteConfig) *Service {
	return &Service{cfg: cfg}
}

func (s *Service) langDefault() string {
	if s.cfg.Langs.Default != "" {
		return s.cfg.Langs.Default
	}
	return DefaultLang
}

func (s *Service) langsEnabled() []string {
	return s.cfg.Langs.Enabled
}

// SiteInfo returns the public site info (V10405): site identity + enabled
// languages.
func (s *Service) SiteInfo() SiteInfo {
	return SiteInfo{
		Name:         s.cfg.Name,
		DefaultLang:  s.langDefault(),
		EnabledLangs: s.langsEnabled(),
	}
}

// Home resolves the home route GET / (lang "") or GET /:lang. It delegates to
// ResolveLanguage; a disabled/unknown language prefix is ErrNotFound (404),
// never a silent fallback. The returned Language's Alternates list contains
// only enabled languages.
func (s *Service) Home(lang string) (Language, error) {
	return ResolveLanguage(lang, LanguageConfig{
		Default: s.langDefault(),
		Enabled: s.langsEnabled(),
	})
}

// Enter returns the verdict for GET /site-publish/enter (Index::enter): set
// the entered cookie and redirect to the home root (302).
func (s *Service) Enter() Verdict {
	return Verdict{
		Status:   http.StatusFound,
		Location: "/",
		Cookies: []Cookie{{
			Name:   EnteredCookieName,
			Value:  "1",
			MaxAge: EnteredCookieTTL,
			Path:   "/",
		}},
	}
}

// SwitchLang returns the verdict for GET /lang/switch (Index::switchLang):
// a disabled target is ErrNotFound (404); otherwise a 302 to the language-
// prefixed (or default-unprefixed) location with the no-store headers and the
// content_lang cookie. back is the sanitized + language-rebased return path
// (default "/").
func (s *Service) SwitchLang(to, back string) (Verdict, error) {
	enabled := s.langsEnabled()
	def := s.langDefault()

	if !contains(enabled, to) {
		return Verdict{}, ErrNotFound
	}

	back = switchBack(back, enabled)
	location := switchLocation(to, def, back)

	return Verdict{
		Status:   http.StatusFound,
		Location: location,
		Headers:  NoStoreHeaders(),
		Cookies: []Cookie{{
			Name:     LangCookieName,
			Value:    to,
			MaxAge:   LangCookieTTL,
			Path:     "/",
			HTTPOnly: true,
			SameSite: "Lax",
			Secure:   false, // integrator sets true on HTTPS (v11 isSsl())
		}},
	}, nil
}

// switchBack mirrors Index::switchLang's back sanitization + language rebase:
// an over-long, non-root, protocol-relative, scheme-carrying or control-byte
// value collapses to "/"; then a leading enabled-language segment is stripped
// (so the redirect never double-prefixes the language).
func switchBack(back string, enabled []string) string {
	if back == "" {
		back = "/"
	}
	if len(back) > switchBackMax || back[0] != '/' ||
		strings.HasPrefix(back, "//") || strings.HasPrefix(back, "/\\") ||
		strings.Contains(back, "://") || hasControlByte(back) {
		return "/"
	}

	trimmed := strings.TrimLeft(back, "/")
	first, rest := trimmed, ""
	if i := strings.IndexByte(trimmed, '/'); i >= 0 {
		first, rest = trimmed[:i], trimmed[i+1:]
	}
	if contains(enabled, first) {
		return "/" + rest
	}
	return back
}

// switchLocation mirrors Index::switchLang's location assembly: the default
// language redirects to the (rebased) back path unprefixed; any other language
// prefixes "/{lang}" (with "/" preserved when back is the bare root).
func switchLocation(target, def, back string) string {
	if target == def {
		return back
	}
	if back == "/" {
		return "/" + target + "/"
	}
	return "/" + target + back
}

// GateGroup is one group entry rendered on the gate page (id, title, href).
type GateGroup struct {
	ID    string
	Title string
	Href  string
}

// GatePage is the publish gate page model (Index::renderPublishGate). It is
// served for the home route when the gate is active and the visitor has not
// entered; it carries no-store headers and is never written to PageCache.
type GatePage struct {
	SiteName      string
	DefaultLang   string
	EnabledLangs  []string
	Lang          string
	Canonical     string
	Alternates    []Alternate
	EnterHref     string
	HasPermanent  bool
	PermanentText string
	PermanentURL  string
	HasGroups     bool
	Groups        []GateGroup
	Links         []Link
}

// GateActive reports whether the home route (lang) with the given query and
// entered-cookie state should serve the publish gate page instead of the home
// page (Index::renderIndex's gate branch): publish_status on, the bare home
// (lang ""), a front-door request, and no entered cookie.
func (s *Service) GateActive(lang string, query map[string][]string, entered bool) bool {
	if !s.cfg.PublishStatus {
		return false
	}
	if lang != "" {
		return false
	}
	if !IsFrontDoor(query) {
		return false
	}
	return !entered
}

// GatePage returns the publish gate page model (Index::renderPublishGate). It
// mirrors the v11 data: the enter link, the permanent address fields, and
// either the parsed groups (with their detail hrefs) or the legacy links when
// no group is configured.
func (s *Service) GatePage() GatePage {
	def := s.langDefault()
	enabled := s.langsEnabled()
	permanent := resolvePermanent(s.cfg.PublishPermanentText, s.cfg.PublishPermanentURL)

	p := GatePage{
		SiteName:      s.cfg.Name,
		DefaultLang:   def,
		EnabledLangs:  enabled,
		Lang:          def,
		Canonical:     "/",
		Alternates:    []Alternate{{Lang: def, Href: "/"}},
		EnterHref:     EnterHref,
		HasPermanent:  permanent.has,
		PermanentText: permanent.text,
		PermanentURL:  permanent.url,
	}

	if groups := ParseGroups(s.cfg.PublishGroups); len(groups) > 0 {
		p.HasGroups = true
		for _, g := range groups {
			p.Groups = append(p.Groups, GateGroup{ID: g.ID, Title: g.Title, Href: GroupHrefPrefix + g.ID})
		}
	} else {
		p.HasGroups = false
		p.Links = ParseLinks(s.cfg.PublishLinks)
	}

	return p
}

// permanent is the resolved permanent-address display state (Index::
// resolvePermanent): has is true when either field is non-empty, and an empty
// text with a non-empty url falls back to the url as the display text.
type permanent struct {
	has  bool
	text string
	url  string
}

func resolvePermanent(text, url string) permanent {
	text = strings.TrimSpace(text)
	has := text != "" || url != ""
	if text == "" && url != "" {
		text = url
	}
	return permanent{has: has, text: text, url: url}
}

// GroupPage is the publish group detail page model (Index::publishGroup). It
// is served for GET /site-publish/group/:id and is never routed through the
// gate (no publish_status/cookie check) — a valid, configured group id is
// reachable even when the gate is off, exactly like v10/v11.
type GroupPage struct {
	SiteName      string
	DefaultLang   string
	EnabledLangs  []string
	Lang          string
	Canonical     string
	Alternates    []Alternate
	BackHref      string
	GroupTitle    string
	GroupHint     string
	GroupURLs     []string
	HasPermanent  bool
	PermanentText string
	PermanentURL  string
}

// Group returns the group page for GET /site-publish/group/:id. A malformed id
// or an unknown group is ErrNotFound (404), never a fallback.
func (s *Service) Group(id string) (GroupPage, error) {
	groups := ParseGroups(s.cfg.PublishGroups)
	group, ok := FindGroup(groups, id)
	if !ok {
		return GroupPage{}, ErrNotFound
	}

	def := s.langDefault()
	permanent := resolvePermanent(s.cfg.PublishPermanentText, s.cfg.PublishPermanentURL)

	return GroupPage{
		SiteName:      s.cfg.Name,
		DefaultLang:   def,
		EnabledLangs:  s.langsEnabled(),
		Lang:          def,
		Canonical:     GroupHrefPrefix + id,
		Alternates:    []Alternate{{Lang: def, Href: GroupHrefPrefix + id}},
		BackHref:      "/",
		GroupTitle:    group.Title,
		GroupHint:     group.Hint,
		GroupURLs:     group.URLs,
		HasPermanent:  permanent.has,
		PermanentText: permanent.text,
		PermanentURL:  permanent.url,
	}, nil
}
