package versionledger

import (
	"context"
	"fmt"
)

// Service is the version-ledger write slice: apply migrations in ascending
// version order, roll back the head, and compute the schema fingerprint. It
// owns the validation and ordering rules; Store owns persistence.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Up validates the ordered migration list and applies every version not yet
// recorded, in ascending order. It is idempotent: a second Up over the same
// schema applies nothing. A pending version that sorts below the
// already-applied head is rejected as out of order (never gap-filled
// backwards). It returns the number of versions applied in this call.
func (s *Service) Up(ctx context.Context, migrations []Migration) (int, error) {
	if err := Validate(migrations); err != nil {
		return 0, err
	}
	if err := s.store.EnsureSchema(ctx); err != nil {
		return 0, err
	}
	applied, err := s.store.AppliedVersions(ctx)
	if err != nil {
		return 0, err
	}

	appliedSet := make(map[int]bool, len(applied))
	maxApplied := 0
	for _, v := range applied {
		appliedSet[v] = true
		if v > maxApplied {
			maxApplied = v
		}
	}

	count := 0
	for _, m := range migrations {
		if appliedSet[m.Version] {
			continue // already recorded: reentrant no-op
		}
		if m.Version <= maxApplied {
			return count, fmt.Errorf("%w: version %d below applied head %d", ErrOutOfOrder, m.Version, maxApplied)
		}
		if err := s.store.Apply(ctx, m); err != nil {
			return count, err
		}
		appliedSet[m.Version] = true
		maxApplied = m.Version
		count++
	}
	return count, nil
}

// RollbackLast rolls back the most recently applied version: it removes the
// version record and runs that migration's Down statements. The migration list
// is used only to look up the head version and its Down statements. A
// migration without Down is not reversible. After a rollback, a subsequent Up
// replays the removed version and restores the identical schema fingerprint.
func (s *Service) RollbackLast(ctx context.Context, migrations []Migration) (Migration, error) {
	if err := Validate(migrations); err != nil {
		return Migration{}, err
	}
	applied, err := s.store.AppliedVersions(ctx)
	if err != nil {
		return Migration{}, err
	}
	if len(applied) == 0 {
		return Migration{}, ErrNotApplied
	}
	head := applied[len(applied)-1]

	var headMig Migration
	found := false
	for _, m := range migrations {
		if m.Version == head {
			headMig = m
			found = true
			break
		}
	}
	if !found {
		return Migration{}, fmt.Errorf("%w: version %d", ErrUnknownVersion, head)
	}
	if len(headMig.Down) == 0 {
		return Migration{}, fmt.Errorf("%w: version %d", ErrNotReversible, head)
	}
	if err := s.store.Rollback(ctx, headMig); err != nil {
		return Migration{}, err
	}
	return headMig, nil
}

// Fingerprint returns the current schema fingerprint.
func (s *Service) Fingerprint(ctx context.Context) (string, error) {
	return s.store.Fingerprint(ctx)
}

// AppliedVersions returns the recorded versions in ascending order.
func (s *Service) AppliedVersions(ctx context.Context) ([]int, error) {
	return s.store.AppliedVersions(ctx)
}
