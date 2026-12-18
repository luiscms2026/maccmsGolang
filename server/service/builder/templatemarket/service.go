package templatemarket

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatelist"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// ActivateStore sets the default site's active template (v11
// ConfigService::update('template', ['active' => dir])). The production adapter
// is the D01 config store; tests inject a recorder.
type ActivateStore interface {
	SetActiveTemplate(ctx context.Context, dir string) error
}

// CacheInvalidator invalidates the template-package page cache. Production wires
// TemplateCacheInvalidationService (invalidateForPack covers the default site
// and every site referencing the pack; invalidateDefaultSite covers the builtin
// activation). The default is a no-op.
type CacheInvalidator interface {
	InvalidateForPack(ctx context.Context, dir string) error
	InvalidateDefaultSite(ctx context.Context) error
}

// InstallResult is Install's payload (v11 {dir, version, catalog_item_id}).
type InstallResult struct {
	Dir           string `json:"dir"`
	Version       string `json:"version"`
	CatalogItemID string `json:"catalog_item_id"`
}

// RefreshResult is RefreshCatalog's payload (v11 {count, error}).
type RefreshResult struct {
	Count int     `json:"count"`
	Error *string `json:"error"`
}

// ActivateResult is Activate's payload (v11
// {dir, version, previous_version, active}).
type ActivateResult struct {
	Dir             string  `json:"dir"`
	Version         *string `json:"version"`
	PreviousVersion *string `json:"previous_version"`
	Active          string  `json:"active"`
}

