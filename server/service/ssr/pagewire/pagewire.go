// Package pagewire assembles the production adapters for the internal page
// resolve/cache contract (P1#2): it turns the real data sources — the MySQL
// `config`/`domain`/`site`/`vod` tables and a standalone Valkey — into the
// resolve.SiteResolver / resolve.ContentResolver / cachewrite.Service the
// internal listener (server/core) mounts.
//
// It reuses the existing slices without re-modelling their rules:
//
//   - the domain whitelist + main-domain fallback come from
//     sites.WhitelistCache + sites.MainDomainProvider + domains.DomainResolver;
//   - the publish gate and enabled languages are read from the `site` table
//     and the `config` table (sites.Store + config.Loader);
//   - the page content is read from the real `vod` table (entity.Vod);
//   - the cache policy/state/store come from cachepolicy + cachewrite.
//
// Fail-explicit contract: a missing database (nil db) or a config-table read
// failure is returned as an error — the caller must refuse to start the
// internal listener, never fall back to the synthetic home. A missing Valkey
// degrades to "no cache licence / no write" (the genuine no-Valkey state),
// which is distinct from the F00 synthetic-home fallback.
package pagewire

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/config"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// DefaultPageSize is the home list page size used when no per-page override is
// configured (matches pagination.PerPageDefault).
const DefaultPageSize = 20

// contentVersionKey is the Valkey key holding the monotonic page-content tag
// version. It is bumped (SETNX 1 + INCR) on content invalidation; resolve
// stamps it into a licence and the StateChecker re-reads it at write time so a
// stale backfill carrying an older version is discarded.
const contentVersionKey = "cachever:page"

// VersionStore is the narrow Valkey surface the content tag version needs.
// A nil VersionStore means "no version source": Current returns an error and
// Bump is a no-op, so no licence is ever granted and no write re-check passes.
type VersionStore interface {
	Get(ctx context.Context, key string) (string, error)
	SetNX(ctx context.Context, key, value string) error
	Incr(ctx context.Context, key string) (int64, error)
}

// Wiring is the assembled internal-page dependency set.
type Wiring struct {
	Resolve *resolve.Service
	Cache   *cachewrite.Service
	// Version is the content tag-version source, exposed so invalidation
	// paths (D02/D03 content commits) can bump it; Bump also serves the
	// integration tests' stale-backfill scenarios.
	Version *ContentVersion
}

