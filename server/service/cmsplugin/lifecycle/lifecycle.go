// Package lifecycle implements the D07 built-in plugin lifecycle state
// machine: the three-state model (`plugin.status` 0 未安装 → 1 已安装 →
// 2 已启用) and the four legal actions install/uninstall/enable/disable,
// plus the default-uninstall-keeps-data rule. It mirrors v11
// PluginManager (app/common/plugin/PluginManager.php:76-210) and the seven
// built-in business plugins registered in PluginRegistry
// (app/common/plugin/PluginRegistry.php).
//
// The package is a self-contained slice: persistence is expressed through the
// Store interface, and the three upstream capabilities it orchestrates —
// hook whitelist validation, plugin migrations, route validation and the
// config-scope delete — are injected through small interfaces so the later
// packages (D07 hooks, D07 routes, the migration runner and the config
// service) can plug in without this package changing. Tests run against the
// in-memory store with synthetic plugins only; no database, network or real
// data is involved.
//
// Semantics mirrored from v11:
//
//   - install: unknown slug → not_found; an unknown declared hook → 422
//     plugin_unknown_hook and NO row written (validation precedes any
//     migration or write); already installed (status>=1) →
//     plugin_already_installed; otherwise run migrate-up then persist
//     status=1 (new rows also stamp installed_at).
//   - uninstall: not installed (no row or status=0) → plugin_not_installed;
//     default keeps data (status→0 only, no migrate-down, no config delete);
//     only an explicit dropData rolls the migrations back and deletes the
//     plugin.<slug> config scope.
//   - enable: not installed → plugin_not_installed; routes validated first
//     (failure leaves the status unchanged); then status=2.
//   - disable: status!=2 → plugin_not_enabled; then status=1.
package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Status is the runtime lifecycle state persisted in `plugin.status`.
type Status int8

// The three states of plugin.status.
const (
	StatusNotInstalled Status = 0 // 未安装
	StatusInstalled    Status = 1 // 已安装
	StatusEnabled      Status = 2 // 已启用
)

// Valid reports whether the status is one of the three defined states.
func (s Status) Valid() bool { return s >= StatusNotInstalled && s <= StatusEnabled }

// String returns a stable name for the status, used only in error output.
func (s Status) String() string {
	switch s {
	case StatusNotInstalled:
		return "not_installed"
	case StatusInstalled:
		return "installed"
	case StatusEnabled:
		return "enabled"
	default:
		return "invalid"
	}
}

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 (not_found → 404, the rest →
// 422).
const (
	CodeNotFound         = "not_found"
	CodeUnknownHook      = "plugin_unknown_hook"
	CodeAlreadyInstalled = "plugin_already_installed"
	CodeNotInstalled     = "plugin_not_installed"
	CodeNotEnabled       = "plugin_not_enabled"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrUnknownPlugin    = errors.New("lifecycle: not_found")
	ErrUnknownHook      = errors.New("lifecycle: plugin_unknown_hook")
	ErrAlreadyInstalled = errors.New("lifecycle: plugin_already_installed")
	ErrNotInstalled     = errors.New("lifecycle: plugin_not_installed")
	ErrNotEnabled       = errors.New("lifecycle: plugin_not_enabled")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnknownPlugin):
		return CodeNotFound
	case errors.Is(err, ErrUnknownHook):
		return CodeUnknownHook
	case errors.Is(err, ErrAlreadyInstalled):
		return CodeAlreadyInstalled
	case errors.Is(err, ErrNotInstalled):
		return CodeNotInstalled
	case errors.Is(err, ErrNotEnabled):
		return CodeNotEnabled
	default:
		return ""
	}
}