// Service implements Catalog / RefreshCatalog / Install / Activate (v11
// TemplateMarketService + TemplateActivationService).
type Service struct {
	config      ConfigStore
	catalog     CatalogFetcher
	download    Downloader
	gate        *PackageGate
	audit       Audit
	activate    ActivateStore
	invalidator CacheInvalidator

	store storage.ObjectStore
	pkgs  *storage.Service
	list  *templatelist.Service

	now func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithDownloader injects the package downloader (required for Install; default
// nil — Install returns template_package_invalid when it is not wired).
func WithDownloader(d Downloader) Option { return func(s *Service) { s.download = d } }

// WithAudit injects the install audit recorder (default: no-op).
func WithAudit(a Audit) Option { return func(s *Service) { s.audit = a } }

// WithActivateStore injects the template.active persistence (required for
// Activate).
func WithActivateStore(a ActivateStore) Option { return func(s *Service) { s.activate = a } }

// WithCacheInvalidator injects the page-cache invalidator (default: no-op).
func WithCacheInvalidator(c CacheInvalidator) Option { return func(s *Service) { s.invalidator = c } }

// WithClock injects the time source (default: time.Now).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// New returns a Service over store (template packages) and catalog (signed
// catalog fetch), with config as the market/template config reader. The package
// gate defaults to the templatepkg-backed gate; download / audit / activate /
// invalidator default to their documented stand-ins until the integrator wires
// them.
func New(store storage.ObjectStore, config ConfigStore, catalog CatalogFetcher, opts ...Option) *Service {
	s := &Service{
		config:      config,
		catalog:     catalog,
		gate:        NewPackageGate(),
		audit:       nopAudit{},
		invalidator: nopCacheInvalidator{},
		store:       store,
		pkgs:        storage.New(store),
		list:        templatelist.New(store),
		now:         time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Catalog returns the verified catalog merged with the local install state,
// plus the local template list (v11 TemplateMarketService::catalog). When the
// market switch is off it still returns the local list without any outbound
// fetch (v11 `local` 开关关闭时也返回).
func (s *Service) Catalog(ctx context.Context) (*CatalogResult, error) {
	cfg, err := s.config.Market(ctx)
	if err != nil {
		return nil, err
	}
	tmpl, err := s.config.Template(ctx)
	if err != nil {
		return nil, err
	}
	local, err := s.localTemplates(ctx, tmpl.Active)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return &CatalogResult{Enabled: false, Items: []CatalogItem{}, Local: local}, nil
	}
	result := s.catalog.Fetch(ctx, cfg, false)
	return &CatalogResult{
		Enabled: true,
		Items:   s.mergeInstalled(ctx, result.Items, tmpl.Active),
		Error:   nullable(result.Err),
		Local:   local,
	}, nil
}

// RefreshCatalog force-re-pulls the catalog and returns the item count (v11
// TemplateMarketService::refreshCatalog). Disabled -> template_market_disabled;
// an empty verified catalog -> template_catalog_unavailable.
func (s *Service) RefreshCatalog(ctx context.Context) (*RefreshResult, error) {
	cfg, err := s.config.Market(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, ErrMarketDisabled
	}
	result := s.catalog.Fetch(ctx, cfg, true)
	if len(result.Items) == 0 {
		return nil, ErrCatalogUnavailable
	}
	return &RefreshResult{Count: len(result.Items), Error: nullable(result.Err)}, nil
}

// Install force-re-pulls the catalog, resolves id, downloads and verifies the
// package, and writes a brand-new version via storage.Service.InstallMarketVersion
// (which never writes current.json and never touches template.active). Every
// branch — success and failure — records exactly one audit row, and no failure
// leaves a half-installed version behind.
func (s *Service) Install(ctx context.Context, id string, adminID uint) (*InstallResult, error) {
	cfg, err := s.config.Market(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Result: ErrMarketDisabled.Code})
		return nil, ErrMarketDisabled
	}

	result := s.catalog.Fetch(ctx, cfg, true)
	if len(result.Items) == 0 {
		s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Result: ErrCatalogUnavailable.Code})
		return nil, ErrCatalogUnavailable
	}
	item := findItem(result.Items, id)
	if item == nil {
		s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Result: ErrMarketItemNotFound.Code})
		return nil, ErrMarketItemNotFound
	}

	dir := strings.TrimSpace(item.Dir)
	hash := strings.ToLower(strings.TrimSpace(item.PackageHash))
	if s.isBuiltin(dir) {
		s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Dir: dir, Result: ErrDirConflict.Code, PackageHash: hash})
		return nil, ErrDirConflict
	}

	files, err := s.downloadAndVerify(ctx, item, dir, hash)
	if err != nil {
		s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Dir: dir, Result: ErrPackageInvalid.Code, PackageHash: hash})
		return nil, err
	}

	version, err := s.pkgs.InstallMarketVersion(ctx, dir, files, map[string]any{
		"catalog_item_id": id,
		"name":            item.Name,
		"catalog_version": item.Version,
		"admin_id":        adminID,
		"installed_at":    s.now().Unix(),
	})
	if err != nil {
		// v11 catch(Throwable) on installMarketVersion → template_package_invalid.
		s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Dir: dir, Result: ErrPackageInvalid.Code, PackageHash: hash})
		return nil, invalidPackage("install_write: " + err.Error())
	}

	s.audit.Record(ctx, AuditEntry{AdminID: adminID, ItemID: id, Dir: dir, Version: version, Result: "success", PackageHash: hash})
	return &InstallResult{Dir: dir, Version: version, CatalogItemID: id}, nil
}