// New builds the production resolve + cachewrite wiring from db, valkey and the
// theme-design object store. prefix is the Valkey key prefix applied uniformly
// (physical key isolation); it may be empty. A nil db is returned as an error
// (fail explicit). A nil valkey degrades to "no cache licence / no write". A
// nil objectStore degrades the channel nav to the embedded preset seed (the
// no-storage fallback) until D16a wires the RustFS adapter.
func New(db *gorm.DB, valkey redis.UniversalClient, prefix string, objectStore storage.ObjectStore) (*Wiring, error) {
	if db == nil {
		return nil, errors.New("pagewire: internal pages require a configured database")
	}

	loader := config.NewLoader(db)
	snapshot, err := loader.Load(context.Background())
	if err != nil {
		return nil, fmt.Errorf("pagewire: load config: %w", err)
	}

	store := sites.NewStore(db)

	// Domain resolution: Valkey-cached whitelist over the `domain` table, with
	// the configured site.url as the main-domain fallback.
	var whitelist *sites.WhitelistCache
	var version *ContentVersion
	if valkey != nil {
		whitelist = sites.NewWhitelistCache(sites.NewRedisCache(valkey), store, prefix)
		version = newContentVersion(redisVersionStore{client: valkey}, prefix)
	} else {
		whitelist = sites.NewWhitelistCache(nil, store, prefix)
		version = newContentVersion(nil, prefix)
	}
	mainDomain := sites.NewMainDomainProvider(snapshotSource{snapshot: snapshot})
	domainResolver := domains.NewDomainResolver(whitelist, mainDomain)

	siteResolver := &siteResolver{
		domains:  domainResolver,
		sites:    store,
		snapshot: snapshot,
	}
	accessSvc, groupsSvc, defs := actorwire.NewAccessService(db)
	var content resolve.ContentResolver = &contentResolver{db: db, siteName: snapshot.SiteName, pageSize: DefaultPageSize, access: accessSvc}
	var memberAuth *auth.Service
	if valkey != nil {
		memberAuth = auth.New(auth.NewGormStore(db), auth.NewTokenStoreAdapter(tokens.NewValkeyStoreFromRedis(valkey, prefix)), nil, auth.Deps{})
	}
	identity := actorwire.NewIdentityResolver(memberAuth)

	// MOD01 actor browsing: compose the actor resolver with the home/vod
	// resolver. The actor resolver fails closed (503) when its permission or
	// show-wall boundary is not wired; the plain list still works.
	cfg, err := actorwire.LoadConfig(context.Background(), db)
	if err != nil {
		return nil, fmt.Errorf("pagewire: wire actor resolver: %w", err)
	}
	actorPolicy := actorwire.NewAccessPolicy(accessSvc, groupsSvc, defs, cfg, actorwire.NewTypeIDSource(db))
	actorResolver, urls := newActorResolver(db, valkey, prefix, snapshot, cfg, actorPolicy)
	content = &compositeContentResolver{actor: actorResolver, fallback: content}

	policy := cachepolicy.New(snapshot.PageCache)

	resolveService := resolve.New(siteResolver, content).WithSEO(themeSEO(db)).WithChannelNav(resolve.DefaultChannelNavRenderer{
		Categories: pagebuilder.NewGormCategoryResolver(db),
		// Pages is the no-storage fallback (embedded preset homepage seed).
		// Published reads the real published.json from the D16a object store
		// (the same storage.ObjectStore the themedesign.Service writes through).
		Pages:     resolve.HomePageTree{},
		Published: resolve.NewPublishedChromeReader(objectStore),
	}).WithCustomRoute(actorCustomRoute(urls)).WithVisibility(func(ctx context.Context, req resolve.Request) (*visibility.Scope, error) {
		id, err := identity(ctx, req.MemberToken)
		if err != nil {
			return nil, err
		}
		return visibility.Load(ctx, db, uint32(id.UserID))
	})
	if valkey != nil {
		issuer := resolve.NewLicenseIssuer(policy, version, resolve.LicenseConfig{
			// The actor list filter keys (v11 ActorPublicService::PAGE_QUERY_KEYS
			// minus page/per_page, which the pagekey pager already folds) must
			// survive into the cache key so different filters never share a page.
			AllowedKeys: []string{
				"page", "per_page", "type_id", "letter", "class", "tag", "level", "order",
				"wd", "sex", "sort", "ids", "area", "blood", "starsign",
			},
			HTMLDir:       snapshot.TemplateHTMLDir,
			AdsVariant:    "",
			PopedomFilter: snapshot.PopedomFilter,
		})
		resolveService = resolveService.WithLicenses(issuer)

		// Read gate (v11 PageCacheGate read half): the resolve side replays a
		// cache hit without reaching the SSR renderer, so cached pages are
		// actually served (and BumpDomain can invalidate them). The reader is
		// the same Valkey + prefix the cachewrite store uses.
		reader := cachestore.NewRedis(valkey, cachestore.Config{
			Enabled:                 snapshot.PageCache.Enabled,
			DisableForAuthenticated: snapshot.PageCache.DisableForAuthenticated,
			Prefix:                  prefix,
		})
		gate := cachegate.New(cachegate.Config{Policy: policy, Reader: reader})
		resolveService = resolveService.WithGate(gate)
	}

	cacheService := cachewrite.New(cachewrite.Config{
		Policy: policy,
		Store:  cacheStore(valkey, prefix),
		State: &stateChecker{
			sites:   siteResolver,
			version: version,
		},
	})

	return &Wiring{
		Resolve: resolveService,
		Cache:   cacheService,
		Version: version,
	}, nil
}