// Plugin is the static metadata of a built-in plugin. It is a compile-time
// fact (mirroring PluginRegistry::PLUGINS), not a runtime row: the same value
// describes a plugin whether or not it has ever been installed.
type Plugin struct {
	Slug           string
	Name           string
	Version        string
	Author         string
	Hooks          []string
	MigrationsPath string
	// Lifecycle is the optional lifecycle callback set (afterEnable /
	// beforeUninstall, v11 PluginLifecycleInterface). It is nil for plugins
	// without such callbacks.
	Lifecycle Lifecycle
}

// Lifecycle is the optional plugin lifecycle callback set. afterEnable runs
// after the status is persisted as enabled; beforeUninstall runs before any
// drop-data work, so a returned error aborts the uninstall and leaves the
// status unchanged (v11 PluginLifecycleInterface).
type Lifecycle interface {
	AfterEnable(ctx context.Context) error
	BeforeUninstall(ctx context.Context, dropData bool) error
}

// HookValidator validates a plugin's declared hook names against the whitelist
// (v11 PluginRegistry::assertKnownHooks). A non-nil error means at least one
// hook is unknown. The real whitelist is owned by the D07 hooks package; this
// package only orchestrates the call and turns any failure into
// ErrUnknownHook without writing anything.
type HookValidator interface {
	Validate(hooks []string) error
}

// Migrator runs a plugin's migrations up (install) and down (drop_data
// uninstall), v11 PluginMigrationRunner. The runner resolves the migrations
// directory from Plugin.MigrationsPath.
type Migrator interface {
	MigrateUp(ctx context.Context, p *Plugin) error
	MigrateDown(ctx context.Context, p *Plugin) error
}

// RouteValidator validates a plugin's declared frontend routes for shape and
// conflicts before it is enabled (v11 PluginRouteService::validate). A non-nil
// error leaves the status unchanged. The real implementation (D07 routes) owns
// the route declarations and the plugin_route_invalid / plugin_route_conflict
// codes.
type RouteValidator interface {
	Validate(ctx context.Context, slug string, p *Plugin) error
}

// ConfigDeleter deletes a config scope by name (v11 ConfigService::deleteScope).
// A drop_data uninstall deletes the scope "plugin.<slug>" (issue #1097).
type ConfigDeleter interface {
	DeleteScope(ctx context.Context, scope string) error
}

// Meta is the observable view of a plugin: its static metadata plus the runtime
// lifecycle state (v11 PluginManager::describe).
type Meta struct {
	Slug        string
	Name        string
	Version     string
	Author      string
	Hooks       []string
	Status      Status
	InstalledAt *time.Time
	UpdatedAt   *time.Time
}

// Manager orchestrates the plugin lifecycle state machine.
type Manager struct {
	registry *Registry
	store    Store
	hooks    HookValidator
	migrator Migrator
	routes   RouteValidator
	configs  ConfigDeleter
	now      func() time.Time
}

// Option configures a Manager.
type Option func(*Manager)

// WithHookValidator injects the hook whitelist validator (default: accepts all
// hooks until the D07 hooks package is wired).
func WithHookValidator(v HookValidator) Option {
	return func(m *Manager) { m.hooks = v }
}

// WithMigrator injects the plugin migration runner (default: no-op).
func WithMigrator(r Migrator) Option {
	return func(m *Manager) { m.migrator = r }
}

// WithRouteValidator injects the route shape/conflict validator (default: no-op).
func WithRouteValidator(v RouteValidator) Option {
	return func(m *Manager) { m.routes = v }
}

// WithConfigDeleter injects the config scope deleter (default: no-op).
func WithConfigDeleter(c ConfigDeleter) Option {
	return func(m *Manager) { m.configs = c }
}

// WithNow injects the clock used for installed_at/updated_at (default: time.Now).
func WithNow(fn func() time.Time) Option {
	return func(m *Manager) { m.now = fn }
}

