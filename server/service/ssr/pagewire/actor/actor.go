// Package actor is the pagewire adapter for the MOD01 actor browsing service
// (server/service/ssr/actorpage). It turns the actorpage.Service into a
// resolve.ContentResolver for both the actor index (/actor, /{lang}/actor) and
// the actor detail (/actor/{id}, /{lang}/actor/{id}) routes, and provides the
// production adapters for the three cross-domain boundaries the actor page
// needs:
//
//   - IdentityResolver — the member token -> actorpage.Identity mapping over
//     the member auth service (v11 ClientIdentity::resolve /
//     UserAuthService::findUserByToken);
//   - AccessPolicy — the member-group detail permission + popedom hidden-type
//     set over member/access + member/groups (v11 UserAccessService::isAllowed
//     / PopedomFilterService::hiddenTypeIds);
//   - ShowGate — the content-list verification wall over member/captcha
//     (v11 ContentListGateService::assertAccessible + VerifyChallengeService).
//
// The Resolver itself only matches the "actor" route kind: an empty route id is
// the index, a non-empty id is the detail. It builds the full resolve.Page
// (template / title / description / canonical / data) from the actorpage
// payload; the cache licence and the page-level SEO domain/scheme assembly are
// the integrator's cachewrite/seometa wiring, not this adapter.
//
// Wiring notes for W07 (integration/modules) — the two public seams this
// package deliberately does NOT modify:
//
//  1. Route: resolve.matchRoute currently only matches the two-segment detail
//     shapes. The index route `/actor` (and `/{lang}/actor`) therefore 404s
//     before any ContentResolver is reached. The integrator must extend
//     matchRoute (or the switch that feeds it) so `/actor` resolves to
//     resolve.Route{Kind:"actor", ID:""}; this Resolver already handles that
//     empty-id shape. No resolve type change is needed for the route.
//  2. Member token: the internal resolve.Request DTO has no user-context field
//     yet, so TokenSource must be wired once the integrator adds it (e.g.
//     Request.MemberToken, populated from the browser member token/cookie and
//     forwarded by the SSR with the service-identity header). Until then a nil
//     TokenSource yields guest identity; the permission gate still decides
//     (never a default allow). The ShowGate token also reads only the
//     `verify_token` query value today — the v11 X-Verify-Token header and the
//     `show_verify` cookie need the same Request extension.
//
// Construction example (the integrator composes these from db / valkey / the
// already-loaded ssr/config.Snapshot):
//
//	cfg, _     := LoadConfig(ctx, db)                       // user.status / content_list.* / lang.default
//	accessSvc, groupsSvc, defs := NewAccessService(db)      // member/access + member/groups over user_group
//	typeIDs    := NewTypeIDSource(db)                       // SELECT id FROM type
//	policy     := NewAccessPolicy(accessSvc, groupsSvc, defs, cfg, typeIDs)
//	captchaSvc := NewShowCaptchaService(valkey, prefix, nil) // member/captcha over Valkey
//	gate       := NewShowGate(captchaSvc, cfg)
//	authSvc    := auth.New(authStore, auth.NewTokenStoreAdapter(tokensStore), nil, auth.Deps{})
//	identity   := NewIdentityResolver(authSvc)
//	urls       := urlrule.New(urlruleCfg, aliasStore)
//	svc        := actorpage.New(db, urls, actorpage.Config{SiteName: snap.SiteName, DefaultLang: cfg.DefaultLang, EnabledLangs: snap.Langs}).
//	                WithAccessPolicy(policy).WithShowGate(gate)
//	res        := New(svc, identity, tokenSource, Meta{SiteName: snap.SiteName, DefaultLang: cfg.DefaultLang, EnabledLangs: snap.Langs})
package actor

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// tagRe matches an HTML tag for the v11 striptags-equivalent meta description.
var tagRe = regexp.MustCompile(`<[^>]*>`)

