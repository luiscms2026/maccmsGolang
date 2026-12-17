package quota

import (
	"context"
	"errors"
	"strconv"

	"gorm.io/gorm"
)

// GORMArchiveReader adapts a GORM connection to the ArchiveReader contract for
// UsageReport's past-day fallback: it reads the open_app_quota_daily row for
// (app_id, date) written by open-app-quota:archive (service/openapp/logging
// QuotaArchiver). A missing row returns found=false so UsageReport falls back to
// the live Valkey peek; a connection error propagates unchanged (v11 lets the
// Db::find exception surface rather than masking a DB outage).
type GORMArchiveReader struct {
	db *gorm.DB
}

// NewGORMArchiveReader returns a GORMArchiveReader over db. The caller wires the
// same open_app_quota_daily connection the archive command uses.
func NewGORMArchiveReader(db *gorm.DB) *GORMArchiveReader {
	return &GORMArchiveReader{db: db}
}

// Find implements ArchiveReader: one indexed lookup on (app_id, date). The date
// column stores the Ymd integer (not a DATE type), matching v11's
// open_app_quota_daily migration and the logging.QuotaArchiver writer.
func (r *GORMArchiveReader) Find(ctx context.Context, appID uint64, ymd int) (*UsageSnapshot, bool, error) {
	var row quotaDailyRow
	err := r.db.WithContext(ctx).
		Where("app_id = ? AND date = ?", appID, ymd).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &UsageSnapshot{
		Date:     strconv.Itoa(ymd),
		Used:     int64(row.Used),
		Rejected: int64(row.Rejected),
	}, true, nil
}

// quotaDailyRow is the GORM read shape for open_app_quota_daily, mirroring the
// v11 migration 20260920000301_create_open_app_quota_daily_table.php: UK
// (app_id, date) named uk_app_id_date, date is the Ymd integer, used/rejected
// default 0. It is unexported and read-only here: the table is written only
// through service/openapp/logging.QuotaArchiver (the archive command), and this
// slice only reads it for UsageReport's fallback.
type quotaDailyRow struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	AppID    uint64 `gorm:"column:app_id"`
	Date     int    `gorm:"column:date"`
	Used     uint32 `gorm:"column:used;default:0"`
	Rejected uint32 `gorm:"column:rejected;default:0"`
}

// TableName pins the model to v11's open_app_quota_daily table name.
func (quotaDailyRow) TableName() string { return "open_app_quota_daily" }
