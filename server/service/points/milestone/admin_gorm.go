// This file holds the GORM persistence adapter for the D18 签到里程碑后台 CRUD
// admin slice: it implements AdminStore against the v11 sign_milestone /
// sign_milestone_log tables, so the integrator wires
// NewAdminService(NewGormAdminStore(db)) once the D18 table migration has been
// registered (the ensure_tables / gorm_biz registration is the integrator's
// wiring-phase job and is deliberately outside this package's writable scope).
//
// Unlike the in-memory test double in admin_test.go, this adapter is the
// production persistence path: List/Find/Create/Save map the full row
// (name, days, points, icon, description, sort, status, created_at,
// updated_at), and Delete runs the existence check, the sign_milestone_log
// reference check and the delete in a single transaction — exactly the
// atomicity the AdminStore contract requires. The datetime columns are the v11
// string form "2006-01-02 15:04:05".
package milestone

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// milestoneRow is the GORM mapping of one sign_milestone row. CreatedAt /
// UpdatedAt are the v11 datetime strings; they are plain string columns (not
// time.Time), so GORM's auto-timestamp machinery never rewrites them — the
// service (AdminService.Create/Update) owns those values.
type milestoneRow struct {
	ID          int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name        string `gorm:"column:name"`
	Days        int    `gorm:"column:days"`
	Points      int64  `gorm:"column:points"`
	Icon        string `gorm:"column:icon"`
	Description string `gorm:"column:description"`
	Sort        int    `gorm:"column:sort"`
	Status      int    `gorm:"column:status"`
	CreatedAt   string `gorm:"column:created_at"`
	UpdatedAt   string `gorm:"column:updated_at"`
}

// TableName pins the v11 table name (GORM's convention would otherwise derive
// "milestone_rows").
func (milestoneRow) TableName() string { return "sign_milestone" }

func (r milestoneRow) toAdminMilestone() AdminMilestone {
	return AdminMilestone{
		ID:          r.ID,
		Name:        r.Name,
		Days:        r.Days,
		Points:      r.Points,
		Icon:        r.Icon,
		Description: r.Description,
		Sort:        r.Sort,
		Status:      r.Status,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

func fromAdminMilestone(m AdminMilestone) milestoneRow {
	return milestoneRow{
		ID:          m.ID,
		Name:        m.Name,
		Days:        m.Days,
		Points:      m.Points,
		Icon:        m.Icon,
		Description: m.Description,
		Sort:        m.Sort,
		Status:      m.Status,
		CreatedAt:   m.CreatedAt,
		UpdatedAt:   m.UpdatedAt,
	}
}

// GormAdminStore is the GORM-backed AdminStore. It is safe for concurrent use
// (each method opens its own query/tx on the shared *gorm.DB).
type GormAdminStore struct {
	db *gorm.DB
}

// NewGormAdminStore returns a GormAdminStore over db. The sign_milestone /
// sign_milestone_log tables must exist (the D18 migration), otherwise the
// methods surface the driver error.
func NewGormAdminStore(db *gorm.DB) *GormAdminStore {
	return &GormAdminStore{db: db}
}

// compile-time assertion that GormAdminStore implements AdminStore.
var _ AdminStore = (*GormAdminStore)(nil)

// List implements AdminStore: every milestone row in no particular order (the
// service applies filter/sort/pagination).
func (s *GormAdminStore) List(ctx context.Context) ([]AdminMilestone, error) {
	var rows []milestoneRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]AdminMilestone, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAdminMilestone())
	}
	return out, nil
}

// Find implements AdminStore.
func (s *GormAdminStore) Find(ctx context.Context, id int64) (*AdminMilestone, bool, error) {
	var r milestoneRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m := r.toAdminMilestone()
	return &m, true, nil
}

// Create implements AdminStore: inserts the full row and returns it with the
// database-assigned id.
func (s *GormAdminStore) Create(ctx context.Context, m AdminMilestone) (*AdminMilestone, error) {
	row := fromAdminMilestone(m)
	row.ID = 0 // let the database assign the auto-increment id
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := row.toAdminMilestone()
	return &out, nil
}

// Save implements AdminStore: rewrites the full row for id (the service has
// already resolved existence and merged the submitted fields) and returns the
// refreshed row. A map update is used so every column — including zero values
// (an empty icon/description or sort 0) — is written, matching the service's
// whole-row rewrite.
//
// The committed row is re-read after the update rather than trusting
// RowsAffected: MySQL without CLIENT_FOUND_ROWS reports 0 affected rows for a
// same-value update while the row still exists, so RowsAffected == 0 must not
// be mapped to not_found. The re-read returns the row when it still exists
// (no-op update included) and ErrAdminNotFound only when the row genuinely
// vanished (a concurrent delete raced the service's pre-check).
func (s *GormAdminStore) Save(ctx context.Context, id int64, m AdminMilestone) (*AdminMilestone, error) {
	res := s.db.WithContext(ctx).Model(&milestoneRow{}).Where("id = ?", id).Updates(map[string]interface{}{
		"name":        m.Name,
		"days":        m.Days,
		"points":      m.Points,
		"icon":        m.Icon,
		"description": m.Description,
		"sort":        m.Sort,
		"status":      m.Status,
		"created_at":  m.CreatedAt,
		"updated_at":  m.UpdatedAt,
	})
	if res.Error != nil {
		return nil, res.Error
	}

	var row milestoneRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAdminNotFound
	}
	if err != nil {
		return nil, err
	}
	out := row.toAdminMilestone()
	return &out, nil
}

// Delete implements AdminStore atomically: one transaction locks the milestone
// row (SELECT ... FOR UPDATE — emitted on MySQL; the SQLite dialector strips it
// while still serializing writers through its own write lock), then performs
// the sign_milestone_log reference check and the delete. The row lock makes two
// concurrent deletes of the same row serialize to "exactly one success, one
// not_found", and keeps the existence check, the reference check and the delete
// one unit of work. A full serialization against a *concurrent claim insert*
// (RecordClaim in milestone.go) additionally needs a foreign key on
// sign_milestone_log.milestone_id, which the D18 migration owns — out of this
// package's writable scope — so that residual race is documented, not silently
// claimed closed.
func (s *GormAdminStore) Delete(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockRow milestoneRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).Take(&lockRow).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return ErrAdminNotFound
		case err != nil:
			return err
		}

		var refs int64
		if err := tx.Table("sign_milestone_log").Where("milestone_id = ?", id).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return ErrMilestoneInUse
		}

		return tx.Where("id = ?", id).Delete(&milestoneRow{}).Error
	})
}
