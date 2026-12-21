package roles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gin-gonic/gin"
)

// wireSchema creates the role / role_i18n / vod / actor tables the production
// factory needs. SQLite stands in for MySQL here to prove the factory composes
// the real GORM stores, never the in-memory stores.
func wireSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	ddl := []string{
		`CREATE TABLE role (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL DEFAULT 0, actor_id INTEGER NOT NULL DEFAULT 0, actor_name TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, is_locked INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0, level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, tpl TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', content TEXT, hits_at DATETIME, made_at DATETIME, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
		`CREATE TABLE role_i18n (role_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (role_id, lang))`,
		`CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE actor (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	if err := db.Exec(`INSERT INTO vod (id, name) VALUES (1, 'film')`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
}

type wireSink struct{ bumps, syncs int }

func (w *wireSink) BumpDomain(context.Context, string) error                       { w.bumps++; return nil }
func (w *wireSink) InvalidateContent(context.Context, string, int32, *int32) error { return nil }
func (w *wireSink) SyncMeili(context.Context, int, []int32)                        { w.syncs++ }

func TestProductionFactoryUsesGormStores(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "wire.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	wireSchema(t, db)

	sink := &wireSink{}
	api := NewProductionRolesApi(db, allowAllActor(), sink)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRolesRouter(r.Group("/admin"), api)

	body := `{"vod_id":1,"name":"角色名","i18n":{"en":{"name":"Role Name"}}}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/roles", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data, ok := env.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data not object: %#v", env.Data)
	}
	id := uint32(data["id"].(float64))

	var count int64
	if err := db.Table("role").Where("id = ? AND name = ?", id, "角色名").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("role persisted count=%d err=%v, want 1", count, err)
	}
	if err := db.Table("role_i18n").Where("role_id = ?", id).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("role_i18n count=%d err=%v, want 1", count, err)
	}
	if sink.bumps == 0 || sink.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%d syncs=%d", sink.bumps, sink.syncs)
	}
}
