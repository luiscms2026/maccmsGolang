// Package extstore is the D10 persistence slice for the three external
// data-source tables: it provides the GORM models for `ext_provider`
// (external data-source provider), `ext_sync_job` (sync task with its param
// snapshot) and `ext_sync_log` (per-run log), plus the production
// extprovider.Store adapter (GormStore) over the real `ext_provider` table
// (with its uk_code unique key).
//
// It plugs into the already-verified extprovider service without changing it:
// wire a *extprovider.Service with NewGormStore(db). The service keeps every
// validation rule (code regex/immutability, conf url/mid whitelist, type
// api-only, enabled 0/1, partial-update semantics) and the adapter only maps
// rows to and from the tables, reproducing the v11 persistence contract:
//
//   - `code` is the uk_code unique key: an insert (or a defensive code change)
//     that collides with an existing code returns extprovider.ErrCodeConflict,
//     which the service maps back to validation_failed (422) exactly like v11
//     catching think DuplicateException;
//   - `conf` is the field-whitelist JSON (url/mid required) stored verbatim —
//     the adapter round-trips extprovider.Conf byte-for-byte without adding or
//     dropping keys, so appkey stays plaintext in storage and is masked only at
//     the service's format() layer;
//   - `ext_sync_job.param` is the param snapshot JSON (only `page`), stored via
//     the same round-trip type;
//   - `ext_sync_log` is the run-log model (job_id/provider_code/status/msg/
//     total/success/created_at), written by the queue worker (an integrator
//     wiring concern, like the HTTP endpoints V28603–V28960).
//
// Schema ownership: the central migration registration is the integrator's
// concern — this package only exposes the idempotent EnsureSchema(db)
// (AutoMigrate) for tests and as the migration bootstrap, and does not touch
// ensure_tables.go / gorm_biz.go or any shared registry. Production uses MySQL;
// tests use an isolated SQLite file so no external service is involved.
package extstore

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// v11TimeLayout is the v11 datetime column format ("Y-m-d H:i:s", produced by
// date('Y-m-d H:i:s') in ExtProviderService/ExtSyncJobService). The adapter
// formats time.Time values with it so Row.CreatedAt/UpdatedAt strings match the
// MemoryStore representation byte-for-byte.
const v11TimeLayout = "2006-01-02 15:04:05"

// jsonDBDataType resolves the physical column type for a JSON column: native
// JSON on MySQL/Postgres/etc. (v11 semantics) and TEXT on SQLite, so the JSON
// bytes survive the driver's type affinity (the same trick settings.configJSON
// uses to keep scalar JSON numbers intact).
func jsonDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db != nil && db.Dialector != nil && db.Dialector.Name() == "sqlite" {
		return "TEXT"
	}
	return "JSON"
}

// jsonBytes normalises a driver value into raw JSON bytes.
func jsonBytes(value any) ([]byte, bool) {
	switch t := value.(type) {
	case []byte:
		return t, true
	case string:
		return []byte(t), true
	default:
		return nil, false
	}
}

// confJSON is the ext_provider.conf column type. It stores extprovider.Conf as
// JSON, marshalling the exact v11 field whitelist (url/mid required, plus
// collect_type/appid/appkey/param/remark) so the stored bytes match
// ExtProviderService::assertConf output verbatim. AppKey is never masked here:
// masking is the service's format() concern.
type confJSON extprovider.Conf

// GormDataType reports the logical column type to GORM.
func (confJSON) GormDataType() string { return "json" }

// GormDBDataType resolves the physical column type (see jsonDBDataType).
func (confJSON) GormDBDataType(db *gorm.DB, field *schema.Field) string {
	return jsonDBDataType(db, field)
}

// Value returns the conf JSON as a string.
func (c confJSON) Value() (driver.Value, error) {
	b, err := json.Marshal(extprovider.Conf(c))
	if err != nil {
		return nil, fmt.Errorf("extstore: encode ext_provider.conf: %w", err)
	}
	return string(b), nil
}

// Scan reads a stored conf JSON value back into extprovider.Conf. A SQL NULL
// yields the zero Conf (the service always writes a conf, so NULL only appears
// on legacy/hand-crafted rows).
func (c *confJSON) Scan(value any) error {
	if value == nil {
		*c = confJSON{}
		return nil
	}
	b, ok := jsonBytes(value)
	if !ok {
		return fmt.Errorf("extstore: ext_provider.conf: unsupported scan type %T", value)
	}
	var conf extprovider.Conf
	if err := json.Unmarshal(b, &conf); err != nil {
		return fmt.Errorf("extstore: decode ext_provider.conf: %w", err)
	}
	*c = confJSON(conf)
	return nil
}

// syncJobParamJSON is the ext_sync_job.param column type. It stores the
// extprovider.SyncJobParam snapshot (only `page`, v11 ExtSyncJobService::
// assertParam whitelist) as JSON.
type syncJobParamJSON extprovider.SyncJobParam

// GormDataType reports the logical column type to GORM.
func (syncJobParamJSON) GormDataType() string { return "json" }

