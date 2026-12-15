package sites

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Invalidator is the cache-invalidation boundary shared by DomainService and
// SiteService. v11 calls DomainResolver::invalidate() (CacheKey::bumpDomain)
// after every `domain` write; the production implementation is the
// WhitelistCache in whitelist.go, and a failure is propagated (v11's
// bumpDomain is a write path that does not swallow errors).
type Invalidator interface {
	Invalidate(ctx context.Context) error
}

// Store is the persistence boundary for the domain/site CRUD slice. The GORM
// adapter below is the production implementation; tests back it with SQLite.
//
// Contract notes mirroring v11:
//   - CreateDomain/UpdateDomain map the `uk_domain` unique-index violation to
//     ErrDomainDuplicate (v11 catches think DuplicateException);
//   - FindDomain/FindSite return (nil, nil) for a missing row; the service
//     maps that to ErrNotFound after an explicit findOrFail;
//   - DeleteSite removes the site row AND, in the same transaction, every
//     domain row bound to it (bind_type ∈ {site, mobile}, bind_id = id),
//     mirroring v11 SiteService::delete (issue #830).
type Store interface {
	// --- domain ---
	FindDomain(ctx context.Context, id int64) (*Domain, error)
	CreateDomain(ctx context.Context, d *Domain) (*Domain, error)
	UpdateDomain(ctx context.Context, d *Domain) (*Domain, error)
	DeleteDomain(ctx context.Context, id int64) error
	ListDomains(ctx context.Context, page, perPage int) ([]Domain, int64, error)
	// ListEnabledDomains returns status=1 rows ordered sort ASC, id ASC — the
	// exact shape DomainResolver::loadWhitelist feeds the whitelist map.
	ListEnabledDomains(ctx context.Context) ([]Domain, error)

	// --- bind target existence (no foreign keys; v11 checks in service) ---
	SiteExists(ctx context.Context, id int64) (bool, error)
	TypeExists(ctx context.Context, id int64) (bool, error)
	TopicExists(ctx context.Context, id int64) (bool, error)

	// --- site ---
	FindSite(ctx context.Context, id int64) (*Site, error)
	CreateSite(ctx context.Context, s *Site) (*Site, error)
	UpdateSite(ctx context.Context, s *Site) (*Site, error)
	DeleteSite(ctx context.Context, id int64) error
	ListSites(ctx context.Context, page, perPage int) ([]Site, int64, error)
}

// gormStore is the GORM-backed Store over the `domain` / `site` tables.
type gormStore struct{ db *gorm.DB }

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) Store { return &gormStore{db: db} }

func (s *gormStore) FindDomain(ctx context.Context, id int64) (*Domain, error) {
	var d Domain
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *gormStore) CreateDomain(ctx context.Context, d *Domain) (*Domain, error) {
	if err := s.db.WithContext(ctx).Create(d).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDomainDuplicate
		}
		return nil, err
	}
	return d, nil
}

func (s *gormStore) UpdateDomain(ctx context.Context, d *Domain) (*Domain, error) {
	err := s.db.WithContext(ctx).Model(&Domain{}).Where("id = ?", d.ID).
		Select("domain", "bind_type", "bind_id", "status", "sort", "updated_at").
		Updates(map[string]any{
			"domain":     d.Domain,
			"bind_type":  d.BindType,
			"bind_id":    d.BindID,
			"status":     d.Status,
			"sort":       d.Sort,
			"updated_at": time.Now(),
		}).Error
	if isUniqueViolation(err) {
		return nil, ErrDomainDuplicate
	}
	if err != nil {
		return nil, err
	}
	return s.FindDomain(ctx, d.ID)
}

// isUniqueViolation reports whether err is the `uk_domain` unique-index
// conflict. The driver translates it to gorm.ErrDuplicatedKey when the GORM
// config enables TranslateError; the string checks cover the raw driver error
// (sqlite "UNIQUE constraint failed") and the MySQL 1062 "Duplicate entry"
// text when translation is off — the same belt-and-braces approach the points
// ledger's GORM store uses.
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

func (s *gormStore) DeleteDomain(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Where("id = ?", id).Delete(&Domain{}).Error
}

func (s *gormStore) ListDomains(ctx context.Context, page, perPage int) ([]Domain, int64, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&Domain{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []Domain
	if err := s.db.WithContext(ctx).Order("sort ASC, id ASC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

func (s *gormStore) ListEnabledDomains(ctx context.Context) ([]Domain, error) {
	var rows []Domain
	if err := s.db.WithContext(ctx).
		Where("status = ?", 1).
		Order("sort ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *gormStore) SiteExists(ctx context.Context, id int64) (bool, error) {
	return s.countByID(ctx, "site", id)
}

func (s *gormStore) TypeExists(ctx context.Context, id int64) (bool, error) {
	return s.countByID(ctx, "type", id)
}

func (s *gormStore) TopicExists(ctx context.Context, id int64) (bool, error) {
	return s.countByID(ctx, "topic", id)
}

func (s *gormStore) countByID(ctx context.Context, table string, id int64) (bool, error) {
	var n int64
	if err := s.db.WithContext(ctx).Table(table).Where("id = ?", id).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *gormStore) FindSite(ctx context.Context, id int64) (*Site, error) {
	var st Site
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&st).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *gormStore) CreateSite(ctx context.Context, st *Site) (*Site, error) {
	if err := s.db.WithContext(ctx).Create(st).Error; err != nil {
		return nil, err
	}
	return st, nil
}

func (s *gormStore) UpdateSite(ctx context.Context, st *Site) (*Site, error) {
	err := s.db.WithContext(ctx).Model(&Site{}).Where("id = ?", st.ID).
		Select("name", "keywords", "description", "template_dir", "mob_template_dir",
			"ads_dir", "map_dir", "html_dir", "status", "sort", "updated_at").
		Updates(map[string]any{
			"name":             st.Name,
			"keywords":         st.Keywords,
			"description":      st.Description,
			"template_dir":     st.TemplateDir,
			"mob_template_dir": st.MobTemplateDir,
			"ads_dir":          st.AdsDir,
			"map_dir":          st.MapDir,
			"html_dir":         st.HTMLDir,
			"status":           st.Status,
			"sort":             st.Sort,
			"updated_at":       time.Now(),
		}).Error
	if err != nil {
		return nil, err
	}
	return s.FindSite(ctx, st.ID)
}

func (s *gormStore) DeleteSite(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bind_type IN ? AND bind_id = ?", []string{"site", "mobile"}, id).
			Delete(&Domain{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&Site{}).Error
	})
}

func (s *gormStore) ListSites(ctx context.Context, page, perPage int) ([]Site, int64, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&Site{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []Site
	if err := s.db.WithContext(ctx).Order("sort ASC, id ASC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
