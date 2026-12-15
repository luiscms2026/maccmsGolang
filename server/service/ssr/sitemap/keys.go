// Package sitemap implements the D05 sitemap object-path and shard-boundary
// slice: the object-storage key naming shared by the sitemap builder and the
// robots.txt `Sitemap:` line, plus the per-domain shard accumulator that
// enforces the single-file url/byte ceilings.
//
// It mirrors v11 `app/common/service/seo/SitemapObjectKeys.php` and
// `app/common/service/seo/SitemapShardBuffer.php`. The key side is pure and
// side-effect free; shard writes go through the Sink interface so the
// integrator can plug the object-storage default disk (`s3`) without this
// package holding credentials or a filesystem handle. Until that wiring
// exists, tests run against a synthetic in-memory sink. No database, network
// or real content is touched.
//
// Out of scope here and left to later slices: the build orchestrator
// `SitemapBuildService::build()` (domain resolution, `type`/`topic` dangling
// bind checks, per-domain URL collection via `UrlRuleService::build()`, and
// the manifest/index rendering) and `RobotsService`. This package owns only
// the key convention and the shard-boundary behaviour those services share.
package sitemap

import (
	"strconv"
	"strings"
)

// Chunk ceilings mirror v11 `ConfigService::SCOPES['seo']` factory defaults
// for `sitemap_chunk_url_limit` / `sitemap_chunk_byte_limit`: a single sitemap
// shard must stay at or under 50,000 URLs and 50 MiB. The config-side bounds
// (url limit min 1 / max 50000, byte limit min 1024 / max 52428800) are
// enforced by the config layer, not by the ShardBuffer, matching v11.
const (
	// DefaultChunkURLLimit is the default `sitemap_chunk_url_limit`.
	DefaultChunkURLLimit = 50000
	// DefaultChunkByteLimit is the default `sitemap_chunk_byte_limit` (50 MiB).
	DefaultChunkByteLimit = 52428800
)

// IndexKey returns the object-storage key of a domain's sitemap index
// (`sitemaps/{domain}/sitemap-index.xml`). domain must be the normalized value
// produced by the domain resolver ([a-z0-9.-]), already safe to embed in a key
// path segment; this package does not re-validate it, matching v11's
// SitemapObjectKeys::indexKey().
func IndexKey(domain string) string {
	return "sitemaps/" + domain + "/sitemap-index.xml"
}

// ShardKey returns the object-storage key of the shardNumber-th shard
// (`sitemaps/{domain}/sitemap-{n}.xml`), 1-based, mirroring v11's
// SitemapObjectKeys::shardKey().
func ShardKey(domain string, shardNumber int) string {
	return "sitemaps/" + domain + "/sitemap-" + strconv.Itoa(shardNumber) + ".xml"
}

// ManifestKey returns the object-storage key of a domain's build manifest
// (`sitemaps/{domain}/manifest.json`), mirroring v11's
// SitemapObjectKeys::manifestKey().
func ManifestKey(domain string) string {
	return "sitemaps/" + domain + "/manifest.json"
}

// PublicBaseURL returns the public read base URL of the configured
// object-storage disk with trailing slashes stripped, or "" when unset. It
// mirrors v11 SitemapObjectKeys::publicBaseUrl() minus the config lookup: the
// integrator resolves `filesystem.default` and `filesystem.disks.<default>.url`
// and passes the resolved disk URL here, because this package has no config
// dependency. An empty result lets callers degrade (no `Sitemap:` line / no
// absolute addresses in the index), exactly as v11's null return does.
func PublicBaseURL(diskURL string) string {
	return strings.TrimRight(diskURL, "/")
}
