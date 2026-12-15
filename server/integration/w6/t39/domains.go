// Package t39 is the D05 integration (联调) slice for the read-only
// "主域与移动域选择" module server/service/ssr/domains. It cross-package
// verifies that the three already-implemented ssr slices — domains (raw Host →
// DomainContext via the whitelist/main-domain providers), seo (ordered-slice
// canonical/mobile selection) and robots (per-domain robots.txt) — agree on
// the SAME synthetic whitelist and carry the main-vs-mobile distinction
// end-to-end without any of them re-parsing the request Host.
//
// This package owns only the integration seam documented as 待联调 in the
// wave5 T39/R12 rounds: the domains.DomainContext (string BindType) →
// robots.DomainContext (robots.BindType) mapping. The two packages still keep
// their own context types today (robots.go 注释已标明待复用/迁移), so the
// wiring layer must carry the already-resolved domain across without ever
// touching the raw Host. All data is synthetic; no database, cache, config
// store or network is touched.
package t39

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/robots"
)

// toRobotsContext maps a resolved domains.DomainContext onto the
// robots.DomainContext contract. Both types carry the same six fields; the
// only difference is that domains keeps BindType as a plain string (it reuses
// seo.BindType* constants) while robots keeps its own BindType type with
// identical values. The cast is value-preserving and never re-derives any
// field from a Host header.
func toRobotsContext(dc domains.DomainContext) robots.DomainContext {
	return robots.DomainContext{
		Domain:   dc.Domain,
		BindType: robots.BindType(dc.BindType),
		BindID:   dc.BindID,
		SiteID:   dc.SiteID,
		IsMobile: dc.IsMobile,
		Matched:  dc.Matched,
	}
}
