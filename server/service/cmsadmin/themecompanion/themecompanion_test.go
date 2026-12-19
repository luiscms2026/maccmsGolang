package themecompanion

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Synthetic fixtures for the pure-orchestration slice. They back the
// acceptance cases below and must not be wired to a real plugin registry, site
// store or config table: the service under test only exercises the narrow
// boundaries and the assembly logic.

// memTemplate implements TemplateSource.
type memTemplate struct {
	active       string
	mobileActive string
	err          error
}

func (m memTemplate) Template(context.Context) (TemplateConfig, error) {
	if m.err != nil {
		return TemplateConfig{}, m.err
	}
	return TemplateConfig{Active: m.active, MobileActive: m.mobileActive}, nil
}

// memSites implements SiteDirSource.
type memSites struct {
	dirs []string
	err  error
}

func (m memSites) SiteTemplateDirs(context.Context) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	return append([]string(nil), m.dirs...), nil
}

// memPlugins implements PluginSource.
type memPlugins struct {
	rows []PluginRow
	err  error
}

func (m memPlugins) EnabledPlugins(context.Context) ([]PluginRow, error) {
	if m.err != nil {
		return nil, m.err
	}
	return append([]PluginRow(nil), m.rows...), nil
}

// memBinding implements ThemeBindingProvider. Absent slugs report no binding.
type memBinding struct {
	dirs map[string]string
}

func (m memBinding) ThemeDir(slug string) (string, bool) {
	d, ok := m.dirs[slug]
	return d, ok
}

// memSchema implements SchemaProvider. A slug absent from both shows and fail
// surfaces an error, matching the "schema provider missing slug → explicit
// error" negative contract.
type memSchema struct {
	shows map[string]SchemaShow
	fail  map[string]error
}

func (m memSchema) Show(_ context.Context, slug string) (SchemaShow, error) {
	if err, ok := m.fail[slug]; ok {
		return SchemaShow{}, err
	}
	show, ok := m.shows[slug]
	if !ok {
		return SchemaShow{}, fmt.Errorf("themecompanion: schema for %q: not_found", slug)
	}
	return show, nil
}

// memPerms implements Permissions.
type memPerms struct {
	points map[string]struct{}
}

func (m memPerms) Has(point string) bool {
	_, ok := m.points[point]
	return ok
}

func perms(points ...string) memPerms {
	p := memPerms{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		p.points[pt] = struct{}{}
	}
	return p
}

func show(values map[string]any, schema ...map[string]any) SchemaShow {
	return SchemaShow{Values: values, Schema: schema}
}

// TestD01 is the D01 domain entry for the theme-companions slice. It runs the
// acceptance cases under V09552 (GET /admin/config-display/theme-companions)
// at the service boundary, because this package is the service slice only
// (HTTP mounting belongs to the integrator).
func TestD01(t *testing.T) {
	t.Run("V09552", func(t *testing.T) {
		t.Run("kanju_active_with_lulu_site_returns_both", testD01V09552BothThemes)
		t.Run("default_fallback", testD01V09552DefaultFallback)
		t.Run("non_theme_plugins_filtered", testD01V09552NonThemeFiltered)
		t.Run("no_enabled_theme_default_empty", testD01V09552NoEnabledTheme)
		t.Run("schema_missing_slug_surfaces_error", testD01V09552SchemaMissing)
		t.Run("can_update_permission", testD01V09552CanUpdate)
	})
}

