package themedisplay

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// tableName pins the model to v11's theme_display_config table.
const tableName = "theme_display_config"

// Config is the GORM shape of the theme_display_config singleton row. JSON
// columns use datatypes.JSON so GORM stores/reads them as JSON; a NULL column
// (never written) scans to the literal "null", which configToRow treats as
// absent. Scalar columns are pointers so NULL is distinguishable from a zero
// value.
type Config struct {
	ID uint64 `gorm:"column:id;primaryKey"`

	LogoJSON       datatypes.JSON `gorm:"column:logo_json;type:json"`
	SiteCardJSON   datatypes.JSON `gorm:"column:site_card_json;type:json"`
	AppDlJSON      datatypes.JSON `gorm:"column:app_dl_json;type:json"`
	HomeTypesJSON  datatypes.JSON `gorm:"column:home_types_json;type:json"`
	HotvodJSON     datatypes.JSON `gorm:"column:hotvod_json;type:json"`
	MangaJSON      datatypes.JSON `gorm:"column:manga_json;type:json"`
	ArtJSON        datatypes.JSON `gorm:"column:art_json;type:json"`
	TopicJSON      datatypes.JSON `gorm:"column:topic_json;type:json"`
	ActorJSON      datatypes.JSON `gorm:"column:actor_json;type:json"`
	RankJSON       datatypes.JSON `gorm:"column:rank_json;type:json"`
	LinksJSON      datatypes.JSON `gorm:"column:links_json;type:json"`
	BannerJSON     datatypes.JSON `gorm:"column:banner_json;type:json"`
	ThemePlayJSON  datatypes.JSON `gorm:"column:theme_play_json;type:json"`
	NavJSON        datatypes.JSON `gorm:"column:nav_json;type:json"`
	AllmenuJSON    datatypes.JSON `gorm:"column:allmenu_json;type:json"`
	BnavJSON       datatypes.JSON `gorm:"column:bnav_json;type:json"`
	ListCoverJSON  datatypes.JSON `gorm:"column:list_cover_json;type:json"`
	ColorJSON      datatypes.JSON `gorm:"column:color_json;type:json"`
	SeosJSON       datatypes.JSON `gorm:"column:seos_json;type:json"`
	AdsJSON        datatypes.JSON `gorm:"column:ads_json;type:json"`
	CoverRatioJSON datatypes.JSON `gorm:"column:cover_ratio_json;type:json"`
	BadgeJSON      datatypes.JSON `gorm:"column:badge_json;type:json"`
	AdSlotsJSON    datatypes.JSON `gorm:"column:ad_slots_json;type:json"`
	HomemenuJSON   datatypes.JSON `gorm:"column:homemenu_json;type:json"`
	LiveJSON       datatypes.JSON `gorm:"column:live_json;type:json"`

	Lazy        *string `gorm:"column:lazy"`
	HeadText    *string `gorm:"column:head_text"`
	FootText    *string `gorm:"column:foot_text"`
	ContactURL  *string `gorm:"column:contact_url"`
	VodHnum     *int    `gorm:"column:vod_hnum"`
	ShowFilter  *string `gorm:"column:show_filter"`
	PlaylinkBtn *bool   `gorm:"column:playlink_btn"`
	GbookTitle  *string `gorm:"column:gbook_title"`
	UserTitle   *string `gorm:"column:user_title"`

	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's theme_display_config table.
func (Config) TableName() string { return tableName }

// Store is the GORM adapter: it binds Service to the real theme_display_config
// table.
type Store struct {
	db *gorm.DB
}

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Compile-time assertion that Store satisfies the Repository interface.
var _ Repository = (*Store)(nil)

// GetRow implements Repository: it reads the singleton row (id=RowID). A
// not-found row returns a nil Row with a nil error (never written).
func (s *Store) GetRow(ctx context.Context) (Row, error) {
	var cfg Config
	err := s.db.WithContext(ctx).Table(tableName).Where("id = ?", RowID).Take(&cfg).Error
	switch {
	case err == nil:
		return configToRow(&cfg), nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, nil
	default:
		return nil, err
	}
}

// Upsert implements Repository: it writes the given columns onto the singleton row
// as an atomic INSERT ... ON DUPLICATE KEY UPDATE on the fixed primary key
// id=RowID (v11 update()'s duplicate() strategy). Insert covers id, created_at
// and the written columns; on conflict only the written columns (plus
// updated_at) are updated, so created_at is never overwritten and partial
// updates never touch columns that were not in the patch. Concurrent first
// writes therefore cannot fail with a duplicate-key error — the point upsert on
// a single fixed key takes no gap locks.
func (s *Store) Upsert(ctx context.Context, row Row) error {
	cfg := Config{}
	for column, value := range row {
		applyColumn(&cfg, column, value)
	}

	var updateCols []string
	for column := range row {
		if column == "id" || column == "created_at" {
			continue
		}
		updateCols = append(updateCols, column)
	}
	sort.Strings(updateCols)
	insertCols := append([]string{"id", "created_at"}, updateCols...)

	return s.db.WithContext(ctx).
		Select(insertCols).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.AssignmentColumns(updateCols),
		}).
		Create(&cfg).Error
}

