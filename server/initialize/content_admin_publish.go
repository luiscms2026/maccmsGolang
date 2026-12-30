package initialize

import (
	"context"
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/builder/templateads"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/builder/templatefile"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/builder/templatelist"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/sitemaps"
	siteapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/sites"
	ads "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templateads"
	templates "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatelist"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/config"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/siteimport"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemapbuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func mountPublishing(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor, inv actorWriteInvalidator, store storage.ObjectStore) {
	siteStore := sites.NewStore(db)
	var cache sites.Cache
	if inv.valkey != nil {
		cache = sites.NewRedisCache(inv.valkey)
	}
	whitelist := sites.NewWhitelistCache(cache, siteStore, "")
	siteGroup := group.Group("", inv.afterWrite("site"))
	siteapi.InitDomainsRouter(siteGroup, siteapi.NewDomainApi(sites.NewDomainService(siteStore, whitelist), actor))
	siteapi.InitSitesRouter(siteGroup, siteapi.NewSiteApi(sites.NewSiteService(siteStore, whitelist), siteimport.NewSiteImportExportService(siteimport.NewStore(db), whitelist), actor))
	if store == nil {
		return
	}
	publisher := group.Group("", inv.afterWrite("template"))
	packages := templatepkg.New(store)
	list := templates.New(store)
	listing := templatelist.NewTemplateListApi(list, actor)
	templatelist.InitTemplateListRouter(publisher, listing)
	listing.RegisterLifecycle(publisher, list, db)
	templatefile.InitTemplateFileRouter(publisher, templatefile.NewTemplateFileApi(packages, actor))
	templateads.InitTemplateAdsRouter(publisher, templateads.NewTemplateAdsApi(ads.New(packages, nil, nil), actor))
	trigger := schedule.NewService(schedule.DefaultRegistry(), schedule.NewGormStore(db), schedule.NewValkeyEnqueuerFromRedis(inv.valkey, ""))
	sitemaps.InitSitemapsRouter(group, sitemaps.NewSitemapsApi(newAdminSitemap(db, store), trigger, actor))
}

type sitemapStore struct{ storage.ObjectStore }

func (store sitemapStore) Write(ctx context.Context, key string, data []byte) error {
	return store.Put(ctx, key, data)
}
func (store sitemapStore) Read(ctx context.Context, key string) ([]byte, error) {
	data, err := store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, sitemapbuild.ErrNotFound
	}
	return data, err
}

type sitemapRows struct{ db *gorm.DB }

func newAdminSitemap(db *gorm.DB, store storage.ObjectStore) *sitemapbuild.Service {
	rows := sitemapRows{db}
	return sitemapbuild.New(pagewire.ConfiguredURLRules(db), rows, rows, sitemapStore{store}, sitemapbuild.Config{})
}
func (rows sitemapRows) Rows(ctx context.Context) ([]seo.DomainRow, error) {
	var result []seo.DomainRow
	err := rows.db.WithContext(ctx).Table("domain").Select("domain,bind_type,bind_id").Where("status=1").Order("sort,id").Find(&result).Error
	return result, err
}
func (rows sitemapRows) SiteURL(ctx context.Context) (string, error) {
	snapshot, err := config.NewLoader(rows.db).Load(ctx)
	return snapshot.SiteURL, err
}
func (rows sitemapRows) MainDomain(ctx context.Context) (string, error) {
	return sites.NewMainDomainProvider(rows).MainDomain(ctx)
}
func (rows sitemapRows) TypeRow(ctx context.Context, id int64) (sitemapbuild.TypeRow, bool, error) {
	var row sitemapbuild.TypeRow
	result := rows.db.WithContext(ctx).Table("type").Select("id,en").Where("id=? AND status=1", id).Find(&row)
	return row, result.RowsAffected == 1, result.Error
}
func (rows sitemapRows) TopicRow(ctx context.Context, id int64) (sitemapbuild.TopicRow, bool, error) {
	var row sitemapbuild.TopicRow
	result := rows.db.WithContext(ctx).Table("topic").Select("id,en").Where("id=? AND status=1 AND recycled_at IS NULL", id).Find(&row)
	return row, result.RowsAffected == 1, result.Error
}
func (rows sitemapRows) WalkTypes(ctx context.Context, visit func(sitemapbuild.TypeRow) error) error {
	var items []sitemapbuild.TypeRow
	return rows.db.WithContext(ctx).Table("type").Select("id,en").Where("status=1").FindInBatches(&items, 500, func(_ *gorm.DB, _ int) error {
		for _, item := range items {
			if err := visit(item); err != nil {
				return err
			}
		}
		return nil
	}).Error
}
func (rows sitemapRows) WalkVods(ctx context.Context, typeID *int64, visit func(sitemapbuild.VodRow) error) error {
	query := rows.db.WithContext(ctx).Table("vod").Select("id,en,type_id").Where("status=1 AND recycled_at IS NULL")
	if typeID != nil {
		query = query.Where("type_id=?", *typeID)
	}
	var items []sitemapbuild.VodRow
	return query.FindInBatches(&items, 500, func(_ *gorm.DB, _ int) error {
		for _, item := range items {
			if err := visit(item); err != nil {
				return err
			}
		}
		return nil
	}).Error
}
