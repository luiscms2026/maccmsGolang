package seometa

import (
	"net/url"
	"strconv"
	"strings"
)

// phpTrimChars is PHP trim()'s default character mask `" \t\n\r\0\x0B"`,
// matching the sibling packages' narrowing (not Go's Unicode-aware
// strings.TrimSpace).
const phpTrimChars = " \t\n\r\x00\x0B"

// CanonicalScheme mirrors v11 DomainResolver::canonicalScheme(): the scheme is
// trusted only when site.url parses to http/https AND its normalized host
// equals the canonical domain. Otherwise "" — the caller omits the canonical
// rather than guessing (v11 "拿不准协议时不生成": a wrong protocol is worse
// than no canonical). When site.url is unset, "" is returned.
func CanonicalScheme(siteURL, mainDomain, canonicalDomain string) string {
	scheme := siteURLScheme(siteURL)
	if scheme == "" {
		return ""
	}
	if mainDomain == "" || canonicalDomain != mainDomain {
		return ""
	}
	return scheme
}

// BestEffortScheme mirrors v11 DomainResolver::bestEffortScheme(): site.url's
// scheme when it is http/https, else "https" (the only sane default when no
// second information source exists).
func BestEffortScheme(siteURL string) string {
	if s := siteURLScheme(siteURL); s != "" {
		return s
	}
	return "https"
}

// AuthorityFor mirrors v11 DomainResolver::authorityFor(): the matching
// (normalized) domain is returned unchanged unless it equals the main domain
// AND site.url carries a non-default port, in which case the port is appended.
// Only the main domain can carry a port; bound whitelist domains store no port
// (v11 known limitation).
func AuthorityFor(siteURL, mainDomain, domain string) string {
	if domain == "" || domain != mainDomain {
		return domain
	}
	u, err := url.Parse(strings.Trim(siteURL, phpTrimChars))
	if err != nil || u.Port() == "" {
		return domain
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return domain
	}
	def := 80
	if siteURLScheme(siteURL) == "https" {
		def = 443
	}
	if port == def {
		return domain
	}
	return domain + ":" + strconv.Itoa(port)
}

// canonicalSchemeFor is the scheme used for canonical and hreflang: the
// trusted canonicalScheme() for the default site, bestEffortScheme() for a
// concrete site (no second source to cross-check, v11 SeoMetaService::
// canonicalUrl).
func canonicalSchemeFor(siteURL, mainDomain, canonicalDomain string, siteID *int64) string {
	if siteID != nil {
		return BestEffortScheme(siteURL)
	}
	return CanonicalScheme(siteURL, mainDomain, canonicalDomain)
}

// siteURLScheme mirrors v11 DomainResolver::siteUrlScheme(): the lowercased
// scheme of site.url when it is http/https, else "".
func siteURLScheme(siteURL string) string {
	u, err := url.Parse(strings.Trim(siteURL, phpTrimChars))
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return scheme
}
