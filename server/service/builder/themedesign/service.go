package themedesign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// DesignConfig is a theme-design configuration (the draft/published/history
// blob): a JSON object with attributes / navbar / footer / homepage and the
// bookkeeping fields theme / updated_at / meta.
type DesignConfig map[string]any

// Publisher writes a brand-new version of dir from files and switches the
// current.json pointer, unless the current version's files are already
// sha256-identical (idempotent no-op — v11 rebuildPageBuilderTheme).
// storage.Service.RebuildPageBuilderTheme satisfies this interface via
// PublisherFunc.
type Publisher interface {
	Publish(ctx context.Context, dir string, files map[string]string, provenance map[string]any) (*string, error)
}

// PublisherFunc adapts a func to Publisher. In production wiring, pass
// PublisherFunc(store.RebuildPageBuilderTheme) where store is a
// *storage.Service (the D16a version writer with sha256 idempotency).
type PublisherFunc func(ctx context.Context, dir string, files map[string]string, provenance map[string]any) (*string, error)

// Publish implements Publisher.
func (f PublisherFunc) Publish(ctx context.Context, dir string, files map[string]string, provenance map[string]any) (*string, error) {
	return f(ctx, dir, files, provenance)
}

// Cloner publishes the source dir's current files into targetDir as a new
// version, overlaying files, and switches targetDir's current.json pointer
// (v11 TemplatePackageService::publishFiles with sourceDir != targetDir — the
// mode=new "copy the package as a new theme" semantic). The default
// implementation (objectStoreCloner) reads the source's current-version files
// from the object store and writes them through storage.Service.
type Cloner interface {
	Clone(ctx context.Context, sourceDir, targetDir string, files map[string]string, provenance map[string]any) (*string, error)
}

// ClonerFunc adapts a func to Cloner.
type ClonerFunc func(ctx context.Context, sourceDir, targetDir string, files map[string]string, provenance map[string]any) (*string, error)

// Clone implements Cloner.
func (f ClonerFunc) Clone(ctx context.Context, sourceDir, targetDir string, files map[string]string, provenance map[string]any) (*string, error) {
	return f(ctx, sourceDir, targetDir, files, provenance)
}

// DirLister reports whether a theme dir exists (v11 TemplateListService::exists).
// ObjectStoreDirLister implements it against the object store; the real
// template-list service (builtin packs + installed packs) is the integrator's
// wiring.
type DirLister interface {
	Exists(ctx context.Context, dir string) (bool, error)
}

// PBThemeChecker reports whether dir is a Page Builder theme (v11
// TemplatePackPbMeta::isPageBuilderTheme). It reads the pack's pb_enabled
// marker, which the templatepkg slice owns; until then the allow-all default
// keeps the designer usable.
type PBThemeChecker interface {
	IsPageBuilderTheme(ctx context.Context, dir string) (bool, error)
}

// ActivateStore sets the default site's active template (v11
// ConfigService::update('template', ['active' => dir])).
type ActivateStore interface {
	SetActiveTemplate(ctx context.Context, dir string) error
}

// CacheInvalidator mirrors v11
// TemplateCacheInvalidationService::invalidateDefaultSite.
type CacheInvalidator interface {
	InvalidateDefaultSite(ctx context.Context) error
}

// PresetApplier materializes the package side-effects of the preset /
// preset_reset SaveStep branches (v11 PageBuilderPresetApplier): writing the
// preset shell CSS overlay (ApplyShellToPackage) and rebasing the package onto
// the preset skeleton (RebasePackageToSkeleton). The design state in draft.json
// is always written by SaveStep; this port only performs the package writes and
// is the integrator's wiring (a *pagebuilder.PresetApplier over a D16a
// PackageWriter). When no PresetApplier is injected, preset / preset_reset
// write the draft and then return ErrPresetApplierNotWired rather than a
// silently-skipped materialization.
type PresetApplier interface {
	ApplyShellToPackage(ctx context.Context, dir, presetID string) error
	RebasePackageToSkeleton(ctx context.Context, dir, presetID string, pbArtifactFiles map[string]string) error
}

