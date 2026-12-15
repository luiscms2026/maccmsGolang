package seo

// BindType values mirror v11 DomainService::ALLOWED_KEYS / DomainResolver's
// whitelist semantics: a domain row binds either the default/main site, the
// WAP (mobile) variant, or a concrete content target (type / topic).
const (
	BindTypeSite   = "site"
	BindTypeMobile = "mobile"
	BindTypeType   = "type"
	BindTypeTopic  = "topic"
)

// DomainRow is one normalized whitelist entry from the `domain` table
// (status=1 rows only). BindID is the nullable bind_id column: it is nil for
// the default site alias / default WAP, and non-nil when the row targets a
// concrete site/type/topic.
//
// Order matters: v11 DomainResolver::canonicalDomain()/mobileDomain()
// iterate the whitelist in stored order and return the first match. The
// caller (the future DB/cache-backed resolver) must supply rows in select
// order; this pure slice does not reorder or deduplicate.
type DomainRow struct {
	Domain   string
	BindType string
	BindID   *int64
}

// CanonicalDomain mirrors v11 DomainResolver::canonicalDomain(?int $siteId):
//
//   - siteID == nil: return the first bind_type=site row; when the whitelist
//     has no site row, fall back to mainDomain (the normalized host of
//     site.url). This is the default-site semantic and may be the empty
//     string when site.url is unset/unparseable.
//   - siteID != nil: return the first bind_type=site row whose bind_id equals
//     siteID, with NO fallback — a concrete site without a bound domain is
//     "currently unreachable", never reported as the default site's domain.
//
// The result is always a whitelist/configuration value, never the raw request
// Host, so a forged Host cannot leak into the returned canonical domain (v11
// SeoMetaService 取舍 3).
func CanonicalDomain(rows []DomainRow, mainDomain string, siteID *int64) string {
	if siteID != nil {
		for _, r := range rows {
			if r.BindType == BindTypeSite && r.BindID != nil && *r.BindID == *siteID {
				return r.Domain
			}
		}
		return ""
	}

	for _, r := range rows {
		if r.BindType == BindTypeSite {
			return r.Domain
		}
	}
	return mainDomain
}

// MobileDomain mirrors v11 DomainResolver::mobileDomain(?int $siteId): the
// WAP domain used for the SEO alternate link. No WAP binding means "" (no
// alternate is emitted).
//
//   - siteID == nil: first bind_type=mobile row, regardless of bind_id.
//   - siteID != nil: first bind_type=mobile row whose bind_id equals siteID.
//
// Multiple mobile rows are a configuration anomaly; like v11, the first hit
// wins with no deduplication or priority resolution.
func MobileDomain(rows []DomainRow, siteID *int64) string {
	for _, r := range rows {
		if r.BindType != BindTypeMobile {
			continue
		}
		if siteID == nil {
			return r.Domain
		}
		if r.BindID != nil && *r.BindID == *siteID {
			return r.Domain
		}
	}
	return ""
}