// applyColumn copies a single Row column value into cfg.
func applyColumn(cfg *Config, column string, value any) {
	if value == nil {
		return
	}
	switch column {
	case "id":
		if v, ok := value.(uint64); ok {
			cfg.ID = v
		}
	case "created_at":
		if v, ok := value.(time.Time); ok {
			cfg.CreatedAt = v
		}
	case "updated_at":
		if v, ok := value.(time.Time); ok {
			cfg.UpdatedAt = v
		}
	case "lazy":
		cfg.Lazy = stringPtr(value)
	case "head_text":
		cfg.HeadText = stringPtr(value)
	case "foot_text":
		cfg.FootText = stringPtr(value)
	case "contact_url":
		cfg.ContactURL = stringPtr(value)
	case "vod_hnum":
		if v, ok := intValue(value); ok {
			cfg.VodHnum = &v
		}
	case "show_filter":
		cfg.ShowFilter = stringPtr(value)
	case "playlink_btn":
		if v, ok := value.(bool); ok {
			cfg.PlaylinkBtn = &v
		}
	case "gbook_title":
		cfg.GbookTitle = stringPtr(value)
	case "user_title":
		cfg.UserTitle = stringPtr(value)
	default:
		applyJSONColumn(cfg, column, value)
	}
}

// applyJSONColumn writes a whole-group JSON column value into cfg.
func applyJSONColumn(cfg *Config, column string, value any) {
	raw, ok := value.(json.RawMessage)
	if !ok {
		return
	}
	j := datatypes.JSON(raw)
	switch column {
	case "logo_json":
		cfg.LogoJSON = j
	case "site_card_json":
		cfg.SiteCardJSON = j
	case "app_dl_json":
		cfg.AppDlJSON = j
	case "home_types_json":
		cfg.HomeTypesJSON = j
	case "hotvod_json":
		cfg.HotvodJSON = j
	case "manga_json":
		cfg.MangaJSON = j
	case "art_json":
		cfg.ArtJSON = j
	case "topic_json":
		cfg.TopicJSON = j
	case "actor_json":
		cfg.ActorJSON = j
	case "rank_json":
		cfg.RankJSON = j
	case "links_json":
		cfg.LinksJSON = j
	case "banner_json":
		cfg.BannerJSON = j
	case "theme_play_json":
		cfg.ThemePlayJSON = j
	case "nav_json":
		cfg.NavJSON = j
	case "allmenu_json":
		cfg.AllmenuJSON = j
	case "bnav_json":
		cfg.BnavJSON = j
	case "list_cover_json":
		cfg.ListCoverJSON = j
	case "color_json":
		cfg.ColorJSON = j
	case "seos_json":
		cfg.SeosJSON = j
	case "ads_json":
		cfg.AdsJSON = j
	case "cover_ratio_json":
		cfg.CoverRatioJSON = j
	case "badge_json":
		cfg.BadgeJSON = j
	case "ad_slots_json":
		cfg.AdSlotsJSON = j
	case "homemenu_json":
		cfg.HomemenuJSON = j
	case "live_json":
		cfg.LiveJSON = j
	}
}

