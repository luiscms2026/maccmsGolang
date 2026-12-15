package versionledger

import "context"

// Store is the persistence boundary: the schema_migrations ledger plus a
// stable schema fingerprint. A GORM adapter implements it in the integration
// layer. Apply / Rollback are atomic where the dialect allows (SQLite DDL is
// transactional; MySQL DDL is not — see GormStore for the crash-consistency
// strategy).
type Store interface {
	// EnsureSchema creates the schema_migrations tracking table if missing.
	EnsureSchema(ctx context.Context) error

	// AppliedVersions returns the recorded versions in ascending order.
	AppliedVersions(ctx context.Context) ([]int, error)

	// Apply runs one migration's Up statements and records its version.
	Apply(ctx context.Context, m Migration) error

	// Rollback removes one migration's version record and runs its Down
	// statements.
	Rollback(ctx context.Context, m Migration) error

	// Fingerprint returns a stable textual snapshot of tables, columns and
	// indexes, used to prove a replay does not drift the schema.
	Fingerprint(ctx context.Context) (string, error)
}
