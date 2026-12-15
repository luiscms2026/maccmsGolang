package store

import (
	"context"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"gorm.io/gorm"
)

// Migrator runs plugin migrations against the shared database, mirroring v11
// PluginMigrationRunner. It is the real lifecycle.Migrator: MigrateUp applies
// every pending migration for a plugin in ascending version order (idempotent —
// applied versions are recorded in the ledger and skipped on re-run);
// MigrateDown reverses every applied migration in descending version order and
// is only ever invoked by an explicit drop_data uninstall (the lifecycle
// manager never calls Down for a default uninstall).
//
// A plugin with no migrations (aicontent/lulutheme/socialws) is a no-op in
// both directions.
type Migrator struct {
	db *gorm.DB
	// now injects the ledger timestamp (defaults to time.Now).
	now func() time.Time
}

// NewMigrator returns a Migrator over db. MigrateUp/MigrateDown ensure the
// core schema themselves, so the wiring layer does not need a separate
// bootstrap call (though EnsureCoreSchema remains idempotent and available).
func NewMigrator(db *gorm.DB) *Migrator {
	return &Migrator{db: db, now: time.Now}
}

// MigrateUp implements lifecycle.Migrator.
func (m *Migrator) MigrateUp(ctx context.Context, p *lifecycle.Plugin) error {
	if err := EnsureCoreSchema(m.db); err != nil {
		return err
	}

	ms := migrationsFor(p.Slug)
	if len(ms) == 0 {
		return nil
	}

	applied, err := appliedVersions(m.db.WithContext(ctx), p.Slug)
	if err != nil {
		return err
	}

	for _, mig := range ms {
		if applied[mig.Version] {
			continue
		}
		if err := m.apply(ctx, p.Slug, mig, true); err != nil {
			return err
		}
	}
	return nil
}

// MigrateDown implements lifecycle.Migrator.
func (m *Migrator) MigrateDown(ctx context.Context, p *lifecycle.Plugin) error {
	if err := EnsureCoreSchema(m.db); err != nil {
		return err
	}

	ms := migrationsFor(p.Slug)
	if len(ms) == 0 {
		return nil
	}

	applied, err := appliedVersions(m.db.WithContext(ctx), p.Slug)
	if err != nil {
		return err
	}

	// Reverse order, only the applied ones (v11 PluginMigrationRunner::migrateDown).
	for i := len(ms) - 1; i >= 0; i-- {
		mig := ms[i]
		if !applied[mig.Version] {
			continue
		}
		if err := m.apply(ctx, p.Slug, mig, false); err != nil {
			return err
		}
	}
	return nil
}

// apply runs one migration's Up (direction==true) or Down, then writes or
// clears its ledger row in the same transaction so a partial failure leaves the
// ledger unchanged and the step is retried (AutoMigrate is idempotent).
func (m *Migrator) apply(ctx context.Context, slug string, mig Migration, up bool) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var run func(*gorm.DB) error
		if up {
			run = mig.Up
		} else {
			run = mig.Down
		}
		if err := run(tx); err != nil {
			return fmt.Errorf("plugin %s migration %d (%s): %w", slug, mig.Version, mig.Name, err)
		}

		if up {
			row := migrationLedgerRow{
				Slug:      slug,
				Version:   mig.Version,
				Name:      mig.Name,
				AppliedAt: m.now(),
			}
			return tx.Create(&row).Error
		}
		return tx.Where("slug = ? AND version = ?", slug, mig.Version).
			Delete(&migrationLedgerRow{}).Error
	})
}
