package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// CatalogSource retrieves the raw catalog body from catalog_url. Only the
// transport/HTTP failure kind is reported here; the RS256 signature and the
// structural checks are the service's responsibility (VerifyCatalog /
// validateCatalog). The body is kept raw so the signature can be verified over
// the exact byte stream v11 signed (PHP json_encode preserves item key order,
// which a decoded Go map cannot).
type CatalogSource interface {
	Fetch(ctx context.Context, url string) (raw []byte, err FetchError)
}

// RateLimiter is the fixed-window rate limiter boundary (v11 SocialRateLimiter
// used by PluginMarketService::assertRateLimit). Allow consumes one token for
// key and reports whether the window's limit would be exceeded; err reports a
// limiter failure (not a limit hit), which the service propagates as an
// internal error.
type RateLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
}

// MockCatalog supplies the repository's mock catalog items (v11
// resources/market/plugin-catalog.mock.json). The service filters and strips
// them the same way as a real catalog.
type MockCatalog interface {
	Items() []CatalogItem
}

// MockCatalogFunc adapts a function to MockCatalog.
type MockCatalogFunc func() []CatalogItem

// Items implements MockCatalog.
func (f MockCatalogFunc) Items() []CatalogItem {
	if f == nil {
		return nil
	}
	return f()
}

// BuiltinRegistry reports whether a slug belongs to a built-in plugin (the
// seven business plugins). A real catalog install must not collide with one
// (v11 plugin_slug_conflict).
type BuiltinRegistry interface {
	Has(slug string) bool
}

// Installer materializes a validated catalog entry: it downloads the package,
// verifies its sha256 hash, validates the archive and writes the version to
// object storage (v11 PluginMarketService::installUnlocked). It is a separate
// slice (SafeHttpClient + object storage + archive validator); the market
// service performs every catalog-side validation and delegates here. A nil
// installer means the download path is not wired and Install reports it.
type Installer interface {
	Install(ctx context.Context, item CatalogItem, adminID int64) (InstallResult, error)
}

// AppVersion supplies the current program version for the cms_compat range
// check. A non-comparable version (default "dev") always passes.
type AppVersion interface {
	Version() string
}

// AppVersionFunc adapts a function to AppVersion.
type AppVersionFunc func() string

// Version implements AppVersion.
func (f AppVersionFunc) Version() string {
	if f == nil {
		return "dev"
	}
	return f()
}

// Service is the plugin market service slice. It is assembled from interfaces
// so the concrete GORM store, Valkey rate limiter, HTTP client and mock
// catalog can be wired in by the integrator without touching this package.
type Service struct {
	config   ConfigProvider
	source   CatalogSource
	limiter  RateLimiter
	versions VersionStore
	history  History
	mock     MockCatalog
	builtin  BuiltinRegistry
	install  Installer
	appVer   AppVersion
}

// Deps carries the Service dependencies. Config, Source, Limiter, Versions and
// History are required for the real mode; Mock and Builtin are used by the mock
// catalog and the slug-conflict check respectively, Install by the real
// install materialization and AppVersion by the compat check (default "dev").
type Deps struct {
	Config   ConfigProvider
	Source   CatalogSource
	Limiter  RateLimiter
	Versions VersionStore
	History  History
	Mock     MockCatalog
	Builtin  BuiltinRegistry
	Install  Installer
	AppVer   AppVersion
}

// New assembles a Service. Nil optional dependencies fall back to safe no-ops
// (empty mock catalog, no built-ins, a "dev" app version); nil Config, Source,
// Limiter, Versions or History are programming errors that panic on first use
// only when the corresponding mode is exercised.
func New(d Deps) *Service {
	s := &Service{
		config:   d.Config,
		source:   d.Source,
		limiter:  d.Limiter,
		versions: d.Versions,
		history:  d.History,
		mock:     d.Mock,
		builtin:  d.Builtin,
		install:  d.Install,
		appVer:   d.AppVer,
	}
	if s.mock == nil {
		s.mock = MockCatalogFunc(func() []CatalogItem { return nil })
	}
	if s.builtin == nil {
		s.builtin = noBuiltins{}
	}
	if s.appVer == nil {
		s.appVer = AppVersionFunc(func() string { return "dev" })
	}
	return s
}

type noBuiltins struct{}

func (noBuiltins) Has(string) bool { return false }

// rateLimitWindow is the shared fixed window for the admin and IP dimensions
// (v11 PluginMarketService::assertRateLimit uses 3600 seconds).
const rateLimitWindow = time.Hour

// assertRateLimit consumes one token for both the admin and the IP dimension
// and returns ErrMarketRateLimited when either window is exhausted (v11
// PluginMarketService::assertRateLimit). A limiter error propagates unchanged.
func (s *Service) assertRateLimit(ctx context.Context, adminID int64, ip string, limit int) error {
	for _, key := range []string{"plugin_market:admin:" + strconv.FormatInt(adminID, 10), "plugin_market:ip:" + ip} {
		ok, err := s.limiter.Allow(ctx, key, limit, rateLimitWindow)
		if err != nil {
			return err
		}
		if !ok {
			return ErrMarketRateLimited
		}
	}
	return nil
}