// Meta is the page-level SEO context the Resolver needs (site name + the
// default/enabled language set + the actor SEO config). It is the same data
// the integrator passes to actorpage.New's Config; keeping a copy here lets
// the Resolver assemble the title/canonical without reaching into the
// actorpage service internals.
type Meta struct {
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
	// ActorName / ActorKey / ActorDes are the v11 `seo.actor_name` /
	// `seo.actor_key` / `seo.actor_des` config values (the actor index page
	// title/keywords/description). Empty falls back to the factory defaults.
	ActorName string
	ActorKey  string
	ActorDes  string
}

// ActorNameOrDefault returns the configured actor index title, falling back to
// the v11 factory default "演员首页".
func (m Meta) ActorNameOrDefault() string {
	if m.ActorName != "" {
		return m.ActorName
	}
	return "演员首页"
}

// ActorKeyOrDefault returns the configured actor index keywords, falling back
// to the v11 factory default.
func (m Meta) ActorKeyOrDefault() string {
	if m.ActorKey != "" {
		return m.ActorKey
	}
	return "大陆明星,港台明星,日韩明星,欧美明星,最火明星"
}

// ActorDesOrDefault returns the configured actor index description, falling
// back to the v11 factory default.
func (m Meta) ActorDesOrDefault() string {
	if m.ActorDes != "" {
		return m.ActorDes
	}
	return "明星个人信息介绍"
}

// TokenSource extracts the raw member token from the resolve request. It is
// nil until the integrator adds the user-context field to resolve.Request; a
// nil source means "no token" (guest), and the permission gate still decides.
type TokenSource func(req resolve.Request) string

// IdentityResolver resolves the trusted member identity from a member token.
// It is produced by NewIdentityResolver; a nil resolver fails closed on any
// non-guest path (see Resolve).
type IdentityResolver func(ctx context.Context, memberToken string) (actorpage.Identity, error)

// Resolver adapts actorpage.Service to resolve.ContentResolver.
type Resolver struct {
	actor    *actorpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

// New returns a Resolver. identity/token may be nil (see the type docs for the
// fail-closed consequences).
func New(actor *actorpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{actor: actor, identity: identity, token: token, meta: meta}
}

// Resolve implements resolve.ContentResolver for the actor index and detail
// routes. Any other route kind is a miss (the shared switch dispatches those
// elsewhere).
func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "actor" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	lang := r.effectiveLang(langFromPath(req.Path))
	if route.ID == "" {
		return r.list(ctx, site, lang, req)
	}
	return r.detail(ctx, site, lang, route.ID, req)
}

// list resolves the actor index route: query validation + show wall are
// pre-checked inside actorpage.Service.List before any content read.
func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (resolve.Result, error) {
	// The show-wall token follows v11 VerifyWall::token priority: X-Verify-Token
	// header > verify_token query > mac_verify_<type> cookie. It is stripped from
	// the validated query.
	showToken := req.VerifyToken
	if showToken == "" {
		showToken = firstQueryValue(req.Query, "verify_token")
	}
	if showToken == "" {
		showToken = req.VerifyCookie
	}
	query := withoutKey(req.Query, "verify_token")

	data, err := r.actor.List(ctx, lang, query, showToken)
	if err != nil {
		return r.mapActorError(err, site, lang)
	}
	return resolve.Result{
		Kind:        resolve.KindMiss,
		SEO:         &metadata.Theme{Module: "actor"},
		Page:        r.buildListPage(site, lang, data),
		AllowedKeys: actorpage.PageQueryKeys(),
		PageType:    cachepolicy.PageCategory,
		Tags:        []string{cachegate.HomeTag},
	}, nil
}