// Activate pre-warms the target version, switches the current.json pointer,
// writes template.active and invalidates the pack cache (v11
// TemplateActivationService::activate). Unknown dir/version →
// template_not_installed; pre-warm failure → template_package_unavailable; a
// builtin theme with no installed version activates via template.active alone.
//
// Failure contract (v11 "先预热再改指针"): the pointer and template.active are
// only left in the new state when every later step succeeded. A missing
// ActivateStore is detected BEFORE the pointer switch; a config-write or
// cache-invalidation failure restores the pointer and template.active.
func (s *Service) Activate(ctx context.Context, dir string, version *string) (*ActivateResult, error) {
	if !isValidName(dir) || strings.HasPrefix(dir, "_") {
		return nil, ErrValidation
	}
	if version != nil && !versionPattern.MatchString(*version) {
		return nil, ErrValidation
	}

	installed, err := s.installedVersions(ctx, dir)
	if err != nil {
		return nil, ErrPackageUnavailable
	}
	if len(installed) == 0 {
		if version == nil && s.isBuiltin(dir) {
			return s.activateBuiltin(ctx, dir)
		}
		return nil, ErrNotInstalled
	}

	ver := ""
	if version == nil {
		ver = installed[0]
	} else if contains(installed, *version) {
		ver = *version
	} else {
		return nil, ErrNotInstalled
	}

	prev, err := s.pkgs.CurrentVersion(ctx, dir)
	if err != nil {
		return nil, err
	}
	if err := s.prewarm(ctx, dir, ver); err != nil {
		return nil, ErrPackageUnavailable
	}
	// The activate store must be wired BEFORE any pointer switch: a missing
	// adapter must not leave current.json pointing at a version that was
	// never activated.
	if s.activate == nil {
		return nil, ErrActivateNotWired
	}
	// Read the previous active template so a later failure can undo
	// template.active as well as the pointer.
	prevActive := ""
	if tmpl, err := s.config.Template(ctx); err == nil {
		prevActive = tmpl.Active
	}

	if err := s.pkgs.SetCurrent(ctx, dir, ver); err != nil {
		return nil, err
	}
	if err := s.activate.SetActiveTemplate(ctx, dir); err != nil {
		// v11 restores the previous pointer when the config write fails.
		_ = s.restorePointer(ctx, dir, prev)
		return nil, err
	}
	if err := s.invalidator.InvalidateForPack(ctx, dir); err != nil {
		// Cache invalidation is part of the activate transaction: on failure
		// undo both the pointer switch and the template.active write.
		_ = s.restorePointer(ctx, dir, prev)
		_ = s.restoreActive(ctx, prevActive)
		return nil, err
	}
	return &ActivateResult{Dir: dir, Version: &ver, PreviousVersion: nullable(prev), Active: dir}, nil
}

// downloadAndVerify downloads (10 MiB cap, re-checked on the returned body),
// verifies sha256, unzips, runs the file whitelist and the whole-package gate;
// any failure maps to template_package_invalid with the detail only in the
// error (log-only).
func (s *Service) downloadAndVerify(ctx context.Context, item *RawCatalogItem, dir, hash string) (map[string]string, error) {
	if s.download == nil {
		return nil, invalidPackage("dir=" + dir + ": download not wired")
	}
	body, err := s.download.Get(ctx, item.PackageURL, MaxPackageBytes)
	if err != nil {
		return nil, invalidPackage("dir=" + dir + ": download: " + err.Error())
	}
	// Defense in depth: never trust the adapter to have honoured the cap.
	if len(body) > MaxPackageBytes {
		return nil, invalidPackage(fmt.Sprintf("dir=%s: download exceeds %d bytes", dir, MaxPackageBytes))
	}
	sum := sha256.Sum256(body)
	if !hashEquals(strings.TrimPrefix(hash, "sha256:"), hex.EncodeToString(sum[:])) {
		return nil, invalidPackage("dir=" + dir + ": hash_mismatch")
	}

	files, err := extractZip(body)
	if err != nil {
		return nil, invalidPackage("dir=" + dir + ": unzip: " + err.Error())
	}
	files = unwrap(files)
	if reason := rejectPackage(files); reason != "" {
		return nil, invalidPackage("dir=" + dir + ": file_guard: " + reason)
	}
	if r := s.gate.RunPackage(files, dir); !r.Passed {
		return nil, invalidPackage("dir=" + dir + ": theme_gate: " + strings.Join(r.Errors, " | "))
	}
	return files, nil
}

// installedVersions lists the installed versions (manifest exists) of dir in
// descending version order (v11 TemplateActivationService::installedVersions).
func (s *Service) installedVersions(ctx context.Context, dir string) ([]string, error) {
	prefix := storage.DirPrefix(dir) + "/manifest/"
	keys, err := s.store.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var versions []string
	for _, key := range keys {
		name := strings.TrimPrefix(key, prefix)
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		v := strings.TrimSuffix(name, ".json")
		if versionPattern.MatchString(v) {
			versions = append(versions, v)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(versions)))
	return versions, nil
}