// cacheStore returns a cachewrite.Store over valkey, or nil when valkey is
// absent (writes then fail closed with ReasonStoreFailure).
func cacheStore(valkey redis.UniversalClient, prefix string) cachewrite.Store {
	if valkey == nil {
		return nil
	}
	return cachewrite.NewValkeyStoreFromRedis(valkey, prefix)
}

// siteResolver adapts domains.DomainResolver + the `site` table into the
// resolve.SiteResolver boundary (publish gate, template, enabled languages).
type siteResolver struct {
	domains  *domains.DomainResolver
	sites    sites.Store
	snapshot config.Snapshot
}

// Resolve maps a normalized request host to a publish-gated Site. A database
// failure is returned verbatim (the caller maps it to a controlled 502); a
// host that resolves to no concrete site still yields a Site (publish gate on,
// empty domain) so the content resolver — never the synthetic home — decides
// the page.
func (s *siteResolver) Resolve(ctx context.Context, host string) (*resolve.Site, error) {
	dc, err := s.domains.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	site := &resolve.Site{
		Domain:      dc.Domain,
		Published:   true,
		Template:    s.snapshot.TemplateActive,
		DefaultLang: s.snapshot.DefaultLang,
		Langs:       s.snapshot.Langs,
	}
	if dc.SiteID != nil {
		row, err := s.sites.FindSite(ctx, *dc.SiteID)
		if err != nil {
			return nil, err
		}
		if row != nil {
			site.Published = row.Status == 1
			site.Keywords = row.Keywords
			site.Description = row.Description
		}
	}
	return site, nil
}

// snapshotSource adapts the config snapshot to the sites.SiteURLSource boundary.
type snapshotSource struct {
	snapshot config.Snapshot
}

func (s snapshotSource) SiteURL(context.Context) (string, error) {
	return s.snapshot.SiteURL, nil
}

// contentResolver reads the real `vod` table into resolve.Page models. It
// never fabricates content: a home with no rows renders an empty list, and a
// detail whose row is absent (or not published) is a miss with no page, which
// the resolve service turns into a 404.
type contentResolver struct {
	access   *access.Service
	db       *gorm.DB
	siteName string
	pageSize int
}

// Resolve implements resolve.ContentResolver for the home route and the vod
// detail route. Every other detail kind has no content adapter yet and
// resolves to a miss with no page (404), never fabricated data.
func (c *contentResolver) Resolve(ctx context.Context, _ *resolve.Site, r resolve.Route, req resolve.Request) (resolve.Result, error) {
	switch r.Kind {
	case resolve.RouteHome:
		return c.home(ctx, req)
	case "vod":
		return c.vodDetail(ctx, r.ID)
	default:
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
}

// home reads the published vod list (status=1, not recycled) and returns the
// real home page model with pager links derived from the request page number.
func (c *contentResolver) home(ctx context.Context, req resolve.Request) (resolve.Result, error) {
	page := pageFromQuery(req)
	var rows []struct {
		ID   uint32 `gorm:"column:id"`
		Name string `gorm:"column:name"`
		Pic  string `gorm:"column:pic"`
	}
	q := c.db.WithContext(ctx).Table("vod").
		Select("id", "name", "pic").
		Where("status = ? AND recycled_at IS NULL", 1).
		Order("id DESC").
		Limit(c.pageSize + 1). // fetch one extra to detect a next page
		Offset((page - 1) * c.pageSize)
	q = visibility.Exclude(q, "type_id", visibility.From(ctx).PublicIDs())
	if err := q.Find(&rows).Error; err != nil {
		return resolve.Result{}, fmt.Errorf("pagewire: home vod list: %w", err)
	}

	hasNext := len(rows) > c.pageSize
	if hasNext {
		rows = rows[:c.pageSize]
	}
	items := make([]resolve.PageItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, resolve.PageItem{
			Title: r.Name,
			Pic:   r.Pic,
			URL:   "/vod/" + strconv.FormatUint(uint64(r.ID), 10) + ".html",
		})
	}
	p := &resolve.Page{
		Template:    "page.html",
		Title:       c.siteName,
		Description: "",
		Data:        resolve.PageData{Items: items},
	}
	if page > 1 {
		p.Data.Prev = seoPaged(req.Path, page-1)
	}
	if hasNext {
		p.Data.Next = seoPaged(req.Path, page+1)
	}
	return resolve.Result{
		Kind:     resolve.KindMiss,
		Page:     p,
		SEO:      &metadata.Theme{Slot: "index", Canonical: seo.PagedCanonical(req.Path, page)},
		PageType: cachepolicy.PageHome,
		Tags:     []string{"home"},
	}, nil
}

