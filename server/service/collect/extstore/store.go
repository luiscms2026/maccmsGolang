package extstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GormStore adapts extprovider.Store to a *gorm.DB over the real
// `ext_provider` table (with its uk_code unique key). It is the production
// replacement for extprovider.MemoryStore.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Compile-time assertion that GormStore satisfies extprovider.Store.
var _ extprovider.Store = (*GormStore)(nil)

// EnsureSchema creates the ext_provider / ext_sync_job / ext_sync_log tables if
// they are absent. It is idempotent (AutoMigrate) and safe to call on every
// startup. It is NOT wired into the central migration registry — that wiring is
// the integrator's concern; this function is the bootstrap hook they register.
func EnsureSchema(db *gorm.DB) error {
	return db.AutoMigrate(&ExtProviderModel{}, &ExtSyncJobModel{}, &ExtSyncLogModel{})
}

// Find implements extprovider.Store: one raw ext_provider row by id (plaintext
// Conf.AppKey), or ErrNotFound when it does not exist.
func (s *GormStore) Find(ctx context.Context, id int64) (*extprovider.Row, error) {
	var m ExtProviderModel
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, extprovider.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return m.toRow(), nil
}

// Insert implements extprovider.Store: it persists a new row and returns its
// assigned id. A uk_code unique-key violation is mapped to ErrCodeConflict
// (v11 catches think DuplicateException), which the service translates to
// validation_failed (422).
func (s *GormStore) Insert(ctx context.Context, row extprovider.Row) (int64, error) {
	m := modelFromRow(row)
	if err := s.db.WithContext(ctx).Create(&m).Error; err != nil {
		if isUniqueViolation(err) {
			return 0, extprovider.ErrCodeConflict
		}
		return 0, err
	}
	return m.ID, nil
}

// Update implements extprovider.Store: it writes only the non-nil fields of
// patch, or returns ErrNotFound when the row does not exist. The adapter owns
// updated_at and runs the whole read-merge-write inside one transaction with a
// row lock (SELECT ... FOR UPDATE), mirroring v11 DeadlockRetry + transaction
// + lock(true). A defensive code change that collides with another row's code
// is mapped to ErrCodeConflict (the service never rewrites code, but a stray
// caller must not corrupt the unique key).
func (s *GormStore) Update(ctx context.Context, id int64, patch extprovider.Write) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m ExtProviderModel
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).First(&m).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return extprovider.ErrNotFound
		}
		if err != nil {
			return err
		}

		updates := make(map[string]any, 6)
		if patch.Code != nil {
			updates["code"] = *patch.Code
		}
		if patch.Name != nil {
			updates["name"] = *patch.Name
		}
		if patch.Enabled != nil {
			updates["enabled"] = *patch.Enabled
		}
		if patch.Type != nil {
			updates["type"] = *patch.Type
		}
		if patch.Conf != nil {
			conf := extprovider.Conf(m.Conf)
			applyConfPatch(&conf, patch.Conf)
			updates["conf"] = confJSON(conf)
		}
		if len(updates) == 0 {
			return nil
		}
		updates["updated_at"] = time.Now()

		if err := tx.Model(&ExtProviderModel{}).Where("id = ?", id).
			Updates(updates).Error; err != nil {
			if isUniqueViolation(err) {
				return extprovider.ErrCodeConflict
			}
			return err
		}
		return nil
	})
}

// Delete implements extprovider.Store: it removes the row, or returns
// ErrNotFound when it does not exist.
func (s *GormStore) Delete(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&ExtProviderModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return extprovider.ErrNotFound
	}
	return nil
}

// List implements extprovider.Store: it returns the rows ordered by id asc
// (v11 order('id','asc')), paginated (page is 1-based), and the total count.
func (s *GormStore) List(ctx context.Context, page, perPage int) ([]extprovider.Row, int64, error) {
	q := s.db.WithContext(ctx).Model(&ExtProviderModel{})
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page, perPage = normalizePage(page, perPage)
	var models []ExtProviderModel
	if err := q.Order("id asc").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&models).Error; err != nil {
		return nil, 0, err
	}

	rows := make([]extprovider.Row, 0, len(models))
	for i := range models {
		rows = append(rows, *models[i].toRow())
	}
	return rows, total, nil
}

// toRow converts a model into the extprovider.Row representation, formatting
// the datetime columns back to the v11 "Y-m-d H:i:s" strings.
func (m *ExtProviderModel) toRow() *extprovider.Row {
	return &extprovider.Row{
		ID:        m.ID,
		Code:      m.Code,
		Name:      m.Name,
		Enabled:   int(m.Enabled),
		Type:      m.Type,
		Conf:      extprovider.Conf(m.Conf),
		CreatedAt: formatTime(m.CreatedAt),
		UpdatedAt: formatTime(m.UpdatedAt),
	}
}

// modelFromRow converts an extprovider.Row into the GORM model, setting the
// created/updated timestamps to now (the v11 insert path writes date('Y-m-d
// H:i:s') for both). Conf.AppKey is stored verbatim (plaintext); masking is the
// service's format() concern.
func modelFromRow(row extprovider.Row) ExtProviderModel {
	now := time.Now()
	return ExtProviderModel{
		Code:      row.Code,
		Name:      row.Name,
		Enabled:   uint8(row.Enabled),
		Type:      row.Type,
		Conf:      confJSON(row.Conf),
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// applyConfPatch writes the non-nil ConfWrite fields into conf, mirroring the
// extprovider partial-update semantics for the conf JSON column (the service
// always submits a complete Conf; this handles a stray partial patch too).
func applyConfPatch(conf *extprovider.Conf, p *extprovider.ConfWrite) {
	if p.URL != nil {
		conf.URL = *p.URL
	}
	if p.Mid != nil {
		conf.Mid = *p.Mid
	}
	if p.AppID != nil {
		conf.AppID = *p.AppID
	}
	if p.AppKey != nil {
		conf.AppKey = *p.AppKey
	}
	if p.Param != nil {
		conf.Param = *p.Param
	}
	if p.CollectType != nil {
		conf.CollectType = *p.CollectType
	}
	if p.Remark != nil {
		conf.Remark = *p.Remark
	}
}

// formatTime renders a time.Time as the v11 datetime string, or "" for the
// zero time (SQL NULL datetime).
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(v11TimeLayout)
}

// normalizePage clamps a 1-based page/perPage to sane bounds (the same
// defensive defaults extprovider.MemoryStore applies).
func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}

// isUniqueViolation reports whether err is the uk_code unique-index conflict
// (belt-and-braces like the sites/siteimport GORM stores: gorm.ErrDuplicatedKey
// when TranslateError is on, raw driver text otherwise).
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") ||
		strings.Contains(s, "Duplicate entry")
}
