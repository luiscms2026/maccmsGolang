// Package migratestate implements the D16b 「Go 自有迁移状态」 slice: the
// server-side migration-state service behind the v11 issue #840 endpoints
// GET /admin/system/migrations (V04188) and POST /admin/system/migrations/run
// (V04221). It is the Go counterpart of
// app/common/service/system/MigrationStatusService.php.
//
// Responsibilities (and what it deliberately does NOT do):
//
//   - Pending / Applied lists: the difference between the integrator-injected
//     business migration list and versionledger's recorded
//     schema_migrations versions. The ordered []versionledger.Migration list is
//     supplied by the integrator (the same list wired into
//     initialize.businessMigrations() for versionledger.Up); this package does
//     not own the ordering, it only computes the difference.
//   - RunTrigger: enqueues one system.migrate run (a queued jobs_task row on the
//     registered system.migrate queue, role queue-db) with single-flight
//     semantics — a concurrent trigger while a run is queued/running observes
//     422 migration_already_running, an unknown stored status is rejected, and a
//     terminal (done/failed) run is reset in place for a fresh run.
//   - Read-only toward the migration ledger: this package never writes
//     schema_migrations; applying migrations is the queue worker's job
//     (versionledger.Service.Up), not this service's.
//
// Reuse: it depends on the read-only versionledger ledger (AppliedVersions) and
// on the jobs/task foundation's system.migrate queue (task.Service.Enqueue,
// which validates the queue name against task.Registry and uses the jobs_task
// unique Key as the concurrency guard). There is no Valkey state here: the run
// state is the jobs_task row itself (the DB-backed queue), and the single-flight
// verdict is the unique-key insert plus the queued/running status check.
package migratestate

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// AppliedVersionsReader is the read-only version-ledger boundary: it returns the
// recorded schema_migrations versions in ascending order. *versionledger.Service
// and *versionledger.GormStore both satisfy it.
type AppliedVersionsReader interface {
	AppliedVersions(ctx context.Context) ([]int, error)
}

// Runner is the run-trigger boundary: it atomically enqueues one system.migrate
// run when none is in flight and reports the current run state. The production
// adapter is TaskRunner (jobs/task system.migrate queue); tests use a fake.
type Runner interface {
	Trigger(ctx context.Context) (RunView, error)
	Run(ctx context.Context) (*RunView, error)
}

// RunView is the observable state of the singleton migrate run — the v11 `run`
// field of MigrationStatusService::status / ::enqueue.
type RunView struct {
	// Status is one of queued | running | done | failed.
	Status string
	// ID is the jobs_task row id of the run (0 for a synthetic view).
	ID uint64
	// StartedAt is set once the run is claimed by the worker (nil while queued).
	StartedAt *time.Time
	// FinishedAt is set when the run reaches a terminal state.
	FinishedAt *time.Time
	// Output is the run result (done) or the error message (failed).
	Output string
	// ErrorCode is the terminal failure code (failed only).
	ErrorCode string
}

// Service is the migration-state service: read-only pending/applied views over
// the version ledger plus a manual run trigger. It never writes the migration
// ledger itself.
type Service struct {
	ledger AppliedVersionsReader
	runner Runner
}

// New returns a Service backed by the ledger reader and the run runner.
func New(ledger AppliedVersionsReader, runner Runner) *Service {
	return &Service{ledger: ledger, runner: runner}
}

// Pending returns the migrations from the injected, integrator-owned ordered
// list whose version is not recorded in the ledger, preserving list order. An
// empty ledger (fresh database) yields every migration.
func (s *Service) Pending(ctx context.Context, migrations []versionledger.Migration) ([]versionledger.Migration, error) {
	_, pending, err := s.split(ctx, migrations)
	return pending, err
}

// Applied returns the migrations whose version is recorded in the ledger,
// preserving list order.
func (s *Service) Applied(ctx context.Context, migrations []versionledger.Migration) ([]versionledger.Migration, error) {
	applied, _, err := s.split(ctx, migrations)
	return applied, err
}

// RunTrigger enqueues one system.migrate run and returns its run view. It
// returns ErrMigrationAlreadyRunning (422 migration_already_running) when a run
// is already queued/running, and ErrUnknownRunState when the stored state is
// not recognized.
func (s *Service) RunTrigger(ctx context.Context) (RunView, error) {
	return s.runner.Trigger(ctx)
}

// Run returns the current run view, or nil when no run exists.
func (s *Service) Run(ctx context.Context) (*RunView, error) {
	return s.runner.Run(ctx)
}

// split partitions migrations into applied and pending by the recorded ledger
// versions. It is read-only toward the ledger and preserves the injected list
// order in both results.
func (s *Service) split(ctx context.Context, migrations []versionledger.Migration) (applied, pending []versionledger.Migration, err error) {
	versions, err := s.ledger.AppliedVersions(ctx)
	if err != nil {
		return nil, nil, err
	}
	set := make(map[int]bool, len(versions))
	for _, v := range versions {
		set[v] = true
	}
	applied = make([]versionledger.Migration, 0, len(migrations))
	pending = make([]versionledger.Migration, 0, len(migrations))
	for _, m := range migrations {
		if set[m.Version] {
			applied = append(applied, m)
		} else {
			pending = append(pending, m)
		}
	}
	return applied, pending, nil
}
