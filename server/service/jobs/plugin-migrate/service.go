package pluginmigrate

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Registry is the compile-time built-in plugin registry boundary. The real
// adapter is lifecycle.Builtin() (*lifecycle.Registry, which has Has); tests
// use a small synthetic registry. Only Has is needed because the migration
// running is delegated to the Migrator (which resolves the plugin itself).
type Registry interface {
	Has(slug string) bool
}

// Store is the persistence boundary for the installed-builtin-plugin lookup. It
// reads the `plugin` lifecycle ledger only (never writes it): the command
// migrates plugins that are installed but does not change their status.
type Store interface {
	// InstalledBuiltinSlugs returns the slugs of built-in plugins with
	// status>=1, sorted ascending by slug (v11 `order('slug', 'asc')`).
	InstalledBuiltinSlugs(ctx context.Context) ([]string, error)

	// IsInstalled reports whether slug has a builtin row with status>=1.
	IsInstalled(ctx context.Context, slug string) (bool, error)
}

// Migrator is the plugin migration runner boundary. It owns the migration list
// and the ledger; the service only orchestrates "which installed plugin to run".
type Migrator interface {
	// MigrateUp applies the pending migrations for slug and returns the version
	// numbers applied by this call (ascending). Idempotent: already-applied
	// versions are skipped and return an empty list on a re-run.
	MigrateUp(ctx context.Context, slug string) ([]int64, error)

	// PendingVersions returns the still-pending migration version numbers for
	// slug (ascending), read-only. It never applies anything.
	PendingVersions(ctx context.Context, slug string) ([]int64, error)
}

// Service is the D07 plugin:migrate command body (v11 BuiltinPluginMigrateService).
type Service struct {
	registry Registry
	store    Store
	migrator Migrator
}

// New returns a Service backed by registry, store and migrator. All three are
// required: a nil dependency makes Migrate/Check fail closed (errMissingDependency)
// instead of panicking or reporting a false success.
func New(registry Registry, store Store, migrator Migrator) *Service {
	return &Service{registry: registry, store: store, migrator: migrator}
}

func (s *Service) validateDeps() error {
	if s.registry == nil || s.store == nil || s.migrator == nil {
		return errMissingDependency
	}
	return nil
}

// target is the resolved work item: slug plus whether it is skipped (installed
// but unregistered).
type target struct {
	slug    string
	skipped bool
}

// targets resolves the plugins to process. A non-empty slug must be registered
// and installed (else the matching sentinel error); an empty slug means every
// installed built-in plugin, with unregistered slugs marked skipped.
func (s *Service) targets(ctx context.Context, slug string) ([]target, error) {
	if slug != "" {
		if !s.registry.Has(slug) {
			return nil, fmt.Errorf("%w：%s", ErrSlugNotRegistered, slug)
		}
		installed, err := s.store.IsInstalled(ctx, slug)
		if err != nil {
			return nil, err
		}
		if !installed {
			return nil, fmt.Errorf("%w：%s", ErrSlugNotInstalled, slug)
		}
		return []target{{slug: slug}}, nil
	}

	slugs, err := s.store.InstalledBuiltinSlugs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]target, 0, len(slugs))
	for _, sl := range slugs {
		if s.registry.Has(sl) {
			out = append(out, target{slug: sl})
		} else {
			out = append(out, target{slug: sl, skipped: true})
		}
	}
	return out, nil
}

