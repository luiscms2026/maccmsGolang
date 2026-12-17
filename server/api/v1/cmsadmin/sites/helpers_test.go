package sites

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/siteimport"
	svcsites "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database, auto-migrates the `domain` and
// `site` tables, and creates minimal `type`/`topic` tables (only the id column
// the bind-target existence check needs). All data is synthetic and the file
// lives in t.TempDir().
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "sites.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := db.AutoMigrate(&svcsites.Domain{}, &svcsites.Site{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT)`,
		`CREATE TABLE topic (id INTEGER PRIMARY KEY AUTOINCREMENT)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

// seedType / seedTopic insert a row into the minimal `type`/`topic` tables so
// the bind-target existence check can pass.
func seedType(t *testing.T, db *gorm.DB, id int64) {
	t.Helper()
	if err := db.Exec(`INSERT INTO type (id) VALUES (?)`, id).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

func seedTopic(t *testing.T, db *gorm.DB, id int64) {
	t.Helper()
	if err := db.Exec(`INSERT INTO topic (id) VALUES (?)`, id).Error; err != nil {
		t.Fatalf("seed topic %d: %v", id, err)
	}
}

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 1, f.set, f.err
}

// wildcardActor authorizes every action (super-admin marker).
func wildcardActor() fakeActor {
	return fakeActor{set: permissions.NewSet(permissions.Wildcard)}
}

// actorWith authorizes exactly the given concrete actions.
func actorWith(actions ...permissions.Action) fakeActor {
	return fakeActor{set: permissions.NewSet(actions...)}
}

// errActor is a synthetic ActorResolver whose Resolve always fails, mapping
// to the 401 unauthorized identity counter-example.
type errActor struct{}

func (errActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, errors.New("sites: resolve failed")
}

// newDomainSvc builds the real domain service over one shared SQLite database,
// returning the db too so tests can seed the type/topic bind-target tables.
func newDomainSvc(t *testing.T) (*svcsites.DomainService, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	return svcsites.NewDomainService(svcsites.NewStore(db), nil), db
}

// newSiteSvc builds the site CRUD + import/export services over one shared
// SQLite database, returning the store and db too so tests can seed bind
// targets.
func newSiteSvc(t *testing.T) (*svcsites.SiteService, *svcsites.DomainService, *siteimport.SiteImportExportService, svcsites.Store, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	store := svcsites.NewStore(db)
	return svcsites.NewSiteService(store, nil),
		svcsites.NewDomainService(store, nil),
		siteimport.NewSiteImportExportService(siteimport.NewStore(db), nil),
		store, db
}

func newDomainRouter(api *DomainApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitDomainsRouter(r.Group("/admin"), api)
	return r
}

func newSiteRouter(api *SiteApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSitesRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// doJSON issues a JSON request and decodes the GVA envelope.
func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// doRaw issues a request and returns the recorder without decoding JSON (for
// the raw export download).
func doRaw(r http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// doMultipart issues a multipart form request carrying one file field and
// optional extra form values. It decodes the GVA envelope.
func doMultipart(t *testing.T, r *gin.Engine, path string, field, filename, content string, extra map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatalf("write file: %v", err)
	}
	for k, v := range extra {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("write field: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return rec, env
}

// errCode extracts the machine code from the GVA error envelope.
func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// itoa formats an int64 id for URL paths.
func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// act builds a concrete Casbin action.
func act(path, method string) permissions.Action {
	return permissions.Action{Path: path, Method: method}
}