// testD01V09552BothThemes: template.active='kanju' with a site using 'lulu'
// must return both theme companion plugins (kanjutheme and lulutheme).
func testD01V09552BothThemes(t *testing.T) {
	svc := New(
		memTemplate{active: "kanju"},
		memSites{dirs: []string{"", "lulu"}}, // site template_dir empty, mob_template_dir=lulu
		memPlugins{rows: []PluginRow{
			{Slug: "socialws", Name: "实时社交推送（socialws）"},
			{Slug: "kanjutheme", Name: "Kanju 主题配套路由"},
			{Slug: "mpt", Name: "会员付费点播（mpt）"},
			{Slug: "lulutheme", Name: "Lulu 主题配套"},
		}},
		memBinding{dirs: map[string]string{
			"kanjutheme": "kanju",
			"lulutheme":  "lulu",
		}},
		memSchema{shows: map[string]SchemaShow{
			"kanjutheme": show(map[string]any{"a": 1}, map[string]any{"key": "a"}),
			"lulutheme":  show(map[string]any{"b": 2}, map[string]any{"key": "b"}),
		}},
	)

	got, err := svc.ForAdmin(context.Background(), nil)
	if err != nil {
		t.Fatalf("ForAdmin: %v", err)
	}
	if got.Active != "kanju" {
		t.Fatalf("active = %q, want %q", got.Active, "kanju")
	}
	if len(got.Companions) != 2 {
		t.Fatalf("companions = %+v, want exactly [kanjutheme lulutheme]", got.Companions)
	}
	if got.Companions[0].Slug != "kanjutheme" || got.Companions[1].Slug != "lulutheme" {
		t.Fatalf("companion order = %q,%q, want kanjutheme,lulutheme (slug asc)",
			got.Companions[0].Slug, got.Companions[1].Slug)
	}
	if got.Companions[0].Name != "Kanju 主题配套路由" || got.Companions[1].Name != "Lulu 主题配套" {
		t.Fatalf("companion names = %q,%q", got.Companions[0].Name, got.Companions[1].Name)
	}
}

// testD01V09552DefaultFallback: template.active empty falls back to 'default',
// and only plugins bound to 'default' are selected.
func testD01V09552DefaultFallback(t *testing.T) {
	svc := New(
		memTemplate{active: "", mobileActive: ""},
		memSites{},
		memPlugins{rows: []PluginRow{
			{Slug: "defaulttheme", Name: "Default 主题配套"},
			{Slug: "kanjutheme", Name: "Kanju 主题配套路由"},
		}},
		memBinding{dirs: map[string]string{
			"defaulttheme": "default",
			"kanjutheme":   "kanju",
		}},
		memSchema{shows: map[string]SchemaShow{
			"defaulttheme": show(map[string]any{"x": 1}, map[string]any{"key": "x"}),
		}},
	)

	got, err := svc.ForAdmin(context.Background(), nil)
	if err != nil {
		t.Fatalf("ForAdmin: %v", err)
	}
	if got.Active != "default" {
		t.Fatalf("active = %q, want %q (default fallback)", got.Active, "default")
	}
	if len(got.Companions) != 1 || got.Companions[0].Slug != "defaulttheme" {
		t.Fatalf("companions = %+v, want exactly [defaulttheme]", got.Companions)
	}
}

// testD01V09552NonThemeFiltered: non-theme plugins (socialws/mpt) have no
// theme binding and must be filtered out.
func testD01V09552NonThemeFiltered(t *testing.T) {
	svc := New(
		memTemplate{active: "kanju"},
		memSites{},
		memPlugins{rows: []PluginRow{
			{Slug: "socialws", Name: "实时社交推送（socialws）"},
			{Slug: "kanjutheme", Name: "Kanju 主题配套路由"},
			{Slug: "mpt", Name: "会员付费点播（mpt）"},
		}},
		memBinding{dirs: map[string]string{"kanjutheme": "kanju"}},
		memSchema{shows: map[string]SchemaShow{
			"kanjutheme": show(map[string]any{"a": 1}, map[string]any{"key": "a"}),
		}},
	)

	got, err := svc.ForAdmin(context.Background(), nil)
	if err != nil {
		t.Fatalf("ForAdmin: %v", err)
	}
	if len(got.Companions) != 1 || got.Companions[0].Slug != "kanjutheme" {
		t.Fatalf("companions = %+v, want exactly [kanjutheme] (socialws/mpt filtered)", got.Companions)
	}
}

// testD01V09552NoEnabledTheme: with no active/mobile theme and no site dirs,
// the result is active='default' with an empty companion list.
func testD01V09552NoEnabledTheme(t *testing.T) {
	svc := New(
		memTemplate{active: "", mobileActive: ""},
		memSites{},
		memPlugins{rows: []PluginRow{
			{Slug: "kanjutheme", Name: "Kanju 主题配套路由"},
			{Slug: "lulutheme", Name: "Lulu 主题配套"},
		}},
		memBinding{dirs: map[string]string{
			"kanjutheme": "kanju",
			"lulutheme":  "lulu",
		}},
		memSchema{shows: map[string]SchemaShow{}},
	)

	got, err := svc.ForAdmin(context.Background(), nil)
	if err != nil {
		t.Fatalf("ForAdmin: %v", err)
	}
	if got.Active != "default" {
		t.Fatalf("active = %q, want %q", got.Active, "default")
	}
	if len(got.Companions) != 0 {
		t.Fatalf("companions = %+v, want empty", got.Companions)
	}
}

