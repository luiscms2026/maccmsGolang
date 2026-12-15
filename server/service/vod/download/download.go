// Package download implements the D02 「下载线路与集号」 validation slice for
// the down_sources field of the vod write path. It is a thin download-specific
// facade over the generic sources engine (server/service/vod/sources), which
// already owns input validation, the gap-preserving sid/nid allocation and the
// canonical sid/nid ordering: Normalize wires the download URL scheme whitelist
// (v11 UrlSchemeGuard::DOWN_URL_SCHEMES), and Sort aliases the canonical read
// order. It re-implements none of the rules.
//
// Like the generic engine it is pure and self-contained — no database, cache or
// network. It turns a raw down_sources JSON field value into a validated,
// normalized []Source the persistence layer writes verbatim to
// vod_down_source / vod_down_url (v11 writeSources), and does not touch
// storage.
package download

import (
	"encoding/json"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// Source is one normalized download line (vod_down_source row). It is an alias
// of sources.Source so download callers and the generic engine share one type.
type Source = sources.Source

// URL is one normalized download episode (vod_down_url row).
type URL = sources.URL

// ValidationError is a structured download-validation failure. Every rejection
// in this slice carries the single machine code CodeValidationFailed, the same
// 422 code v11 uses for normalizeSourceList.
type ValidationError = sources.ValidationError

// CodeValidationFailed is the generic 422 machine code for every rejection in
// this slice (v11 ErrorCode::ValidationFailed).
const CodeValidationFailed = sources.CodeValidationFailed

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	return sources.ValidationCode(err)
}

// Normalize validates and normalizes one raw down_sources field value (a JSON
// array of download source objects) using the download URL scheme whitelist
// (http, https, ftp, magnet, ed2k, thunder — v11
// UrlSchemeGuard::DOWN_URL_SCHEMES). The result preserves the input order of
// sources and their URLs; use Sort to obtain the canonical sid/nid-ascending
// read order.
func Normalize(raw json.RawMessage) ([]Source, error) {
	return sources.NormalizeSourceList(raw, sources.DownURLSchemes)
}

// Sort reorders src into the canonical read shape v11 loadSources produces via
// ORDER BY sid ASC, nid ASC: sources ascending by SID, each source's URLs
// ascending by NID. It mutates src in place and is stable for equal keys.
func Sort(src []Source) {
	sources.Sort(src)
}