// PresetApplierFunc adapts a func to PresetApplier.
type PresetApplierFunc func(ctx context.Context, dir, presetID string, pbArtifactFiles map[string]string) error

// ApplyShellToPackage implements PresetApplier (shell CSS only).
func (f PresetApplierFunc) ApplyShellToPackage(ctx context.Context, dir, presetID string) error {
	return f(ctx, dir, presetID, nil)
}

// RebasePackageToSkeleton implements PresetApplier.
func (f PresetApplierFunc) RebasePackageToSkeleton(ctx context.Context, dir, presetID string, pbArtifactFiles map[string]string) error {
	return f(ctx, dir, presetID, pbArtifactFiles)
}

// pagebuilderPresetApplier adapts *pagebuilder.PresetApplier to PresetApplier.
// It is the production adapter: NewPresetApplier(packages) where packages is a
// D16a PackageWriter.
type pagebuilderPresetApplier struct{ inner *pagebuilder.PresetApplier }

// ApplyShellToPackage implements PresetApplier.
func (a pagebuilderPresetApplier) ApplyShellToPackage(ctx context.Context, dir, presetID string) error {
	if !a.inner.ApplyShellToPackage(ctx, dir, presetID) {
		return errors.New("themedesign: preset applier did not write shell overlay")
	}
	return nil
}

// RebasePackageToSkeleton implements PresetApplier.
func (a pagebuilderPresetApplier) RebasePackageToSkeleton(ctx context.Context, dir, presetID string, pbArtifactFiles map[string]string) error {
	return a.inner.RebasePackageToSkeleton(ctx, dir, presetID, pbArtifactFiles)
}

// NewPresetApplierAdapter wraps a *pagebuilder.PresetApplier as a PresetApplier.
func NewPresetApplierAdapter(inner *pagebuilder.PresetApplier) PresetApplier {
	return pagebuilderPresetApplier{inner: inner}
}

// LoadResult is the Load payload (v11 ThemeDesignService::load): draft +
// published + factory defaults in one view.
type LoadResult struct {
	Theme        string
	Draft        DesignConfig
	Published    DesignConfig // nil when nothing published yet
	HasPublished bool
	Defaults     DesignConfig
	PBTheme      bool
}

// PublishResult is the Publish payload (v11 {dir, version, history_ts}).
// Version is "" when the publish was an idempotent no-op (the current version
// already carries identical artifacts).
type PublishResult struct {
	Dir       string
	Version   string
	HistoryTS string
}

// HistoryItem is one history snapshot (v11 {ts, time}).
type HistoryItem struct {
	Ts   string
	Time string
}

// ActivateResult is the Activate payload (v11 {dir, active}).
type ActivateResult struct {
	Dir    string
	Active bool
}

// Service implements Load / SaveStep / Publish / History / Rollback / Activate.
type Service struct {
	store         storage.ObjectStore
	publisher     Publisher
	cloner        Cloner
	dirs          DirLister
	pbTheme       PBThemeChecker
	activate      ActivateStore
	invalidator   CacheInvalidator
	presetApplier PresetApplier
	pages         *pagebuilder.Sanitizer
	now           func() time.Time

	mu         sync.Mutex
	lastHistTS string
}

// Option configures a Service.
type Option func(*Service)

// WithDirLister injects the theme-dir existence check (default:
// ObjectStoreDirLister over the service's object store).
func WithDirLister(l DirLister) Option { return func(s *Service) { s.dirs = l } }

// WithPBThemeChecker injects the Page Builder theme gate (default: allow all,
// pending the templatepkg pack meta wiring).
func WithPBThemeChecker(c PBThemeChecker) Option { return func(s *Service) { s.pbTheme = c } }

// WithCloner injects the mode=new package cloner (default: objectStoreCloner
// over the service's object store).
func WithCloner(c Cloner) Option { return func(s *Service) { s.cloner = c } }

// WithActivateStore injects the template.active persistence (required for
// Activate).
func WithActivateStore(a ActivateStore) Option { return func(s *Service) { s.activate = a } }

