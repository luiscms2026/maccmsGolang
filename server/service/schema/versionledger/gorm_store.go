package versionledger

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// migrationRecord is the schema_migrations row shape (version primary key /
// unique, name, applied_at).
type migrationRecord struct {
	Version   int       `gorm:"column:version;primaryKey"`
	Name      string    `gorm:"column:name;size:128;not null"`
	AppliedAt time.Time `gorm:"column:applied_at"`
}

// TableName returns the ledger table name.
func (migrationRecord) TableName() string { return "schema_migrations" }

// GormStore adapts Store to GVA's *gorm.DB. It creates the schema_migrations
// table via AutoMigrate (dialect-agnostic) and computes the schema fingerprint
// from the GORM Migrator's table / column / index metadata, so it works
// against both the production MySQL and the test SQLite.
//
// MySQL DDL is not transactional: Apply runs each reentrant Up statement
// directly and only records the version after every statement succeeds, so a
// crash mid-apply leaves no version row and a later Up re-runs the reentrant
// statements. Rollback deletes the version row first, then runs Down, so a
// failed Down leaves the version unrecorded and a later Up self-heals via the
// reentrant Up statements.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// EnsureSchema implements Store.
func (s *GormStore) EnsureSchema(ctx context.Context) error {
	return s.db.WithContext(ctx).AutoMigrate(&migrationRecord{})
}

// AppliedVersions implements Store. A database whose ledger table has not been
// created yet has no applied versions (nil/empty, not a table-not-found error),
// so RollbackLast on an empty database returns ErrNotApplied as documented.
func (s *GormStore) AppliedVersions(ctx context.Context) ([]int, error) {
	db := s.db.WithContext(ctx)
	if !db.Migrator().HasTable(&migrationRecord{}) {
		return nil, nil
	}
	var versions []int
	err := db.Model(&migrationRecord{}).Order("version").Pluck("version", &versions).Error
	if err != nil {
		return nil, err
	}
	return versions, nil
}

// Apply implements Store.
func (s *GormStore) Apply(ctx context.Context, m Migration) error {
	for _, stmt := range m.Up {
		if err := s.db.WithContext(ctx).Exec(stmt).Error; err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
	}
	rec := migrationRecord{Version: m.Version, Name: m.Name, AppliedAt: time.Now()}
	if err := s.db.WithContext(ctx).Create(&rec).Error; err != nil {
		return fmt.Errorf("record migration %d (%s): %w", m.Version, m.Name, err)
	}
	return nil
}

// Rollback implements Store.
func (s *GormStore) Rollback(ctx context.Context, m Migration) error {
	// Remove the version record first: a failed Down then leaves the version
	// unrecorded, so the next Up re-applies the reentrant Up statements and
	// self-heals.
	if err := s.db.WithContext(ctx).Where("version = ?", m.Version).Delete(&migrationRecord{}).Error; err != nil {
		return err
	}
	for _, stmt := range m.Down {
		if err := s.db.WithContext(ctx).Exec(stmt).Error; err != nil {
			return fmt.Errorf("rollback migration %d (%s): %w", m.Version, m.Name, err)
		}
	}
	return nil
}

// Fingerprint implements Store, producing a stable snapshot of tables, columns
// and indexes via the GORM Migrator. Tables and indexes are sorted so the
// string is deterministic across calls and dialects.
func (s *GormStore) Fingerprint(ctx context.Context) (string, error) {
	m := s.db.WithContext(ctx).Migrator()
	tables, err := m.GetTables()
	if err != nil {
		return "", err
	}
	sort.Strings(tables)

	var b strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&b, "TABLE %s\n", t)

		cols, err := m.ColumnTypes(t)
		if err != nil {
			return "", err
		}
		for _, c := range cols {
			pk, _ := c.PrimaryKey()
			nullable, _ := c.Nullable()
			autoinc, _ := c.AutoIncrement()
			def, _ := c.DefaultValue()
			fmt.Fprintf(&b, "  COL %s|%s|nullable=%t|default=%s|pk=%t|autoinc=%t\n",
				c.Name(), c.DatabaseTypeName(), nullable, def, pk, autoinc)
		}

		idxs, err := m.GetIndexes(t)
		if err != nil {
			return "", err
		}
		sort.Slice(idxs, func(i, j int) bool { return idxs[i].Name() < idxs[j].Name() })
		for _, idx := range idxs {
			unique, _ := idx.Unique()
			primary, _ := idx.PrimaryKey()
			fmt.Fprintf(&b, "  IDX %s(%s) unique=%t pk=%t\n",
				idx.Name(), strings.Join(idx.Columns(), ","), unique, primary)
		}
	}
	return b.String(), nil
}
