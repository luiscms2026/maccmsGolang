package siteimport

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"gorm.io/gorm"
)

// Store is the persistence boundary for the site import/export slice. It
// reuses the sites.Site / sites.Domain models (single schema source of truth)
// but declares its own, narrower surface: the import/export flow needs
// list-all / find-by-domain / bound-domain / transactional-delete operations
// that the CRUD-only sites.Store does not expose, and the sites package is
// outside this task's writable path. The GORM adapter below is the production
// implementation; tests back it with SQLite.
//
// Contract notes mirroring v11 SiteImportExportService:
//   - ListSitesAll / ListBoundDomains order rows exactly like the PHP queries
//     (sort ASC, id ASC; domains additionally bind_type ASC, sort ASC, id ASC);
//   - FindDomainByName / FindSite return (nil, nil) for a missing row;
//   - CreateDomain maps the `uk_domain` unique-index violation to
//     sites.ErrDomainDuplicate (v11 catches think DuplicateException);
//   - DeleteSiteAndDomains removes the site row AND, in the same transaction,
//     every domain row bound to it (bind_type ∈ {site, mobile});
//   - Transaction runs fn inside one DB transaction; the Store passed to fn
//     is bound to the same transaction (Import runs its whole upsert+delete
//     batch through it).
type Store interface {
	ListSitesAll(ctx context.Context) ([]sites.Site, error)
	FindSite(ctx context.Context, id int64) (*sites.Site, error)
	CreateSite(ctx context.Context, s *sites.Site) (*sites.Site, error)
	UpdateSite(ctx context.Context, s *sites.Site) (*sites.Site, error)
	FindDomainByName(ctx context.Context, domain string) (*sites.Domain, error)
	ListBoundDomains(ctx context.Context, siteID int64) ([]sites.Domain, error)
	CreateDomain(ctx context.Context, d *sites.Domain) (*sites.Domain, error)
	DeleteSiteAndDomains(ctx context.Context, siteID int64) error
	Transaction(ctx context.Context, fn func(Store) error) error
}

// gormStore is the GORM-backed Store over the `site` / `domain` tables.
type gormStore struct{ db *gorm.DB }

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) Store { return &gormStore{db: db} }

func (s *gormStore) ListSitesAll(ctx context.Context) ([]sites.Site, error) {
	var rows []sites.Site
	err := s.db.WithContext(ctx).Order("sort ASC, id ASC").Find(&rows).Error
	return rows, err
}

func (s *gormStore) FindSite(ctx context.Context, id int64) (*sites.Site, error) {
	var st sites.Site
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&st).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *gormStore) CreateSite(ctx context.Context, st *sites.Site) (*sites.Site, error) {
	if err := s.db.WithContext(ctx).Create(st).Error; err != nil {
		return nil, err
	}
	return st, nil
}

func (s *gormStore) UpdateSite(ctx context.Context, st *sites.Site) (*sites.Site, error) {
	err := s.db.WithContext(ctx).Model(&sites.Site{}).Where("id = ?", st.ID).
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

func (s *gormStore) FindDomainByName(ctx context.Context, domain string) (*sites.Domain, error) {
	var d sites.Domain
	err := s.db.WithContext(ctx).Where("domain = ?", domain).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *gormStore) ListBoundDomains(ctx context.Context, siteID int64) ([]sites.Domain, error) {
	var rows []sites.Domain
	err := s.db.WithContext(ctx).
		Where("bind_type IN ? AND bind_id = ?", []string{"site", "mobile"}, siteID).
		Order("bind_type ASC, sort ASC, id ASC").
		Find(&rows).Error
	return rows, err
}

func (s *gormStore) CreateDomain(ctx context.Context, d *sites.Domain) (*sites.Domain, error) {
	if err := s.db.WithContext(ctx).Create(d).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, sites.ErrDomainDuplicate
		}
		return nil, err
	}
	return d, nil
}

func (s *gormStore) DeleteSiteAndDomains(ctx context.Context, siteID int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bind_type IN ? AND bind_id = ?", []string{"site", "mobile"}, siteID).
			Delete(&sites.Domain{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", siteID).Delete(&sites.Site{}).Error
	})
}

func (s *gormStore) Transaction(ctx context.Context, fn func(Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&gormStore{db: tx})
	})
}

// isUniqueViolation reports whether err is the `uk_domain` unique-index
// conflict (the same belt-and-braces approach the sites GORM store uses:
// gorm.ErrDuplicatedKey when TranslateError is on, raw driver text otherwise).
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
