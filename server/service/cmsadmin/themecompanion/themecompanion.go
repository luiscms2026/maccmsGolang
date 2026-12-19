// Package themecompanion implements the D01 read-only theme-companions slice
// (01-admin.md A9, v11 app/common/service/plugin/ThemeCompanionService.php and
// ThemeCompanionIndex.php, route GET /admin/config-display/theme-companions,
// trace V09552). It derives the set of themes actually in use from the
// template scope's active/mobile_active plus every enabled site's
// template_dir/mob_template_dir, selects the enabled (status=2) plugins that
// serve one of those themes (through a theme binding), and assembles the admin
// view {active, companions:[{slug,name,can_update,values,schema}]}, where
// can_update comes from the admin's plugin.update|plugin.config permission.
//
// The package is pure orchestration: it owns no persistence, no HTTP, no theme
// or plugin registry resolution. It consumes narrow structural boundaries
// (template source, site template-dir source, enabled-plugin source,
// theme-binding provider, schema provider) so the concrete adapters — config
// table reader, site store, plugin store, the PluginThemeBinding registry, and
// the cmsplugin/config schema slice — can be wired without this package
// depending on them. cmsplugin has no ThemeBinding yet (actual gap): the
// ThemeBindingProvider adapter is supplied by the integrator later. The
// permission set is supplied per request, mirroring v11's forAdmin(?Admin).
//
// This package does not register routes or mount HTTP. The
// GET /admin/config-display/theme-companions adapter (currently noted as
// blocked in api/v1/cmsadmin/configdisplay/theme.go) belongs to the
// integrator: this slice only delivers the service contract and orchestration.
package themecompanion

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// DefaultTheme is the fallback active theme when template.active is empty
// (v11 ThemeCompanionService::forAdmin and ThemeCompanionIndex::themesInUse).
const DefaultTheme = "default"

// Permission points that grant can_update (v11 plugin.update|plugin.config;
// the same strings as cmsplugin/config's PointUpdate/PointConfig, re-declared
// here so this package stays decoupled from the plugin config slice).
const (
	PointUpdate = "plugin.update"
	PointConfig = "plugin.config"
)

// TemplateConfig carries the `template` scope fields the service reads.
type TemplateConfig struct {
	// Active is the global default theme directory (template.active).
	Active string
	// MobileActive is the global mobile theme directory (template.mobile_active).
	MobileActive string
}

// TemplateSource supplies the template scope's active/mobile_active (v11
// ConfigService::get('template')). The concrete adapter reads the config table.
type TemplateSource interface {
	Template(ctx context.Context) (TemplateConfig, error)
}

// SiteDirSource supplies the template_dir and mob_template_dir of every
// enabled (status=1) site (v11 ThemeCompanionService::siteTemplateDirs). Each
// site contributes its template_dir then its mob_template_dir; an empty entry
// means "follow the global theme" and is skipped in ThemesInUse.
type SiteDirSource interface {
	SiteTemplateDirs(ctx context.Context) ([]string, error)
}

// PluginRow is one enabled plugin row (v11 `plugin` table, status=2).
type PluginRow struct {
	Slug string
	Name string
}

// PluginSource supplies the enabled (status=2) plugin rows (v11
// `Db::name('plugin')->where('status',2)->order('slug','asc')`).
type PluginSource interface {
	EnabledPlugins(ctx context.Context) ([]PluginRow, error)
}

// ThemeBindingProvider resolves a slug to the theme directory it serves (v11
// PluginThemeBinding::themeDir, or the market manifest `theme` key). A plugin
// with no theme binding — or a non-theme plugin such as socialws/mpt — reports
// ok=false and is filtered out. cmsplugin has no ThemeBinding yet (actual gap);
// the production adapter supplies this later.
type ThemeBindingProvider interface {
	ThemeDir(slug string) (themeDir string, ok bool)
}

// SchemaShow is one companion's config view (v11
// PluginConfigSchemaService::show): the admin-visible (secret-masked) values
// and the described field schema, carried through opaquely.
type SchemaShow struct {
	Values map[string]any   `json:"values"`
	Schema []map[string]any `json:"schema"`
}

// SchemaProvider supplies a companion's config values and field schema (v11
// PluginConfigSchemaService::show). The existing cmsplugin/config slice
// (config.Service.GetConfig) is adapted to this by the wiring layer. A slug the
// provider does not know must surface an error; the service does not swallow it.
type SchemaProvider interface {
	Show(ctx context.Context, slug string) (SchemaShow, error)
}

// Permissions is the current admin's permission set (v11 Admin::hasPermission).
// It is supplied per request; nil means "no admin", so can_update is false.
type Permissions interface {
	Has(point string) bool
}

// Result is the theme-companions admin view (v11
// ThemeCompanionService::forAdmin).
type Result struct {
	Active     string      `json:"active"`
	Companions []Companion `json:"companions"`
}