// WithCacheInvalidator injects the page-cache invalidator (default: no-op).
func WithCacheInvalidator(c CacheInvalidator) Option { return func(s *Service) { s.invalidator = c } }

// WithPresetApplier injects the package materialization port for the preset /
// preset_reset steps (default: nil — the draft state is written and the step
// returns ErrPresetApplierNotWired). Wire NewPresetApplierAdapter over a
// D16a PackageWriter in production.
func WithPresetApplier(a PresetApplier) Option { return func(s *Service) { s.presetApplier = a } }

// WithClock injects the time source (default: time.Now).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// New returns a Service backed by store (design blobs) and publisher (version
// writes). Production wires the D16a object storage for both; the remaining
// ports default to their documented stand-ins until the integrator wires them.
func New(store storage.ObjectStore, publisher Publisher, opts ...Option) *Service {
	s := &Service{
		store:       store,
		publisher:   publisher,
		cloner:      objectStoreCloner{store: store, svc: storage.New(store)},
		dirs:        ObjectStoreDirLister{store: store},
		pbTheme:     allowAllPBTheme{},
		invalidator: nopCacheInvalidator{},
		pages:       pagebuilder.NewSanitizer(),
		now:         time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ObjectStoreDirLister reports a theme dir as existing when any object exists
// directly under its prefix (draft.json, published.json, manifest, current.json,
// ...). The trailing "/" is essential: it prevents dir "foo" from matching the
// objects of a sibling dir "foobar".
type ObjectStoreDirLister struct{ store storage.ObjectStore }

// Exists implements DirLister.
func (l ObjectStoreDirLister) Exists(ctx context.Context, dir string) (bool, error) {
	keys, err := l.store.List(ctx, storage.DirPrefix(dir)+"/")
	if err != nil {
		return false, err
	}
	return len(keys) > 0, nil
}

// objectStoreCloner implements Cloner over the object store + storage.Service:
// it reads the source's current-version files and publishes them (plus the
// overlay) as a new version of the target, switching current.json last.
type objectStoreCloner struct {
	store storage.ObjectStore
	svc   *storage.Service
}

// Clone implements Cloner.
func (c objectStoreCloner) Clone(ctx context.Context, sourceDir, targetDir string, files map[string]string, provenance map[string]any) (*string, error) {
	combined := make(map[string]string, len(files)+8)
	version, err := c.svc.CurrentVersion(ctx, sourceDir)
	if err != nil {
		return nil, err
	}
	if version != "" {
		prefix := storage.FileKey(sourceDir, version, "")
		keys, err := c.store.List(ctx, prefix)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			relpath := strings.TrimPrefix(key, prefix)
			if relpath == "" || strings.HasSuffix(relpath, "/") {
				continue
			}
			b, err := c.store.Get(ctx, key)
			if err != nil {
				return nil, err
			}
			combined[relpath] = string(b)
		}
	}
	for relpath, content := range files {
		combined[relpath] = content
	}
	newVersion, err := c.svc.InstallMarketVersion(ctx, targetDir, combined, provenance)
	if err != nil {
		return nil, err
	}
	if err := c.svc.SetCurrent(ctx, targetDir, newVersion); err != nil {
		return nil, err
	}
	return &newVersion, nil
}

type allowAllPBTheme struct{}

func (allowAllPBTheme) IsPageBuilderTheme(context.Context, string) (bool, error) { return true, nil }

type nopCacheInvalidator struct{}

func (nopCacheInvalidator) InvalidateDefaultSite(context.Context) error { return nil }

// Load returns the draft, published and factory defaults for dir in one view
// (v11 ThemeDesignService::load). The display metadata (schemes, fonts,
// pb_presets, sections_catalog, theme list, logo/avatar URLs) is out of scope.
func (s *Service) Load(ctx context.Context, dir string) (*LoadResult, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	published, err := s.readJSON(ctx, publishedKey(dir))
	if err != nil {
		return nil, err
	}
	draft, err := s.currentDraft(ctx, dir)
	if err != nil {
		return nil, err
	}
	pbTheme, err := s.pbTheme.IsPageBuilderTheme(ctx, dir)
	if err != nil {
		return nil, err
	}
	return &LoadResult{
		Theme:        dir,
		Draft:        draft,
		Published:    published,
		HasPublished: published != nil,
		Defaults:     buildDefaults(dir),
		PBTheme:      pbTheme,
	}, nil
}

// SaveStep applies one wizard step to the draft and persists draft.json (v11
// ThemeDesignService::saveStep). step must be in the STEPS whitelist. The
// A-segment steps (attributes / navbar / footer / site_chrome / homepage with
// `sections`) and auth_modal are implemented here; the Page Builder branches
// (page / preset / preset_reset, and homepage with a `page` payload) consume
// the pagebuilder slice (PB37).
func (s *Service) SaveStep(ctx context.Context, dir, step string, data map[string]any) (DesignConfig, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := s.assertPbThemeForStep(ctx, dir, step); err != nil {
		return nil, err
	}
	if !isStepAllowed(step) {
		return nil, ErrValidation
	}

	config, err := s.currentDraft(ctx, dir)
	if err != nil {
		return nil, err
	}

	// materialize carries the package side-effect of the preset / preset_reset
	// steps; it runs after draft.json is written (v11 writeJson then
	// applyShellToPackage / rebaseThemePackForPreset).
	var materialize func(context.Context) error

	switch step {
	case "site_chrome":
		if attrs, ok := data["attributes"].(map[string]any); ok {
			config["attributes"] = mergeMap(asAnyMap(config["attributes"]), sanitizeSiteChromeAttributes(attrs))
		}
		if nav, ok := data["navbar"].(map[string]any); ok {
			merged, err := sanitizeWizardStep("navbar", nav)
			if err != nil {
				return nil, err
			}
			config["navbar"] = merged
		}
		if foot, ok := data["footer"].(map[string]any); ok {
			merged, err := sanitizeWizardStep("footer", foot)
			if err != nil {
				return nil, err
			}
			config["footer"] = merged
		}
	case "attributes":
		merged, err := sanitizeWizardStep("attributes", data)
		if err != nil {
			return nil, err
		}
		config["attributes"] = mergeMap(asAnyMap(config["attributes"]), merged)
	case "auth_modal":
		// v11 saveStep auth_modal: replace with kit default + this submission,
		// never merge with the old value.
		config["auth_modal"] = sanitizeAuthModal(data)
	case "homepage":
		_, hasPage := data["page"]
		_, hasSections := data["sections"]
		if !hasPage && hasSections {
			merged, err := sanitizeHomepageStep(data)
			if err != nil {
				return nil, err
			}
			config["homepage"] = mergeMap(asAnyMap(config["homepage"]), merged)
		} else {
			// The Page Builder `page` form of the homepage step (v11
			// sanitizeHomepageStep on the PB page tree).
			existing := existingPbPageFromConfig(config, "index/index")
			merged := s.pages.SanitizeHomepageStep(data, existing)
			merged = s.rehydrateMergedHomepageFromPreset(merged, config)
			config["homepage"] = mergeMap(asAnyMap(config["homepage"]), merged)
			if page, ok := merged["page"].(map[string]any); ok {
				ensurePages(config)["index/index"] = page
			}
		}
	case "page":
		route := s.pages.NormalizeRoute(scalarString(data["route"]))
		existing := existingPbPageFromConfig(config, route)
		merged := s.pages.SanitizePageStep(route, data, existing)
		if len(merged) == 0 {
			return nil, ErrValidation
		}
		if route == "index/index" {
			merged = s.rehydrateMergedHomepageFromPreset(merged, config)
			config["homepage"] = mergeMap(asAnyMap(config["homepage"]), merged)
		}
		if page, ok := merged["page"].(map[string]any); ok {
			ensurePages(config)[route] = page
		}
	case "preset":
		presetID := pagebuilder.NormalizePresetID(scalarString(data["preset_id"]))
		keepHomepage := true
		if v, ok := data["keep_homepage"]; ok {
			keepHomepage = truthy(v)
		} else if v, ok := data["keep_draft"]; ok {
			keepHomepage = truthy(v)
		}
		pagebuilder.MergePbDraftAttributes(config, presetID)
		if !keepHomepage {
			pagebuilder.ApplyHomepageSeed(config, presetID)
		}
		materialize = func(ctx context.Context) error {
			return s.presetApplier.ApplyShellToPackage(ctx, dir, presetID)
		}
	case "preset_reset":
		presetID := pagebuilder.NormalizePresetID(scalarString(data["preset_id"]))
		keepChrome := true
		if v, ok := data["keep_chrome"]; ok {
			keepChrome = truthy(v)
		}
		previous, err := s.readJSON(ctx, draftKey(dir))
		if err != nil {
			return nil, err
		}
		if previous != nil {
			if _, err := s.writeHistory(ctx, dir, previous); err != nil {
				return nil, err
			}
		}
		config = buildDefaults(dir)
		pagebuilder.MergePbDraftAttributes(config, presetID)
		pagebuilder.BootstrapPbPagesConfig(config, presetID)
		config["auth_modal"] = pagebuilder.MergeAuthModal(nil)
		if keepChrome && previous != nil {
			config = carryOverChrome(config, previous)
		}
		materialize = func(ctx context.Context) error {
			return s.presetApplier.RebasePackageToSkeleton(ctx, dir, presetID, map[string]string{
				cssPath:  buildOverrideCss(config),
				jsonPath: buildDesignJson(config),
			})
		}
	default: // navbar, footer
		merged, err := sanitizeWizardStep(step, data)
		if err != nil {
			return nil, err
		}
		config[step] = merged
	}

	config["theme"] = dir
	config["updated_at"] = s.now().Unix()
	if err := s.writeJSON(ctx, draftKey(dir), config); err != nil {
		return nil, err
	}
	if materialize != nil {
		if s.presetApplier == nil {
			return nil, ErrPresetApplierNotWired
		}
		if err := materialize(ctx); err != nil {
			return nil, err
		}
	}
	return config, nil
}

// Publish publishes the current draft (v11 ThemeDesignService::publish).
// mode=normal republishes dir (idempotent via the Publisher's sha256 check);
// mode=new copies the source package into a brand-new dir (Cloner) and rejects
// an existing target with theme_design_dir_exists (409).
func (s *Service) Publish(ctx context.Context, dir, mode string, newDir, newName, newIntro *string) (*PublishResult, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := s.assertPageBuilderTheme(ctx, dir); err != nil {
		return nil, err
	}

	config, err := s.readJSON(ctx, draftKey(dir))
	if err != nil {
		return nil, err
	}
	if config == nil {
		return nil, ErrNoDraft
	}

	target := dir
	name, intro := "", ""
	if mode == "new" {
		target, err = s.assertNewDirAvailable(ctx, newDir)
		if err != nil {
			return nil, err
		}
		if newName == nil || strings.TrimSpace(*newName) == "" {
			return nil, ErrValidation
		}
		name = strings.TrimSpace(*newName)
		if newIntro != nil {
			intro = strings.TrimSpace(*newIntro)
		}
		config["meta"] = map[string]any{"name": name, "intro": intro}
	}

	config["theme"] = target
	config["updated_at"] = s.now().Unix()

	files := map[string]string{
		jsonPath: buildDesignJson(config),
		cssPath:  buildOverrideCss(config),
	}
	provenance := map[string]any{"source": "theme_designer"}
	if mode == "new" {
		// issue #1964/#1130: a PB source must keep pb_enabled even when the
		// draft has no `pages`. The source is asserted to be a PB theme, so the
		// preset resolves from the draft or the default.
		preset := normalizePresetId(scalarString(asAnyMap(config["attributes"])["preset_id"]))
		files["info.ini"] = buildInfoIni(name, intro, s.now(), preset)
		provenance["name"] = name
		provenance["intro"] = intro
	}

	var version *string
	if mode == "new" {
		version, err = s.cloner.Clone(ctx, dir, target, files, provenance)
	} else {
		version, err = s.publisher.Publish(ctx, target, files, provenance)
	}
	if err != nil {
		return nil, err
	}

	if err := s.writeJSON(ctx, draftKey(target), config); err != nil {
		return nil, err
	}
	if err := s.writeJSON(ctx, publishedKey(target), config); err != nil {
		return nil, err
	}
	ts, err := s.writeHistory(ctx, target, config)
	if err != nil {
		return nil, err
	}
	if err := s.trimHistory(ctx, target, HistoryKeep); err != nil {
		return nil, err
	}

	ver := ""
	if version != nil {
		ver = *version
	}
	return &PublishResult{Dir: target, Version: ver, HistoryTS: ts}, nil
}

// History lists the design-history snapshots newest first (v11
// ThemeDesignService::history).
func (s *Service) History(ctx context.Context, dir string) ([]HistoryItem, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	tss, err := s.historyTimestamps(ctx, dir)
	if err != nil {
		return nil, err
	}
	items := make([]HistoryItem, 0, len(tss))
	for _, ts := range tss {
		items = append(items, HistoryItem{Ts: ts, Time: historyTime(ts)})
	}
	return items, nil
}

// Rollback writes a history snapshot back to draft.json (v11
// ThemeDesignService::rollback). It never touches published.json or
// current.json — the rolled-back design takes effect only after the next
// Publish.
func (s *Service) Rollback(ctx context.Context, dir, ts string) (DesignConfig, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := s.assertPageBuilderTheme(ctx, dir); err != nil {
		return nil, err
	}
	if !isHistoryTS(ts) {
		return nil, ErrValidation
	}
	config, err := s.readJSON(ctx, designHistoryKey(dir, ts))
	if err != nil {
		return nil, err
	}
	if config == nil {
		return nil, ErrNotFound
	}
	config["theme"] = dir
	config["updated_at"] = s.now().Unix()
	if err := s.writeJSON(ctx, draftKey(dir), config); err != nil {
		return nil, err
	}
	return config, nil
}

// Activate sets the default site's active template to dir and invalidates the
// default-site page cache (v11 ThemeDesignService::activate).
func (s *Service) Activate(ctx context.Context, dir string) (*ActivateResult, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := s.assertPageBuilderTheme(ctx, dir); err != nil {
		return nil, err
	}
	if s.activate == nil {
		return nil, ErrActivateNotWired
	}
	if err := s.activate.SetActiveTemplate(ctx, dir); err != nil {
		return nil, err
	}
	if err := s.invalidator.InvalidateDefaultSite(ctx); err != nil {
		return nil, err
	}
	return &ActivateResult{Dir: dir, Active: true}, nil
}

// --- internal helpers ---

func (s *Service) assertDirExists(ctx context.Context, dir string) error {
	if !isValidName(dir) {
		return ErrValidation
	}
	exists, err := s.dirs.Exists(ctx, dir)
	if err != nil {
		return err
	}
	if !exists {
		return ErrTemplateInvalid
	}
	return nil
}

func (s *Service) assertNewDirAvailable(ctx context.Context, newDir *string) (string, error) {
	d := normalizeNewDir(newDir)
	if !isAllowedNewDir(d) {
		return "", ErrValidation
	}
	exists, err := s.dirs.Exists(ctx, d)
	if err != nil {
		return "", err
	}
	if exists {
		return "", ErrDirExists
	}
	return d, nil
}

func (s *Service) assertPageBuilderTheme(ctx context.Context, dir string) error {
	ok, err := s.pbTheme.IsPageBuilderTheme(ctx, dir)
	if err != nil {
		return err
	}
	if !ok {
		return ErrRequiresPbTheme
	}
	return nil
}

func (s *Service) assertPbThemeForStep(ctx context.Context, dir, step string) error {
	ok, err := s.pbTheme.IsPageBuilderTheme(ctx, dir)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	switch step {
	case "preset_reset":
		return ErrPresetResetRequiresPbTheme
	case "preset":
		return ErrPresetRequiresPbTheme
	default:
		return ErrRequiresPbTheme
	}
}

// currentDraft mirrors v11 ThemeDesignService::currentDraft: draft, else
// published, else factory defaults.
func (s *Service) currentDraft(ctx context.Context, dir string) (DesignConfig, error) {
	cfg, err := s.readJSON(ctx, draftKey(dir))
	if err != nil || cfg != nil {
		return cfg, err
	}
	cfg, err = s.readJSON(ctx, publishedKey(dir))
	if err != nil || cfg != nil {
		return cfg, err
	}
	return buildDefaults(dir), nil
}

func (s *Service) readJSON(ctx context.Context, key string) (DesignConfig, error) {
	b, err := s.store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg DesignConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (s *Service) writeJSON(ctx context.Context, key string, cfg DesignConfig) error {
	return s.store.Put(ctx, key, marshalJSON(cfg))
}

// writeHistory writes a snapshot under history/{ts}.json and returns the
// 17-digit timestamp. The monotonic newHistoryTS guard makes same-millisecond
// clock draws strictly increasing, and the existence check retries a fresh
// Service against a persisted store; when the retry budget is exhausted the
// call returns ErrHistoryCollision rather than overwriting an existing
// snapshot (v11 usleep(1000)+re-fetch semantics, review P1).
func (s *Service) writeHistory(ctx context.Context, dir string, config DesignConfig) (string, error) {
	ts := s.newHistoryTS()
	for attempt := 0; ; attempt++ {
		exists, err := s.store.Exists(ctx, designHistoryKey(dir, ts))
		if err != nil {
			return "", err
		}
		if !exists {
			break
		}
		if attempt >= maxHistoryCollisionRetries {
			return "", ErrHistoryCollision
		}
		ts = s.newHistoryTS()
	}
	if err := s.writeJSON(ctx, designHistoryKey(dir, ts), config); err != nil {
		return "", err
	}
	return ts, nil
}

// trimHistory deletes the oldest snapshots beyond keep, mirroring v11
// ThemeDesignService::trimHistory (only the newest keep survive).
func (s *Service) trimHistory(ctx context.Context, dir string, keep int) error {
	tss, err := s.historyTimestamps(ctx, dir)
	if err != nil {
		return err
	}
	if len(tss) <= keep {
		return nil
	}
	for _, ts := range tss[keep:] {
		if err := s.store.Delete(ctx, designHistoryKey(dir, ts)); err != nil {
			return err
		}
	}
	return nil
}

// historyTimestamps returns the design-history timestamps newest first. Only
// direct 17-digit .json children of history/ are design snapshots; the
// history/edits/ subtree (online-edit snapshots) is excluded by the 17-digit
// match.
func (s *Service) historyTimestamps(ctx context.Context, dir string) ([]string, error) {
	prefix := designHistoryPrefix(dir)
	keys, err := s.store.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var tss []string
	for _, key := range keys {
		suffix := strings.TrimPrefix(key, prefix)
		if !strings.HasSuffix(suffix, ".json") {
			continue
		}
		ts := strings.TrimSuffix(suffix, ".json")
		if isHistoryTS(ts) {
			tss = append(tss, ts)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(tss)))
	return tss, nil
}

// newHistoryTS builds a strictly-increasing 17-digit timestamp (YmdHis + 3
// millisecond digits, v11 ThemeDesignService::newHistoryTimestamp). A real
// clock can return the same millisecond across consecutive calls (and an
// injected clock may even go backwards); the monotonic guard bumps the value
// past the last one emitted so history ordering and uniqueness are preserved
// and no snapshot is silently overwritten (review P1, r22-44-review-T37).
func (s *Service) newHistoryTS() string {
	ts := historyTimestamp(s.now())
	s.mu.Lock()
	if s.lastHistTS != "" && ts <= s.lastHistTS {
		if n, err := strconv.ParseInt(s.lastHistTS, 10, 64); err == nil {
			ts = fmt.Sprintf("%017d", n+1)
		}
	}
	s.lastHistTS = ts
	s.mu.Unlock()
	return ts
}

// historyTimestamp formats t as a 17-digit history timestamp. The same-second
// collision avoidance is handled by writeHistory's retry loop; with a real
// clock the millisecond component advances.
func historyTimestamp(t time.Time) string {
	return t.Format("20060102150405") + fmt.Sprintf("%03d", t.Nanosecond()/1e6)
}

// historyTime formats a 17-digit ts as "Y-m-d H:i:s" (v11 history()).
func historyTime(ts string) string {
	if len(ts) < 14 {
		return ""
	}
	t, err := time.Parse("20060102150405", ts[:14])
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

func asAnyMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func mergeMap(dst, src map[string]any) map[string]any {
	out := make(map[string]any, len(dst)+len(src))
	for k, v := range dst {
		out[k] = v
	}
	for k, v := range src {
		out[k] = v
	}
	return out
}

// existingPbPageFromConfig mirrors v11 ThemeDesignService::existingPbPageFromConfig:
// the already-sanitized page for route from config.pages, falling back to
// config.homepage.page for index/index.
func existingPbPageFromConfig(config DesignConfig, route string) map[string]any {
	route = pagebuilder.NormalizeRoute(route)
	if pages, ok := config["pages"].(map[string]any); ok {
		if p, ok := pages[route].(map[string]any); ok {
			return p
		}
	}
	if route == "index/index" {
		if home, ok := config["homepage"].(map[string]any); ok {
			if p, ok := home["page"].(map[string]any); ok {
				return p
			}
		}
	}
	return nil
}

// rehydrateMergedHomepageFromPreset mirrors v11
// ThemeDesignService::rehydrateMergedHomepageFromPreset: fill the preset slots
// a PB autosave stripped away, pairing the merged page blocks with the preset
// seed blocks per component occurrence (#1480/#1492).
func (s *Service) rehydrateMergedHomepageFromPreset(merged map[string]any, config DesignConfig) map[string]any {
	presetID := pagebuilder.NormalizePresetID(scalarString(asAnyMap(config["attributes"])["preset_id"]))
	if presetID == "" {
		return merged
	}
	page, ok := merged["page"].(map[string]any)
	if !ok {
		return merged
	}
	merged["page"] = s.pages.RehydratePageSlotsFromPreset(page, presetID)
	return merged
}

// ensurePages returns config["pages"] as a map, creating it when absent (v11
// `if (!isset($config['pages'])) { $config['pages'] = []; }`).
func ensurePages(config DesignConfig) map[string]any {
	if pages, ok := config["pages"].(map[string]any); ok {
		return pages
	}
	pages := map[string]any{}
	config["pages"] = pages
	return pages
}

// truthy mirrors v11 ThemeDesignService::isTruthy: false for false/0/null and
// the strings ""/"0"/"false"/"no"/"off", true otherwise.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		switch strings.ToLower(x) {
		case "", "0", "false", "no", "off":
			return false
		}
		return true
	default:
		return true
	}
}

