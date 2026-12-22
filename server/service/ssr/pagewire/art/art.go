// Package art is the pagewire adapter for the ART01 article browsing service
// (server/service/ssr/artpage). It turns the artpage.Service into a
// resolve.ContentResolver for the article channel home (/art), detail
// (/art/{id}) and read page (/art/{id}/{page}), and provides the production
// AccessPolicy / IdentityResolver adapters over the member domain's real
// services.
//
// It reuses the pagewire/actor package's exported production constructors
// (NewAccessService / NewTypeIDSource / LoadConfig) and follows the same
// fail-closed pattern, but it does NOT modify pagewire/actor or any shared
// resolve/pagewire file.
//
// Wiring notes for W07 (integration/modules) — the public seams this package
// does NOT modify:
//
//  1. Routes: resolve.matchRoute only matches the two-segment detail shape
//     (/art/{id}). The channel home `/art` (and `/{lang}/art`) and the read
//     page `/art/{id}/{page}` (and `/{lang}/art/{id}/{page}`) therefore 404
//     before any ContentResolver is reached. The integrator must extend
//     matchRoute (or the switch that feeds it) so those shapes route to this
//     Resolver with route.Kind == "art"; this Resolver parses req.Path to
//     distinguish channel/detail/read, so no resolve type change is needed for
//     the route itself.
//  2. Page data: resolve.PageData has no `Arts` field yet. The integrator must
//     add `Arts *artpage.ArtData` (JSON tag `arts`) to resolve.PageData and map
//     it to page.data.arts on the SSR side. Until then ResolveFull carries the
//     Art data; Resolve (the ContentResolver seam) returns the SEO envelope.
//  3. Member token: resolve.Request has no user-context field yet; TokenSource
//     must be wired once the integrator adds it (same as pagewire/actor).
//  4. Password unlock / purchase: the production Valkey/GORM adapters for the
//     password-unlock evidence and the content_unlock purchase record do not
//     exist yet (catalog/publicapi.Store and trade/unlock.Store are
//     memory-only). Until W07 wires them, password-protected articles stay
//     locked and chargeable articles stay unpurchased (fail-closed).
//
// The password-wall page (detail_pwd) and its no-store are expressed through
// ArtData.Password (the SSR renders the wall); the no-store signal itself is a
// shared resolve.Result gap — the integrator must add a cacheable/no-store flag
// (or a PageType) so a password-pending detail is never licensed for caching.
package art

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// artPageRe matches a valid article page segment (v11 route.php `[1-9]\d{0,8}`).
var artPageRe = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// Meta is the page-level SEO context the Resolver needs.
type Meta struct {
	SiteName    string
	DefaultLang string
	// ArtName / ArtKey / ArtDes are the v11 `seo.art_name` / `art_key` /
	// `art_des` config values (the channel-home title/keywords/description).
	ArtName string
	ArtKey  string
	ArtDes  string
}

// ArtNameOrDefault returns the configured channel title, falling back to the
// v11 factory default "文章首页".
func (m Meta) ArtNameOrDefault() string {
	if m.ArtName != "" {
		return m.ArtName
	}
	return "文章首页"
}

// ArtKeyOrDefault returns the configured channel keywords, falling back to the
// v11 factory default.
func (m Meta) ArtKeyOrDefault() string {
	if m.ArtKey != "" {
		return m.ArtKey
	}
	return "新闻资讯,娱乐新闻,八卦娱乐,狗仔队,重大事件"
}

// ArtDesOrDefault returns the configured channel description, falling back to
// the v11 factory default.
func (m Meta) ArtDesOrDefault() string {
	if m.ArtDes != "" {
		return m.ArtDes
	}
	return "提供最新最快的新闻资讯"
}

// TokenSource extracts the raw member token from the resolve request (nil until
// the integrator adds the user-context field).
type TokenSource func(req resolve.Request) string

// Resolver adapts artpage.Service to resolve.ContentResolver.
type Resolver struct {
	art      *artpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

// New returns a Resolver. identity/token may be nil (see the type docs).
func New(art *artpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{art: art, identity: identity, token: token, meta: meta}
}

// fullResult is the adapter's full projection: the shared resolve.Page SEO
// envelope plus the Art data model (page.data.arts) and the cache disposition.
type fullResult struct {
	page     *resolve.Page
	art      *artpage.ArtData
	pageType cachepolicy.PageType
	tags     []string
}

// Resolve implements resolve.ContentResolver for the art routes.
func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "art" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveArt(ctx, site, route, req)
	if err != nil {
		return mapArtError(err)
	}
	// Glue the Art data into the shared page envelope (page.data.arts).
	fr.page.Data.Arts = fr.art
	// v11 Art.php::show renders ANY password-protected article (locked or
	// unlocked) as cacheable=false: the unlocked body must never enter the
	// shared cache and leak across identities. Both the Result-level signal
	// (skips the licence) and the Page-level signal (SSR no-store header) are
	// set.
	res := resolve.Result{Kind: resolve.KindMiss, Page: fr.page, PageType: fr.pageType, Tags: fr.tags}
	if fr.art != nil && fr.art.Password != nil {
		res.NoStore = true
		fr.page.NoStore = true
	}
	return res, nil
}

