package pagewire

import (
	"context"
	"net/url"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
)

func (resolver *contentResolver) previous(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	route.Historical = false
	result, err := resolver.Resolve(ctx, site, route, req)
	if err != nil {
		return resolve.Result{}, err
	}
	if result.Kind != resolve.KindMiss || result.Page == nil || result.Page.NoStore {
		return reject(404)
	}
	path := result.Page.Canonical
	if path == req.Path || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\\r\n") {
		return reject(404)
	}
	domainsForSite, err := (resources{resolver}).Rows(ctx)
	if err != nil {
		return resolve.Result{}, err
	}
	main, _ := domains.MainDomain(resolver.settings.SiteURL)
	canonical := seo.CanonicalDomain(domainsForSite, main, site.SiteID)
	if canonical == "" {
		return reject(404)
	}
	scheme := "https"
	source, parseErr := url.Parse(resolver.settings.SiteURL)
	if parseErr == nil && (source.Scheme == "https" || source.Scheme == "http") {
		scheme = source.Scheme
	} else if site.SiteID == nil {
		return reject(404)
	}
	if site.SiteID == nil && main != canonical {
		return reject(404)
	}
	if site.Mobile {
		if mobile := seo.MobileDomain(domainsForSite, site.SiteID); mobile != "" {
			canonical = mobile
		}
	}
	target := scheme + "://" + seometa.AuthorityFor(resolver.settings.SiteURL, main, canonical) + path
	if host, _ := domains.Normalize(req.Host); host != canonical && (host == "localhost" || host == "127.0.0.1" || strings.HasSuffix(host, ".localhost")) {
		target = path
	}
	return resolve.Result{Kind: resolve.KindRedirect, Status: 301, Location: target}, nil
}
