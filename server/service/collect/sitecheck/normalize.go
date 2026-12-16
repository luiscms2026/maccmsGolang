// Package sitecheck implements the D10 resource-site health-check persistence
// slice: the pure-logic part of v11 ResourceSiteCheckService::recordCheckResult
// (app/common/service/resourcehub/ResourceSiteCheckService.php) together with
// the URL normalizer (ResourceSiteUrlNormalizer), the status state machine
// (CollectCheckStatus) and the failure classifier (CollectCheckError).
//
// It mirrors v11 faithfully:
//
//   - the `resource_site_check` table is keyed by the sha256 of the normalized
//     URL (`uk_url_hash`), so `HTTP://Foo.com:80/a/` and `http://foo.com/a`
//     collapse onto the same row instead of producing duplicate check records
//     for casing / default-port / trailing-slash noise;
//   - `recordCheckResult` writes the four health columns —
//     `check_status` / `checked_at` / `check_latency_ms` / `check_error` — and
//     nothing else; `Ok` always carries the measured latency (milliseconds),
//     `Failed` always carries exactly one of the four fixed classification
//     words and a NULL latency;
//   - the failure classifier (`CollectCheckError::classify`) is the single
//     entry that maps a probe failure onto one of four fixed words
//     (`blocked` / `network` / `too_large` / `parse`) and rejects anything
//     else, so the `check_error` column can never carry a raw exception
//     message (a resource-site `url` often carries query secrets such as
//     `appid`/`appkey` that would leak if echoed back through a list/detail
//     response).
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `resource_site_check` table
// without touching this package. The MemoryStore backs tests and local dev.
//
// Out of scope for this slice and left to the integrator / later slices: the
// probe itself (CollectSourceClient::fetchPage), the
// `resource_hub_unknown_url` eligibility gate (the sourcecheck package), the
// manual/auto check HTTP + queue wiring (ResourceCenter::check, CheckJob), and
// the plan's hard constraint 4 that also mirrors a URL's check result onto a
// matching `collect` row (syncCollectRow) — that cross-table sync needs the
// `collect` table adapter and is not part of this single-table slice.
package sitecheck

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

// Normalize ports v11 ResourceSiteUrlNormalizer::normalize: a lossless
// canonicalization that never changes URL semantics.
//
//   - scheme and host are lowercased;
//   - the scheme's default port is dropped (80 for http, 443 for https); a
//     non-default port is kept;
//   - an empty path becomes "/"; a non-root path's trailing "/" is dropped;
//   - query and fragment are preserved verbatim (a different query is a
//     different resource and must not be merged).
//
// An input that does not parse as an absolute URL (no scheme or no host) is
// returned as the trimmed input, exactly like v11: this function does not
// validate legality, the upper-layer format validation does.
func Normalize(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	parts, err := url.Parse(u)
	if err != nil || parts.Scheme == "" || parts.Host == "" {
		return u
	}

	scheme := strings.ToLower(parts.Scheme)
	host := strings.ToLower(parts.Hostname())

	port := parts.Port()
	if port != "" {
		isDefault := (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
		if isDefault {
			port = ""
		}
	}

	path := parts.Path
	if path == "" {
		path = "/"
	} else if path != "/" && strings.HasSuffix(path, "/") {
		path = strings.TrimRight(path, "/")
	}

	normalized := scheme + "://" + host
	if port != "" {
		normalized += ":" + port
	}
	normalized += path
	if parts.RawQuery != "" {
		normalized += "?" + parts.RawQuery
	}
	if parts.Fragment != "" {
		normalized += "#" + parts.Fragment
	}
	return normalized
}

// Hash ports v11 ResourceSiteUrlNormalizer::hash: the sha256 hex digest
// (64 lowercase hex chars) of the normalized URL. It is the `resource_site_check`
// `url_hash` unique key: URLs that normalize to the same canonical form share
// the same hash and therefore the same row.
func Hash(rawURL string) string {
	sum := sha256.Sum256([]byte(Normalize(rawURL)))
	return hex.EncodeToString(sum[:])
}
