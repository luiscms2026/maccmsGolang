// Package market implements the D07 plugin online-market slice behind
// GET /admin/plugin-market, POST /admin/plugin-market/{refresh,install} and
// GET/POST /admin/plugin-market/{slug}/{versions,rollback} (v11
// app/admin/controller/PluginMarket.php:30-69, domains/07-plugin.md §A4/§G6,
// decisions/confirmed.md B04).
//
// The slice is read-mostly and self-contained. It covers:
//
//   - Catalog (read-only): in mock mode it reads the repository's mock catalog
//     (no outbound, no signature check); in the real mode it fetches the signed
//     catalog and verifies its RS256 signature (v11 CatalogSignatureVerifier),
//     then merges the local install state and strips the sensitive
//     package_url/package_hash/signature fields before returning.
//   - Refresh / Install: both reject the mock mode with
//     market_mock_no_install (422); in the real mode they share one admin+IP
//     fixed-window rate limit (market_rate_limited, 429) before any outbound
//     request, and an unreachable catalog surfaces as
//     market_catalog_unavailable (502).
//   - Rollback / Versions: version switching across the retained versions of a
//     market plugin (the `plugin.market_version` pointer), and the historical
//     version list together with the recent switch events.
//
// B04 constrains the market to switching the seven precompiled business modules
// and their controlled resources; executing uploaded code is out of scope (no
// POST /admin/plugin-market/upload). The final package materialization step of
// a real catalog install (download, sha256 verify, archive validation and the
// object-storage write, v11 PluginMarketService::installUnlocked) is a separate
// slice and is expressed here as the Installer interface so it can be wired
// without touching this package.
//
// Persistence is expressed through the VersionStore interface, history through
// the History interface, outbound through CatalogSource and rate limiting
// through RateLimiter. Tests run against in-memory doubles with synthetic data
// only — no database, cache, network or real credential is involved.
package market

import (
	"errors"
	"regexp"
)

// Config is the plugin_market config scope (v11 plugin_market.* keys). It is
// read through ConfigProvider so the service picks up live config changes the
// way v11 PluginMarketService re-reads the scope on every call.
type Config struct {
	Enabled    bool
	Mock       bool
	CatalogURL string
	PublicKey  string // PEM-encoded RSA public key used for RS256 verification
	CacheTTL   int    // catalog cache TTL (seconds); reserved, cache is out of scope
	RateLimit  int    // per admin / per IP requests allowed in one hour
}

// ConfigProvider supplies the current plugin_market config.
type ConfigProvider interface {
	Get() Config
}

// ConfigFunc adapts a function to ConfigProvider.
type ConfigFunc func() Config

// Get implements ConfigProvider.
func (f ConfigFunc) Get() Config {
	if f == nil {
		return Config{}
	}
	return f()
}

// Sentinel errors returned by this package. They are returned directly so
// callers can use errors.Is; Code maps them back to the v11 machine codes.
var (
	ErrMarketDisabled           = errors.New("market: market_disabled")
	ErrMarketMockNoInstall      = errors.New("market: market_mock_no_install")
	ErrMarketCatalogUnavailable = errors.New("market: market_catalog_unavailable")
	ErrMarketItemNotFound       = errors.New("market: market_item_not_found")
	ErrMarketRateLimited        = errors.New("market: market_rate_limited")
	ErrMarketPackageInvalid     = errors.New("market: market_package_invalid")
	ErrMarketIncompatible       = errors.New("market: market_incompatible")
	ErrPluginSlugConflict       = errors.New("market: plugin_slug_conflict")
	ErrPluginInstallBusy        = errors.New("market: plugin_install_busy")
	ErrPluginVersionNotFound    = errors.New("market: plugin_version_not_found")
	ErrPluginVersionAlreadyCur  = errors.New("market: plugin_version_already_current")
	ErrPluginNotInstalled       = errors.New("market: plugin_not_installed")
	ErrPluginPackageUnavailable = errors.New("market: plugin_package_unavailable")
	ErrForbidden                = errors.New("market: forbidden")
	ErrValidation               = errors.New("market: validation_failed")
	ErrNotFound                 = errors.New("market: not_found")
)

