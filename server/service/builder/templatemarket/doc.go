// Package templatemarket implements the D06 builder slice for the template
// market: `GET /admin/template-market` (catalog), `POST .../refresh`
// (refresh), `POST .../install {id}` (install) and `POST .../activate
// {dir,version?}` (activate) — trace.tsv V39773 / V39815 / V39856 / V39925,
// v11 app/common/service/template/market/TemplateMarketService.php and
// app/common/service/template/TemplateActivationService.php.
//
// Catalog returns the signature-verified market catalog merged with the local
// install state and the local template list. The catalog is Ed25519-signed (a
// deliberate deviation from v11's RS256 SignedCatalogFetcher, per 06-builder.md
// D: "目录签名用 TemplateCatalogPublicKeyProvider（Ed25519，与插件市场公钥互不
// 通用）"); the public key is NOT interchangeable with the plugin market's.
// The catalog response strips package_url / package_hash / signature from every
// item before it is returned to the caller, and preserves every other catalog
// field (id/name/dir/version/intro/author/image/...), with tags normalized to a
// []string and the local install state (installed / local_version / active)
// merged in — exactly v11 TemplateMarketService::mergeInstalled.
//
// Install runs the v11 failure chain, branch by branch: market switch off
// (template_market_disabled) → catalog unavailable (template_catalog_unavailable)
// → item not found (template_market_item_not_found) → dir conflicts with a
// builtin pack (template_dir_conflict) → download / sha256 verify / unzip /
// TemplatePackageFileGuard whitelist / whole-package gate / object-store write,
// any of which maps to template_package_invalid (details only to log). Every
// branch — success and failure — writes one audit record. The service also
// enforces the 10 MiB download cap on the returned body (defense in depth: it
// never trusts the Downloader adapter to have honoured the cap). Install writes
// a brand new version via storage.Service.InstallMarketVersion (which never
// writes current.json and never touches template.active: install and enable are
// separate steps). On failure no half-installed version is left behind (the
// storage slice best-effort deletes every object written in the attempt).
//
// Activate pre-warms the target version (reads the manifest and verifies every
// file's sha256 AND size, re-checking each manifest relpath for path safety)
// before switching the current.json pointer, then writes template.active and
// invalidates the pack's page cache. A pre-warm failure is
// template_package_unavailable (422), an unknown dir/version is
// template_not_installed (404), and a builtin theme activates via the same
// template.active path without a pointer. The failure contract is "先预热再改
// 指针": the current.json pointer and template.active are only ever left in the
// new state when every later step succeeded; a config-write or cache-invalidation
// failure restores both the pointer and template.active.
//
// Scope of this slice: the four service methods and the download / verify /
// unzip / whitelist / gate / signature-verification / audit logic. Out of scope
// (integrator / later slices): the HTTP routes and permission points
// (template_market.read/install/activate), the SafeHttpClient over a controlled
// outbound proxy, the Valkey catalog cache adapter, the admin_audit GORM
// adapter, and the real template.active config store. All external seams are
// injected ports so the D01 config / D15 audit / D16a object-storage services
// plug in without touching this package.
package templatemarket
