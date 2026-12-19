// Package pluginmigrate implements the D07 `plugin:migrate` command body (v11
// `php think plugin:migrate [slug] [--check]`, app/common/command/PluginMigrate.php
// + app/common/service/plugin/BuiltinPluginMigrateService.php): give already
// installed (`plugin` table `source='builtin'` and `status>=1`) built-in plugins
// the migrations their updated code newly ships. Migrations normally run only at
// install time (`PluginManager::install`); a site that upgrades code in place
// has no other entry point, so this command back-fills them at deploy time
// (issue #1491).
//
// Core facts reproduced from v11:
//
//   - Scope is the built-in plugin ledger only: rows with source='builtin' and
//     status>=1 (installed, including not-yet-enabled). Uninstalled plugins are
//     never touched — matching "migrations run at install time". Market plugins
//     follow their own version path and are out of scope.
//   - A slug that is installed but no longer registered in code (the plugin was
//     removed) is reported as skipped, never as a failure, and never migrated.
//   - When a slug argument is given it must be both registered AND installed,
//     otherwise the command fails (exit 1) with a distinct error — it never
//     silently runs against the wrong plugin.
//   - Per-plugin fault isolation: one plugin's failed migration does not abort
//     the remaining plugins; each failure is recorded in that plugin's result
//     and the overall run still exits non-zero (fail-closed, never a false
//     success).
//   - `check` mode only lists the still-pending migrations (read-only) and does
//     not apply anything; any pending migration makes the run exit 1 (the
//     release-script health check).
//
// The package is a self-contained command-body slice: the "installed builtin
// slugs" lookup and the migration running are expressed through the Store and
// Migrator interfaces. The real GORM adapters (gorm.go) wrap the already-verified
// cmsplugin/store slice — store.NewGormStore for the `plugin` ledger table and
// store.NewMigrator for the real migration runner — so the command applies the
// genuine migrations rather than a fake. MemoryStore/MemoryMigrator back the
// service tests with synthetic values only; no database, cache, network or real
// data is involved in the pure tests.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the CLI option
// parsing (`slug` argument, `--check` flag), the exit-code→process-status
// mapping, and the command/schedule registration — Service.Run already renders
// the v11 output and computes the exit code, so the wiring layer only has to
// surface them.
package pluginmigrate

import (
	"errors"
	"sort"
	"strconv"
	"strings"
)

// State is the per-plugin outcome, matching v11 BuiltinPluginMigrateService's
// `state` field.
type State string

const (
	// StateDone is a plugin that was processed: in migrate mode its Versions are
	// the versions applied this run; in check mode its Versions are the pending
	// versions.
	StateDone State = "done"
	// StateSkipped is a plugin row that is installed but no longer registered in
	// code (v11 "代码里没有注册这个插件，跳过"). It is never migrated and never
	// counts as a failure.
	StateSkipped State = "skipped"
	// StateFailed is a plugin whose migration (or pending-version read) errored.
	// The message carries the underlying error; the run exits non-zero.
	StateFailed State = "failed"
)

// Result is one plugin's migration outcome.
type Result struct {
	Slug     string
	State    State
	Versions []int64
	Message  string
}

// Sentinel errors for the slug-argument validation (v11 InvalidArgumentException
// from BuiltinPluginMigrateService::targets). The command layer maps any error
// returned by Migrate/Check/Run to exit code 1.
var (
	// ErrSlugNotRegistered is returned when the requested slug is not in the
	// built-in registry.
	ErrSlugNotRegistered = errors.New("plugin-migrate: 未注册的内置插件")
	// ErrSlugNotInstalled is returned when the requested slug is registered but
	// not installed (no builtin row with status>=1); its migrations would run at
	// install time instead.
	ErrSlugNotInstalled = errors.New("plugin-migrate: 插件未安装，迁移会在安装时执行")
	// errMissingDependency is the fail-closed error for a nil Store/Migrator/
	// Registry. It is package-private: callers surface it via the returned error.
	errMissingDependency = errors.New("plugin-migrate: missing dependency (not wired)")
)

// joinVersions renders a version list as "v1, v2, ..." for the command output.
func joinVersions(vs []int64) string {
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, strconv.FormatInt(v, 10))
	}
	return strings.Join(parts, ", ")
}

// sortedInt64 returns a sorted copy of a version set (ascending).
func sortedInt64(set map[int64]bool) []int64 {
	out := make([]int64, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