// vodDetail reads a single published vod and returns its real detail page.
func (c *contentResolver) vodDetail(ctx context.Context, idRaw string) (resolve.Result, error) {
	id, err := strconv.ParseUint(idRaw, 10, 32)
	if err != nil {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	var v struct {
		entity.Vod
		SEOTitle string `gorm:"column:seo_title"`
		SEODes   string `gorm:"column:seo_des"`
	}
	scope := visibility.From(ctx)
	err = scope.ExcludeDisabled(c.db.WithContext(ctx).Table("vod"), "type_id").
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).
		Select("id", "name", "blurb", "content", "pic", "type_id", "seo_title", "seo_des", "group_id", "points", "pwd").
		First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	if err != nil {
		return resolve.Result{}, fmt.Errorf("pagewire: vod detail: %w", err)
	}
	if scope.MemberEnabled {
		ok, err := c.access.IsAllowed(ctx, scope.UserID, int(v.TypeID), access.ActionDetail)
		if err != nil {
			return resolve.Result{}, err
		}
		if !ok {
			return resolve.Result{Kind: resolve.KindReject, Status: 403}, nil
		}
	}
	if v.GroupID != 0 || v.Points != 0 || v.Pwd != "" {
		return resolve.Result{Kind: resolve.KindReject, Status: 403}, nil
	}
	item := metadata.Item{Kind: "vod", ID: int64(id), Name: v.Name, Content: v.Content, Blurb: v.Blurb, Pic: v.Pic, SEO: metadata.Fields{Title: v.SEOTitle, Description: v.SEODes}}
	if err := c.db.WithContext(ctx).Table("content_tag ct").Joins("JOIN tag t ON t.id=ct.tag_id").Where("ct.mid=1 AND ct.rid=?", id).Order("ct.sort,ct.tag_id").Pluck("t.name", &item.Tags).Error; err != nil {
		return resolve.Result{}, err
	}
	var typ metadata.Fields
	if v.TypeID != 0 {
		if err := c.db.WithContext(ctx).Table("type").Select("seo_des AS description,seo_key AS keywords").Where("id=? AND status=1", v.TypeID).Limit(1).Find(&typ).Error; err != nil {
			return resolve.Result{}, err
		}
	}
	p := &resolve.Page{
		Template:    "page.html",
		Title:       v.Name,
		Description: v.Blurb,
		Data:        resolve.PageData{},
	}
	return resolve.Result{
		Kind:     resolve.KindMiss,
		Page:     p,
		SEO:      &metadata.Theme{Item: item, Type: typ, Canonical: "/vod/" + strconv.FormatUint(id, 10) + ".html"},
		PageType: cachepolicy.PageDetail,
		Tags:     []string{"content:vod:" + strconv.FormatUint(id, 10)},
	}, nil
}

