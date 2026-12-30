package initialize

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilihttp"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
	"gorm.io/gorm"
)

// meiliConfigRow is one config-table row (scope/name/value JSON).
type meiliConfigRow struct {
	Scope string `gorm:"column:scope"`
	Name  string `gorm:"column:name"`
	Value string `gorm:"column:value"`
}

// loadMeiliRows reads the meili + lang config rows from the `config` table.
func loadMeiliRows(ctx context.Context, db *gorm.DB) map[[2]string]string {
	values := map[[2]string]string{}
	if db == nil {
		return values
	}
	var rows []meiliConfigRow
	if err := db.WithContext(ctx).Table("config").
		Select("scope", "name", "value").
		Where("scope IN ?", []string{"meili", "lang"}).
		Find(&rows).Error; err != nil {
		return values
	}
	for _, r := range rows {
		values[[2]string{r.Scope, r.Name}] = r.Value
	}
	return values
}

// meiliStringValue reads a JSON string with a default fallback.
func meiliStringValue(values map[[2]string]string, scope, name, def string) string {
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

// meiliBoolValue reads a JSON bool with a default fallback.
func meiliBoolValue(values map[[2]string]string, scope, name string, def bool) bool {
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

// meiliIntValue reads a JSON int with a default fallback.
func meiliIntValue(values map[[2]string]string, scope, name string, def int) int {
	raw, ok := values[[2]string{scope, name}]
	if !ok || raw == "" || raw == "null" {
		return def
	}
	var n int
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		return def
	}
	return n
}

// gormRowReader is a meilisync.RowReader over the seven content master tables
// (table name resolved by meilisync.TableForMid).
type gormRowReader struct{ db *gorm.DB }

func (r gormRowReader) RowsByIDs(ctx context.Context, mid int, ids []int) ([]meilisync.Row, error) {
	table, ok := meilisync.TableForMid(mid)
	if !ok || r.db == nil {
		return nil, nil
	}
	var rows []map[string]any
	if err := r.db.WithContext(ctx).Table(table).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]meilisync.Row, 0, len(rows))
	for _, m := range rows {
		out = append(out, meilisync.Row(m))
	}
	return out, nil
}

// meiliSyncAdapter wraps the production MeiliSyncService and satisfies the
// actor/content WriteInvalidator.SyncMeili contract (best-effort, never fails).
type meiliSyncAdapter struct {
	db *gorm.DB
}

// SyncMeili triggers the incremental Meili sync for the module/ids. When
// meili.enabled is false the underlying service is a no-op (no HTTP request,
// no fake success).
func (a meiliSyncAdapter) SyncMeili(ctx context.Context, mid int, ids []int32) {
	values := loadMeiliRows(ctx, a.db)
	if len(ids) == 0 || !meiliBoolValue(values, "meili", "enabled", false) {
		return
	}
	ints := make([]int, len(ids))
	for i, id := range ids {
		ints[i] = int(id)
	}
	configuredMeili(a.db, values).SyncMany(ctx, mid, ints)
}

// meiliSlogLogger adapts slog to the meilisync.Logger (Errorf) contract.
type meiliSlogLogger struct{}

func (meiliSlogLogger) Errorf(format string, args ...any) {
	slog.Error(fmt.Sprintf(format, args...))
}

// newMeiliSyncer wires the production MeiliSyncService from the config table +
// the real meilihttp client. A missing db or a read failure degrades to a
// disabled config (enabled=false) so SyncMeili becomes an explicit no-request,
// never a fake success.
func newMeiliSyncer(db *gorm.DB) *meiliSyncAdapter {
	return &meiliSyncAdapter{db: db}
}

func configuredMeili(db *gorm.DB, values map[[2]string]string) *meilisync.MeiliSyncService {
	cfg := meilisync.Config{
		Enabled:     meiliBoolValue(values, "meili", "enabled", false),
		SyncOnSave:  meiliBoolValue(values, "meili", "sync_on_save", true),
		IndexUID:    meiliStringValue(values, "meili", "index_uid", ""),
		IndexPrefix: meiliStringValue(values, "meili", "index_prefix", ""),
		DefaultLang: meiliStringValue(values, "lang", "default", "zh-Hans"),
	}
	provider := func() meilisync.Config { return cfg }

	client := meilihttp.New(meilihttp.Config{
		Scheme:  meiliStringValue(values, "meili", "scheme", "http"),
		Host:    meiliStringValue(values, "meili", "host", ""),
		Port:    meiliIntValue(values, "meili", "port", 0),
		APIKey:  meiliStringValue(values, "meili", "api_key", ""),
		Timeout: 0,
	})

	reader := gormRowReader{db: db}
	return meilisync.NewSyncService(
		provider,
		meilisync.NewIndexNaming(provider),
		client,
		meilisync.NewDocumentMapper(meilisync.WithTaxonomy(reader), meilisync.WithPersons(reader)),
		reader,
		meiliSlogLogger{},
	)
}
