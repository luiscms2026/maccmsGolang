// Package config reads the small slice of the v11 `config` table (scope/name/
// value) that the internal page resolve/cache wiring needs. It is a read-only,
// fail-explicit loader: every key the internal page listener depends on is
// resolved from the authoritative `config` table with the v11 SCOPES default
// when the row is absent, and a database failure is returned to the caller so
// the listener can refuse to start instead of serving synthetic data.
//
// It deliberately does not model the full ConfigService (scope whitelist,
// cache, write path, deadlock retry) — that belongs to the D01 admin config
// domain. This package only reads the exact keys the resolve/cache contract
// consumes:
//
//	site.url, template.active, template.html_dir, lang.enabled,
//	page_cache.{enabled,disable_for_authenticated,ttl_home,ttl_detail,ttl_category},
//	content_list.popedom_filter
//
// Defaults mirror v11 ConfigService::SCOPES (see docs/reference/domains/
// 05-ssr.md §B 配置侧 and ConfigService.php).
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"gorm.io/gorm"
)

// Row is one `config` table row (migration 20260910000001_create_config_tables.php).
// It is read-only here: the loader only SELECTs scope/name/value.
type Row struct {
	Scope     string     `gorm:"column:scope"`
	Name      string     `gorm:"column:name"`
	Value     string     `gorm:"column:value"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

// TableName returns the literal v11 table name.
func (Row) TableName() string { return "config" }

// v11 ConfigService::SCOPES defaults for the keys this package reads.
const (
	defaultSiteName   = "maccms"
	defaultTemplate   = "default"
	defaultHTMLDir    = "html"
	defaultTTLSeconds = 3600
)

// Snapshot is the resolved configuration the internal page wiring needs.
type Snapshot struct {
	InstallDir, SiteDescription                                            string
	PublishStatus                                                          bool
	PublishGroups, PublishLinks, PublishPermanentText, PublishPermanentURL string
	// SiteName / SiteURL mirror site.name / site.url.
	SiteName  string
	SiteEmail string
	SiteURL   string
	// TemplateActive mirrors template.active (default "default").
	TemplateActive                                                    string
	MobileActive                                                      string
	CopyrightStatus                                                   int
	CopyrightNotice                                                   string
	SearchEnabled, SearchVerify                                       bool
	SearchTimespan                                                    int
	GbookEnabled, GbookAudit, GbookLogin, GbookVerify, CommentEnabled bool
	GbookSize, CommentSize, GbookTimespan, GbookMaxLen                int
	AdsDir                                                            string
	// TemplateHTMLDir mirrors template.html_dir (default "html").
	TemplateHTMLDir string
	// DefaultLang and Langs mirror lang.default and lang.enabled. Empty
	// enabled lists select only the configured default (factory zh-Hans).
	DefaultLang string
	Langs       []string
	// PageCache is the cachepolicy.Config resolved from page_cache scope.
	PageCache cachepolicy.Config
	// PopedomFilter mirrors content_list.popedom_filter.
	PopedomFilter bool
}

// Loader reads the required config rows from the `config` table.
type Loader struct {
	db *gorm.DB
}

// NewLoader returns a Loader over db. A nil db is an error only at Load time,
// not at construction (so the caller can decide the failure policy).
func NewLoader(db *gorm.DB) *Loader { return &Loader{db: db} }

// ErrNoDatabase reports that no *gorm.DB was configured — the internal page
// listener must not fall back to synthetic data.
var ErrNoDatabase = errors.New("config: no database configured")

// Load resolves the Snapshot. A database failure is returned verbatim (never
// silently defaulted); a missing row falls back to the v11 SCOPES default.
func (l *Loader) Load(ctx context.Context) (Snapshot, error) {
	if l.db == nil {
		return Snapshot{}, ErrNoDatabase
	}
	rows, err := l.fetch(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	values := map[[2]string]string{}
	for _, r := range rows {
		values[[2]string{r.Scope, r.Name}] = r.Value
	}

	s := Snapshot{
		InstallDir: stringValue(values, "site", "install_dir", "/"), SiteDescription: stringValue(values, "site", "description", ""),
		PublishStatus:        boolValue(values, "site", "publish_status", false),
		PublishGroups:        stringValue(values, "site", "publish_groups", "[]"),
		PublishLinks:         stringValue(values, "site", "publish_links", ""),
		PublishPermanentText: stringValue(values, "site", "publish_permanent_text", ""),
		PublishPermanentURL:  stringValue(values, "site", "publish_permanent_url", ""),
		SiteName:             stringValue(values, "site", "name", defaultSiteName),
		SiteEmail:            stringValue(values, "site", "email", ""),
		SiteURL:              stringValue(values, "site", "url", ""),
		TemplateActive:       stringValue(values, "template", "active", defaultTemplate),
		GbookEnabled:         boolValue(values, "gbook", "status", true), GbookAudit: boolValue(values, "gbook", "audit", false), GbookLogin: boolValue(values, "gbook", "login", false), GbookVerify: boolValue(values, "gbook", "verify", true),
		GbookSize: intValue(values, "gbook", "pagesize", 20), GbookTimespan: intValue(values, "gbook", "timespan", 3), GbookMaxLen: intValue(values, "gbook", "content_max_len", 0),
		CommentEnabled: boolValue(values, "comment", "status", true), CommentSize: intValue(values, "comment", "pagesize", 20),
		SearchEnabled:   boolValue(values, "search", "enabled", true),
		SearchVerify:    boolValue(values, "search", "verify", false),
		SearchTimespan:  intValue(values, "search", "timespan", 3),
		CopyrightStatus: intValue(values, "site", "copyright_status", 1),
		CopyrightNotice: stringValue(values, "site", "copyright_notice", ""),
		MobileActive:    stringValue(values, "template", "mobile_active", ""),
		AdsDir:          stringValue(values, "template", "ads_dir", "ads"),
		TemplateHTMLDir: stringValue(values, "template", "html_dir", defaultHTMLDir),
		DefaultLang:     stringValue(values, "lang", "default", "zh-Hans"),
		Langs:           stringListValue(values, "lang", "enabled"),
		PopedomFilter:   boolValue(values, "content_list", "popedom_filter", false),
	}
	s.PageCache = cachepolicy.Config{
		Enabled:                 boolValue(values, "page_cache", "enabled", false),
		DisableForAuthenticated: boolPtrValue(values, "page_cache", "disable_for_authenticated", true),
		TTLHome:                 intValue(values, "page_cache", "ttl_home", defaultTTLSeconds),
		TTLDetail:               intValue(values, "page_cache", "ttl_detail", defaultTTLSeconds),
		TTLCategory:             intValue(values, "page_cache", "ttl_category", defaultTTLSeconds),
	}
	return s, nil
}

func (l *Loader) fetch(ctx context.Context) ([]Row, error) {
	var rows []Row
	if err := l.db.WithContext(ctx).
		Table("config").
		Select("scope", "name", "value", "updated_at").
		Where("scope IN ?", []string{"site", "template", "lang", "page_cache", "content_list", "search", "gbook", "comment"}).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("config: read table: %w", err)
	}
	return rows, nil
}

// value fetches the raw JSON value for (scope, name); ok is false when absent
// or a stored NULL.
func value(values map[[2]string]string, scope, name string) (string, bool) {
	raw, ok := values[[2]string{scope, name}]
	if !ok || raw == "" || raw == "null" {
		return "", false
	}
	return raw, true
}

// stringValue reads a JSON string (v11 type string/url). Non-string stored
// values (a JSON number or bool) fall back to the default rather than failing:
// the loader must not invent a value for a mistyped row.
func stringValue(values map[[2]string]string, scope, name, def string) string {
	raw, ok := value(values, scope, name)
	if !ok {
		return def
	}
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return def
	}
	return s
}

// stringListValue reads a JSON array of strings (v11 type string_list).
func stringListValue(values map[[2]string]string, scope, name string) []string {
	raw, ok := value(values, scope, name)
	if !ok {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// boolValue reads a JSON bool (v11 type bool).
func boolValue(values map[[2]string]string, scope, name string, def bool) bool {
	raw, ok := value(values, scope, name)
	if !ok {
		return def
	}
	var b bool
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return def
	}
	return b
}

// boolPtrValue reads a JSON bool and returns a *bool so a stored false is
// distinguishable from "absent → default true" (v11 disable_for_authenticated
// defaults true).
func boolPtrValue(values map[[2]string]string, scope, name string, def bool) *bool {
	raw, ok := value(values, scope, name)
	if !ok {
		return &def
	}
	var b bool
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return &def
	}
	return &b
}

// intValue reads a JSON number (v11 type int).
func intValue(values map[[2]string]string, scope, name string, def int) int {
	raw, ok := value(values, scope, name)
	if !ok {
		return def
	}
	var n int
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		return def
	}
	return n
}
