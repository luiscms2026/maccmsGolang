package roles

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// roleRow is the GORM shape of the `role` table (see
// server/service/schema/actor for the owning migration 20260910000007; the
// recycled_at column comes from 20260912000001_add_recycled_at_to_actor_role).
// The table carries no GORM deleted_at soft-delete column: the domain recycles
// via `recycled_at`.
type roleRow struct {
	ID         uint32     `gorm:"column:id;primaryKey;autoIncrement"`
	VodID      uint32     `gorm:"column:vod_id"`
	ActorID    uint32     `gorm:"column:actor_id"`
	ActorName  string     `gorm:"column:actor_name"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Status     uint8      `gorm:"column:status"`
	IsLocked   uint8      `gorm:"column:is_locked"`
	Letter     string     `gorm:"column:letter"`
	Color      string     `gorm:"column:color"`
	Remarks    string     `gorm:"column:remarks"`
	Pic        string     `gorm:"column:pic"`
	Sort       uint32     `gorm:"column:sort"`
	Level      uint32     `gorm:"column:level"`
	Hits       uint32     `gorm:"column:hits"`
	HitsDay    uint32     `gorm:"column:hits_day"`
	HitsWeek   uint32     `gorm:"column:hits_week"`
	HitsMonth  uint32     `gorm:"column:hits_month"`
	Score      float64    `gorm:"column:score"`
	ScoreAll   uint32     `gorm:"column:score_all"`
	ScoreNum   uint32     `gorm:"column:score_num"`
	Up         uint32     `gorm:"column:up"`
	Down       uint32     `gorm:"column:down"`
	Tpl        string     `gorm:"column:tpl"`
	JumpURL    string     `gorm:"column:jump_url"`
	Content    *string    `gorm:"column:content"`
	HitsAt     *time.Time `gorm:"column:hits_at"`
	MadeAt     *time.Time `gorm:"column:made_at"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// TableName pins the model to v11's role table name.
func (roleRow) TableName() string { return "role" }

// roleI18nRow is the GORM shape of the `role_i18n` table (the three
// translatable columns name/remarks/content).
type roleI18nRow struct {
	RoleID    uint32     `gorm:"column:role_id;primaryKey"`
	Lang      string     `gorm:"column:lang;primaryKey"`
	Name      string     `gorm:"column:name"`
	Remarks   string     `gorm:"column:remarks"`
	Content   *string    `gorm:"column:content"`
	Status    uint8      `gorm:"column:status"`
	Source    string     `gorm:"column:source"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's role_i18n table name.
func (roleI18nRow) TableName() string { return "role_i18n" }

// vodRow / actorRow are the minimal shapes for the existence hooks.
type vodRow struct {
	ID uint32 `gorm:"column:id;primaryKey"`
}

func (vodRow) TableName() string { return "vod" }

type actorRow struct {
	ID uint32 `gorm:"column:id;primaryKey"`
}

func (actorRow) TableName() string { return "actor" }

// GormStore is the GORM RoleStore + RoleContentStore adapter over the real
// `role` table and its related tables. A nil db fails closed.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a RoleStore (and RoleContentStore) backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertions.
var (
	_ RoleStore        = (*GormStore)(nil)
	_ RoleContentStore = (*GormStore)(nil)
)

// errMissingDependency is the closed failure for a nil db.
var errMissingDependency = errors.New("roles: gorm store missing database dependency")

// NewVodExists returns a VodExists over the real `vod` table.
func NewVodExists(db *gorm.DB) VodExists {
	return func(ctx context.Context, id uint32) (bool, error) {
		if db == nil {
			return false, errMissingDependency
		}
		var count int64
		err := db.WithContext(ctx).Model(&vodRow{}).Where("id = ?", id).Count(&count).Error
		return count > 0, err
	}
}

// NewActorExists returns an ActorExists over the real `actor` table.
func NewActorExists(db *gorm.DB) ActorExists {
	return func(ctx context.Context, id uint32) (bool, error) {
		if db == nil {
			return false, errMissingDependency
		}
		var count int64
		err := db.WithContext(ctx).Model(&actorRow{}).Where("id = ?", id).Count(&count).Error
		return count > 0, err
	}
}

// Find implements RoleStore.
func (s *GormStore) Find(ctx context.Context, id uint32) (*Role, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var row roleRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fromRoleRow(&row), nil
}

// List implements RoleStore: applies the recycle visibility, the vod_id/
// status/level filters and the v11 ordering (vod_id → sort ASC,id ASC; else
// updated_at DESC,id DESC), returning all matching rows (the Manager slices).
func (s *GormStore) List(ctx context.Context, q ListQuery) ([]Role, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	db := s.db.WithContext(ctx).Model(&roleRow{})
	if q.Recycle {
		db = db.Where("recycled_at IS NOT NULL")
	} else {
		db = db.Where("recycled_at IS NULL")
	}
	if q.VodID != nil {
		db = db.Where("vod_id = ?", *q.VodID)
	}
	if q.Status != nil {
		db = db.Where("status = ?", *q.Status)
	}
	if q.Level != nil {
		db = db.Where("level = ?", *q.Level)
	}
	if q.VodID != nil {
		db = db.Order("sort ASC").Order("id ASC")
	} else {
		db = db.Order("updated_at DESC").Order("id DESC")
	}

	var rows []roleRow
	if err := db.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Role, 0, len(rows))
	for i := range rows {
		out = append(out, *fromRoleRow(&rows[i]))
	}
	return out, nil
}

// Insert implements RoleStore.
func (s *GormStore) Insert(ctx context.Context, r Role) (uint32, error) {
	if s == nil || s.db == nil {
		return 0, errMissingDependency
	}
	row := toRoleRow(&r)
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// Update implements RoleStore (main table only).
func (s *GormStore) Update(ctx context.Context, id uint32, r Role) error {
	if s == nil || s.db == nil {
		return errMissingDependency
	}
	row := toRoleRow(&r)
	return s.db.WithContext(ctx).Model(&roleRow{}).Where("id = ?", id).Updates(updatesOf(row)).Error
}

// I18n implements RoleContentStore.
func (s *GormStore) I18n(ctx context.Context, id uint32) (map[string]I18nRow, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var rows []roleI18nRow
	if err := s.db.WithContext(ctx).Where("role_id = ?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]I18nRow, len(rows))
	for i := range rows {
		out[rows[i].Lang] = I18nRow{Name: rows[i].Name, Remarks: rows[i].Remarks, Content: strFromPtr(rows[i].Content)}
	}
	return out, nil
}

// InsertWithI18n implements RoleContentStore: inserts the main row plus its
// role_i18n rows in ONE transaction.
func (s *GormStore) InsertWithI18n(ctx context.Context, r Role, i18n map[string]*I18nRow) (uint32, error) {
	if s == nil || s.db == nil {
		return 0, errMissingDependency
	}
	row := toRoleRow(&r)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return writeI18n(tx, row.ID, i18n)
	})
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}

// UpdateWithI18n implements RoleContentStore: rewrites the main row and
// writes/deletes the submitted role_i18n languages in ONE transaction.
func (s *GormStore) UpdateWithI18n(ctx context.Context, id uint32, r Role, i18n map[string]*I18nRow) error {
	if s == nil || s.db == nil {
		return errMissingDependency
	}
	row := toRoleRow(&r)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&roleRow{}).Where("id = ?", id).Updates(updatesOf(row)).Error; err != nil {
			return err
		}
		return writeI18n(tx, id, i18n)
	})
}

// writeI18n upserts (or deletes, when nil) the submitted role_i18n languages
// inside the caller's transaction, mirroring v11 ContentI18nRepository::write.
func writeI18n(tx *gorm.DB, roleID uint32, i18n map[string]*I18nRow) error {
	if i18n == nil {
		return nil
	}
	for lang, r := range i18n {
		if r == nil {
			if err := tx.Exec("DELETE FROM role_i18n WHERE role_id = ? AND lang = ?", roleID, lang).Error; err != nil {
				return err
			}
			continue
		}
		row := roleI18nRow{
			RoleID:    roleID,
			Lang:      lang,
			Name:      r.Name,
			Remarks:   r.Remarks,
			Content:   &r.Content,
			Status:    1,
			Source:    "manual",
			UpdatedAt: timeToPtr(time.Now()),
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "role_id"}, {Name: "lang"}},
			DoUpdates: clause.AssignmentColumns([]string{"name", "remarks", "content", "status", "source", "updated_at"}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// ——— mapping helpers ———

func toRoleRow(r *Role) *roleRow {
	content := r.Content
	return &roleRow{
		ID:         r.ID,
		VodID:      r.VodID,
		ActorID:    r.ActorID,
		ActorName:  r.ActorName,
		Name:       r.Name,
		En:         r.En,
		Status:     uint8(r.Status),
		IsLocked:   uint8(r.IsLocked),
		Letter:     r.Letter,
		Color:      r.Color,
		Remarks:    r.Remarks,
		Pic:        r.Pic,
		Sort:       r.Sort,
		Level:      r.Level,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		Score:      float64(r.Score),
		ScoreAll:   r.ScoreAll,
		ScoreNum:   r.ScoreNum,
		Up:         r.Up,
		Down:       r.Down,
		Tpl:        r.Tpl,
		JumpURL:    r.JumpURL,
		Content:    &content,
		HitsAt:     cloneTime(r.HitsAt),
		MadeAt:     cloneTime(r.MadeAt),
		CreatedAt:  timeToPtr(r.CreatedAt),
		UpdatedAt:  timeToPtr(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

func fromRoleRow(r *roleRow) *Role {
	return &Role{
		ID:         r.ID,
		VodID:      r.VodID,
		ActorID:    r.ActorID,
		ActorName:  r.ActorName,
		Name:       r.Name,
		En:         r.En,
		Status:     uint32(r.Status),
		IsLocked:   uint32(r.IsLocked),
		Letter:     r.Letter,
		Color:      r.Color,
		Remarks:    r.Remarks,
		Pic:        r.Pic,
		Sort:       r.Sort,
		Level:      r.Level,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		Score:      float32(r.Score),
		ScoreAll:   r.ScoreAll,
		ScoreNum:   r.ScoreNum,
		Up:         r.Up,
		Down:       r.Down,
		Tpl:        r.Tpl,
		JumpURL:    r.JumpURL,
		Content:    strFromPtr(r.Content),
		HitsAt:     cloneTime(r.HitsAt),
		MadeAt:     cloneTime(r.MadeAt),
		CreatedAt:  timeVal(r.CreatedAt),
		UpdatedAt:  timeVal(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

func updatesOf(row *roleRow) map[string]any {
	return map[string]any{
		"vod_id":     row.VodID,
		"actor_id":   row.ActorID,
		"actor_name": row.ActorName,
		"name":       row.Name,
		"en":         row.En,
		"status":     row.Status,
		"is_locked":  row.IsLocked,
		"letter":     row.Letter,
		"color":      row.Color,
		"remarks":    row.Remarks,
		"pic":        row.Pic,
		"sort":       row.Sort,
		"level":      row.Level,
		"tpl":        row.Tpl,
		"jump_url":   row.JumpURL,
		"content":    row.Content,
		"made_at":    row.MadeAt,
		"updated_at": row.UpdatedAt,
	}
}

func strFromPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func timeToPtr(t time.Time) *time.Time { return &t }

func timeVal(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
