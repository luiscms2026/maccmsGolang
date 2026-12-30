package pagewire

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pwa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/robots"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rss"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rssfeed"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

type resources struct{ *contentResolver }
type manifestSites struct{ resources }

func (provider manifestSites) SiteName(ctx context.Context, siteID *int64) (string, error) {
	if siteID != nil {
		site, err := provider.Find(ctx, *siteID)
		if err != nil {
			return "", err
		}
		if site != nil {
			return site.Name, nil
		}
	}
	return provider.siteName, nil
}
func (provider resources) PublicBaseURL(context.Context) (string, error) {
	return metadata.SiteBase(provider.settings.SiteURL), nil
}
func (provider resources) SiteName(context.Context) (string, error) { return provider.siteName, nil }
func (provider resources) SiteDescription(context.Context) (string, error) {
	return provider.settings.SiteDescription, nil
}
func (provider resources) InstallDir(context.Context) (string, error) {
	return provider.settings.InstallDir, nil
}
func (provider resources) DefaultLang(context.Context) (string, error) {
	return provider.settings.DefaultLang, nil
}
func (provider resources) SiteURL(context.Context) (string, error) {
	return provider.settings.SiteURL, nil
}
func (provider resources) MainDomain(context.Context) (string, error) {
	host, _ := domains.MainDomain(provider.settings.SiteURL)
	return host, nil
}
func (provider resources) Rows(ctx context.Context) ([]seo.DomainRow, error) {
	rows, err := sites.NewStore(provider.db).ListEnabledDomains(ctx)
	if err != nil {
		return nil, err
	}
	var result []seo.DomainRow
	for _, row := range rows {
		if host, ok := domains.Normalize(row.Domain); ok {
			result = append(result, seo.DomainRow{Domain: host, BindType: row.BindType, BindID: row.BindID})
		}
	}
	return result, nil
}
func (provider resources) Find(ctx context.Context, id int64) (*rssfeed.Site, error) {
	site, err := sites.NewStore(provider.db).FindSite(ctx, id)
	if err != nil || site == nil || site.Status != 1 {
		return nil, err
	}
	return &rssfeed.Site{Name: site.Name, Description: site.Description}, nil
}
func (provider resources) FindByMapDir(ctx context.Context, dir string) ([]rss.SiteRow, error) {
	var rows []rss.SiteRow
	err := provider.db.WithContext(ctx).Table("site").Select("id,map_dir").Where("status=1 AND map_dir=?", dir).Find(&rows).Error
	return rows, err
}
func (provider resources) Feed(ctx context.Context, kind urlrule.Kind, _ []int64) ([]rssfeed.FeedRow, error) {
	if kind != urlrule.KindVod && kind != urlrule.KindArt {
		return nil, rssfeed.ErrNotFound
	}
	var rows []rssfeed.FeedRow
	query := provider.db.WithContext(ctx).Table(string(kind) + " AS item").Joins("LEFT JOIN type AS category ON category.id=item.type_id").Where("item.status=1 AND item.recycled_at IS NULL AND item.pwd='' AND item.points=0 AND item.group_id=0")
	query = visibility.Exclude(query, "item.type_id", visibility.From(ctx).PublicIDs())
	err := query.Select("item.id,item.en,item.name,item.remarks,item.blurb AS content,item.pic,item.hits,item.type_id,category.name AS type_name,category.en AS type_en,item.updated_at").Order("item.updated_at DESC,item.id DESC").Limit(100).Find(&rows).Error
	return rows, err
}