// chromeAttributeKeys mirrors v11 ThemeDesignPresetChrome::KEPT_ATTRIBUTE_KEYS:
// the attributes keys carried over on preset_reset (preset_id / pb_shell are
// decided by the chosen preset, so they are excluded).
var chromeAttributeKeys = []string{
	"color_scheme", "colors", "font_family", "font_size", "logo",
	"footer_copyright", "default_avatar",
}

// carryOverChrome mirrors v11 ThemeDesignPresetChrome::carryOver: overlay the
// site chrome (attributes, navbar, footer, meta, auth_modal) from the previous
// draft onto the freshly rebuilt one, only where the previous value exists.
func carryOverChrome(fresh, previous DesignConfig) DesignConfig {
	prevAttrs := asAnyMap(previous["attributes"])
	attrs := asAnyMap(fresh["attributes"])
	for _, key := range chromeAttributeKeys {
		if v, ok := prevAttrs[key]; ok {
			attrs[key] = v
		}
	}
	if len(attrs) > 0 {
		fresh["attributes"] = attrs
	}

	for _, key := range []string{"navbar", "footer", "meta"} {
		if prev, ok := previous[key].(map[string]any); ok && len(prev) > 0 {
			fresh[key] = prev
		}
	}

	stored, _ := previous["auth_modal"].(map[string]any)
	fresh["auth_modal"] = pagebuilder.MergeAuthModal(stored)
	return fresh
}
