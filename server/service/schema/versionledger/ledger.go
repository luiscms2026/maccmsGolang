// Package versionledger implements the F00 「版本账本」 (schema version ledger)
// slice: the server-side business-table version ledger over the schema_migrations
// table — version unique / ordered / reentrant — plus a stable schema
// fingerprint, wired to GVA's *gorm.DB.
//
// It is the server-side counterpart of the independent docker/e2e harness's
// applyMigrations + schemaFingerprint (docker/e2e/main.go:216-226,347-350).
// Unlike that self-contained harness — which speaks raw database/sql and
// hardcodes its own migration list — this package is a reusable ledger service
// over GVA GORM. It does NOT own the ordered migration list: the integrator
// supplies the []Migration slice (serial wiring of DDL ordering); this package
// only applies it in ascending version order, records each version in
// schema_migrations, and rejects duplicate or out-of-order versions.
//
// Guarantees (plans/20261215-go-rewrite.md M0 核验单):
//   - empty DB: Up applies every version; a second Up applies nothing and the
//     schema fingerprint is unchanged (reentrant, idempotent);
//   - an application restart (a fresh Service over the same database) applies
//     nothing and does not alter business tables;
//   - isolated rollback (RollbackLast) removes the head version's objects and
//     its version record, and a subsequent Up replays them to the identical
//     fingerprint;
//   - duplicate versions within one list, and a pending version that sorts
//     below the already-applied head, are rejected before any write.
package versionledger

import (
	"errors"
	"fmt"
)

// Migration is one versioned, reentrant DDL step. Up statements must be
// reentrant (IF NOT EXISTS etc.) because MySQL DDL is not transactional; Down
// statements undo Up (e.g. DROP TABLE IF EXISTS) and are optional — a
// migration without Down is not reversible and RollbackLast returns
// ErrNotReversible.
type Migration struct {
	Version int
	Name    string
	Up      []string
	Down    []string
}

// Error is a structured ledger failure carrying a machine code.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of err, or "" when err is not a versionledger
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures. Codes are this package's own machine strings (there is no
// v11 migration_ledger endpoint to mirror; the docker/e2e harness returns plain
// errors).
var (
	// ErrInvalidVersion: a migration version is not a positive integer.
	ErrInvalidVersion = &Error{Code: "migration_invalid_version"}
	// ErrDuplicateVersion: the same version appears twice in one list.
	ErrDuplicateVersion = &Error{Code: "migration_duplicate_version"}
	// ErrOutOfOrder: the list is not strictly ascending, or a pending version
	// sorts below an already-applied head (a backward gap-fill).
	ErrOutOfOrder = &Error{Code: "migration_out_of_order"}
	// ErrNotApplied: RollbackLast on an empty ledger (nothing to roll back).
	ErrNotApplied = &Error{Code: "migration_not_applied"}
	// ErrNotReversible: RollbackLast on a migration with no Down statements.
	ErrNotReversible = &Error{Code: "migration_not_reversible"}
	// ErrUnknownVersion: the ledger head is not present in the supplied list
	// (it was applied by a different migration set).
	ErrUnknownVersion = &Error{Code: "migration_unknown_version"}
)

// Validate checks the migration list is well-formed and strictly ascending:
// positive, unique versions in increasing order. It is a pure function and
// touches no storage. It is the source of the "duplicate / out-of-order are
// rejected" guarantee at the list level.
func Validate(migrations []Migration) error {
	seen := make(map[int]bool, len(migrations))
	prev := 0
	for _, m := range migrations {
		if m.Version <= 0 {
			return fmt.Errorf("%w: version %d", ErrInvalidVersion, m.Version)
		}
		if seen[m.Version] {
			return fmt.Errorf("%w: version %d", ErrDuplicateVersion, m.Version)
		}
		if m.Version <= prev {
			return fmt.Errorf("%w: version %d after %d", ErrOutOfOrder, m.Version, prev)
		}
		seen[m.Version] = true
		prev = m.Version
	}
	return nil
}
