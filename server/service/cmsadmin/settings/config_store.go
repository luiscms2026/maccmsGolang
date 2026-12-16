// Config-store adapter: the production persistence boundary for the D01
// settings slice. It replaces MemoryStore (tests/local dev only) with the real
// v11 `config` table (20260910000001_create_config_tables.php:15):
//
//   - (scope, name) unique key uk_scope_name;
//   - value stored as JSON (scalars too, decoded on read);
//   - no soft delete and no created_at — only updated_at (01-admin.md B).
//
// Both Save and UpdateScope run inside one transaction: first lock the scope's
// rows (SELECT ... FOR UPDATE, the v11 `WHERE scope=? LOCK`), then upsert keys
// with INSERT ... ON DUPLICATE KEY UPDATE value/updated_at (v11 duplicate()).
// UpdateScope is the atomic partial-update path Service.Update uses: it reads the
// current scope and persists only the submitted keys inside the same locked
// transaction, so concurrent partial updates to one scope serialise and never
// lose each other's keys. Replaying the same write is idempotent and never
// touches another scope's rows. All values are synthetic in tests; no
// credentials are read or written by this package.
package settings

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// configJSON is the value-column type for the config table. v11 declares the
// column as native JSON; MySQL keeps that type. SQLite (used by the isolated
// tests) assigns NUMERIC affinity to a column named "json" and coerces bare JSON
// numbers ("465", "10.5") to INTEGER/REAL on read, which would fail to
// round-trip. Mapping the column to TEXT on SQLite keeps the JSON bytes intact
// (the content is still valid JSON); every other dialect uses native JSON.
type configJSON []byte

// GormDataType reports the logical column type to GORM.
func (configJSON) GormDataType() string { return "json" }

// GormDBDataType resolves the physical column type: TEXT on SQLite (so scalar
// numbers survive the driver's type affinity) and JSON elsewhere (v11 semantics).
func (configJSON) GormDBDataType(db *gorm.DB, field *schema.Field) string {
	if db != nil && db.Dialector != nil && db.Dialector.Name() == "sqlite" {
		return "TEXT"
	}
	return "JSON"
}

// Value returns the JSON bytes as a string, or NULL for an empty/JSON-null
// value (never written).
func (v configJSON) Value() (driver.Value, error) {
	if len(v) == 0 || string(v) == "null" {
		return nil, nil
	}
	return string(v), nil
}

// Scan reads a stored JSON value back as raw bytes.
func (v *configJSON) Scan(value any) error {
	if value == nil {
		*v = nil
		return nil
	}
	switch t := value.(type) {
	case []byte:
		*v = append((*v)[:0], t...)
	case string:
		*v = configJSON(t)
	default:
		return fmt.Errorf("settings: config value: unsupported scan type %T", value)
	}
	return nil
}

// ConfigRow is the GORM model for the v11 `config` table. It mirrors the v11
// schema exactly — PK id, unique (scope,name), JSON value, remark, updated_at —
// and deliberately omits CreatedAt/DeletedAt, which v11 does not have. GORM's
// convention would otherwise auto-inject created_at/deleted_at and diverge from
// the v11 semantics (01-admin.md B).
type ConfigRow struct {
	ID        uint64     `gorm:"column:id;primaryKey;autoIncrement"`
	Scope     string     `gorm:"column:scope;type:varchar(32);not null;default:'';uniqueIndex:uk_scope_name,priority:1"`
	Name      string     `gorm:"column:name;type:varchar(64);not null;default:'';uniqueIndex:uk_scope_name,priority:2"`
	Value     configJSON `gorm:"column:value;type:json"`
	Remark    string     `gorm:"column:remark;type:varchar(255);not null;default:''"`
	UpdatedAt time.Time  `gorm:"column:updated_at"`
}

// TableName pins the model to v11's `config` table.
func (ConfigRow) TableName() string { return "config" }

// ConfigStore is the `config`-table Store adapter, the production replacement
// for MemoryStore. Load decodes each row's JSON value into the returned map;
// Save and UpdateScope persist atomically under the scope row lock.
type ConfigStore struct {
	db *gorm.DB
}

// NewConfigStore returns a ConfigStore backed by db. A nil db is a programming
// error and will panic on first use.
func NewConfigStore(db *gorm.DB) *ConfigStore { return &ConfigStore{db: db} }

// Compile-time assertions that ConfigStore satisfies Store and ScopeUpdater.
var (
	_ Store        = (*ConfigStore)(nil)
	_ ScopeUpdater = (*ConfigStore)(nil)
)