// testD01V09552SchemaMissing: when the schema provider does not know a selected
// companion's slug, ForAdmin surfaces the error instead of swallowing it.
func testD01V09552SchemaMissing(t *testing.T) {
	svc := New(
		memTemplate{active: "kanju"},
		memSites{},
		memPlugins{rows: []PluginRow{{Slug: "kanjutheme", Name: "Kanju 主题配套路由"}}},
		memBinding{dirs: map[string]string{"kanjutheme": "kanju"}},
		memSchema{shows: map[string]SchemaShow{}}, // kanjutheme missing
	)

	_, err := svc.ForAdmin(context.Background(), nil)
	if err == nil {
		t.Fatal("ForAdmin must return an error when the schema provider misses the slug")
	}
	// The wrapper preserves the underlying error via %w and mentions the slug,
	// proving the miss was surfaced, not silently skipped.
	if !strings.Contains(err.Error(), "not_found") || !strings.Contains(err.Error(), "kanjutheme") {
		t.Fatalf("error must surface the missing slug and its cause, got %v", err)
	}
}

// testD01V09552CanUpdate: can_update is true only when the admin holds
// plugin.update or plugin.config.
func testD01V09552CanUpdate(t *testing.T) {
	newSvc := func() *Service {
		return New(
			memTemplate{active: "kanju"},
			memSites{},
			memPlugins{rows: []PluginRow{{Slug: "kanjutheme", Name: "Kanju 主题配套路由"}}},
			memBinding{dirs: map[string]string{"kanjutheme": "kanju"}},
			memSchema{shows: map[string]SchemaShow{
				"kanjutheme": show(map[string]any{"a": 1}, map[string]any{"key": "a"}),
			}},
		)
	}

	cases := []struct {
		name string
		p    Permissions
		want bool
	}{
		{"nil_perms_false", nil, false},
		{"no_plugin_points_false", perms("plugin.read"), false},
		{"plugin_update_true", perms(PointUpdate), true},
		{"plugin_config_true", perms(PointConfig), true},
		{"both_true", perms(PointUpdate, PointConfig), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := newSvc().ForAdmin(context.Background(), tc.p)
			if err != nil {
				t.Fatalf("ForAdmin: %v", err)
			}
			if len(got.Companions) != 1 || got.Companions[0].CanUpdate != tc.want {
				t.Fatalf("can_update = %v, want %v (companions=%+v)",
					got.Companions[0].CanUpdate, tc.want, got.Companions)
			}
		})
	}
}

// TestThemesInUse covers the pure theme-set helper (v11
// ThemeCompanionIndex::themesInUse), including the PHP unit-test cases.
func TestThemesInUse(t *testing.T) {
	cases := []struct {
		name         string
		active       string
		mobileActive string
		siteDirs     []string
		want         []string
	}{
		{
			name:   "empty_active_falls_back_to_default",
			active: "", mobileActive: "",
			siteDirs: nil,
			want:     []string{"default"},
		},
		{
			name:   "site_kanju_adds_kanju_to_default",
			active: "default", mobileActive: "",
			siteDirs: []string{"", "kanju", "kanju"},
			want:     []string{"default", "kanju"},
		},
		{
			name:   "dedup_and_skip_empty",
			active: "kanju", mobileActive: "kanju",
			siteDirs: []string{"", "lulu", "lulu"},
			want:     []string{"kanju", "lulu"},
		},
		{
			name:   "trims_whitespace",
			active: " kanju ", mobileActive: "",
			siteDirs: []string{" lulu "},
			want:     []string{"kanju", "lulu"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ThemesInUse(tc.active, tc.mobileActive, tc.siteDirs)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ThemesInUse = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestForAdminNilDependency: a nil boundary must surface ErrNilDependency.
func TestForAdminNilDependency(t *testing.T) {
	_, err := New(nil, memSites{}, memPlugins{}, memBinding{}, memSchema{}).ForAdmin(context.Background(), nil)
	if !errors.Is(err, ErrNilDependency) {
		t.Fatalf("nil template source must return ErrNilDependency, got %v", err)
	}
}
