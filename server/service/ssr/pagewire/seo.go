package pagewire

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentseo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedisplay"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/config"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"gorm.io/gorm"
)

// themeSEO runs on the authorized projection before the cache lookup.
func themeSEO(db *gorm.DB) func(context.Context, *resolve.Site, *resolve.Page, metadata.Theme) (string, error) {
	diskURL := uploadPrefix()
	return func(ctx context.Context, site *resolve.Site, p *resolve.Page, t metadata.Theme) (string, error) {
		q := db.WithContext(ctx)
		t.Pack = p.Language.Theme
		if site != nil {
			t.Site.Description = site.Description
			t.Site.Keywords = site.Keywords
		}
		images := imageurl.Defaults()
		images.DiskURL = diskURL
		inject, err := loadThemeSettings(q, &t, &images)
		if err != nil {
			return "", err
		}
		if t.Item.ID == 0 && t.Module != "" && t.ModuleSEO.Title != "" && strings.HasSuffix(p.Template, "/"+t.Module+"_index") {
			p.Title = t.ModuleSEO.Title
		}
		if t.Module == "actor" && t.Item.ID == 0 {
			if t.ModuleSEO.Description == "" {
				t.ModuleSEO.Description = p.Description
			}
			if t.ModuleSEO.Keywords == "" {
				t.ModuleSEO.Keywords = p.Keywords
			}
			if t.Pack == "default" && t.ModuleSEO.Title != "" {
				p.Title = t.ModuleSEO.Title
			}
		}
		if err := loadItemMeta(q, p, &t, inject); err != nil {
			return "", err
		}
		if p.Canonical != "" {
			t.Canonical = p.Canonical
		} else if t.Item.ID > 0 && p.Language.Lang != p.Language.Default && t.Canonical != "" {
			t.Canonical = "/" + p.Language.Lang + t.Canonical
		}
		// Layout links stay relative. Only Theme.Build uses site.url for social addresses.
		p.Canonical = t.Canonical
		images.SiteURL = t.SiteURL
		projectImages(imageurl.New(images), &p.Data, &t)
		if t.Item.ID > 0 && p.Data.Actors == nil {
			p.Data.ID = t.Item.ID
			p.Data.Name = t.Item.Name
			p.Data.Blurb = metadata.Plain(t.Item.Blurb)
		}
		head := t.Build()
		p.DocumentTitle, p.Description, p.Keywords, p.Social = head.Title, head.Description, head.Keywords, head.Social
		// Reclassification can remove a work or blank its role credit even
		// when the exclusion set itself did not change.
		if a := p.Data.Actors; a != nil {
			a.SiteName = t.Site.Title
			if a.Actor != nil {
				p.Title = head.Title
			}
		}
		// A hot switch or changed result must not replay stale metadata. Vary
		// the template component symmetrically for cache reads and writes.
		data, err := json.Marshal([]any{
			t.Site.Title, images, visibility.From(ctx), p,
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%x", sha256.Sum256(data)), nil
	}
}

// Select only display fields and the switch, never providers or prompts.
func loadThemeSettings(q *gorm.DB, t *metadata.Theme, images *imageurl.Config) (bool, error) {
	var rows []config.Row
	err := q.Select("scope", "name", "value").Where(`(scope='site' AND name IN ?)
 OR (scope='upload' AND name IN ?)
 OR (scope='ai_seo' AND name='template_inject') OR (scope='seo' AND name IN ?)`,
		[]string{"name", "url", "description", "keywords", "install_dir"},
		[]string{"protocol", "mode", "remoteurl", "img_key", "img_api"}, []string{t.Module + "_des", t.Module + "_key", t.Module + "_name"}).Find(&rows).Error
	if err != nil {
		return false, err
	}
	inject := false
	t.Site.Title = "maccms"
	for _, r := range rows {
		switch r.Scope + "." + r.Name {
		case "site.install_dir":
			images.InstallDir = strValue(r.Value)
		case "upload.protocol":
			images.Protocol = strValue(r.Value)
		case "upload.mode":
			images.Mode = strValue(r.Value)
		case "upload.remoteurl":
			images.RemoteURL = strValue(r.Value)
		case "upload.img_key":
			images.ImgKey = strValue(r.Value)
		case "upload.img_api":
			images.ImgAPI = strValue(r.Value)
		case "site.url":
			t.SiteURL = strValue(r.Value)
		case "site.name":
			t.Site.Title = strValue(r.Value)
		case "site.keywords":
			if t.Site.Keywords == "" {
				t.Site.Keywords = strValue(r.Value)
			}
		case "site.description":
			if t.Site.Description == "" {
				t.Site.Description = strValue(r.Value)
			}
		case "ai_seo.template_inject":
			inject = strings.TrimSpace(r.Value) == "true"
		case "seo." + t.Module + "_key":
			t.ModuleSEO.Keywords = strValue(r.Value)
		case "seo." + t.Module + "_des":
			t.ModuleSEO.Description = strValue(r.Value)
		case "seo." + t.Module + "_name":
			t.ModuleSEO.Title = strValue(r.Value)
		}
	}
	if t.Pack == "kanju" || t.ThemeSlot() == "" {
		return inject, nil
	}
	var display themedisplay.Config
	if err := q.Select("seos_json").Where("id=?", themedisplay.RowID).Limit(1).Find(&display).Error; err != nil {
		return false, err
	}
	if len(display.SeosJSON) > 0 {
		var slots map[string]any
		if err := json.Unmarshal(display.SeosJSON, &slots); err != nil {
			return false, err
		}
		t.Seos = make(map[string]string, len(slots))
		for k, v := range slots {
			if s, ok := v.(string); ok {
				t.Seos[k] = s
			}
		}
	}
	return inject, nil
}

func loadItemMeta(q *gorm.DB, p *resolve.Page, t *metadata.Theme, inject bool) error {
	if t.Item.ID <= 0 {
		return nil
	}
	if t.Item.Kind == "vod" && t.Slot == "" && p.Language.Lang != p.Language.Default {
		var tr struct{ Name, Blurb, Content, Tag string }
		err := q.Table("vod_i18n").Select("name,blurb,content,tag").Where("vod_id=? AND lang=?", t.Item.ID, p.Language.Lang).Limit(1).Find(&tr).Error
		if err != nil {
			return err
		}
		if tr.Name != "" {
			t.Item.Name = tr.Name
			p.Title = tr.Name
		}
		if tr.Blurb != "" {
			t.Item.Blurb = tr.Blurb
		}
		if tr.Content != "" {
			t.Item.Content = tr.Content
		}
		if tr.Tag != "" {
			t.Item.Tags = strings.Split(tr.Tag, ",")
		}
	}
	if !inject {
		return nil
	}
	// SeoAiService::find uses manga=8 (not the catalog's manga=12) and
	// returns both generated and fallback records, with no language retry.
	mid := map[string]int{"vod": contentseo.MidVod, "art": contentseo.MidArt, "manga": contentseo.MidManga}[t.Item.Kind]
	if mid == 0 {
		return nil
	}
	return q.Table("seo_ai_result").Select("title,keywords,description").
		Where("mid=? AND rid=? AND lang=?", mid, t.Item.ID, p.Language.Lang).Limit(1).Find(&t.AI).Error
}