// fetchApproved fetches the raw catalog and returns its approved items,
// mirroring v11 SignedCatalogFetcher::fetch: transport failure → FetchNetwork,
// failed RS256 verification → FetchSignature, structural failure → FetchFormat.
func (s *Service) fetchApproved(ctx context.Context, cfg Config) ([]CatalogItem, FetchError) {
	raw, ferr := s.source.Fetch(ctx, cfg.CatalogURL)
	if ferr != FetchOK {
		return nil, ferr
	}
	if !VerifyCatalog(raw, cfg.PublicKey) {
		return nil, FetchSignature
	}
	catalog, err := decodeCatalog(raw)
	if err != nil || !validateCatalog(catalog) {
		return nil, FetchFormat
	}
	return approvedItems(catalog), FetchOK
}

// decodeCatalog decodes a raw catalog body into a map (for validation and item
// extraction). Signature verification happens against the raw bytes; this
// decoded form is only used after verification succeeded.
func decodeCatalog(raw []byte) (map[string]any, error) {
	var catalog map[string]any
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, err
	}
	return catalog, nil
}

// Catalog returns the read-only market catalog (v11
// PluginMarketService::catalog). A disabled market returns an empty result
// without any outbound request; the mock mode reads the local mock catalog; the
// real mode fetches + verifies + merges the local install state and strips the
// sensitive fields. A fetch failure is reported in the result's Error field,
// never thrown.
func (s *Service) Catalog(ctx context.Context, search string) (CatalogResult, error) {
	cfg := s.config.Get()
	if !cfg.Enabled {
		return CatalogResult{Enabled: false, Mock: false, Items: nil, Error: nil}, nil
	}
	if cfg.Mock {
		items := stripSensitive(approvedMockItems(s.mock.Items()))
		return CatalogResult{Enabled: true, Mock: true, Items: s.merge(ctx, items, search), Error: nil}, nil
	}
	items, ferr := s.fetchApproved(ctx, cfg)
	return CatalogResult{
		Enabled: true,
		Mock:    false,
		Items:   s.merge(ctx, stripSensitive(items), search),
		Error:   fetchErrorPtr(ferr),
	}, nil
}

// merge merges the local install state and applies the search filter (shared by
// the mock and real catalog paths).
func (s *Service) merge(ctx context.Context, items []CatalogItem, search string) []CatalogItem {
	rows, err := s.versions.MarketRows(ctx)
	if err != nil {
		rows = nil
	}
	items = mergeInstalled(items, rows, s.appVer.Version())
	return searchItems(items, search)
}

// Refresh forces a catalog refresh (v11 PluginMarketService::refreshCatalog).
// The mock mode is rejected with market_mock_no_install; the real mode shares
// the admin+IP rate limit and then fetches. A fetch failure is reported in the
// result's Error field (count 0), never thrown.
func (s *Service) Refresh(ctx context.Context, adminID int64, ip string) (RefreshResult, error) {
	cfg := s.config.Get()
	if !cfg.Enabled {
		return RefreshResult{}, ErrMarketDisabled
	}
	if cfg.Mock {
		return RefreshResult{}, ErrMarketMockNoInstall
	}
	if err := s.assertRateLimit(ctx, adminID, ip, cfg.RateLimit); err != nil {
		return RefreshResult{}, err
	}
	items, ferr := s.fetchApproved(ctx, cfg)
	return RefreshResult{Count: len(items), Error: fetchErrorPtr(ferr)}, nil
}

// Install validates a catalog install request and delegates the package
// materialization to the Installer (v11 PluginMarketService::installConfigured
// / install). The mock mode is rejected with market_mock_no_install; an
// unreachable catalog (no approved items after a failed fetch) surfaces as
// market_catalog_unavailable (502). B04: executing uploaded code is out of
// scope — only the catalog validation and the Installer delegation live here.
func (s *Service) Install(ctx context.Context, id string, adminID int64, ip string) (InstallResult, error) {
	cfg := s.config.Get()
	if !cfg.Enabled {
		return InstallResult{}, ErrMarketDisabled
	}
	if cfg.Mock {
		return InstallResult{}, ErrMarketMockNoInstall
	}
	if err := s.assertRateLimit(ctx, adminID, ip, cfg.RateLimit); err != nil {
		return InstallResult{}, err
	}
	items, ferr := s.fetchApproved(ctx, cfg)
	if ferr != FetchOK && len(items) == 0 {
		return InstallResult{}, ErrMarketCatalogUnavailable
	}
	item, ok := findItem(items, id)
	if !ok {
		return InstallResult{}, ErrMarketItemNotFound
	}
	if compatOK, msg := cmsCompat(item, s.appVer.Version()); !compatOK {
		return InstallResult{}, fmt.Errorf("%w: %s", ErrMarketIncompatible, msg)
	}
	slug := itemString(item, "slug")
	if s.builtin.Has(slug) {
		return InstallResult{}, ErrPluginSlugConflict
	}
	if row, err := s.versions.Row(ctx, slug); err == nil && row != nil && row.Source == "builtin" {
		return InstallResult{}, ErrPluginSlugConflict
	}
	if s.install == nil {
		return InstallResult{}, errors.New("market: installer not wired")
	}
	return s.install.Install(ctx, item, adminID)
}

// fetchErrorPtr renders a FetchError as a *string (nil for FetchOK).
func fetchErrorPtr(e FetchError) *string {
	if e == FetchOK {
		return nil
	}
	s := string(e)
	return &s
}