// GormDBDataType resolves the physical column type (see jsonDBDataType).
func (syncJobParamJSON) GormDBDataType(db *gorm.DB, field *schema.Field) string {
	return jsonDBDataType(db, field)
}

// Value returns the param snapshot JSON as a string.
func (p syncJobParamJSON) Value() (driver.Value, error) {
	b, err := json.Marshal(extprovider.SyncJobParam(p))
	if err != nil {
		return nil, fmt.Errorf("extstore: encode ext_sync_job.param: %w", err)
	}
	return string(b), nil
}

// Scan reads a stored param JSON value back into extprovider.SyncJobParam. A
// SQL NULL yields the zero param (the service always writes {} or {page:N}).
func (p *syncJobParamJSON) Scan(value any) error {
	if value == nil {
		*p = syncJobParamJSON{}
		return nil
	}
	b, ok := jsonBytes(value)
	if !ok {
		return fmt.Errorf("extstore: ext_sync_job.param: unsupported scan type %T", value)
	}
	var param extprovider.SyncJobParam
	if err := json.Unmarshal(b, &param); err != nil {
		return fmt.Errorf("extstore: decode ext_sync_job.param: %w", err)
	}
	*p = syncJobParamJSON(param)
	return nil
}

// ExtProviderModel is the GORM model for the v11 `ext_provider` table
// (database/migrations/20260910000012_create_collect_tables.php:88). It mirrors
// the schema: PK id, uk_code unique key on code, idx_enabled on enabled, conf
// as JSON. It deliberately carries no deleted_at (v11 has no soft delete for
// ext_provider).
type ExtProviderModel struct {
	ID   int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Code string `gorm:"column:code;type:varchar(32);not null;default:'';uniqueIndex:uk_code"`
	Name string `gorm:"column:name;type:varchar(80);not null;default:''"`
	// Enabled has no `default` tag: 0 (disabled) is a meaningful value the
	// service writes, and a `default:1` tag would make GORM substitute the
	// default over an explicit zero on create.
	Enabled   uint8     `gorm:"column:enabled;type:tinyint;not null;index:idx_enabled"`
	Type      string    `gorm:"column:type;type:varchar(32);not null;default:api"`
	Conf      confJSON  `gorm:"column:conf;type:json"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's ext_provider table.
func (ExtProviderModel) TableName() string { return "ext_provider" }

// ExtSyncJobModel is the GORM model for the v11 `ext_sync_job` table
// (migration 20260910000012:151): the sync-task row whose `param` column holds
// the param snapshot and whose `retry`/`last_run_at`/`next_run_at` are
// system-maintained (written by the queue worker / collect:dispatch-due, never
// by the client).
type ExtSyncJobModel struct {
	ID           int64  `gorm:"column:id;primaryKey;autoIncrement"`
	ProviderCode string `gorm:"column:provider_code;type:varchar(32);not null;default:'';index:idx_provider"`
	Type         string `gorm:"column:type;type:varchar(32);not null;default:feed_recent"`
	// Status has no `default` tag for the same reason as Enabled: 0 (停用) is a
	// meaningful value, so an explicit zero must survive create.
	Status      uint8            `gorm:"column:status;type:tinyint;not null;index:idx_status_next,priority:1"`
	Param       syncJobParamJSON `gorm:"column:param;type:json"`
	IntervalSec uint32           `gorm:"column:interval_sec;type:integer;not null;default:3600"`
	Retry       uint8            `gorm:"column:retry;type:tinyint;not null;default:0"`
	LastRunAt   *time.Time       `gorm:"column:last_run_at"`
	NextRunAt   *time.Time       `gorm:"column:next_run_at;index:idx_status_next,priority:2"`
	CreatedAt   time.Time        `gorm:"column:created_at"`
	UpdatedAt   time.Time        `gorm:"column:updated_at"`
}

// TableName pins the model to v11's ext_sync_job table.
func (ExtSyncJobModel) TableName() string { return "ext_sync_job" }

// ExtSyncLogModel is the GORM model for the v11 `ext_sync_log` table
// (migration 20260910000012:167): one run-log row per sync-job execution,
// written by the ext.sync queue worker.
type ExtSyncLogModel struct {
	ID           int64  `gorm:"column:id;primaryKey;autoIncrement"`
	JobID        int64  `gorm:"column:job_id;type:bigint;not null;default:0;index:idx_job"`
	ProviderCode string `gorm:"column:provider_code;type:varchar(32);not null;default:'';index:idx_provider_time,priority:1"`
	// Status has no `default` tag: 0 (失败) must survive create (a `default:1`
	// tag would overwrite an explicit zero with the default).
	Status    uint8     `gorm:"column:status;type:tinyint;not null"`
	Msg       string    `gorm:"column:msg;type:varchar(1000);not null;default:''"`
	Total     uint32    `gorm:"column:total;type:integer;not null;default:0"`
	Success   uint32    `gorm:"column:success;type:integer;not null;default:0"`
	CreatedAt time.Time `gorm:"column:created_at;index:idx_provider_time,priority:2"`
}

// TableName pins the model to v11's ext_sync_log table.
func (ExtSyncLogModel) TableName() string { return "ext_sync_log" }
