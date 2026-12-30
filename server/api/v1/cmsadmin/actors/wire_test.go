package actors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// wireSchema creates the actor / type / actor-related tables the production
// factory needs. SQLite stands in for MySQL here to prove the factory composes
// the real GORM stores (actorsvc.NewGormStore + content.NewGormStore), never the
// in-memory stores; MySQL-specific FOR UPDATE locking is covered by the shared
// integration run owned by the integrator.
func wireSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	ddl := []string{
		`CREATE TABLE actor (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', alias TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, is_locked INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', sex TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '', height TEXT NOT NULL DEFAULT '', weight TEXT NOT NULL DEFAULT '', birthday TEXT NOT NULL DEFAULT '', birth_area TEXT NOT NULL DEFAULT '', blood TEXT NOT NULL DEFAULT '', starsign TEXT NOT NULL DEFAULT '', school TEXT NOT NULL DEFAULT '', works TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, tpl TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', content TEXT, hits_at DATETIME, made_at DATETIME, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
		`CREATE TABLE type (id INTEGER PRIMARY KEY, mid INTEGER NOT NULL DEFAULT 0, pid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE actor_i18n (actor_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', alias TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', content TEXT, area TEXT NOT NULL DEFAULT '', birth_area TEXT NOT NULL DEFAULT '', starsign TEXT NOT NULL DEFAULT '', school TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', works TEXT NOT NULL DEFAULT '', tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (actor_id, lang))`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
		`CREATE TABLE vod_person (id INTEGER PRIMARY KEY AUTOINCREMENT, actor_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE role (id INTEGER PRIMARY KEY AUTOINCREMENT, actor_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	// A valid actor category (mid=8) for the type lookup.
	if err := db.Exec(`INSERT INTO type (id, mid, pid) VALUES (10, 8, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
}

// recordingSink records invalidation calls to prove the factory wires the
// write-after invalidation sink into both the actor manager and the content
// service.
type recordingSink struct {
	bumps    []string
	contents int
	syncs    int
}

func (r *recordingSink) BumpDomain(_ context.Context, domain string) error {
	r.bumps = append(r.bumps, domain)
	return nil
}

func (r *recordingSink) InvalidateContent(_ context.Context, domain string, id int32, categoryID *int32) error {
	r.contents++
	return nil
}

func (r *recordingSink) SyncMeili(_ context.Context, mid int, ids []int32) {
	r.syncs++
}

func TestActorTranslationsAndBatch(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "actors.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	wireSchema(t, db)
	sink := &recordingSink{}
	router := gin.New()
	InitActorsRouter(router.Group("/admin"), NewProductionActorsApi(db, fakeActor{id: 1, set: allSet}, sink))
	write := func(method, path, body string) map[string]any {
		recorder, result := do(t, router, method, "/admin/actors"+path, body)
		if recorder.Code != http.StatusOK || result.Code != 0 {
			t.Fatalf("%s %s: %d %+v", method, path, recorder.Code, result)
		}
		return result.Data
	}
	created := write("POST", "", `{"name":"张三","type_id":10,"i18n":{"en":{"name":"Test","content":"<p onclick='bad'>ok</p><script>bad</script>"},"fr":{"name":"Essai"}}}`)
	if created["en"] != "zhangsan" || created["letter"] != "Z" || created["i18n"].(map[string]any)["en"].(map[string]any)["content"] != "<p>ok</p>" {
		t.Fatalf("create: %+v", created)
	}
	write("PUT", "/1", `{"i18n":{"en":{"name":""}}}`)
	cleared := write("GET", "/1", "")["i18n"].(map[string]any)
	if cleared["en"].(map[string]any)["content"] != "" || cleared["fr"].(map[string]any)["name"] != "Essai" {
		t.Fatalf("clear changed wrong fields: %+v", cleared)
	}
	write("PUT", "/1", `{"i18n":{"en":null}}`)
	remaining := write("GET", "/1", "")["i18n"].(map[string]any)
	if len(remaining) != 1 || remaining["fr"] == nil {
		t.Fatalf("delete: %+v", remaining)
	}
	write("POST", "", `{"name":"second","type_id":10}`)
	*sink = recordingSink{}
	for _, body := range []string{
		`{"ids":[],"set":{"level":2}}`, `{"ids":[1,0],"set":{"status":1}}`,
		`{"ids":[1],"set":{"status":1,"name":"x"}}`, `{"ids":[1],"set":{"level":10}}`,
		`{"ids":[1],"set":{"type_id":7}}`, `{"ids":[1],"set":{"hits_random":{"min":2,"max":1}}}`,
		`{"ids":[1],"set":{"level":2}} {}`, `{"ids":[1],"set":{"status":null}}`,
	} {
		if recorder, result := do(t, router, "POST", "/admin/actors/batch", body); recorder.Code != 422 {
			t.Fatalf("invalid body accepted: %s %+v", body, result)
		}
	}
	if err := db.Exec(`CREATE TRIGGER stop_second BEFORE UPDATE ON actor WHEN OLD.id=2 AND NEW.level=8 BEGIN SELECT RAISE(ABORT,'synthetic'); END`).Error; err != nil {
		t.Fatal(err)
	}
	recorder, result := do(t, router, "POST", "/admin/actors/batch", `{"ids":[2,1],"set":{"level":8}}`)
	if recorder.Code != 500 || errData(result) != "internal_error" || write("GET", "/1", "")["level"] != float64(0) || len(sink.bumps)+sink.syncs+sink.contents != 0 {
		t.Fatalf("failed batch leaked updates: %+v %+v", result, sink)
	}
	if err := db.Exec(`INSERT INTO type (id,mid,pid) VALUES (11,8,10)`).Error; err != nil {
		t.Fatal(err)
	}
	batch := write("POST", "/batch", `{"ids":[2,1,99,1],"set":{"level":5,"is_locked":1,"type_id":11,"status":1,"hits_random":{"min":4294967295,"max":4294967295}}}`)
	if batch["matched"] != float64(3) || batch["updated"] != float64(2) || batch["skipped"] != float64(1) || batch["skipped_ids"].([]any)[0] != float64(99) || len(sink.bumps) != 1 || sink.syncs != 1 || sink.contents != 4 {
		t.Fatalf("batch: %+v sink: %+v", batch, sink)
	}
	for _, path := range []string{"/1", "/2"} {
		row := write("GET", path, "")
		if row["level"] != float64(5) || row["type_id"] != float64(11) || row["type_id_1"] != float64(10) || row["hits"] != float64(4294967295) || row["is_locked"] != float64(1) || row["status"] != float64(1) {
			t.Fatalf("batch readback: %+v", row)
		}
	}
}

func TestProductionFactoryUsesGormStores(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "wire.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	wireSchema(t, db)

	sink := &recordingSink{}
	api := NewProductionActorsApi(db, fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)}, sink)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitActorsRouter(r.Group("/admin"), api)

	// Create persists through the actor GORM store.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/actors", strings.NewReader(`{"type_id":10,"name":"  张三  ","status":1,"content":"<p>介绍<img src='mac://images.example/a.jpg' onerror='bad'></p>"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	id := int32(env.Data["id"].(float64))

	// The row really landed in the DB (not an in-memory store).
	var count int64
	if err := db.Table("actor").Where("id = ? AND name = ?", id, "张三").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("actor persisted count = %d err=%v, want 1", count, err)
	}

	var saved struct{ Content, Blurb string }
	if err := db.Table("actor").Where("id = ?", id).Take(&saved).Error; err != nil || saved.Content != `<p>介绍<img src="mac://images.example/a.jpg"></p>` || saved.Blurb != "介绍" {
		t.Fatalf("stored profile: %+v err=%v", saved, err)
	}

	// Recycle persists through the content GORM store.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/admin/actors/recycle", strings.NewReader(`{"ids":[`+strconv.Itoa(int(id))+`]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("recycle status=%d body=%s", w.Code, w.Body.String())
	}
	var recycled int
	if err := db.Table("actor").Select("COUNT(*)").Where("id = ? AND recycled_at IS NOT NULL", id).Scan(&recycled).Error; err != nil || recycled != 1 {
		t.Fatalf("recycled persisted count = %d err=%v, want 1", recycled, err)
	}

	// Restore persists through the content GORM store.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/admin/actors/restore", strings.NewReader(`{"ids":[`+strconv.Itoa(int(id))+`]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", w.Code, w.Body.String())
	}
	var visible int
	if err := db.Table("actor").Select("COUNT(*)").Where("id = ? AND recycled_at IS NULL", id).Scan(&visible).Error; err != nil || visible != 1 {
		t.Fatalf("restore persisted count = %d err=%v, want 1", visible, err)
	}

	// The invalidation sink fired on create (actor manager) and recycle/restore
	// (content service): bumpDomain('actor') each time + Meili syncs.
	if len(sink.bumps) == 0 || sink.syncs == 0 {
		t.Fatalf("invalidation not fired: bumps=%v syncs=%d", sink.bumps, sink.syncs)
	}
	for _, d := range sink.bumps {
		if d != "actor" {
			t.Fatalf("bump domain = %q, want actor", d)
		}
	}
}