// New returns a Manager backed by the given registry and store. The optional
// upstream capabilities default to no-ops; production wiring must inject the
// real hook whitelist, migration runner, route validator and config deleter
// (marked 待联调 until those packages land).
func New(registry *Registry, store Store, opts ...Option) *Manager {
	m := &Manager{
		registry: registry,
		store:    store,
		hooks:    nopHookValidator{},
		migrator: nopMigrator{},
		routes:   nopRouteValidator{},
		configs:  nopConfigDeleter{},
		now:      time.Now,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// Install runs the install transition (0→1). It validates the declared hooks
// before touching migrations or the store; an unknown hook fails with
// ErrUnknownHook and writes nothing. It rejects a slug that is already
// installed (status>=1) with ErrAlreadyInstalled.
func (m *Manager) Install(ctx context.Context, slug string) (*Meta, error) {
	p, ok := m.registry.Get(slug)
	if !ok {
		return nil, ErrUnknownPlugin
	}

	if err := m.hooks.Validate(p.Hooks); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnknownHook, err)
	}

	row, err := m.store.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if row != nil && row.Status >= StatusInstalled {
		return nil, ErrAlreadyInstalled
	}

	if err := m.migrator.MigrateUp(ctx, p); err != nil {
		return nil, err
	}

	now := m.now()
	saved, err := m.store.Save(ctx, &Row{
		Slug:        slug,
		Name:        p.Name,
		Version:     p.Version,
		Author:      p.Author,
		Status:      StatusInstalled,
		HooksJSON:   encodeHooks(p.Hooks),
		InstalledAt: installedAt(row, now),
		UpdatedAt:   &now,
	})
	if err != nil {
		return nil, err
	}

	return m.describe(p, saved), nil
}

// Uninstall runs the uninstall transition (>=1→0). By default it only moves the
// status back to 0 and keeps the data tables and the plugin.<slug> config; only
// an explicit dropData rolls migrations back and deletes the config scope
// (v11 "卸载默认保留数据"). It rejects a slug that is not installed (no row or
// status=0) with ErrNotInstalled.
func (m *Manager) Uninstall(ctx context.Context, slug string, dropData bool) (*Meta, error) {
	p, ok := m.registry.Get(slug)
	if !ok {
		return nil, ErrUnknownPlugin
	}

	row, err := m.store.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if row == nil || row.Status == StatusNotInstalled {
		return nil, ErrNotInstalled
	}

	if p.Lifecycle != nil {
		if err := p.Lifecycle.BeforeUninstall(ctx, dropData); err != nil {
			return nil, err
		}
	}

	if dropData {
		if err := m.migrator.MigrateDown(ctx, p); err != nil {
			return nil, err
		}
		if err := m.configs.DeleteScope(ctx, "plugin."+slug); err != nil {
			return nil, err
		}
	}

	now := m.now()
	saved, err := m.store.Save(ctx, &Row{
		Slug:        slug,
		Name:        p.Name,
		Version:     p.Version,
		Author:      p.Author,
		Status:      StatusNotInstalled,
		HooksJSON:   row.HooksJSON,
		InstalledAt: row.InstalledAt,
		UpdatedAt:   &now,
	})
	if err != nil {
		return nil, err
	}

	return m.describe(p, saved), nil
}

// Enable runs the enable transition (1→2). It rejects a slug that is not
// installed with ErrNotInstalled and validates routes before the status change,
// so a route failure leaves the status unchanged.
func (m *Manager) Enable(ctx context.Context, slug string) (*Meta, error) {
	p, ok := m.registry.Get(slug)
	if !ok {
		return nil, ErrUnknownPlugin
	}

	row, err := m.store.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if row == nil || row.Status == StatusNotInstalled {
		return nil, ErrNotInstalled
	}

	if err := m.routes.Validate(ctx, slug, p); err != nil {
		return nil, err
	}

	now := m.now()
	saved, err := m.store.Save(ctx, &Row{
		Slug:        slug,
		Name:        p.Name,
		Version:     p.Version,
		Author:      p.Author,
		Status:      StatusEnabled,
		HooksJSON:   encodeHooks(p.Hooks),
		InstalledAt: row.InstalledAt,
		UpdatedAt:   &now,
	})
	if err != nil {
		return nil, err
	}

	if p.Lifecycle != nil {
		if err := p.Lifecycle.AfterEnable(ctx); err != nil {
			return nil, err
		}
	}

	return m.describe(p, saved), nil
}

