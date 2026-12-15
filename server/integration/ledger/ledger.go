// Package ledger is the F00 「迁移账本」 integration slice: it wires the
// server-side schema version ledger (service/schema/versionledger, delivered by
// T55 / R07) onto a real MySQL 8.4 instance and proves the M0 acceptance
// behaviours from plans/20261215-go-rewrite.md:
//
//   - 双节点串行迁移 (dual-node serial migration): two application nodes share
//     one MySQL database. Node A applies the ordered migration list; node B — a
//     fresh Service over the same database, mirroring an application restart or
//     a second replica — applies nothing further and observes the identical
//     schema fingerprint. The schema_migrations ledger (version unique /
//     ordered / reentrant) is the single source of truth both nodes read.
//
//   - 校验漂移拒绝 (drift-check rejection): a schema that has drifted away from
//     the ledger's recorded state is refused, never silently accepted. Three
//     drift classes are pinned: a backward gap-fill (migration_out_of_order), a
//     ledger head unknown to the node's migration list
//     (migration_unknown_version), and an out-of-band schema alteration
//     detected by fingerprint comparison (schema_drift).
//
// It owns only this orchestration. The migration semantics — ordering,
// idempotence, rollback, fingerprint computation — stay in
// service/schema/versionledger; this package is a thin, reusable wiring layer
// (Node + CheckDrift) plus the MySQL connection scaffolding its tests use. No
// HTTP routes, permissions or error mapping are mounted here; the ordered DDL
// list is supplied by the caller (the integrator performs the serial DDL
// wiring), exactly as T55 left it.
//
// Out of scope / 待联调 (pending wiring): the ordered business DDL list itself
// (integrator-owned), and any production MySQL connection pool / DSN injection
// (GVA initialize) — this slice receives an already-open *gorm.DB.
package ledger

import (
	"context"
	"errors"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"gorm.io/gorm"
)

// ErrSchemaDrift is returned by Node.CheckDrift when the current schema
// fingerprint differs from the baseline the ledger recorded (e.g. a business
// table was altered out-of-band, or a node started from a drifted database).
// Callers use errors.Is to detect it. It is a distinct failure from the
// versionledger ordering errors: it signals that the physical schema, not the
// version list, has diverged.
var ErrSchemaDrift = errors.New("schema drift")

// Node is one application node's view of the shared MySQL migration ledger. It
// wraps a versionledger.Service over a *gorm.DB so an integrator can drive
// migration, fingerprint and drift checks through one surface. Two Nodes over
// two connections to the same database model a dual-node deployment.
type Node struct {
	db  *gorm.DB
	svc *versionledger.Service
}

// NewNode returns a Node backed by db, wiring db through the real
// versionledger.GormStore (the production MySQL/SQLite adapter from T55).
func NewNode(db *gorm.DB) *Node {
	return &Node{db: db, svc: versionledger.New(versionledger.NewGormStore(db))}
}

// DB returns the underlying *gorm.DB (exposed for assertions that need direct
// table inspection, e.g. verifying a drifted DDL was not applied).
func (n *Node) DB() *gorm.DB { return n.db }

// Migrate applies the ordered migration list via the version ledger and
// returns the number of versions applied in this call plus the resulting schema
// fingerprint. On a second node / restart the count is 0 and the fingerprint
// equals the first node's, proving idempotence and no drift.
func (n *Node) Migrate(ctx context.Context, migrations []versionledger.Migration) (applied int, fingerprint string, err error) {
	applied, err = n.svc.Up(ctx, migrations)
	if err != nil {
		return 0, "", err
	}
	fp, err := n.svc.Fingerprint(ctx)
	if err != nil {
		return applied, "", err
	}
	return applied, fp, nil
}

// Fingerprint returns the current schema fingerprint via the ledger's store.
func (n *Node) Fingerprint(ctx context.Context) (string, error) {
	return n.svc.Fingerprint(ctx)
}

// AppliedVersions returns the recorded ledger versions in ascending order.
func (n *Node) AppliedVersions(ctx context.Context) ([]int, error) {
	return n.svc.AppliedVersions(ctx)
}

// RollbackLast rolls back the most recently applied version (ledger record +
// Down statements) and returns it.
func (n *Node) RollbackLast(ctx context.Context, migrations []versionledger.Migration) (versionledger.Migration, error) {
	return n.svc.RollbackLast(ctx, migrations)
}

// CheckDrift rejects a node whose schema fingerprint differs from baseline. An
// empty baseline is treated as "no baseline recorded" (no-op), matching the
// first-node case where there is nothing to compare against. A mismatch returns
// an error wrapping ErrSchemaDrift so callers can distinguish it from
// versionledger ordering errors.
func (n *Node) CheckDrift(ctx context.Context, baseline string) error {
	if baseline == "" {
		return nil
	}
	current, err := n.Fingerprint(ctx)
	if err != nil {
		return err
	}
	if current != baseline {
		return fmt.Errorf("%w: fingerprint differs from baseline", ErrSchemaDrift)
	}
	return nil
}
