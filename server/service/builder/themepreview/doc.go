// Package themepreview implements the D06 theme-designer preview-token and
// preview-asset slice behind the v11 controller endpoints
// `GET /admin/theme-design/{dir}/preview` (token issuance) and
// `GET /td-pkg-asset/{dir}/{relpath}` (preview asset serving), mirroring
// app/common/service/themedesign/ThemePreviewService.php,
// app/common/service/themedesign/ThemePreviewToken.php,
// app/web/controller/ThemePackAsset.php and
// ThemeDesignService::previewLink (06-builder.md §A5/A8, §C).
//
// # Token format (v11 ThemePreviewToken)
//
// A preview token is "exp.theme.sig" where sig is the first 32 hex chars of
// HMAC-SHA256("exp.theme", secret). exp is the expiry epoch second (TTL 7200s
// by default, clamped to [300, 86400]); theme is the theme dir sanitized to
// [A-Za-z0-9_-]. Verification requires a well-formed token, an unexpired exp,
// a theme matching the expected dir, and a constant-time signature match. The
// token binds the directory (not a single path): any path inside the dir is
// previewable with the dir's token, exactly as v11.
//
// # Secret provisioning (v11 ThemePreviewService)
//
// The signing secret lives in a protected config item independent of the
// ad-click token (v11 config.template.design_preview_secret; the ad-click key is
// config.security.ad_click_token_secret — same protected-config pattern, never
// read from .env plaintext). This package never reads configuration or hardcodes
// a secret: it consumes the injected SecretStore. Issuance (PreviewLink) reads
// the secret and, when empty, generates a fresh 64-hex value and persists it
// (v11 secretForIssue). Verification (Verify) reads only and treats an empty or
// unreadable secret as "invalid" — a public verify must never write
// configuration.
//
// # Asset location (v11 ThemePackAsset::serve)
//
// ServeAsset resolves one preview asset. It verifies the token first — before
// any storage access — so an invalid, expired or dir-mismatched token is
// indistinguishable from a missing asset (a uniform not_found, no existence
// leak). The relpath must then be a safe relative path and start with
// page-builder-components/ or asset/; the local materialized overlay is tried
// first and the object-storage fallback second. A hit returns the bytes and the
// v11 Content-Type; the HTTP adapter must send Cache-Control: no-store (the
// preview asset never-cache semantic is part of the asset contract).
//
// Out of scope (integrator / later slices), documented rather than faked: the
// gin routes (GET /admin/theme-design/{dir}/preview and GET /td-pkg-asset/...),
// the SecretStore backed by the config slice, the local materialization
// (DynamicTemplatePackCache::materialize + .pb-preview-overlay) and the
// object-storage registry read (TemplatePackageKeys::fileKey). Tests run
// against in-memory fixtures with synthetic data only.
package themepreview
