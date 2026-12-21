package actor

import (
	"context"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

// defaultLangTag is the v11 factory default language (resolve.defaultLang).
const defaultLangTag = "zh-Hans"

// Config is the resolved configuration subset the actor page adapters need
// beyond the actorpage.Config (site name / enabled languages, which the
// integrator fills from ssr/config.Snapshot). It mirrors the v11 `config`
// scope defaults documented in ConfigService::SCOPES:
//
//	lang.default                 -> "zh-Hans"
//	user.status                  -> true   (member system on/off)
//	content_list.enabled         -> true   (show wall switch)
//	content_list.verify          -> false  (show wall token requirement)
//	content_list.popedom_filter  -> false  (member-group type filtering)
type Config struct {
	DefaultLang         string
	MemberSystemEnabled bool
	ContentListEnabled  bool
	ContentListVerify   bool
	PopedomFilter       bool
}

// LoadConfig reads the five actor-page config keys from the v11 `config` table.
// Missing rows fall back to the v11 defaults; a database failure is returned so
// the caller refuses to wire the resolver rather than serving with guessed
// permissions.
func LoadConfig(ctx context.Context, db *gorm.DB) (Config, error) {
	if db == nil {
		return Config{}, fmt.Errorf("pagewire/actor: no database configured")
	}
	var rows []configRow
	err := db.WithContext(ctx).
		Table("config").
		Select("scope", "name", "value").
		Where("scope IN ?", []string{"user", "content_list", "lang"}).
		Find(&rows).Error
	if err != nil {
		return Config{}, fmt.Errorf("pagewire/actor: read config: %w", err)
	}
	values := map[[2]string]string{}
	for _, r := range rows {
		values[[2]string{r.Scope, r.Name}] = r.Value
	}

	return Config{
		DefaultLang:         stringValue(values, "lang", "default", defaultLangTag),
		MemberSystemEnabled: boolValue(values, "user", "status", true),
		ContentListEnabled:  boolValue(values, "content_list", "enabled", true),
		ContentListVerify:   boolValue(values, "content_list", "verify", false),
		PopedomFilter:       boolValue(values, "content_list", "popedom_filter", false),
	}, nil
}

// configRow is one `config` table row (scope/name/value JSON), read-only here.
type configRow struct {
	Scope string `gorm:"column:scope"`
	Name  string `gorm:"column:name"`
	Value string `gorm:"column:value"`
}

// stringValue reads a JSON string with a default fallback.
func stringValue(values map[[2]string]string, scope, name, def string) string {
	raw, ok := values[[2]string{scope, name}]
	if !ok || raw == "" || raw == "null" {
		return def
	}
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return def
	}
	return s
}

// boolValue reads a JSON bool with a default fallback.
func boolValue(values map[[2]string]string, scope, name string, def bool) bool {
	raw, ok := values[[2]string{scope, name}]
	if !ok || raw == "" || raw == "null" {
		return def
	}
	var b bool
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return def
	}
	return b
}
