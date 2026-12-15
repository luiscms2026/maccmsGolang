package sites

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
)

// SiteURLSource is the configuration boundary the main-domain adapter needs:
// the `site` scope `url` key (v11 ConfigService::get('site')['url']).
type SiteURLSource interface {
	SiteURL(ctx context.Context) (string, error)
}

// MainDomainProvider implements domains.MainDomainProvider: it turns the
// configured site.url into the normalized main-domain host that
// DomainResolver::resolve falls back to on a whitelist miss (v11 mainDomain()).
//
// An empty/unparseable site.url yields an empty domain (no error), exactly
// like v11 mainDomain() returning null — the fallback context then has an
// empty Domain, never a fabricated host.
type MainDomainProvider struct {
	source SiteURLSource
}

// NewMainDomainProvider returns a MainDomainProvider backed by source.
func NewMainDomainProvider(source SiteURLSource) *MainDomainProvider {
	return &MainDomainProvider{source: source}
}

// MainDomain returns the normalized host of site.url, or "" when it is unset
// or unparseable.
func (p *MainDomainProvider) MainDomain(ctx context.Context) (string, error) {
	url, err := p.source.SiteURL(ctx)
	if err != nil {
		return "", err
	}
	domain, _ := domains.MainDomain(url)
	return domain, nil
}