// Migrate runs the pending migrations for the requested plugin(s) (v11
// BuiltinPluginMigrateService::migrate). slug == "" means every installed
// built-in plugin. Per-plugin fault isolation: one plugin's failure is recorded
// as StateFailed and the remaining plugins still run; only the slug-argument
// validation and a missing dependency are returned as an error.
func (s *Service) Migrate(ctx context.Context, slug string) ([]Result, error) {
	if err := s.validateDeps(); err != nil {
		return nil, err
	}
	targets, err := s.targets(ctx, slug)
	if err != nil {
		return nil, err
	}

	out := make([]Result, 0, len(targets))
	for _, t := range targets {
		if t.skipped {
			out = append(out, Result{Slug: t.slug, State: StateSkipped, Message: "代码里没有注册这个插件，跳过"})
			continue
		}
		versions, err := s.migrator.MigrateUp(ctx, t.slug)
		if err != nil {
			out = append(out, Result{Slug: t.slug, State: StateFailed, Message: err.Error()})
			continue
		}
		out = append(out, Result{Slug: t.slug, State: StateDone, Versions: versions})
	}
	return out, nil
}

// Check lists the pending migrations for the requested plugin(s) without
// applying them (v11 BuiltinPluginMigrateService::check). slug == "" means every
// installed built-in plugin. A pending-version read failure is recorded as
// StateFailed; only the slug-argument validation and a missing dependency are
// returned as an error.
func (s *Service) Check(ctx context.Context, slug string) ([]Result, error) {
	if err := s.validateDeps(); err != nil {
		return nil, err
	}
	targets, err := s.targets(ctx, slug)
	if err != nil {
		return nil, err
	}

	out := make([]Result, 0, len(targets))
	for _, t := range targets {
		if t.skipped {
			out = append(out, Result{Slug: t.slug, State: StateSkipped, Message: "代码里没有注册这个插件，跳过"})
			continue
		}
		versions, err := s.migrator.PendingVersions(ctx, t.slug)
		if err != nil {
			out = append(out, Result{Slug: t.slug, State: StateFailed, Message: err.Error()})
			continue
		}
		out = append(out, Result{Slug: t.slug, State: StateDone, Versions: versions})
	}
	return out, nil
}

// Run is the command-level entry: it executes migrate (check=false) or check
// (check=true) and returns the v11 process exit code plus the rendered output.
//
// Exit-code mapping (v11 PluginMigrate::execute):
//   - slug-argument validation error (unregistered / not installed) or a missing
//     dependency → 1;
//   - no installed built-in plugins → 0 ("没有已安装的内置插件");
//   - any plugin with StateFailed → 1 (fail-closed, never a false success);
//   - check mode with any pending migration → 1 (health check fails);
//   - otherwise → 0.
func (s *Service) Run(ctx context.Context, slug string, check bool) (exitCode int, output string) {
	var (
		results []Result
		err     error
	)
	if check {
		results, err = s.Check(ctx, slug)
	} else {
		results, err = s.Migrate(ctx, slug)
	}
	if err != nil {
		return 1, "<error>" + err.Error() + "</error>"
	}
	if len(results) == 0 {
		return 0, "没有已安装的内置插件"
	}

	exit := 0
	var b strings.Builder
	for _, r := range results {
		switch r.State {
		case StateSkipped:
			fmt.Fprintf(&b, "%s：%s\n", r.Slug, r.Message)
		case StateFailed:
			fmt.Fprintf(&b, "%s：迁移失败：%s\n", r.Slug, r.Message)
			exit = 1
		default: // StateDone
			if len(r.Versions) == 0 {
				fmt.Fprintf(&b, "%s：无待执行迁移\n", r.Slug)
			} else if check {
				fmt.Fprintf(&b, "%s：待执行 %d 条：%s\n", r.Slug, len(r.Versions), joinVersions(r.Versions))
				exit = 1
			} else {
				fmt.Fprintf(&b, "%s：已执行 %d 条：%s\n", r.Slug, len(r.Versions), joinVersions(r.Versions))
			}
		}
	}
	return exit, b.String()
}

// IsSlugNotRegistered reports whether err is (or wraps) ErrSlugNotRegistered.
func IsSlugNotRegistered(err error) bool { return errors.Is(err, ErrSlugNotRegistered) }

// IsSlugNotInstalled reports whether err is (or wraps) ErrSlugNotInstalled.
func IsSlugNotInstalled(err error) bool { return errors.Is(err, ErrSlugNotInstalled) }