// v11 machine codes carried by this package's errors (ErrorCode.php:807-856).
const (
	CodeMarketDisabled           = "market_disabled"
	CodeMarketMockNoInstall      = "market_mock_no_install"
	CodeMarketCatalogUnavailable = "market_catalog_unavailable"
	CodeMarketItemNotFound       = "market_item_not_found"
	CodeMarketRateLimited        = "market_rate_limited"
	CodeMarketPackageInvalid     = "market_package_invalid"
	CodeMarketIncompatible       = "market_incompatible"
	CodePluginSlugConflict       = "plugin_slug_conflict"
	CodePluginInstallBusy        = "plugin_install_busy"
	CodePluginVersionNotFound    = "plugin_version_not_found"
	CodePluginVersionAlreadyCur  = "plugin_version_already_current"
	CodePluginNotInstalled       = "plugin_not_installed"
	CodePluginPackageUnavailable = "plugin_package_unavailable"
	CodeForbidden                = "forbidden"
	CodeValidation               = "validation_failed"
	CodeNotFound                 = "not_found"
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrMarketDisabled):
		return CodeMarketDisabled
	case errors.Is(err, ErrMarketMockNoInstall):
		return CodeMarketMockNoInstall
	case errors.Is(err, ErrMarketCatalogUnavailable):
		return CodeMarketCatalogUnavailable
	case errors.Is(err, ErrMarketItemNotFound):
		return CodeMarketItemNotFound
	case errors.Is(err, ErrMarketRateLimited):
		return CodeMarketRateLimited
	case errors.Is(err, ErrMarketPackageInvalid):
		return CodeMarketPackageInvalid
	case errors.Is(err, ErrMarketIncompatible):
		return CodeMarketIncompatible
	case errors.Is(err, ErrPluginSlugConflict):
		return CodePluginSlugConflict
	case errors.Is(err, ErrPluginInstallBusy):
		return CodePluginInstallBusy
	case errors.Is(err, ErrPluginVersionNotFound):
		return CodePluginVersionNotFound
	case errors.Is(err, ErrPluginVersionAlreadyCur):
		return CodePluginVersionAlreadyCur
	case errors.Is(err, ErrPluginNotInstalled):
		return CodePluginNotInstalled
	case errors.Is(err, ErrPluginPackageUnavailable):
		return CodePluginPackageUnavailable
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrValidation):
		return CodeValidation
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// HTTPStatus maps a v11 machine code to its HTTP status (ErrorCode.php
// HTTP-mapping block). It is the cheap assertion hook for the HTTP adapter; the
// service itself never speaks HTTP.
func HTTPStatus(code string) int {
	switch code {
	case CodeNotFound, CodeMarketItemNotFound, CodePluginVersionNotFound:
		return 404
	case CodeForbidden:
		return 403
	case CodePluginSlugConflict, CodePluginInstallBusy:
		return 409
	case CodeMarketRateLimited:
		return 429
	case CodeMarketCatalogUnavailable:
		return 502
	default:
		return 422
	}
}

// slugRe matches a market plugin slug (v11 PluginPackageKeys::SLUG_PATTERN):
// lowercase letter then up to 31 of [a-z0-9_], no hyphen. It is stricter than
// the built-in slug pattern so market slugs can never collide after namespace
// normalization.
var slugRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// versionRe matches a market version (v11 PluginPackageKeys::VERSION_PATTERN):
// exactly the 14-digit date('YmdHis') shape, which is both the object-storage
// key segment and the plugin.market_version pointer.
var versionRe = regexp.MustCompile(`^\d{14}$`)

// itemIDRe matches a catalog item id (v11 CatalogItemValidator): a lowercase
// alphanumeric first character then up to 63 of [a-z0-9._-].
var itemIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidSlug reports whether slug is a valid market plugin slug.
func ValidSlug(slug string) bool { return slugRe.MatchString(slug) }

// ValidVersion reports whether version is a valid market version (14 digits).
func ValidVersion(version string) bool { return versionRe.MatchString(version) }

// ValidItemID reports whether id is a valid catalog item id.
func ValidItemID(id string) bool { return itemIDRe.MatchString(id) }