// prewarm materializes dir@version on this node: read the manifest and verify
// every file's sha256 AND size, re-checking each relpath for path safety and
// rejecting an empty manifest (v11 DynamicTemplatePackCache::materializeVersion
// with prune=false). A failure is template_package_unavailable.
func (s *Service) prewarm(ctx context.Context, dir, version string) error {
	b, err := s.store.Get(ctx, storage.ManifestKey(dir, version))
	if err != nil {
		return err
	}
	var manifest storage.Manifest
	if err := json.Unmarshal(b, &manifest); err != nil {
		return err
	}
	if len(manifest) == 0 {
		return errors.New("manifest empty")
	}
	for relpath, entry := range manifest {
		// Deep defense (v11 DynamicTemplatePackCache R2): the manifest is read
		// from object storage and its relpaths are used to build object keys —
		// re-check each for path safety rather than trusting the stored value.
		if !isSafeRelpath(relpath) {
			return errors.New("manifest relpath unsafe: " + relpath)
		}
		content, err := s.store.Get(ctx, storage.FileKey(dir, version, relpath))
		if err != nil {
			return err
		}
		if len(content) != entry.Size {
			return errors.New("manifest size mismatch for " + relpath)
		}
		sum := sha256.Sum256(content)
		if hex.EncodeToString(sum[:]) != entry.Hash {
			return errors.New("manifest hash mismatch for " + relpath)
		}
	}
	return nil
}

// activateBuiltin activates a builtin theme (no installed version): write
// template.active and invalidate the default-site cache (v11 activateBuiltin).
func (s *Service) activateBuiltin(ctx context.Context, dir string) (*ActivateResult, error) {
	if s.activate == nil {
		return nil, ErrActivateNotWired
	}
	prevActive := ""
	if tmpl, err := s.config.Template(ctx); err == nil {
		prevActive = tmpl.Active
	}
	if err := s.activate.SetActiveTemplate(ctx, dir); err != nil {
		return nil, err
	}
	if err := s.invalidator.InvalidateDefaultSite(ctx); err != nil {
		_ = s.restoreActive(ctx, prevActive)
		return nil, err
	}
	return &ActivateResult{Dir: dir, Active: dir}, nil
}

// restorePointer restores the current.json pointer after a failed config write
// (v11 TemplateActivationService::restorePointer).
func (s *Service) restorePointer(ctx context.Context, dir string, previous string) error {
	if previous == "" {
		return s.store.Delete(ctx, storage.CurrentKey(dir))
	}
	return s.pkgs.SetCurrent(ctx, dir, previous)
}

// restoreActive restores template.active after a failed cache invalidation
// (undoing the SetActiveTemplate write).
func (s *Service) restoreActive(ctx context.Context, previous string) error {
	if s.activate == nil {
		return nil
	}
	return s.activate.SetActiveTemplate(ctx, previous)
}

// mergeInstalled strips package_url/package_hash/signature from every catalog
// item, preserves every other field, normalizes tags, and merges the local
// install state (installed / local_version / active). Packages installed in
// object storage that are no longer in the catalog are appended with
// in_catalog=false (v11 TemplateMarketService::mergeInstalled).
func (s *Service) mergeInstalled(ctx context.Context, items []RawCatalogItem, active string) []CatalogItem {
	installs, err := s.listMarketInstalls(ctx)
	if err != nil {
		installs = map[string]MarketInstall{} // v11 logs and continues with empty
	}

	merged := make([]CatalogItem, 0, len(items)+len(installs))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		dir := strings.TrimSpace(item.Dir)
		seen[dir] = true
		inst, ok := installs[dir]
		merged = append(merged, s.catalogItemFromRaw(item, dir, inst, ok, dir != "" && dir == active))
	}
	// deterministic append order for installed-not-in-catalog packs.
	dirs := make([]string, 0, len(installs))
	for dir := range installs {
		if !seen[dir] {
			dirs = append(dirs, dir)
		}
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		inst := installs[dir]
		merged = append(merged, catalogItemInstalledOnly(inst, dir, dir == active))
	}
	return merged
}

