// Package rssfeed implements the D05 RssFeedService.Feed() slice: the full
// RSS/search-engine feed rendering — variant whitelist → XML, :map → site,
// canonical domain/scheme trust, content feed (vod/art) and read-through page
// cache. It mirrors v11 app/common/service/rss/RssFeedService.php::feed() and
// ::render() (05-ssr.md A3/C, G05).
//
// The slice is an orchestration + rendering layer over narrow dependency
// boundaries (no database, cache store, config store or HTTP dependency):
//
//   - variant normalization/whitelist and :map→site disambiguation reuse the
//     sibling rss package (variant.go / site.go), so the rules are not
//     duplicated here;
//   - canonical domain selection reuses seo.CanonicalDomain; scheme trust and
//     authority assembly reuse seometa.CanonicalScheme/BestEffortScheme/
//     AuthorityFor (the exact v11 "拿不准协议时不生成，不猜" rule);
//   - content rows come through ContentFeeder for kind vod/art — the same
//     source v11 VodPublicService::feed / ArtPublicService::feed expose; the
//     production GORM adapter is wired by the integrator (D02/D03);
//   - the read-through page cache uses pagekey.BuildKey, cachepolicy.TTLFor
//     and the cachestore Get/Put adapter (raw XML value, tagged home), exactly
//     like v11 PageCacheService::get/put in feed().
//
// Feed returns ErrNotFound (404) for every rejected request — an illegal
// variant, a :map directory that matches zero or more than one site, a missing
// site row, or an untrusted canonical domain/protocol. A provider failure
// (config/db/cache-context) is returned verbatim for the caller to map to a
// controlled 5xx; the page-cache read itself degrades to a miss and the write
// is fire-and-forget, so neither can turn a healthy render into an error.
package rssfeed

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rss"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// ErrNotFound is the RSS 404 sentinel, shared with the sibling rss package
// (v11 HttpException(404) for every rejected RSS request). Map-site resolution
// (rss.Service) and this slice both return it, so callers map it to 404.
var ErrNotFound = rss.ErrNotFound

// CodeNotFound is the machine code the HTTP layer maps ErrNotFound to.
const CodeNotFound = "not_found"

