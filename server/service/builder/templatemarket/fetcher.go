package templatemarket

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// CatalogFetcher fetches, verifies and (in the default implementation) caches
// the signed template-market catalog (v11 SignedCatalogFetcher). It never
// returns a Go error for remote failures — an unreachable / malformed /
// mis-signed catalog surfaces as FetchResult.Err ("fetch" / "format" /
// "signature") with empty items, so the caller can fall back and report
// template_catalog_unavailable. Only a hard configuration fault (missing public
// key) surfaces as an error.
type CatalogFetcher interface {
	Fetch(ctx context.Context, cfg MarketConfig, refresh bool) FetchResult
}

// MarketConfig is the template_market config scope read via ConfigStore.
type MarketConfig struct {
	Enabled    bool
	CatalogURL string
	CacheTTL   int
}

// TemplateConfig is the template config scope read via ConfigStore.
type TemplateConfig struct {
	Active  string
	HTMLDir string
}

// ConfigStore reads the template_market and template config scopes (v11
// ConfigService::get). The production adapter is the D01 config store; tests
// use an in-memory double.
type ConfigStore interface {
	Market(ctx context.Context) (MarketConfig, error)
	Template(ctx context.Context) (TemplateConfig, error)
}

// CatalogCache is the catalog cache contract used by DefaultCatalogFetcher
// (v11 Cache::store('redis') for the template_market domain). Get returns
// (raw, false) on miss. The production adapter is Valkey; tests use a memory
// double.
type CatalogCache interface {
	Get(ctx context.Context, key string) ([]byte, bool)
	Put(ctx context.Context, key string, raw []byte, ttl time.Duration) error
}

// DefaultCatalogFetcher is the production CatalogFetcher: fetch the catalog
// over the Downloader (1 MiB cap), verify its Ed25519 signature against the
// PublicKeyProvider, validate the items, cache the verified raw body, and on
// failure fall back to the last verified backup — exactly v11
// SignedCatalogFetcher's fetch/format/signature failure categories and the
// "失败回落已验签备份" behavior. The catalog cache TTL is max(60, cfg.CacheTTL);
// the backup TTL is 10x.
type DefaultCatalogFetcher struct {
	download Downloader
	keys     PublicKeyProvider
	cache    CatalogCache
	now      func() time.Time
}

// NewCatalogFetcher returns a DefaultCatalogFetcher over download / keys /
// cache. A nil cache disables caching (fetch every time).
func NewCatalogFetcher(download Downloader, keys PublicKeyProvider, cache CatalogCache) *DefaultCatalogFetcher {
	return &DefaultCatalogFetcher{download: download, keys: keys, cache: cache, now: time.Now}
}

// catalogHTTPCap is the catalog download cap (v11 SignedCatalogFetcher uses
// SafeHttpClient::get($url, 1024*1024)).
const catalogHTTPCap = 1024 * 1024

// backupTTLFactor mirrors v11 SignedCatalogFetcher: the backup is kept 10x the
// catalog TTL.
const backupTTLFactor = 10

// Fetch implements CatalogFetcher. It returns the verified items, Err="" on
// success, Err="fetch"/"format"/"signature" on fallback, and Cached=true when
// the result came from the catalog cache or the verified backup.
func (f *DefaultCatalogFetcher) Fetch(ctx context.Context, cfg MarketConfig, refresh bool) FetchResult {
	pub, err := f.keys.PublicKey(ctx)
	if err != nil {
		return FetchResult{Err: "signature"}
	}
	ttl := time.Duration(cfg.CacheTTL) * time.Second
	if ttl < 60*time.Second {
		ttl = 60 * time.Second
	}
	digest := sha256.Sum256([]byte(cfg.CatalogURL + "\n" + hex.EncodeToString(pub)))
	base := hex.EncodeToString(digest[:])

	if !refresh && f.cache != nil {
		if raw, ok := f.cache.Get(ctx, base+":catalog"); ok {
			if items, verr := verifyCatalog(raw, pub); verr == nil {
				return FetchResult{Items: items, Cached: true}
			}
		}
	}

	raw, err := f.download.Get(ctx, cfg.CatalogURL, catalogHTTPCap)
	if err != nil {
		return f.fallback(ctx, base, pub, "fetch")
	}
	items, verr := verifyCatalog(raw, pub)
	if verr != nil {
		// Distinguish format (JSON / items / per-item validation) from
		// signature (base64 / algorithm / verification) by the structured
		// error category, mirroring v11's separate error/format/signature
		// stages — not by matching error text.
		return f.fallback(ctx, base, pub, catalogVerifyCategory(verr))
	}
	if f.cache != nil {
		_ = f.cache.Put(ctx, base+":catalog", raw, ttl)
		_ = f.cache.Put(ctx, base+":backup", raw, ttl*backupTTLFactor)
	}
	return FetchResult{Items: items}
}

// fallback returns the last verified backup when it still verifies, else empty
// items with the failure category (v11 SignedCatalogFetcher's backup path).
func (f *DefaultCatalogFetcher) fallback(ctx context.Context, base string, pub []byte, cat string) FetchResult {
	if f.cache == nil {
		return FetchResult{Err: cat}
	}
	raw, ok := f.cache.Get(ctx, base+":backup")
	if !ok {
		return FetchResult{Err: cat}
	}
	if items, verr := verifyCatalog(raw, pub); verr == nil {
		return FetchResult{Items: items, Err: cat, Cached: true}
	}
	return FetchResult{Err: cat}
}