// configToRow projects a stored Config into the domain Row. JSON columns that
// are NULL (datatypes.JSON scans NULL to the literal "null") or empty are
// omitted; scalar NULL columns are omitted.
func configToRow(cfg *Config) Row {
	row := make(Row)
	row["id"] = cfg.ID
	row["created_at"] = cfg.CreatedAt
	row["updated_at"] = cfg.UpdatedAt

	addJSON := func(column string, j datatypes.JSON) {
		if len(j) == 0 || string(j) == "null" {
			return
		}
		row[column] = json.RawMessage(j)
	}
	addJSON("logo_json", cfg.LogoJSON)
	addJSON("site_card_json", cfg.SiteCardJSON)
	addJSON("app_dl_json", cfg.AppDlJSON)
	addJSON("home_types_json", cfg.HomeTypesJSON)
	addJSON("hotvod_json", cfg.HotvodJSON)
	addJSON("manga_json", cfg.MangaJSON)
	addJSON("art_json", cfg.ArtJSON)
	addJSON("topic_json", cfg.TopicJSON)
	addJSON("actor_json", cfg.ActorJSON)
	addJSON("rank_json", cfg.RankJSON)
	addJSON("links_json", cfg.LinksJSON)
	addJSON("banner_json", cfg.BannerJSON)
	addJSON("theme_play_json", cfg.ThemePlayJSON)
	addJSON("nav_json", cfg.NavJSON)
	addJSON("allmenu_json", cfg.AllmenuJSON)
	addJSON("bnav_json", cfg.BnavJSON)
	addJSON("list_cover_json", cfg.ListCoverJSON)
	addJSON("color_json", cfg.ColorJSON)
	addJSON("seos_json", cfg.SeosJSON)
	addJSON("ads_json", cfg.AdsJSON)
	addJSON("cover_ratio_json", cfg.CoverRatioJSON)
	addJSON("badge_json", cfg.BadgeJSON)
	addJSON("ad_slots_json", cfg.AdSlotsJSON)
	addJSON("homemenu_json", cfg.HomemenuJSON)
	addJSON("live_json", cfg.LiveJSON)

	if cfg.Lazy != nil {
		row["lazy"] = *cfg.Lazy
	}
	if cfg.HeadText != nil {
		row["head_text"] = *cfg.HeadText
	}
	if cfg.FootText != nil {
		row["foot_text"] = *cfg.FootText
	}
	if cfg.ContactURL != nil {
		row["contact_url"] = *cfg.ContactURL
	}
	if cfg.VodHnum != nil {
		row["vod_hnum"] = *cfg.VodHnum
	}
	if cfg.ShowFilter != nil {
		row["show_filter"] = *cfg.ShowFilter
	}
	if cfg.PlaylinkBtn != nil {
		row["playlink_btn"] = *cfg.PlaylinkBtn
	}
	if cfg.GbookTitle != nil {
		row["gbook_title"] = *cfg.GbookTitle
	}
	if cfg.UserTitle != nil {
		row["user_title"] = *cfg.UserTitle
	}
	return row
}

func stringPtr(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func intValue(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

// MemoryStore is an in-memory Store for tests and local development. It mirrors
// the v11 semantics this slice asserts: a single row id=1, and an atomic upsert
// that inserts on the first write and updates in place afterwards. It is not
// shared across processes and must not be used for real data.
type MemoryStore struct {
	mu  sync.RWMutex
	row Row
}

// NewMemoryStore returns an empty in-memory store (row not yet written).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// Seed seeds the store with a pre-written row (columns copied defensively).
func (m *MemoryStore) Seed(row Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.row = cloneRow(row)
}

// Snapshot returns a defensive copy of the current row (nil if never written)
// for test assertions.
func (m *MemoryStore) Snapshot() Row {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneRow(m.row)
}

// GetRow implements Repository.
func (m *MemoryStore) GetRow(_ context.Context) (Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneRow(m.row), nil
}

// Upsert implements Repository with the single-row id=1 insert/update semantics.
func (m *MemoryStore) Upsert(_ context.Context, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.row == nil {
		m.row = cloneRow(row)
		return nil
	}
	for column, value := range row {
		m.row[column] = cloneValue(value)
	}
	return nil
}

func cloneRow(row Row) Row {
	if row == nil {
		return nil
	}
	out := make(Row, len(row))
	for column, value := range row {
		out[column] = cloneValue(value)
	}
	return out
}

func cloneValue(v any) any {
	if raw, ok := v.(json.RawMessage); ok {
		cp := make(json.RawMessage, len(raw))
		copy(cp, raw)
		return cp
	}
	return v
}
