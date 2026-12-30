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
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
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
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/publishgate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/copyright"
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
	if client, ok := valkey.(*redis.Client); ok && client == nil {
		valkey = nil
	}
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
	actorResolver, actors, urls := newActorResolver(db, valkey, prefix, snapshot, cfg, actorPolicy)
	content := &contentResolver{memberAuth: memberAuth, passwords: PasswordAccess{DB: db, Client: valkey, Prefix: prefix}, db: db, siteName: snapshot.SiteName, pageSize: DefaultPageSize, access: accessSvc, urls: urls, actor: actorResolver}
	content.mpt = mpt.NewGormGate(db)
	content.actors = actors
	content.initPages(snapshot, cfg, groupsSvc, defs, valkey, prefix)

	policy := cachepolicy.New(snapshot.PageCache)

	resolveService := resolve.New(siteResolver, content).WithPreviewVerifier(previewVerifier(db)).WithSEO(themeSEO(db)).WithChannelNav(resolve.DefaultChannelNavRenderer{
		Categories: pagebuilder.NewGormCategoryResolver(db),
		// Pages is the no-storage fallback (embedded preset homepage seed).
		// Published reads the real published.json from the D16a object store
		// (the same storage.ObjectStore the themedesign.Service writes through).
		Pages:     resolve.HomePageTree{},
		Published: resolve.NewPublishedChromeReader(objectStore),
	}).WithRoutes(publicRoute(db, urls)).WithVisibility(func(ctx context.Context, req resolve.Request) (*visibility.Scope, error) {
		id, err := identity(ctx, req.MemberToken)
		if err != nil {
			return nil, err
		}
		return visibility.Load(ctx, db, uint32(id.UserID))
	})
	state := &stateChecker{sites: siteResolver, version: version, client: valkey}
	if valkey != nil {
		issuer := resolve.NewLicenseIssuer(policy, version, resolve.LicenseConfig{
			HTMLDir:       snapshot.TemplateHTMLDir,
			AdsVariant:    "",
			PopedomFilter: snapshot.PopedomFilter,
		})
		resolveService = resolveService.WithLicenses(issuer).WithLicenseRegistration(state.register)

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
		State:  state,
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
		SiteID: dc.SiteID, Mobile: dc.IsMobile,
		Domain:      dc.Domain,
		Published:   true,
		Template:    s.snapshot.TemplateActive,
		HTMLDir:     s.snapshot.TemplateHTMLDir,
		AdsDir:      s.snapshot.AdsDir,
		DefaultLang: s.snapshot.DefaultLang,
		Langs:       s.snapshot.Langs,
	}
	mobile := s.snapshot.MobileActive
	if dc.SiteID != nil {
		row, err := s.sites.FindSite(ctx, *dc.SiteID)
		if err != nil {
			return nil, err
		}
		if row == nil {
			site.Published = false
		} else {
			site.Template = cmp.Or(row.TemplateDir, site.Template)
			mobile = cmp.Or(row.MobTemplateDir, mobile)
			site.HTMLDir = cmp.Or(row.HTMLDir, site.HTMLDir)
			site.AdsDir = cmp.Or(row.AdsDir, site.AdsDir)
			site.Published = row.Status == 1
			site.Keywords = row.Keywords
			site.Description = row.Description
		}
	}
	if dc.IsMobile {
		site.Template = cmp.Or(mobile, site.Template)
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
	memberAuth *auth.Service
	mpt        *mpt.Gate
	passwords  PasswordAccess
	publicPages
	urls     *urlrule.Service
	actor    resolve.ContentResolver
	access   *access.Service
	db       *gorm.DB
	siteName string
	pageSize int
}

func (c *contentResolver) Resolve(ctx context.Context, site *resolve.Site, r resolve.Route, req resolve.Request) (resolve.Result, error) {
	if req.ContentGrant != "" {
		ctx = context.WithValue(ctx, grantKey{}, req.ContentGrant)
	}
	if r.Historical {
		return c.previous(ctx, site, r, req)
	}
	switch r.Kind {
	case "oauth":
		return oauthRedirect(r, req)
	case "plugin":
		return c.pluginPage(ctx, site, r, req)
	case "resource":
		return c.resource(ctx, site, r, req)
	case "publish":
		return c.publish(req)
	case resolve.RouteHome:
		if req.Path == "/" && c.settings.PublishStatus && publishgate.IsFrontDoor(req.Query) {
			if !req.PublishEntered {
				return c.publish(req)
			}
			result, err := c.home(ctx, site, r, req)
			result.NoStore = true
			return result, err
		}
		return c.home(ctx, site, r, req)
	case "member":
		return c.member(ctx, site, r, req)
	case "actor":
		return c.actor.Resolve(ctx, site, r, req)
	default:
		return c.public(ctx, site, r, req)
	}
}

// home reads the published vod list (status=1, not recycled) and returns the
// real home page model with pager links derived from the request page number.
func (c *contentResolver) home(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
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
		link, err := c.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": int64(r.ID)})
		if err != nil {
			return resolve.Result{}, err
		}
		items = append(items, resolve.PageItem{
			ID: int64(r.ID), Title: r.Name,
			Pic: r.Pic,
			URL: langPrefix(site, route) + link,
		})
	}
	p := &resolve.Page{
		Template:    site.Template + "/index",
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
		Kind:        resolve.KindMiss,
		Page:        p,
		SEO:         &metadata.Theme{Slot: "index", Canonical: seo.PagedCanonical(req.Path, page)},
		AllowedKeys: []string{"tab"},
		PageType:    cachepolicy.PageHome,
		Tags:        []string{"home"},
	}, nil
}

