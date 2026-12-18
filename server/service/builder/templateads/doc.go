// Package templateads implements the D06 builder slice for ad-script management
// (v11 app/admin/controller/TemplateAds.php → TemplatePackageService::listAds/
// saveAds/deleteAds, reference/raw/trace.tsv V40570/V40633/V40692,
// reference/raw/routes.tsv 420–422).
//
// It manages the template package's `asset/{ads_dir}/*.js` files — a flat,
// single-directory list of static JavaScript resources. The directory is the
// configured `template.ads_dir` (issue #784, read through the injected
// AdsDirResolver, the Go equivalent of SitePresentationResolver::adsDirectory
// reading 01-admin's ConfigService); an empty or invalid name falls back to
// "ads" (v11 TemplatePackageService::adsDir/validAdsDir). The scripts are served
// as static resources and are never executed, parsed or template-evaluated by
// the server: SaveAds runs the server-code guard only (TemplateEditContentGuard
// — the v11 equivalent of rejecting `<?php`/`<%`/`{php}`/`<script language=php`)
// and never the ThemeGate, so a `.js` body that would be rejected as a template
// (e.g. `{% if %}` or an unregistered function) is stored byte-for-byte.
//
// SaveAds/DeleteAds reuse templatepkg's immutable-version write verbatim: every
// save or delete delegates to templatepkg.Service.SaveFile/DeleteFile, so a new
// version (writeVersion → new files + manifest + current.json switched last) is
// produced and a rejected save or delete writes zero objects (atomicity). The
// relpath is fixed to `asset/{ads_dir}/{name}.js`: the name is validated against
// v11 TemplateFilePathGuard::isValidAdsName (^[A-Za-z0-9_-]{1,60}\z), and the
// ads_dir against TemplateListService::isValidName, so a name can never smuggle
// a path separator, a `..` traversal, a non-.js extension or a php-family
// executable suffix into the object-store key.
//
// Out of scope (integrator / later slices): the HTTP routes
// (GET /admin/templates/:dir/ads, PUT/DELETE .../ads/:name) and permission
// points (template.ads.read / template.ads.write), the production AdsDirResolver
// wiring to the 01-admin ConfigService, the public object-store URL base
// (SitemapObjectKeys::publicBaseUrl), and the real object-store / GORM / Valkey
// adapters (the ObjectStore is injected through templatepkg, whose storage
// sub-package consumes the D16a object-storage contract).
package templateads