// catalogItemFromRaw builds the caller-visible item for a catalog entry: every
// original field except the three sensitive ones, tags normalized, and the
// local install state merged in.
func (s *Service) catalogItemFromRaw(item RawCatalogItem, dir string, inst MarketInstall, ok, active bool) CatalogItem {
	var fields map[string]any
	if item.Fields != nil {
		fields = make(map[string]any, len(item.Fields)+4)
		for k, v := range item.Fields {
			fields[k] = v
		}
	} else {
		// Defensive fallback: reconstruct the base from the typed fields. Only
		// reached when a RawCatalogItem was constructed programmatically rather
		// than decoded by verifyCatalog (which always populates Fields).
		fields = map[string]any{
			"id": item.ID, "name": item.Name, "dir": item.Dir, "version": item.Version,
		}
		if item.PackageURL != "" {
			fields["package_url"] = item.PackageURL
		}
		if item.PackageHash != "" {
			fields["package_hash"] = item.PackageHash
		}
		if item.Signature != "" {
			fields["signature"] = item.Signature
		}
		if item.Tags != nil {
			fields["tags"] = item.Tags
		}
	}
	delete(fields, "package_url")
	delete(fields, "package_hash")
	delete(fields, "signature")
	fields["tags"] = parseTags(item.Tags)
	fields["installed"] = ok
	if ok {
		fields["local_version"] = inst.CatalogVersion
	} else {
		fields["local_version"] = nil
	}
	fields["active"] = active
	return CatalogItem{fields: fields}
}

// catalogItemInstalledOnly builds the appended "installed but no longer in
// catalog" row (v11's `id => null, in_catalog => false` shape).
func catalogItemInstalledOnly(inst MarketInstall, dir string, active bool) CatalogItem {
	return CatalogItem{fields: map[string]any{
		"id":            nil,
		"name":          inst.Name,
		"dir":           dir,
		"version":       inst.CatalogVersion,
		"tags":          []string{},
		"installed":     true,
		"local_version": inst.CatalogVersion,
		"active":        active,
		"in_catalog":    false,
	}}
}

// listMarketInstalls returns dir -> provenance for every market-installed pack,
// taking the newest version whose manifest still exists (v11
// TemplatePackageService::listMarketInstalls).
func (s *Service) listMarketInstalls(ctx context.Context) (map[string]MarketInstall, error) {
	top := storage.DirPrefix("")
	keys, err := s.store.List(ctx, top)
	if err != nil {
		return nil, err
	}
	dirs := make(map[string]bool)
	for _, key := range keys {
		if dir, ok := dirName(key, top); ok && isValidName(dir) {
			dirs[dir] = true
		}
	}
	result := make(map[string]MarketInstall, len(dirs))
	for dir := range dirs {
		version, err := s.pkgs.InstalledVersion(ctx, dir)
		if err != nil {
			return nil, err
		}
		if version == "" {
			continue
		}
		b, err := s.store.Get(ctx, storage.ProvenanceKey(dir, version))
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				continue
			}
			return nil, err
		}
		var p Provenance
		if err := json.Unmarshal(b, &p); err != nil {
			return nil, err
		}
		result[dir] = MarketInstall{
			Version:        version,
			CatalogItemID:  p.CatalogItemID,
			Name:           p.Name,
			CatalogVersion: p.CatalogVersion,
			InstalledAt:    p.InstalledAt,
		}
	}
	return result, nil
}

