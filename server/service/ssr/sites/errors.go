// Package sites implements the D05 multi-site (站群) data slice: the
// `domain` and `site` tables' GORM-backed CRUD services (DomainService /
// SiteService), and the Valkey-cached whitelist + main-domain adapters that
// back the domains.DomainResolver's WhitelistProvider / MainDomainProvider
// interfaces (05-ssr.md A1/A2/B/F).
//
// It mirrors v11 app/common/service/DomainService.php and
// app/common/service/SiteService.php: the same field whitelists, the same
// normalize-then-insert domain pipeline, the same semantic error codes
// (validation_failed / domain_duplicate / site_bind_target_not_found /
// domain_bind_target_not_found / not_found), and the same "write then
// invalidate the whitelist cache" contract (DomainResolver::invalidate).
//
// The package owns its own GORM store (the production adapter is wired here,
// not in an integration package, because this slice is the only writable
// directory for its task). It depends on no real database, Valkey or config
// service at import time: persistence is expressed through the Store and
// Cache interfaces so tests can back them with SQLite and an in-memory cache.
package sites

import "errors"

// Machine codes carried by this package's errors. They match the v11
// ErrorCode strings so an HTTP adapter can map them 1:1 to 422/404 responses.
const (
	CodeValidationFailed         = "validation_failed"
	CodeNotFound                 = "not_found"
	CodeDomainDuplicate          = "domain_duplicate"
	CodeSiteBindTargetNotFound   = "site_bind_target_not_found"
	CodeDomainBindTargetNotFound = "domain_bind_target_not_found"
	CodeSiteDomainBound          = "site_domain_bound"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed         = errors.New("sites: validation_failed")
	ErrNotFound                 = errors.New("sites: not_found")
	ErrDomainDuplicate          = errors.New("sites: domain_duplicate")
	ErrSiteBindTargetNotFound   = errors.New("sites: site_bind_target_not_found")
	ErrDomainBindTargetNotFound = errors.New("sites: domain_bind_target_not_found")
	ErrSiteDomainBound          = errors.New("sites: site_domain_bound")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrDomainDuplicate):
		return CodeDomainDuplicate
	case errors.Is(err, ErrSiteBindTargetNotFound):
		return CodeSiteBindTargetNotFound
	case errors.Is(err, ErrDomainBindTargetNotFound):
		return CodeDomainBindTargetNotFound
	case errors.Is(err, ErrSiteDomainBound):
		return CodeSiteDomainBound
	default:
		return ""
	}
}
