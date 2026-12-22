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
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/config"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	artwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// DefaultPageSize is the home list page size used when no per-page override is
// configured (matches pagination.PerPageDefault).
const DefaultPageSize = 20

// memberTokenPrefix is the Valkey key prefix the member token store uses. It
// must match the public login/sign routes (initialize/sign_router.go,
// initialize/art_public_router.go) so a token issued by the public API is
// readable by the internal page listener.
const memberTokenPrefix = "cmsai:"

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
	var content resolve.ContentResolver = &contentResolver{db: db, siteName: snapshot.SiteName, pageSize: DefaultPageSize}

	// MOD01 actor browsing: compose the actor resolver with the home/vod
	// resolver. The actor resolver fails closed (503) when its permission or
	// show-wall boundary is not wired; the plain list still works.
	actorResolver, urls, err := newActorResolver(db, valkey, prefix, snapshot)
	if err != nil {
		return nil, fmt.Errorf("pagewire: wire actor resolver: %w", err)
	}
	artResolver, err := newArtResolver(db, valkey, prefix, snapshot)
	if err != nil {
		return nil, fmt.Errorf("pagewire: wire art resolver: %w", err)
	}
	content = &compositeContentResolver{actor: actorResolver, art: artResolver, fallback: content}

	policy := cachepolicy.New(snapshot.PageCache)

	resolveService := resolve.New(siteResolver, content).WithChannelNav(resolve.DefaultChannelNavRenderer{
		Categories: pagebuilder.NewGormCategoryResolver(db),
		// Pages is the no-storage fallback (embedded preset homepage seed).
		// Published reads the real published.json from the D16a object store
		// (the same storage.ObjectStore the themedesign.Service writes through).
		Pages:     resolve.HomePageTree{},
		Published: resolve.NewPublishedChromeReader(objectStore),
	}).WithCustomRoute(actorCustomRoute(urls))
	if valkey != nil {
		issuer := resolve.NewLicenseIssuer(policy, version, resolve.LicenseConfig{
			// The actor list filter keys (v11 ActorPublicService::PAGE_QUERY_KEYS
			// minus page/per_page, which the pagekey pager already folds) must
			// survive into the cache key so different filters never share a page.
			AllowedKeys: []string{
				"page", "per_page", "type_id", "letter", "class", "tag", "level", "order",
				"wd", "sex", "sort", "ids", "area", "blood", "starsign",
				// ART01 channel filter keys (v11 Art::index tid/sub/by).
				"tid", "sub", "by",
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
		Domain:    dc.Domain,
		Published: true,
		Template:  s.snapshot.TemplateActive,
		Langs:     s.snapshot.Langs,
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
	}
	q := c.db.WithContext(ctx).Table("vod").
		Select("id", "name").
		Where("status = ? AND recycled_at IS NULL", 1).
		Order("id DESC").
		Limit(c.pageSize + 1). // fetch one extra to detect a next page
		Offset((page - 1) * c.pageSize)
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
	var v entity.Vod
	err = c.db.WithContext(ctx).Table("vod").
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).
		Select("id", "name", "blurb").
		First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	if err != nil {
		return resolve.Result{}, fmt.Errorf("pagewire: vod detail: %w", err)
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
// actor resolver, art routes to the art resolver, everything else to the
// home/vod fallback.
type compositeContentResolver struct {
	actor    resolve.ContentResolver
	art      resolve.ContentResolver
	fallback resolve.ContentResolver
}

// Resolve implements resolve.ContentResolver.
func (c *compositeContentResolver) Resolve(ctx context.Context, site *resolve.Site, r resolve.Route, req resolve.Request) (resolve.Result, error) {
	switch r.Kind {
	case "actor":
		return c.actor.Resolve(ctx, site, r, req)
	case "art":
		return c.art.Resolve(ctx, site, r, req)
	}
	return c.fallback.Resolve(ctx, site, r, req)
}

// memberTokenSource extracts the member bearer token from the resolve request.
func memberTokenSource(req resolve.Request) string { return req.MemberToken }

// newActorResolver wires the MOD01 actor browsing resolver with its production
// boundaries: the actorpage GORM service, the member-group AccessPolicy, the
// content-list ShowGate, the member-auth IdentityResolver and the url_rule
// service. A nil valkey degrades the show gate (verify on -> fail closed) and
// the member identity (guest only); the plain actor list still works.
func newActorResolver(db *gorm.DB, valkey redis.UniversalClient, prefix string, snapshot config.Snapshot) (resolve.ContentResolver, *urlrule.Service, error) {
	cfg, err := actorwire.LoadConfig(context.Background(), db)
	if err != nil {
		return nil, nil, err
	}

	accessSvc, groupsSvc, defs := actorwire.NewAccessService(db)
	policy := actorwire.NewAccessPolicy(accessSvc, groupsSvc, defs, cfg, actorwire.NewTypeIDSource(db))

	var identity actorwire.IdentityResolver
	var gate actorpage.ShowGate
	if valkey != nil {
		authSvc := auth.New(
			auth.NewGormStore(db),
			auth.NewTokenStoreAdapter(tokens.NewValkeyStoreFromRedis(valkey, memberTokenPrefix)),
			nil,
			auth.Deps{},
		)
		identity = actorwire.NewIdentityResolver(authSvc)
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
	}), urls, nil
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
		if err != nil {
			return resolve.Route{}, false, nil
		}
		// Only actor and art detail kinds are reverse-resolved here (the two
		// modules with a wired content resolver).
		kind := ""
		switch res.Kind {
		case urlrule.KindActor:
			kind = "actor"
		case urlrule.KindArt:
			kind = "art"
		default:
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
		return resolve.Route{Kind: kind, ID: idStr}, true, nil
	}
}

// newArtResolver wires the ART01 article browsing resolver with its production
// boundaries: the artpage GORM service, the member-group AccessPolicy and the
// member-auth IdentityResolver. Password unlock / purchase adapters stay
// unwired (fail-closed: protected articles stay locked) until D09 lands their
// production stores.
func newArtResolver(db *gorm.DB, valkey redis.UniversalClient, prefix string, snapshot config.Snapshot) (resolve.ContentResolver, error) {
	cfg, err := actorwire.LoadConfig(context.Background(), db)
	if err != nil {
		return nil, err
	}

	accessSvc, groupsSvc, defs := actorwire.NewAccessService(db)
	policy := artwire.NewAccessPolicy(accessSvc, groupsSvc, defs, cfg.MemberSystemEnabled, cfg.PopedomFilter, actorwire.NewTypeIDSource(db), artwire.NewPointsExemptReader(db))

	var identity artwire.IdentityResolver
	if valkey != nil {
		authSvc := auth.New(
			auth.NewGormStore(db),
			auth.NewTokenStoreAdapter(tokens.NewValkeyStoreFromRedis(valkey, memberTokenPrefix)),
			nil,
			auth.Deps{},
		)
		identity = artwire.NewIdentityResolver(authSvc)
	}

	urls := urlrule.New(loadURLRuleConfig(context.Background(), db), newGormAliasStore(db))
	// v11 Art.php:78-79 — lulu renders 12 hot / 24 latest; default 10 / 20.
	hotLimit, latestLimit := 10, 20
	if snapshot.TemplateActive == "lulu" {
		hotLimit, latestLimit = 12, 24
	}
	artPointsType := loadArtPointsType(context.Background(), db)
	uploadProtocol := loadUploadProtocol(context.Background(), db)
	svc := artpage.New(db, urls, artpage.Config{
		SiteName:       snapshot.SiteName,
		DefaultLang:    cfg.DefaultLang,
		EnabledLangs:   snapshot.Langs,
		HotLimit:       hotLimit,
		LatestLimit:    latestLimit,
		ArtPointsType:  artPointsType,
		UploadProtocol: uploadProtocol,
	}).WithAccessPolicy(policy).WithPasswordUnlock(artwire.NewPasswordUnlock(valkey, prefix)).WithPurchaseCheck(artwire.NewPurchaseCheck(db))

	artName, artKey, artDes := loadArtSeo(context.Background(), db)
	return artwire.New(svc, identity, memberTokenSource, artwire.Meta{
		SiteName:    snapshot.SiteName,
		DefaultLang: cfg.DefaultLang,
		ArtName:     artName,
		ArtKey:      artKey,
		ArtDes:      artDes,
	}), nil
}

// loadArtSeo reads the v11 `seo` scope's art channel SEO fields (art_name /
// art_key / art_des), falling back to empty (the Resolver uses the factory
// defaults).
func loadArtSeo(ctx context.Context, db *gorm.DB) (name, key, des string) {
	if db == nil {
		return "", "", ""
	}
	var rows []urlRuleConfigRow
	if err := db.WithContext(ctx).Table("config").
		Select("name", "value").
		Where("scope = ? AND name IN ?", "seo", []string{"art_name", "art_key", "art_des"}).
		Find(&rows).Error; err != nil {
		return "", "", ""
	}
	for _, r := range rows {
		switch r.Name {
		case "art_name":
			name = strValue(r.Value)
		case "art_key":
			key = strValue(r.Value)
		case "art_des":
			des = strValue(r.Value)
		}
	}
	return name, key, des
}

// loadUploadProtocol reads the v11 `upload` scope's protocol (`http`/`https`),
// defaulting to `http` when missing (v11 ImageProtocol::fromConfig).
func loadUploadProtocol(ctx context.Context, db *gorm.DB) string {
	if db == nil {
		return "http"
	}
	var rows []urlRuleConfigRow
	if err := db.WithContext(ctx).Table("config").
		Select("name", "value").
		Where("scope = ? AND name = ?", "upload", "protocol").
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return "http"
	}
	p := strValue(rows[0].Value)
	if p == "https" {
		return "https"
	}
	return "http"
}

// loadArtPointsType reads the v11 `user` scope's art_points_type flag,
// defaulting to true (whole-content pricing) when missing.
func loadArtPointsType(ctx context.Context, db *gorm.DB) bool {
	if db == nil {
		return true
	}
	var rows []urlRuleConfigRow
	if err := db.WithContext(ctx).Table("config").
		Select("name", "value").
		Where("scope = ? AND name = ?", "user", "art_points_type").
		Find(&rows).Error; err != nil {
		return true
	}
	if len(rows) == 0 {
		return true
	}
	var b bool
	if err := json.Unmarshal([]byte(rows[0].Value), &b); err != nil {
		return true
	}
	return b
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