// detail resolves the actor detail route: the identity is resolved first, then
// actorpage.Service.Detail pre-checks the member-group permission.
func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (resolve.Result, error) {
	identity, err := r.resolveIdentity(ctx, req)
	if err != nil {
		return resolve.Result{}, err
	}

	data, err := r.actor.Detail(ctx, lang, id, identity)
	if err != nil {
		return r.mapActorError(err, site, lang)
	}
	if data.Actor == nil {
		return resolve.Result{Kind: resolve.KindReject, Status: 404}, nil
	}
	actorID, typeID := data.Actor.ID, data.Actor.TypeID
	var tags []string
	if actorID > 0 {
		// v11 PageCacheInvalidator uses the content domain 'actor' (not the DNS
		// domain) for content/category tags, matching InvalidateContent('actor',
		// id, type_id) so a write actually drops the detail cache entry.
		tags = []string{
			cachegate.ContentTag("actor", int(actorID)),
			cachegate.CategoryTag("actor", int(typeID)),
			cachegate.HomeTag,
		}
	}
	return resolve.Result{
		Kind:     resolve.KindMiss,
		SEO:      &metadata.Theme{Item: metadata.Item{Kind: "actor", ID: data.Actor.ID, Name: data.Actor.Name, Blurb: data.Actor.Blurb, Content: data.Actor.Content, Pic: data.Actor.Pic, Tags: data.Actor.Tags}},
		Page:     r.buildDetailPage(site, lang, data),
		PageType: cachepolicy.PageDetail,
		Tags:     tags,
	}, nil
}

// resolveIdentity maps the request's member token to an actorpage.Identity.
// A nil identity resolver fails closed (never a guessed guest).
func (r *Resolver) resolveIdentity(ctx context.Context, req resolve.Request) (actorpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		if token == "" {
			// No token and no resolver: treat as guest; the wired permission
			// gate still decides. (A guest with the default groups is allowed,
			// a restricted guest group is denied.)
			return actorpage.Guest, nil
		}
		return actorpage.Identity{}, errors.New("pagewire/actor: no identity resolver wired")
	}
	return r.identity(ctx, token)
}

// effectiveLang normalises a missing prefix to the site default language.
func (r *Resolver) effectiveLang(lang string) string {
	if lang == "" {
		if r.meta.DefaultLang != "" {
			return r.meta.DefaultLang
		}
		return defaultLangTag
	}
	return lang
}

// buildListPage assembles the actor index page model with the SEO fields.
// The list title is theme-specific (v11): the default theme uses
// maccms.seo.actor.name ("演员首页") and adds " - site.name"; kanju/lulu use
// T.t('pt_actor') ("演员") and their templates add " - site.name". The server
// therefore emits the base title only, and each theme appends the site name.
func (r *Resolver) buildListPage(site *resolve.Site, lang string, data resolve.ActorData) *resolve.Page {
	var title string
	if r.theme(site) == "default" {
		title = r.meta.ActorNameOrDefault() // "演员首页"
	} else {
		title = "演员" // v11 pt_actor
	}
	keys, desc := r.meta.ActorKeyOrDefault(), r.meta.ActorDesOrDefault()
	// Only configured SEO is content. The renderer owns translated factory
	// labels, including the default theme's actor index title.
	if lang != "" && lang != defaultLangTag {
		title, keys, desc = "", r.meta.ActorKey, r.meta.ActorDes
		if r.theme(site) == "default" {
			title = r.meta.ActorName
		}
	}
	return &resolve.Page{
		Template:    r.theme(site) + "/actor/index",
		Title:       title,
		Keywords:    keys,
		Description: desc,
		Canonical:   r.canonicalFor(lang, data),
		Data:        resolve.PageData{Actors: &data},
	}
}