// pageFromQuery parses the validated page number, defaulting to 1 and treating
// any invalid value as 1 (the v11 pre-clamp), mirroring resolve's synthetic
// home page handling.
func pageFromQuery(req resolve.Request) int {
	vals, ok := req.Query["page"]
	if !ok || len(vals) == 0 {
		return 1
	}
	p, err := strconv.Atoi(vals[0])
	if err != nil || p < 1 {
		return 1
	}
	if p > 1000000000 {
		return 1
	}
	return p
}

// seoPaged renders the paged canonical URL for a path and page number.
func seoPaged(path string, page int) string {
	sep := "?"
	for _, r := range path {
		if r == '?' {
			sep = "&"
			break
		}
	}
	return path + sep + "page=" + strconv.Itoa(page)
}

// ContentVersion reads and bumps the monotonic page-content tag version over a
// Valkey counter, mirroring sites.WhitelistCache's bumpDomain pattern
// (SETNX 1 then INCR so the first bump moves 1→2 and cannot equal the
// pre-bump baseline).
type ContentVersion struct {
	store  VersionStore
	prefix string
}

func newContentVersion(store VersionStore, prefix string) *ContentVersion {
	return &ContentVersion{store: store, prefix: prefix}
}

func (v *ContentVersion) key() string { return v.prefix + contentVersionKey }

// Current returns the current tag version: 1 when the key is missing or the
// read is degraded (the same safe fallback sites.WhitelistCache uses). A nil
// store returns an error so no licence is granted without a version source.
func (v *ContentVersion) Current(ctx context.Context) (cachewrite.Version, error) {
	if v.store == nil {
		return 0, errors.New("pagewire: no content version source")
	}
	raw, err := v.store.Get(ctx, v.key())
	if err != nil {
		return 1, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		return 1, nil
	}
	return cachewrite.Version(n), nil
}

// Bump advances the tag version (SETNX 1 + INCR). A nil store is a no-op that
// returns nil; a real failure is returned so invalidation callers know the
// bump did not take effect.
func (v *ContentVersion) Bump(ctx context.Context) error {
	if v.store == nil {
		return nil
	}
	if err := v.store.SetNX(ctx, v.key(), "1"); err != nil {
		return err
	}
	_, err := v.store.Incr(ctx, v.key())
	return err
}

// stateChecker re-checks a licence at write time: the current tag version and
// whether the licensed site is still published. A version/store failure is
// returned as an error so cachewrite fails closed (ReasonStateUnavailable).
type stateChecker struct {
	sites   resolve.SiteResolver
	version *ContentVersion
}

// Check implements cachewrite.StateChecker.
func (s *stateChecker) Check(ctx context.Context, lic cachewrite.License) (cachewrite.State, error) {
	version, err := s.version.Current(ctx)
	if err != nil {
		return cachewrite.State{}, err
	}
	site, err := s.sites.Resolve(ctx, lic.Domain)
	if err != nil {
		return cachewrite.State{}, err
	}
	online := site != nil && site.Published
	return cachewrite.State{Version: version, Online: online}, nil
}

// redisVersionStore adapts a go-redis client to VersionStore.
type redisVersionStore struct {
	client redis.UniversalClient
}

func (r redisVersionStore) Get(ctx context.Context, key string) (string, error) {
	return r.client.Get(ctx, key).Result()
}

func (r redisVersionStore) SetNX(ctx context.Context, key, value string) error {
	_, err := r.client.SetNX(ctx, key, value, 0).Result()
	return err
}

func (r redisVersionStore) Incr(ctx context.Context, key string) (int64, error) {
	return r.client.Incr(ctx, key).Result()
}

// compositeContentResolver dispatches by route kind: actor routes go to the
// actor resolver, everything else to the home/vod fallback.
type compositeContentResolver struct {
	actor    resolve.ContentResolver
	fallback resolve.ContentResolver
}

// Resolve implements resolve.ContentResolver.
func (c *compositeContentResolver) Resolve(ctx context.Context, site *resolve.Site, r resolve.Route, req resolve.Request) (resolve.Result, error) {
	if r.Kind == "actor" {
		return c.actor.Resolve(ctx, site, r, req)
	}
	return c.fallback.Resolve(ctx, site, r, req)
}