// Code maps an error to the v11 machine code the HTTP layer uses. It is a
// convenience so the integrator maps ErrNotFound to 404 not_found; any other
// error returns "" (caller maps it to a controlled 5xx).
func Code(err error) string {
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// Site is the resolved site row's feed-relevant fields (v11 site.name /
// site.description). The remaining site columns are irrelevant to feed output.
type Site struct {
	Name        string
	Description string
}

// SiteResolver finds a site row. (nil, nil) means "not found" → Feed returns
// ErrNotFound (v11 `siteId !== null && site === null`).
type SiteResolver interface {
	Find(ctx context.Context, id int64) (*Site, error)
}

// ConfigProvider reads the small slice of v11 ConfigService the feed needs:
// the global site name/description (site scope), the default language
// (lang.default) and the install directory (site.install_dir, via
// InstallDir::current).
type ConfigProvider interface {
	SiteName(ctx context.Context) (string, error)
	SiteDescription(ctx context.Context) (string, error)
	DefaultLang(ctx context.Context) (string, error)
	InstallDir(ctx context.Context) (string, error)
}

// DomainProvider is the canonical domain/scheme trust boundary. Rows returns
// the ordered enabled domain whitelist (for seo.CanonicalDomain); MainDomain
// returns the normalized site.url host ("" when unset); SiteURL returns the
// raw site.url (for scheme/authority). It mirrors the same boundary in the
// seometa package so a production adapter satisfies both.
type DomainProvider interface {
	Rows(ctx context.Context) ([]seo.DomainRow, error)
	MainDomain(ctx context.Context) (string, error)
	SiteURL(ctx context.Context) (string, error)
}

// FeedRow is one content row of the feed, the columns v11 selects in
// VodPublicService::feed (id,en,name,remarks,content,pic,hits,type_id,
// updated_at + type name/en) and ArtPublicService::feed (the same minus hits
// and type name). TypeName and Hits are empty/zero for kind art, exactly like
// v11 (the video:video block that reads them is vod-only).
type FeedRow struct {
	ID        int64
	En        string
	Name      string
	Remarks   string
	Content   string
	Pic       string
	Hits      int64
	TypeID    int64
	TypeName  string
	TypeEn    string
	UpdatedAt time.Time
}

// ContentFeeder returns the feed rows for a kind (urlrule.KindVod /
// urlrule.KindArt), excluding the given hidden type ids, ordered updated_at
// desc then id desc, capped at 100 (v11 VodPublicService::feed /
// ArtPublicService::feed). The production adapter wires the public vod/art
// read services; the Pic column is already resolved to its public form by the
// adapter (v11 LegacyApiSupport::imageUrl, a D02/D16a concern, stays at that
// boundary — see the package gap note).
type ContentFeeder interface {
	Feed(ctx context.Context, kind urlrule.Kind, excludeTypeIDs []int64) ([]FeedRow, error)
}

// MapSiteResolver resolves a :map directory to a single site id (v11
// RssFeedService::mappedSite). The sibling *rss.Service satisfies it via
// MapSiteAdapter (rss models ids as int32; this slice uses int64 to match
// seo/sites). ErrNotFound means a malformed directory, zero matches or an
// ambiguous multi-site match without a trusted current site.
type MapSiteResolver interface {
	ResolveSite(ctx context.Context, mapDir string, currentSiteID *int64) (int64, error)
}

// URLRule builds content URLs and resolves aliases (v11 UrlRuleService::build
// and ::resolveAlias). A *urlrule.Service satisfies it.
type URLRule interface {
	Build(ctx context.Context, kind urlrule.Kind, params urlrule.Params) (string, error)
	ResolveAlias(idModeKind urlrule.Kind, id int64, rawAlias string) (string, error)
}

// Cache is the read-through page cache boundary, matching v11
// PageCacheService::get/put. *cachestore.Service satisfies it: Get degrades a
// read failure to hit=false (a miss), and Put is fire-and-forget (never fails
// the rendered response). The value is the raw XML string (not the page gate's
// {body, response_type} JSON), exactly as v11 feed() stores it.
type Cache interface {
	Get(ctx context.Context, key string) (value string, hit bool, err error)
	Put(ctx context.Context, key, value string, tags []string, ttl time.Duration, authenticated bool) error
}

// CacheContext supplies the cache-key version tokens and the guest-hidden type
// ids that enter the RSS cache key (v11 RssFeedService::feed's versions array):
// the six cache-domain versions (config, domain_resolve, site_resolve, vod,
// art, type, via CacheKey::make) and PopedomFilterService::guestHiddenTypeIds.
// The hidden ids also exclude invisible types from the content feed.
type CacheContext interface {
	Versions(ctx context.Context) ([]string, error)
	HiddenTypeIDs(ctx context.Context) ([]int64, error)
}

// Service implements RssFeedService::feed/render.
type Service struct {
	sites    SiteResolver
	config   ConfigProvider
	domains  DomainProvider
	feeder   ContentFeeder
	mapSites MapSiteResolver
	urlRule  URLRule
	cache    Cache
	cacheCtx CacheContext
	policy   cachepolicy.Policy
	now      func() time.Time
}

// Config wires a Service. URLRule and Config are required (a nil value panics
// on first use); the read boundaries (sites/domains/feeder/mapSites) and the
// cache may be nil and degrade to their safe empty/absent defaults — which for
// an untrusted domain means a 404, and for the cache means never read/write.
// A zero Policy is resolved to the v11 factory defaults (ttl_home=3600).
type Config struct {
	URLRule  URLRule
	Config   ConfigProvider
	Sites    SiteResolver
	Domains  DomainProvider
	Feeder   ContentFeeder
	MapSites MapSiteResolver
	Cache    Cache
	CacheCtx CacheContext
	Policy   cachepolicy.Policy
}

// New returns a Service over the given dependencies. The clock defaults to
// time.Now (tests in this package may override the unexported now field).
func New(cfg Config) *Service {
	policy := cfg.Policy
	if policy == (cachepolicy.Policy{}) {
		policy = cachepolicy.New(cachepolicy.Config{})
	}
	return &Service{
		sites:    cfg.Sites,
		config:   cfg.Config,
		domains:  cfg.Domains,
		feeder:   cfg.Feeder,
		mapSites: cfg.MapSites,
		urlRule:  cfg.URLRule,
		cache:    cfg.Cache,
		cacheCtx: cfg.CacheCtx,
		policy:   policy,
		now:      time.Now,
	}
}

// Feed renders the feed for a variant (index/baidu/google/so/sogou/bing/sm,
// optional ".xml" suffix), an optional :map directory and the trusted current
// site (siteID) / request domain (requestDomain), mirroring v11
// RssFeedService::feed. mapDir and requestDomain use "" for null.
//
// The rejection order is exactly v11's: variant → map→site → site existence →
// canonical domain/scheme trust, each producing ErrNotFound (404).
func (s *Service) Feed(ctx context.Context, variant, mapDir string, siteID *int64, requestDomain string) (string, error) {
	// v11 feed() strips exactly one ".xml" suffix and then tests strict
	// membership — never normalizing twice. IsValidVariant already folds its
	// own normalization in, so check the raw token first, then normalize the
	// accepted token for rendering ("google.xml.xml" is 404, "google.xml" is
	// accepted and rendered as "google").
	if !rss.IsValidVariant(variant) {
		return "", ErrNotFound
	}
	variant = rss.NormalizeVariant(variant)

	if mapDir != "" {
		resolved, err := s.resolveMapSite(ctx, mapDir, siteID)
		if err != nil {
			return "", err
		}
		siteID = &resolved
	}

	var site *Site
	if siteID != nil {
		st, err := s.sites.Find(ctx, *siteID)
		if err != nil {
			return "", err
		}
		if st == nil {
			return "", ErrNotFound
		}
		site = st
	}

	base, err := s.trustedBase(ctx, siteID)
	if err != nil {
		return "", err
	}

	lang, err := s.config.DefaultLang(ctx)
	if err != nil {
		return "", err
	}

	hidden, tokens, err := s.cacheTokens(ctx)
	if err != nil {
		return "", err
	}

	var key string
	if requestDomain != "" {
		key = s.buildKey(variant, siteID, base, requestDomain, lang, tokens)
		if key != "" && s.cache != nil {
			if cached, hit, _ := s.cache.Get(ctx, key); hit {
				return cached, nil
			}
		}
	}

	name, description, err := s.resolveNameDescription(ctx, site)
	if err != nil {
		return "", err
	}

	xml, err := s.render(ctx, variant, base, name, description, hidden)
	if err != nil {
		return "", err
	}

	if key != "" && s.cache != nil {
		ttl := time.Duration(s.policy.TTLFor(cachepolicy.PageHome)) * time.Second
		_ = s.cache.Put(ctx, key, xml, []string{cachegate.HomeTag}, ttl, false)
	}

	return xml, nil
}

// resolveMapSite delegates to the MapSiteResolver, mapping the resolver's
// ErrNotFound to this slice's sentinel and passing storage errors through.
// A nil resolver with a non-empty mapDir is treated as "no unique site can be
// resolved" (ErrNotFound) — the same 404 v11 yields for a map matching zero
// sites, never a hard failure.
func (s *Service) resolveMapSite(ctx context.Context, mapDir string, siteID *int64) (int64, error) {
	if s.mapSites == nil {
		return 0, ErrNotFound
	}
	id, err := s.mapSites.ResolveSite(ctx, mapDir, siteID)
	if errors.Is(err, ErrNotFound) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// trustedBase assembles scheme://authority[+install-dir] after the v11 trust
// check: canonicalDomain (seo.CanonicalDomain) plus canonicalScheme
// (siteID==nil, untrusted → "") or bestEffortScheme (siteID!=nil, https
// fallback). An empty domain or scheme is ErrNotFound (404) — never a guessed
// protocol (v11 "拿不准协议时不生成，不猜").
func (s *Service) trustedBase(ctx context.Context, siteID *int64) (string, error) {
	base, err := s.ContentBase(ctx, siteID)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", ErrNotFound
	}
	installDir, err := s.config.InstallDir(ctx)
	if err != nil {
		return "", err
	}
	return base + strings.TrimRight(installDir, "/"), nil
}

func (s *Service) ContentBase(ctx context.Context, siteID *int64) (string, error) {
	var rows []seo.DomainRow
	var mainDomain, siteURL string
	if s.domains != nil {
		var err error
		rows, err = s.domains.Rows(ctx)
		if err != nil {
			return "", err
		}
		mainDomain, err = s.domains.MainDomain(ctx)
		if err != nil {
			return "", err
		}
		siteURL, err = s.domains.SiteURL(ctx)
		if err != nil {
			return "", err
		}
	}

	domain := seo.CanonicalDomain(rows, mainDomain, siteID)
	scheme := ""
	if siteID == nil {
		scheme = seometa.CanonicalScheme(siteURL, mainDomain, domain)
	} else {
		scheme = seometa.BestEffortScheme(siteURL)
	}
	if domain == "" || scheme == "" {
		return "", nil
	}
	authority := seometa.AuthorityFor(siteURL, mainDomain, domain)
	return scheme + "://" + authority, nil
}

// cacheTokens returns the guest-hidden type ids (for feed exclusion) and the
// full version token list (six cache-domain versions + "hidden:{ids}") that
// enters the cache-key route component, mirroring v11's versions array. A nil
// CacheContext yields empty versions and no hidden ids (an empty, renderable
// feed — the popedom-filter adapter is the integrator's wiring).
func (s *Service) cacheTokens(ctx context.Context) (hidden []int64, tokens []string, err error) {
	if s.cacheCtx == nil {
		return nil, nil, nil
	}
	versions, err := s.cacheCtx.Versions(ctx)
	if err != nil {
		return nil, nil, err
	}
	hidden, err = s.cacheCtx.HiddenTypeIDs(ctx)
	if err != nil {
		return nil, nil, err
	}
	tokens = append(append([]string{}, versions...), "hidden:"+joinInt64(hidden, ","))
	return hidden, tokens, nil
}

// buildKey assembles the RSS page-cache key (v11 feed's buildKey call): the
// route is "rss:{variant}:{siteId|0}:{base}:{sha256(versions)}" and the domain
// is the trusted request domain. It never falls back to a raw Host.
func (s *Service) buildKey(variant string, siteID *int64, base, requestDomain, lang string, tokens []string) string {
	route := fmt.Sprintf("rss:%s:%d:%s:%s", variant, siteIDInt(siteID), base, sha256Hex(strings.Join(tokens, "|")))
	return pagekey.BuildKey(requestDomain, lang, route, nil, nil, false, "")
}

// resolveNameDescription picks the site row's name/description when a concrete
// site resolved, else the global config site.name/site.description (v11
// `$site['name'] ?? $global['name']`).
func (s *Service) resolveNameDescription(ctx context.Context, site *Site) (string, string, error) {
	if site != nil {
		return site.Name, site.Description, nil
	}
	name, err := s.config.SiteName(ctx)
	if err != nil {
		return "", "", err
	}
	description, err := s.config.SiteDescription(ctx)
	if err != nil {
		return "", "", err
	}
	return name, description, nil
}

func siteIDInt(siteID *int64) int64 {
	if siteID == nil {
		return 0
	}
	return *siteID
}

func joinInt64(vals []int64, sep string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.FormatInt(v, 10)
	}
	return strings.Join(parts, sep)
}