// localTemplates returns the catalog "local" list: every template dir (builtin
// + installed) with its name/version from info.ini (falling back to the market
// catalog_version) and the active flag (v11 TemplateMarketService::localTemplates).
func (s *Service) localTemplates(ctx context.Context, active string) ([]LocalTemplate, error) {
	installs, err := s.listMarketInstalls(ctx)
	if err != nil {
		installs = map[string]MarketInstall{} // v11 logs and continues
	}
	dirs, err := s.list.List(ctx)
	if err != nil {
		return nil, err
	}
	for dir := range installs {
		dirs = append(dirs, dir)
	}
	dirs = uniqueSorted(dirs)

	out := make([]LocalTemplate, 0, len(dirs))
	for _, dir := range dirs {
		name, version := s.localMeta(ctx, dir, installs[dir])
		out = append(out, LocalTemplate{Dir: dir, Name: name, Version: version, Active: dir == active})
	}
	return out, nil
}

// localMeta resolves a local template's display name and version from info.ini,
// falling back to the market catalog_version (v11 TemplatePackageService::localTemplates).
func (s *Service) localMeta(ctx context.Context, dir string, inst MarketInstall) (string, *string) {
	ini := s.readCurrentInfoIni(ctx, dir)
	if ini == "" && inst.Version != "" {
		if b, err := s.store.Get(ctx, storage.FileKey(dir, inst.Version, "info.ini")); err == nil {
			ini = string(b)
		}
	}
	name, ver := parseInfoIni(ini)
	if name == "" {
		name = dir
	}
	if ver == "" {
		ver = inst.CatalogVersion
	}
	if ver == "" {
		return name, nil
	}
	return name, &ver
}

// readCurrentInfoIni reads info.ini from the current (active) version, or "".
func (s *Service) readCurrentInfoIni(ctx context.Context, dir string) string {
	version, err := s.pkgs.CurrentVersion(ctx, dir)
	if err != nil || version == "" {
		return ""
	}
	b, err := s.store.Get(ctx, storage.FileKey(dir, version, "info.ini"))
	if err != nil {
		return ""
	}
	return string(b)
}

// parseInfoIni mirrors v11 TemplatePackageService::infoIni: each line is
// `key = value` (whitespace-trimmed), only name and version are read.
func parseInfoIni(ini string) (name, version string) {
	for _, line := range strings.Split(ini, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])
		switch key {
		case "name":
			name = val
		case "version":
			version = val
		}
	}
	return name, version
}

// isBuiltin reports whether dir is one of the builtin theme packages.
func (s *Service) isBuiltin(dir string) bool {
	return contains(templatelist.BuiltinThemes, dir)
}

// hashEquals is a constant-time comparison of two hex strings (v11 hash_equals).
func hashEquals(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// findItem returns the catalog item whose id equals id, or nil (v11 install's
// linear scan over the verified items).
func findItem(items []RawCatalogItem, id string) *RawCatalogItem {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}

// contains reports whether s is in list.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// dirName extracts the first path segment after prefix ("templates/foo/..." →
// "foo"). ok is false when the key does not start with prefix or has no dir
// segment.
func dirName(key, prefix string) (string, bool) {
	if !strings.HasPrefix(key, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(key, prefix)
	if rest == "" {
		return "", false
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		if i == 0 {
			return "", false
		}
		return rest[:i], true
	}
	return rest, true
}

// uniqueSorted returns the deduplicated, ascending-sorted copy of dirs.
func uniqueSorted(dirs []string) []string {
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		if isValidName(d) {
			seen[d] = true
		}
	}
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// nullable returns nil for "" (v11's null) or a pointer to s.
func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// versionPattern matches v11 TemplateActivationService::VERSION_PATTERN
// (^\d{14}(?:-[0-9a-f]{8})?\z).
var versionPattern = regexp.MustCompile(`^[0-9]{14}(?:-[0-9a-f]{8})?$`)

type nopAudit struct{}

func (nopAudit) Record(context.Context, AuditEntry) {}

type nopCacheInvalidator struct{}

func (nopCacheInvalidator) InvalidateForPack(context.Context, string) error { return nil }
func (nopCacheInvalidator) InvalidateDefaultSite(context.Context) error     { return nil }