// buildDetailPage assembles the actor detail page model with the SEO fields.
func (r *Resolver) buildDetailPage(site *resolve.Site, lang string, data resolve.ActorData) *resolve.Page {
	title := ""
	description := ""
	keywords := ""
	if data.Actor != nil {
		title = data.Actor.Name
		// Detail meta description is theme-specific (v11): the default theme
		// uses content|striptags|substring(150); kanju/lulu seo_meta.twig use
		// blurb → content.
		if r.theme(site) == "default" {
			description = actorMetaDescription(data.Actor.Content)
		} else {
			description = data.Actor.Blurb
			if description == "" {
				description = actorMetaDescription(data.Actor.Content)
			}
		}
		// v11 kanju/lulu detail keywords are the actor's tags.
		keywords = strings.Join(data.Actor.Tags, ",")
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return &resolve.Page{
		Template:    r.theme(site) + "/actor/detail",
		Title:       title,
		Keywords:    keywords,
		Description: description,
		Canonical:   r.canonicalFor(lang, data),
		Data:        resolve.PageData{Actors: &data},
	}
}

// actorMetaDescription strips HTML tags from the actor content and truncates to
// 150 runes (v11 actor.content|striptags|substring(150)).
func actorMetaDescription(content string) string {
	s := tagRe.ReplaceAllString(content, "")
	runes := []rune(s)
	if len(runes) > 150 {
		runes = runes[:150]
	}
	return string(runes)
}

// canonicalFor derives the language-prefixed canonical path: the detail card's
// unprefixed URL for detail pages, or the current-language alternate href for
// the index.
func (r *Resolver) canonicalFor(lang string, data resolve.ActorData) string {
	if data.Actor != nil && data.Actor.URL != "" {
		return r.langPrefix(lang) + data.Actor.URL
	}
	for _, a := range data.Alternates {
		if a.Lang == lang {
			return a.Href
		}
	}
	return ""
}

// langPrefix returns the leading language segment ("" for the default language).
func (r *Resolver) langPrefix(lang string) string {
	if lang == "" || lang == r.meta.DefaultLang {
		return ""
	}
	return "/" + lang
}

// theme returns the active template pack (resolve.Site.Template), defaulting to
// "default" so the template token is always concrete.
func (r *Resolver) theme(site *resolve.Site) string {
	if site != nil && site.Template != "" {
		return site.Template
	}
	return "default"
}

// langFromPath returns the language tag when the first path segment is one of
// the nine v11 tags, else "" (the default language).
func langFromPath(path string) string {
	if len(path) < 2 || path[0] != '/' {
		return ""
	}
	rest := path[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			if langTags[rest[:i]] {
				return rest[:i]
			}
			return ""
		}
	}
	if langTags[rest] {
		return rest
	}
	return ""
}

// langTags is the nine v11 language tags recognized in a leading prefix.
var langTags = map[string]bool{
	"zh-Hans": true, "zh-Hant": true, "en": true, "ja": true,
	"ko": true, "de": true, "es": true, "fr": true, "pt": true,
}

// mapActorError maps actorpage sentinel errors to a resolve verdict. A
// dependency-unavailable (or any other real error) is returned as an error so
// the HTTP boundary maps it to a controlled 502/503, matching the fail-closed
// contract.
// mapActorError maps actorpage sentinel errors to a resolve verdict. A
// dependency-unavailable (or any other real error) is returned as an error so
// the HTTP boundary maps it to a controlled 502/503, matching the fail-closed
// contract.
func (r *Resolver) mapActorError(err error, site *resolve.Site, lang string) (resolve.Result, error) {
	switch {
	case errors.Is(err, actorpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, actorpage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, actorpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	case errors.Is(err, actorpage.ErrContentListDisabled):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, actorpage.ErrVerificationRequired):
		// v11 VerifyWall::page: render the theme verification wall page (200
		// no-store) rather than a bare 403. NoStore prevents a licence/cache
		// write, so an unverified request can never cache the wall and block
		// later verified requests at the same URL.
		return resolve.Result{Kind: resolve.KindMiss, NoStore: true, Page: &resolve.Page{
			Template: r.theme(site) + "/public/verify",
			Robots:   "noindex,nofollow",
			NoStore:  true,
			Data: resolve.PageData{Verify: &resolve.VerifyData{
				SiteName:     r.meta.SiteName,
				Lang:         lang,
				VerifyType:   "show",
				VerifyCookie: "mac_verify_show",
			}},
		}}, nil
	default:
		return resolve.Result{}, err
	}
}

// firstQueryValue returns the first value of key, or "".
func firstQueryValue(q map[string][]string, key string) string {
	if vs, ok := q[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}

// withoutKey returns a copy of q without key.
func withoutKey(q map[string][]string, key string) map[string][]string {
	out := make(map[string][]string, len(q))
	for k, v := range q {
		if k != key {
			out[k] = v
		}
	}
	return out
}