// Disable runs the disable transition (2→1). It rejects a slug whose status is
// not 2 with ErrNotEnabled.
func (m *Manager) Disable(ctx context.Context, slug string) (*Meta, error) {
	p, ok := m.registry.Get(slug)
	if !ok {
		return nil, ErrUnknownPlugin
	}

	row, err := m.store.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if row == nil || row.Status != StatusEnabled {
		return nil, ErrNotEnabled
	}

	now := m.now()
	saved, err := m.store.Save(ctx, &Row{
		Slug:        slug,
		Name:        p.Name,
		Version:     p.Version,
		Author:      p.Author,
		Status:      StatusInstalled,
		HooksJSON:   row.HooksJSON,
		InstalledAt: row.InstalledAt,
		UpdatedAt:   &now,
	})
	if err != nil {
		return nil, err
	}

	return m.describe(p, saved), nil
}

// IsInstalled reports whether the slug has a row with status>=1 (v11
// PluginManager::isInstalled, issue #1096). It is false for an unknown slug.
func (m *Manager) IsInstalled(ctx context.Context, slug string) (bool, error) {
	if !m.registry.Has(slug) {
		return false, nil
	}
	row, err := m.store.FindBySlug(ctx, slug)
	if err != nil {
		return false, err
	}
	return row != nil && row.Status >= StatusInstalled, nil
}

// Get returns the observable view of a plugin: static metadata plus its current
// runtime status (0 when it has never been installed). It returns
// ErrUnknownPlugin for an unknown slug.
func (m *Manager) Get(ctx context.Context, slug string) (*Meta, error) {
	p, ok := m.registry.Get(slug)
	if !ok {
		return nil, ErrUnknownPlugin
	}
	row, err := m.store.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	return m.describe(p, row), nil
}

func (m *Manager) describe(p *Plugin, row *Row) *Meta {
	meta := &Meta{
		Slug:    p.Slug,
		Name:    p.Name,
		Version: p.Version,
		Author:  p.Author,
		Hooks:   append([]string(nil), p.Hooks...),
		Status:  StatusNotInstalled,
	}
	if row != nil {
		meta.Status = row.Status
		meta.InstalledAt = cloneTime(row.InstalledAt)
		meta.UpdatedAt = cloneTime(row.UpdatedAt)
	}
	return meta
}

// installedAt preserves the original install time on reinstall (v11 install
// only stamps installed_at when inserting a brand-new row).
func installedAt(existing *Row, now time.Time) *time.Time {
	if existing != nil && existing.InstalledAt != nil {
		return existing.InstalledAt
	}
	return &now
}

// encodeHooks mirrors v11 PluginManager::encodeHooks (json_encode with
// JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES). An empty slice encodes as
// "[]" (never "null").
func encodeHooks(hooks []string) string {
	if hooks == nil {
		hooks = []string{}
	}
	b, err := json.Marshal(hooks)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// No-op defaults used until the real upstream packages are wired (待联调).

type nopHookValidator struct{}

func (nopHookValidator) Validate([]string) error { return nil }

type nopMigrator struct{}

func (nopMigrator) MigrateUp(context.Context, *Plugin) error   { return nil }
func (nopMigrator) MigrateDown(context.Context, *Plugin) error { return nil }

type nopRouteValidator struct{}

func (nopRouteValidator) Validate(context.Context, string, *Plugin) error { return nil }

type nopConfigDeleter struct{}

func (nopConfigDeleter) DeleteScope(context.Context, string) error { return nil }
