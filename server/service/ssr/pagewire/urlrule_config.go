package pagewire

import (
	"context"
	"encoding/json"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// urlRuleConfigRow is one config-table row (scope/name/value JSON).
type urlRuleConfigRow struct {
	Scope string `gorm:"column:scope"`
	Name  string `gorm:"column:name"`
	Value string `gorm:"column:value"`
}

// loadURLRuleConfig reads the v11 url_rule scope from the `config` table and
// builds a urlrule.Config, falling back to the factory defaults for any missing
// or malformed value (v11 ConfigService::SCOPES['url_rule'] defaults).
func ConfiguredURLRules(db *gorm.DB) *urlrule.Service {
	return urlrule.New(loadURLRuleConfig(context.Background(), db), newGormAliasStore(db))
}

func loadURLRuleConfig(ctx context.Context, db *gorm.DB) urlrule.Config {
	cfg := urlrule.DefaultConfig()
	if db == nil {
		return cfg
	}
	var rows []urlRuleConfigRow
	if err := db.WithContext(ctx).Table("config").
		Select("scope", "name", "value").
		Where("scope = ?", "url_rule").
		Find(&rows).Error; err != nil {
		return cfg
	}
	values := map[string]string{}
	for _, r := range rows {
		values[r.Name] = r.Value
	}

	tmpl := map[urlrule.Kind]string{
		urlrule.KindVod: "vod", urlrule.KindArt: "art", urlrule.KindManga: "manga",
		urlrule.KindActor: "actor", urlrule.KindRole: "role", urlrule.KindTopic: "topic",
		urlrule.KindWebsite: "website", urlrule.KindLive: "live", urlrule.KindType: "type",
		urlrule.KindPlay: "play", urlrule.KindDown: "down", urlrule.KindMangaChapter: "manga_chapter",
	}
	for kind, name := range tmpl {
		if s := strValue(values[name]); s != "" {
			cfg.Templates[kind] = s
		}
	}
	idMode := map[urlrule.Kind]string{
		urlrule.KindVod: "vod_id_mode", urlrule.KindArt: "art_id_mode", urlrule.KindManga: "manga_id_mode",
		urlrule.KindActor: "actor_id_mode", urlrule.KindRole: "role_id_mode", urlrule.KindTopic: "topic_id_mode",
		urlrule.KindWebsite: "website_id_mode", urlrule.KindLive: "live_id_mode", urlrule.KindType: "type_id_mode",
	}
	for kind, name := range idMode {
		if n, ok := intValue(values[name]); ok {
			cfg.IDModes[kind] = n
		}
	}
	if s := strValue(values["encode_key"]); s != "" {
		cfg.EncodeKey = s
	}
	if n, ok := intValue(values["encode_len"]); ok && n > 0 {
		cfg.EncodeLen = n
	}
	return cfg
}

// strValue decodes a JSON string value.
func strValue(raw string) string {
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return ""
	}
	return s
}

// intValue decodes a JSON int value.
func intValue(raw string) (int, bool) {
	if raw == "" || raw == "null" {
		return 0, false
	}
	var n int
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		return 0, false
	}
	return n, true
}