// ResolveFull returns the full projection (page + art data) for tests and for
// the integrator's resolve.PageData.Arts glue.
func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.art == nil {
		return fullResult{}, errNoService
	}
	fr, err := r.resolveArt(ctx, site, resolve.Route{Kind: "art"}, req)
	if err != nil {
		return fullResult{}, err
	}
	return fr, nil
}

func (r *Resolver) resolveArt(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (fullResult, error) {
	kind, id, page, ok := parseArtPath(req.Path)
	if !ok {
		// /art/{id}/{page} with an invalid page segment is a hard 404 (v11
		// route.php `[1-9]\d{0,8}`), never a detail fallback.
		if kind == artKindRead {
			return fullResult{}, artpage.ErrNotFound
		}
		// Custom url_rule.art template or {en} alias: the route already carries
		// the article id (reverse-resolved by the custom-route hook or the
		// literal /art/{id} shape).
		if route.ID != "" {
			lang := r.effectiveLang(langFromPath(req.Path))
			return r.detail(ctx, site, lang, route.ID, req)
		}
		return fullResult{}, artpage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	switch kind {
	case artKindList:
		return r.channel(ctx, site, lang, req)
	case artKindRead:
		return r.read(ctx, site, lang, id, page, req)
	default:
		return r.detail(ctx, site, lang, id, req)
	}
}

func (r *Resolver) channel(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	filter := artpage.NovelFilter{}
	if v := firstQuery(req.Query, "tid"); v != "" {
		n, _ := strconv.Atoi(v)
		filter.Tid = n
	}
	if v := firstQuery(req.Query, "sub"); v != "" {
		n, _ := strconv.Atoi(v)
		filter.Sub = n
	}
	if v := firstQuery(req.Query, "by"); v != "" {
		filter.By = strings.TrimSpace(v)
	}
	if v := firstQuery(req.Query, "page"); v != "" {
		n, _ := strconv.Atoi(v)
		filter.Page = n
	}

	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.art.Channel(ctx, lang, filter, identity)
	if err != nil {
		return fullResult{}, err
	}

	title := r.meta.ArtNameOrDefault()
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{
			Template:    r.theme(site) + "/art_index",
			Title:       title,
			Keywords:    r.meta.ArtKeyOrDefault(),
			Description: r.meta.ArtDesOrDefault(),
			Canonical:   r.langPrefix(lang) + "/art",
			Data:        resolve.PageData{},
		},
		art:      &data,
		pageType: cachepolicy.PageCategory,
		tags:     []string{cachegate.HomeTag},
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.art.Detail(ctx, lang, id, identity)
	if err != nil {
		return fullResult{}, err
	}

	title := ""
	description := ""
	keywords := ""
	canonical := ""
	if data.Art != nil {
		title = data.Art.Name
		description = stripTagsTruncate(data.Art.Blurb, 150)
		keywords = strings.Join(data.Art.Tags, ",")
		canonical = r.langPrefix(lang) + data.Art.URL
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	var typeID int64
	var artID int64
	if data.Art != nil {
		typeID = data.Art.TypeID
		artID = data.Art.ID
	}
	tags := []string{cachegate.HomeTag}
	if artID > 0 {
		tags = []string{
			cachegate.ContentTag("art", int(artID)),
			cachegate.CategoryTag("art", int(typeID)),
			cachegate.HomeTag,
		}
	}
	return fullResult{
		page: &resolve.Page{
			Template:    r.theme(site) + "/art_detail",
			Title:       title,
			Description: description,
			Keywords:    keywords,
			Canonical:   canonical,
			Data:        resolve.PageData{},
		},
		art:      &data,
		pageType: cachepolicy.PageDetail,
		tags:     tags,
	}, nil
}

func (r *Resolver) read(ctx context.Context, site *resolve.Site, lang, id string, page int, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.art.Read(ctx, lang, id, page, identity)
	if err != nil {
		return fullResult{}, err
	}

	// v11 read page title: "{chapter} - {article.name} - {site.name}".
	chapter := ""
	artName := ""
	if data.Art != nil {
		artName = data.Art.Name
	}
	if data.ReadPage != nil && data.ReadPage.Title != "" {
		chapter = data.ReadPage.Title
	}
	parts := make([]string, 0, 3)
	if chapter != "" {
		parts = append(parts, chapter)
	} else if artName != "" {
		parts = append(parts, artName)
	}
	if artName != "" && chapter != "" {
		parts = append(parts, artName)
	}
	if r.meta.SiteName != "" {
		parts = append(parts, r.meta.SiteName)
	}
	title := strings.Join(parts, " - ")
	var artID int64
	var typeID int64
	if data.Art != nil {
		artID = data.Art.ID
		typeID = data.Art.TypeID
	}
	tags := []string{cachegate.HomeTag}
	if artID > 0 {
		tags = []string{
			cachegate.ContentTag("art", int(artID)),
			cachegate.CategoryTag("art", int(typeID)),
			cachegate.HomeTag,
		}
	}
	return fullResult{
		page: &resolve.Page{
			Template:  r.theme(site) + "/art_read",
			Title:     title,
			Canonical: r.langPrefix(lang) + "/art/" + id + "/" + strconv.Itoa(page),
			Data:      resolve.PageData{},
		},
		art:      &data,
		pageType: cachepolicy.PageDetail,
		tags:     tags,
	}, nil
}

// identityOf resolves the request identity; a nil identity resolver with an
// empty token yields guest (the permission gate still decides), a non-empty
// token without a resolver fails closed.
func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (artpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	var id artpage.Identity
	if r.identity == nil {
		if token == "" {
			id = artpage.Guest
		} else {
			return artpage.Identity{}, errors.New("pagewire/art: no identity resolver wired")
		}
	} else {
		resolved, err := r.identity(ctx, token)
		if err != nil {
			return artpage.Identity{}, err
		}
		id = resolved
	}
	id.ClientIP = req.ClientIP
	return id, nil
}

func (r *Resolver) effectiveLang(lang string) string {
	if lang == "" {
		if r.meta.DefaultLang != "" {
			return r.meta.DefaultLang
		}
		return "zh-Hans"
	}
	return lang
}

func (r *Resolver) langPrefix(lang string) string {
	if lang == "" || lang == r.meta.DefaultLang {
		return ""
	}
	return "/" + lang
}

func (r *Resolver) theme(site *resolve.Site) string {
	if site != nil && site.Template != "" {
		return site.Template
	}
	return "default"
}

// --- route parsing ---

type artKind int

const (
	artKindList artKind = iota
	artKindDetail
	artKindRead
)

// parseArtPath parses a (language-prefixed or not) art path into kind/id/page.
func parseArtPath(path string) (artKind, string, int, bool) {
	rest := stripLangPrefix(path)
	segs := splitPath(rest)
	if len(segs) == 0 || segs[0] != "art" {
		return artKindList, "", 0, false
	}
	switch len(segs) {
	case 1:
		return artKindList, "", 0, true
	case 2:
		id, ok := stripHTMLExt(segs[1])
		if !ok || id == "" {
			return artKindDetail, "", 0, false
		}
		return artKindDetail, id, 0, true
	case 3:
		id := segs[1]
		// v11 route.php page segment is `[1-9]\d{0,8}`: no zero, no leading
		// zero, at most 9 digits. Anything else is a 404, not a detail fallback.
		if id == "" || !artPageRe.MatchString(segs[2]) {
			return artKindRead, id, 0, false
		}
		page, _ := strconv.Atoi(segs[2])
		return artKindRead, id, page, true
	default:
		return artKindList, "", 0, false
	}
}

func splitPath(path string) []string {
	trimmed := strings.TrimPrefix(path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func stripLangPrefix(path string) string {
	l := langFromPath(path)
	if l == "" {
		return path
	}
	rest := strings.TrimPrefix(path, "/"+l)
	if rest == "" {
		return "/"
	}
	return rest
}

func stripHTMLExt(s string) (string, bool) {
	if strings.HasSuffix(s, ".html") {
		return strings.TrimSuffix(s, ".html"), true
	}
	return s, true
}

// langFromPath returns the language tag when the first path segment is one of
// the nine v11 tags, else "".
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

var langTags = map[string]bool{
	"zh-Hans": true, "zh-Hant": true, "en": true, "ja": true,
	"ko": true, "de": true, "es": true, "fr": true, "pt": true,
}

// --- error mapping ---

func mapArtError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, artpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, artpage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, artpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	default:
		return resolve.Result{}, err
	}
}

// firstQuery returns the first value of key, or "".
func firstQuery(q map[string][]string, key string) string {
	if vs, ok := q[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}

var errNoService = errors.New("pagewire/art: no art service wired")

// tagRe matches an HTML tag for the v11 strip_tags-equivalent meta description.
var tagRe = regexp.MustCompile(`<[^>]*>`)

// stripTagsTruncate strips HTML tags and truncates to n runes (v11
// strip_tags|slice(0,n)).
func stripTagsTruncate(s string, n int) string {
	s = tagRe.ReplaceAllString(s, "")
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}