// Load implements Store: it reads every row of a scope and decodes each JSON
// value. A row whose value column is SQL NULL or JSON null yields no entry (the
// caller, Service.Get, applies field defaults). Values come back as the
// encoding/json shapes (float64 for numbers, bool, string, map/slice); the
// service layer re-types them per the field schema (ConfigService get()).
func (s *ConfigStore) Load(ctx context.Context, scope string) (map[string]any, error) {
	var rows []ConfigRow
	if err := s.db.WithContext(ctx).
		Where("scope = ?", scope).
		Order("name").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return decodeRows(scope, rows)
}

// Save implements Store: it atomically upserts every key of the given map.
// Values are JSON-encoded up front (a non-marshalable value fails before any
// write), then inside one transaction it (1) locks the scope's existing rows and
// (2) upserts each key on the (scope,name) unique key. The upsert only updates
// value and updated_at on conflict, so replaying the same Save is idempotent and
// never affects another scope's rows. Service.Update prefers UpdateScope; Save
// remains for the Store contract and direct store-level callers.
func (s *ConfigStore) Save(ctx context.Context, scope string, values map[string]any) error {
	rows, err := encodeRows(scope, values)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockScope(tx, scope); err != nil {
			return err
		}
		return upsertRows(tx, rows)
	})
}

// UpdateScope implements ScopeUpdater: it atomically applies a partial patch.
// Inside one transaction it (1) locks the scope's rows (SELECT ... FOR UPDATE),
// (2) reads the current stored values, and (3) upserts only the keys present in
// patch. Keys absent from patch keep their stored value, and the read happens
// under the same lock as the write, so concurrent partial updates to the same
// scope serialise (the v11 `SELECT ... FOR UPDATE` then per-key duplicate()
// flow). It returns the resulting stored values.
func (s *ConfigStore) UpdateScope(ctx context.Context, scope string, patch map[string]any) (map[string]any, error) {
	rows, err := encodeRows(scope, patch)
	if err != nil {
		return nil, err
	}

	var result map[string]any
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Lock the scope's existing rows so concurrent writes to the same
		// scope wait here (MySQL SELECT ... FOR UPDATE on the (scope,name)
		// unique key), matching v11 `WHERE scope=? LOCK`.
		var current []ConfigRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("scope = ?", scope).
			Order("name").
			Find(&current).Error; err != nil {
			return err
		}

		// 2. Read the current values under the lock and merge the patch in
		// memory — this is the read-merge-write the row lock protects. The
		// patch keeps its original (already validated) Go types; the service
		// layer re-types the read-back values per the field schema.
		merged, err := decodeRows(scope, current)
		if err != nil {
			return err
		}
		for k, v := range patch {
			merged[k] = v
		}

		// 3. Upsert only the submitted keys.
		if err := upsertRows(tx, rows); err != nil {
			return err
		}

		result = merged
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// lockScope acquires the scope row lock (SELECT ... FOR UPDATE). It must run
// inside a transaction; on MySQL this locks the matching rows of the (scope,name)
// unique index so concurrent writers to the same scope serialise.
func lockScope(tx *gorm.DB, scope string) error {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Model(&ConfigRow{}).
		Where("scope = ?", scope).
		Find(&[]ConfigRow{}).Error
}

// upsertRows writes each row with INSERT ... ON DUPLICATE KEY UPDATE
// value/updated_at, matching v11's duplicate(['value', 'updated_at']).
func upsertRows(tx *gorm.DB, rows []ConfigRow) error {
	for i := range rows {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "scope"}, {Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		}).Create(&rows[i]).Error; err != nil {
			return err
		}
	}
	return nil
}

// encodeRows JSON-encodes every value up front (deterministic key order) so a
// non-marshalable value fails before any write, and sets updated_at to now,
// matching v11's explicit date('Y-m-d H:i:s') per row.
func encodeRows(scope string, values map[string]any) ([]ConfigRow, error) {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)

	now := time.Now()
	rows := make([]ConfigRow, 0, len(values))
	for _, name := range names {
		raw, err := json.Marshal(values[name])
		if err != nil {
			return nil, fmt.Errorf("settings: config %s.%s: %w", scope, name, err)
		}
		rows = append(rows, ConfigRow{
			Scope:     scope,
			Name:      name,
			Value:     configJSON(raw),
			UpdatedAt: now,
		})
	}
	return rows, nil
}

// decodeRows decodes a scope's rows into a name→value map. SQL NULL / JSON null
// values are skipped (the caller applies field defaults); a malformed value
// fails loudly rather than silently dropping the key.
func decodeRows(scope string, rows []ConfigRow) (map[string]any, error) {
	out := make(map[string]any, len(rows))
	for _, r := range rows {
		if len(r.Value) == 0 || string(r.Value) == "null" {
			continue
		}
		var v any
		if err := json.Unmarshal(r.Value, &v); err != nil {
			return nil, fmt.Errorf("settings: config %s.%s: invalid JSON value: %w", scope, r.Name, err)
		}
		out[r.Name] = v
	}
	return out, nil
}