func (resolver *contentResolver) contentRSS(ctx context.Context, site *resolve.Site, route resolve.Route, module string, req resolve.Request) (resolve.Result, error) {
	route.Kind = module
	if module == "plot" {
		route.Kind = "vod"
	}
	req.Query = nil
	detail, err := resolver.Resolve(ctx, site, route, req)
	if err != nil || detail.Page == nil {
		return detail, err
	}
	if detail.SEO == nil || detail.SEO.Item.ID == 0 {
		return reject(404)
	}
	item := detail.SEO.Item
	link := strings.TrimPrefix(detail.Page.Canonical, langPrefix(site, route))
	if module == "plot" {
		link = "/plot/" + route.ID
	}
	if link == "" {
		return reject(404)
	}
	provider := resources{resolver}
	base, err := rssfeed.New(rssfeed.Config{Domains: provider}).ContentBase(ctx, site.SiteID)
	if err != nil {
		return resolve.Result{}, err
	}
	description := metadata.Plain(item.Blurb)
	if description == "" {
		description = metadata.Plain(item.Content)
	}
	text := []rune(description)
	page := &resolve.Page{Template: site.Template + "/content_rss", Title: item.Name, Canonical: base + link, Description: string(text[:min(len(text), 200)]), NoStore: true}
	page.Data.RSSModule = module
	page.Data.Generator = base
	page.Data.Webmaster = resolver.settings.SiteEmail
	return resolve.Result{Kind: resolve.KindMiss, Page: page, NoStore: true}, nil
}

func (resolver *contentResolver) resource(ctx context.Context, site *resolve.Site, route resolve.Route, request resolve.Request) (resolve.Result, error) {
	if request.Path != route.ID {
		return reject(404)
	}
	provider := resources{resolver}
	response := resolve.Result{Kind: resolve.KindHit, Status: 200}
	if route.ID == "/api/robots" {
		binding := robots.BindTypeSite
		if site.Mobile {
			binding = robots.BindTypeMobile
		}
		body, err := robots.New(provider).Render(ctx, robots.DomainContext{Domain: site.Domain, SiteID: site.SiteID, BindType: binding, IsMobile: site.Mobile})
		response.Body = []byte(body)
		response.ContentType = "text/plain; charset=utf-8"
		return response, err
	}
	if strings.HasPrefix(route.ID, "/rss") {
		segments := strings.Split(route.ID, "/")
		variant, dir := "index", ""
		switch len(segments) {
		case 2:
		case 3:
			variant = segments[2]
		case 4:
			dir, variant = segments[2], segments[3]
			if dir == "" {
				return reject(404)
			}
		default:
			return reject(404)
		}
		if variant == "" {
			return reject(404)
		}
		guest, err := visibility.Load(ctx, resolver.db, 0)
		if err != nil {
			return resolve.Result{}, err
		}
		service := rssfeed.New(rssfeed.Config{URLRule: resolver.urls, Config: provider, Sites: provider, Domains: provider, Feeder: provider, MapSites: rssfeed.NewMapSiteAdapter(rss.New(provider))})
		xml, err := service.Feed(visibility.WithScope(ctx, guest), variant, dir, site.SiteID, site.Domain)
		if errors.Is(err, rssfeed.ErrNotFound) {
			return reject(404)
		}
		if err != nil {
			return resolve.Result{}, err
		}
		response.Body = []byte(xml)
		response.ContentType = "text/xml; charset=utf-8"
		return response, nil
	}
	service := pwa.New(manifestSites{provider}, pwa.Langs{Default: site.DefaultLang, Allowed: site.Langs, DefaultLang: site.DefaultLang}, nil)
	var err error
	var endpoint pwa.Endpoint
	switch route.ID {
	case "/pwa/manifest.json":
		endpoint = pwa.EndpointManifest
		response.Body, response.ETag, err = service.Manifest(ctx, site.SiteID, resolver.settings.InstallDir)
	case "/pwa/sw.js":
		endpoint = pwa.EndpointServiceWorker
		response.ServiceWorker = true
		response.Body, response.ETag, err = service.ServiceWorker(resolver.settings.InstallDir)
	case "/pwa/offline":
		endpoint = pwa.EndpointOffline
		response.Body, response.ETag, err = service.OfflineHtml(url.Values(request.Query).Get("lang"))
	default:
		return reject(404)
	}
	if err != nil {
		return resolve.Result{}, err
	}
	headers := pwa.HeadersFor(endpoint)
	response.ContentType = headers.ContentType
	response.CacheControl = headers.CacheControl
	if pwa.IfNoneMatchHits(request.IfNoneMatch, response.ETag) {
		response.Status = 304
		response.Body = nil
	}
	return response, nil
}