// memberTokenSource extracts the member bearer token from the resolve request.
func memberTokenSource(req resolve.Request) string { return req.MemberToken }

// newActorResolver shares the Page API's resolved identity with detail checks.
func newActorResolver(db *gorm.DB, valkey redis.UniversalClient, prefix string, snapshot config.Snapshot, cfg actorwire.Config, policy actorpage.AccessPolicy) (resolve.ContentResolver, *urlrule.Service) {
	identity := func(ctx context.Context, _ string) (actorpage.Identity, error) {
		uid := visibility.From(ctx).UserID
		return actorpage.Identity{UserID: int64(uid), Authenticated: uid != 0}, nil
	}
	var gate actorpage.ShowGate
	if valkey != nil {
		gate = actorwire.NewShowGate(actorwire.NewShowCaptchaService(valkey, prefix, nil), cfg)
	} else {
		gate = actorwire.NewShowGate(nil, cfg)
	}

	urls := urlrule.New(loadURLRuleConfig(context.Background(), db), newGormAliasStore(db))
	svc := actorpage.New(db, urls, actorpage.Config{
		SiteName:     snapshot.SiteName,
		DefaultLang:  cfg.DefaultLang,
		EnabledLangs: snapshot.Langs,
	}).WithAccessPolicy(policy).WithShowGate(gate)

	seoName, seoKey, seoDes := loadActorSeo(context.Background(), db)
	return actorwire.New(svc, identity, memberTokenSource, actorwire.Meta{
		SiteName:     snapshot.SiteName,
		DefaultLang:  cfg.DefaultLang,
		EnabledLangs: snapshot.Langs,
		ActorName:    seoName,
		ActorKey:     seoKey,
		ActorDes:     seoDes,
	}), urls
}

// actorCustomRoute reverse-resolves a custom url_rule.actor template path (v11
// Route::miss → UrlRuleDispatch::parseAny) into an actor detail Route. It only
// matches the actor kind (MOD01); other custom-template kinds remain 404 until
// their resolvers wire their own hook.
func actorCustomRoute(urls *urlrule.Service) func(ctx context.Context, path string) (resolve.Route, bool, error) {
	if urls == nil {
		return nil
	}
	return func(ctx context.Context, path string) (resolve.Route, bool, error) {
		res, err := urls.Parse(ctx, path)
		if err != nil || res.Kind != urlrule.KindActor {
			return resolve.Route{}, false, nil
		}
		raw, ok := res.Params["id"]
		if !ok {
			return resolve.Route{}, false, nil
		}
		var idStr string
		switch v := raw.(type) {
		case int64:
			idStr = strconv.FormatInt(v, 10)
		case string:
			idStr = v
		default:
			return resolve.Route{}, false, nil
		}
		if idStr == "" {
			return resolve.Route{}, false, nil
		}
		return resolve.Route{Kind: "actor", ID: idStr}, true, nil
	}
}

// loadActorSeo reads the v11 `seo` scope's actor index SEO fields from the
// `config` table (actor_name / actor_key / actor_des), falling back to empty
// (the Resolver then uses the factory defaults).
func loadActorSeo(ctx context.Context, db *gorm.DB) (name, key, des string) {
	if db == nil {
		return "", "", ""
	}
	var rows []urlRuleConfigRow
	if err := db.WithContext(ctx).Table("config").
		Select("name", "value").
		Where("scope = ? AND name IN ?", "seo", []string{"actor_name", "actor_key", "actor_des"}).
		Find(&rows).Error; err != nil {
		return "", "", ""
	}
	for _, r := range rows {
		switch r.Name {
		case "actor_name":
			name = strValue(r.Value)
		case "actor_key":
			key = strValue(r.Value)
		case "actor_des":
			des = strValue(r.Value)
		}
	}
	return name, key, des
}