// vodDetail reads a single published vod and returns its real detail page.
func (c *contentResolver) vodDetail(ctx context.Context, idRaw string) (resolve.Result, error) {
	return c.video(ctx, idRaw, false)
}

func (c *contentResolver) video(ctx context.Context, idRaw string, noticeOnly bool) (resolve.Result, error) {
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
		Select("id", "name", "blurb", "content", "pic", "type_id", "seo_title", "seo_des", "group_id", "points", "pwd", "copyright", "jump_url").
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
	if noticeOnly {
		return c.copyrightNotice(v.Vod), nil
	}
	if v.Points != 0 {
		purchased, err := c.purchased(ctx, int64(scope.UserID), "vod", "view", int64(id), 0, 0)
		if err != nil {
			return resolve.Result{}, err
		}
		if !purchased {
			return reject(403)
		}
	}
	if v.Pwd != "" && v.GroupID == 0 {
		allowed, err := c.passwords.allowed(ctx, "vod", "view", int64(id))
		if err != nil {
			return resolve.Result{}, err
		}
		if !allowed {
			return passwordWall("vod", "view", int64(id))
		}
	}
	if v.GroupID != 0 {
		return resolve.Result{Kind: resolve.KindReject, Status: 403}, nil
	}
	if copyright.ShouldShow(v.Copyright != 0, copyright.Status(c.settings.CopyrightStatus), copyright.StatusDetail) {
		return c.copyrightNotice(v.Vod), nil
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
	mediaUnlocked, err := c.mpt.IsVodUnlocked(ctx, int64(scope.UserID), int64(v.TypeID), int64(id))
	if err != nil {
		return resolve.Result{}, err
	}
	p := &resolve.Page{
		Template:    "vod_detail",
		Title:       v.Name,
		Description: v.Blurb,
		Data:        resolve.PageData{},
	}
	if !mediaUnlocked {
		p.Data.GateState = string(copyright.StateLocked)
		p.Data.GateReason = string(copyright.ReasonMPT)
	}
	return resolve.Result{
		Kind:     resolve.KindMiss,
		Page:     p,
		SEO:      &metadata.Theme{Item: item, Type: typ, Canonical: "/vod/" + strconv.FormatUint(id, 10) + ".html"},
		PageType: cachepolicy.PageDetail, NoStore: !mediaUnlocked || v.Points != 0 || v.Pwd != "",
		Tags: []string{"content:vod:" + strconv.FormatUint(id, 10)},
	}, nil
}

func (c *contentResolver) copyrightNotice(video entity.Vod) resolve.Result {
	notice := copyright.NoticePayload(c.settings.CopyrightNotice, video.JumpURL)
	return resolve.Result{Kind: resolve.KindMiss, NoStore: true, Page: &resolve.Page{
		Template: "vod_copyright", Title: video.Name + " - 版权提示", Canonical: fmt.Sprintf("/vod/%d", video.ID),
		Data: resolve.PageData{Name: video.Name, SiteName: c.siteName, Notice: notice.Notice, NoticeURL: notice.JumpURL},
	}}
}

// pageFromQuery parses the validated page number, defaulting to 1 and treating
// any invalid value as 1 (the v11 pre-clamp), mirroring resolve's synthetic
// home page handling.
func pageFromQuery(req resolve.Request) int {
	vals, ok := req.Query["page"]
	if !ok || len(vals) == 0 {
		return 1
	}
	p, err := strconv.Atoi(vals[len(vals)-1])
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

func (v *ContentVersion) Current(ctx context.Context) (cachewrite.Version, error) {
	if v.store == nil {
		return 0, errors.New("pagewire: no content version source")
	}
	raw, err := v.store.Get(ctx, v.key())
	if errors.Is(err, redis.Nil) || errors.Is(err, gorm.ErrRecordNotFound) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		return 0, errors.New("pagewire: invalid page version")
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
	client  redis.UniversalClient
}

func (s *stateChecker) licenseKey(lic cachewrite.License) (string, error) {
	encoded, err := json.Marshal(lic)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%spage:license:%x", s.version.prefix, sha256.Sum256(encoded)), nil
}

func (s *stateChecker) register(ctx context.Context, lic cachewrite.License) error {
	key, err := s.licenseKey(lic)
	if err != nil {
		return err
	}
	ttl := time.Until(lic.ExpiresAt)
	if ttl <= 0 {
		return errors.New("pagewire: expired license")
	}
	return s.client.Set(ctx, key, "1", ttl).Err()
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
	if s.client != nil && online {
		key, err := s.licenseKey(lic)
		if err != nil {
			return cachewrite.State{}, err
		}
		issued, err := s.client.Exists(ctx, key).Result()
		if err != nil {
			return cachewrite.State{}, err
		}
		online = issued == 1 && site.Domain == lic.Domain && site.Template == lic.TemplatePack && site.HTMLDir == lic.HTMLDir && site.AdsDir == lic.AdsVariant
	}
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

// memberTokenSource extracts the member bearer token from the resolve request.
func memberTokenSource(req resolve.Request) string { return req.MemberToken }

// newActorResolver shares the Page API's resolved identity with detail checks.
func newActorResolver(db *gorm.DB, valkey redis.UniversalClient, prefix string, snapshot config.Snapshot, cfg actorwire.Config, policy actorpage.AccessPolicy) (resolve.ContentResolver, *actorpage.Service, *urlrule.Service) {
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
	}), svc, urls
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
