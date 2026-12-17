package logging

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// open-app-quota:archive day bounds (v11 OpenAppQuotaArchive MIN_DAYS/MAX_DAYS
// and config default). days<=0 would silently archive nothing (the offset loop
// runs zero times), so it is rejected rather than quietly succeeding.
const (
	// QuotaArchiveDaysDefault is the config.open_app.quota_archive_days
	// fallback when the command's --days option is omitted (v11 default 2 —
	// the margin corresponding to the Valkey quota key TTL).
	QuotaArchiveDaysDefault = 2
	// QuotaArchiveDaysMin is the inclusive lower bound for an explicit --days.
	QuotaArchiveDaysMin = 1
	// QuotaArchiveDaysMax is the inclusive upper bound for an explicit --days.
	QuotaArchiveDaysMax = 31
)

// Usage is one (app, ymd) quota usage snapshot, mirroring the v11 usageOn
// return shape {date, used, rejected}.
type Usage struct {
	Used     uint32
	Rejected uint32
}

// UsageSource reads the current quota usage for one (app, ymd) from the live
// counter (Valkey), mirroring v11 OpenApiQuotaService::usageOn — the archive
// command snapshots the live counter values; it never derives used/rejected
// from the archive table itself. The integrator adapts the quota slice's
// rate-limiter peek; tests use an in-memory fake.
type UsageSource interface {
	UsageOn(ctx context.Context, appID uint64, ymd int) (Usage, error)
}

// QuotaArchiver is the open-app-quota:archive command body (v11
// OpenAppQuotaArchive::execute): it enumerates the current open_app ids, then
// for each of the last `days` calendar days (including today) reads the live
// usage snapshot and overwrites the open_app_quota_daily row for (app_id, date)
// with INSERT ... ON DUPLICATE KEY UPDATE — an idempotent overwrite, never an
// accumulation.
type QuotaArchiver struct {
	db    *gorm.DB
	usage UsageSource
	clock func() time.Time // wall clock driving the Ymd window (tests override)
	now   func() time.Time // timestamp for created_at/updated_at (tests override)
}

// NewQuotaArchiver returns a QuotaArchiver backed by db (the open_app /
// open_app_quota_daily connection) and usage (the live Valkey counter peek).
// clock and now default to time.Now; tests may override the unexported fields.
func NewQuotaArchiver(db *gorm.DB, usage UsageSource) *QuotaArchiver {
	return &QuotaArchiver{db: db, usage: usage, clock: time.Now, now: time.Now}
}

// ArchiveResult summarizes one archive pass (v11 output shape): the number of
// days, the number of apps, and the total rows written (days × apps).
type ArchiveResult struct {
	Days int
	Apps int
	Rows int
}

// Archive snapshots the live quota usage into open_app_quota_daily for every
// open_app id across the last `days` calendar days (inclusive of today). Each
// (app_id, date) row is overwritten in place (used/rejected take the current
// snapshot values; created_at stays the first-insert time, updated_at moves to
// this pass) — running Archive twice for the same days is idempotent for an
// unchanged snapshot and does not accumulate. days must be within
// [QuotaArchiveDaysMin, QuotaArchiveDaysMax]; otherwise ErrInvalidDays is
// returned (the command layer maps it to exit code 1).
func (a *QuotaArchiver) Archive(ctx context.Context, days int) (ArchiveResult, error) {
	if days < QuotaArchiveDaysMin || days > QuotaArchiveDaysMax {
		return ArchiveResult{}, ErrInvalidDays
	}
	if a.db == nil || a.usage == nil {
		return ArchiveResult{}, errMissingDependency
	}

	appIDs, err := a.listAppIDs(ctx)
	if err != nil {
		return ArchiveResult{}, err
	}

	res := ArchiveResult{Days: days, Apps: len(appIDs)}
	base := a.clock()
	for offset := 0; offset < days; offset++ {
		ymd := ymdInt(base.Add(-time.Duration(offset) * 86400 * time.Second))
		for _, appID := range appIDs {
			usage, err := a.usage.UsageOn(ctx, appID, ymd)
			if err != nil {
				return ArchiveResult{}, err
			}
			if err := a.upsert(ctx, appID, ymd, usage, a.now()); err != nil {
				return ArchiveResult{}, err
			}
			res.Rows++
		}
	}
	return res, nil
}

// listAppIDs returns the current open_app ids in ascending order (v11
// Db::name('open_app')->column('id')). It is deliberately the only read of the
// open_app table in this package: the archive enumerates apps, and reads their
// usage from the live counter through UsageSource, never from the archive.
func (a *QuotaArchiver) listAppIDs(ctx context.Context) ([]uint64, error) {
	var ids []uint64
	if err := a.db.WithContext(ctx).Table("open_app").Order("id").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// upsert overwrites the (app_id, date) row with the snapshot values via one
// atomic INSERT ... ON DUPLICATE KEY UPDATE (v11 OpenAppQuotaArchive::upsert):
// on conflict only used/rejected/updated_at are overwritten — created_at keeps
// the first-insert time. The OnConflict assignments use bound values (not
// dialect-specific VALUES/excluded references) so the statement renders as
// `ON DUPLICATE KEY UPDATE` on MySQL and `ON CONFLICT (app_id, date) DO
// UPDATE` on SQLite (the tests), matching the l2cache/seopush conventions.
func (a *QuotaArchiver) upsert(ctx context.Context, appID uint64, ymd int, usage Usage, now time.Time) error {
	row := quotaDailyRow{
		AppID:     appID,
		Date:      ymd,
		Used:      usage.Used,
		Rejected:  usage.Rejected,
		CreatedAt: now,
		UpdatedAt: now,
	}
	return a.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "app_id"}, {Name: "date"}},
		DoUpdates: clause.Assignments(map[string]any{
			"used":       row.Used,
			"rejected":   row.Rejected,
			"updated_at": row.UpdatedAt,
		}),
	}).Create(&row).Error
}

// ymdInt returns the YYYYMMDD integer for t (v11 date('Ymd', $now)). The date
// column stores this integer rather than a DATE type, matching
// OpenApiQuotaService::usageOn's Ymd format directly and avoiding a date-type
// conversion on both the archive and query ends.
func ymdInt(t time.Time) int {
	return t.Year()*10000 + int(t.Month())*100 + t.Day()
}

// quotaDailyRow is the GORM row shape for open_app_quota_daily, matching the
// v11 migration 20260920000301_create_open_app_quota_daily_table.php: UK
// (app_id, date) named uk_app_id_date, date is the Ymd integer, used/rejected
// default 0, created_at/updated_at nullable datetimes. It is unexported: the
// table is written only through QuotaArchiver.
type quotaDailyRow struct {
	ID        uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	AppID     uint64    `gorm:"column:app_id;uniqueIndex:uk_app_id_date,priority:1"`
	Date      int       `gorm:"column:date;uniqueIndex:uk_app_id_date,priority:2"`
	Used      uint32    `gorm:"column:used;default:0"`
	Rejected  uint32    `gorm:"column:rejected;default:0"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's open_app_quota_daily table name.
func (quotaDailyRow) TableName() string { return "open_app_quota_daily" }