// Companion is one selected theme plugin's config view.
type Companion struct {
	Slug      string           `json:"slug"`
	Name      string           `json:"name"`
	CanUpdate bool             `json:"can_update"`
	Values    map[string]any   `json:"values"`
	Schema    []map[string]any `json:"schema"`
}

// ErrNilDependency is returned by ForAdmin when a required boundary is nil.
var ErrNilDependency = errors.New("themecompanion: nil dependency")

// Service assembles the theme-companions view from the injected boundaries.
type Service struct {
	templates TemplateSource
	sites     SiteDirSource
	plugins   PluginSource
	binding   ThemeBindingProvider
	schema    SchemaProvider
}

// New returns a Service backed by the given boundaries. All of them must be
// non-nil; ForAdmin reports ErrNilDependency otherwise.
func New(templates TemplateSource, sites SiteDirSource, plugins PluginSource, binding ThemeBindingProvider, schema SchemaProvider) *Service {
	return &Service{
		templates: templates,
		sites:     sites,
		plugins:   plugins,
		binding:   binding,
		schema:    schema,
	}
}

// ForAdmin computes the theme-companions view for the given admin permission
// set. It is the v11 ThemeCompanionService::forAdmin orchestration:
//
//  1. Read the template scope's active/mobile_active and the enabled sites'
//     template_dir/mob_template_dir; derive ThemesInUse (active empty →
//     DefaultTheme).
//  2. Read the enabled (status=2) plugins; resolve each slug's theme dir via
//     the binding; drop plugins with no binding (non-theme plugins).
//  3. Select the candidates whose theme is in ThemesInUse, ordered by slug
//     ascending (mirroring v11's ORDER BY slug ASC).
//  4. For each selected candidate, fetch its config view via the schema
//     provider and assemble {slug,name,can_update,values,schema}. A schema
//     provider error (e.g. an unknown slug) is surfaced, not swallowed.
//
// can_update is true iff perms is non-nil and holds plugin.update or
// plugin.config (v11 plugin.update|plugin.config).
func (s *Service) ForAdmin(ctx context.Context, perms Permissions) (Result, error) {
	if s == nil || s.templates == nil || s.sites == nil || s.plugins == nil || s.binding == nil || s.schema == nil {
		return Result{}, ErrNilDependency
	}

	tpl, err := s.templates.Template(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("themecompanion: read template config: %w", err)
	}
	siteDirs, err := s.sites.SiteTemplateDirs(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("themecompanion: read site template dirs: %w", err)
	}
	rows, err := s.plugins.EnabledPlugins(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("themecompanion: read enabled plugins: %w", err)
	}

	// v11 defaults the result `active` AFTER computing themesInUse; the raw
	// (possibly empty) active feeds ThemesInUse, which falls back to default.
	active := tpl.Active
	if active == "" {
		active = DefaultTheme
	}
	themes := ThemesInUse(tpl.Active, tpl.MobileActive, siteDirs)

	canUpdate := perms != nil && (perms.Has(PointUpdate) || perms.Has(PointConfig))

	type candidate struct {
		slug  string
		name  string
		theme string
	}
	candidates := make([]candidate, 0, len(rows))
	for _, row := range rows {
		theme, ok := s.binding.ThemeDir(row.Slug)
		if !ok {
			continue
		}
		name := strings.TrimSpace(row.Name)
		if name == "" {
			name = row.Slug
		}
		candidates = append(candidates, candidate{slug: row.Slug, name: name, theme: theme})
	}

	wanted := make(map[string]struct{}, len(themes))
	for _, t := range themes {
		wanted[t] = struct{}{}
	}
	selected := make([]candidate, 0, len(candidates))
	for _, c := range candidates {
		if _, ok := wanted[c.theme]; !ok {
			continue
		}
		selected = append(selected, c)
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].slug < selected[j].slug })

	companions := make([]Companion, 0, len(selected))
	for _, one := range selected {
		shown, err := s.schema.Show(ctx, one.slug)
		if err != nil {
			return Result{}, fmt.Errorf("themecompanion: show schema for %q: %w", one.slug, err)
		}
		companions = append(companions, Companion{
			Slug:      one.slug,
			Name:      one.name,
			CanUpdate: canUpdate,
			Values:    shown.Values,
			Schema:    shown.Schema,
		})
	}

	return Result{Active: active, Companions: companions}, nil
}

// ThemesInUse returns the ordered, de-duplicated set of theme directories in
// use: the global default theme (falling back to DefaultTheme when active is
// empty), the global mobile theme, and every enabled site's explicitly-set
// template_dir/mob_template_dir. Empty entries (a site without an explicit
// dir) are skipped; duplicates keep their first position (v11
// ThemeCompanionIndex::themesInUse).
func ThemesInUse(active, mobileActive string, siteDirs []string) []string {
	first := active
	if first == "" {
		first = DefaultTheme
	}
	dirs := make([]string, 0, len(siteDirs)+2)
	dirs = append(dirs, first, mobileActive)
	dirs = append(dirs, siteDirs...)

	seen := make(map[string]struct{}, len(dirs))
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if _, dup := seen[d]; dup {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	return out
}
