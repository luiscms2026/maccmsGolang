package openapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	openappapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/openapp"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	schemaopenapp "github.com/flipped-aurora/gin-vue-admin/server/service/schema/openapp"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testKey is a synthetic 32-byte AES key for tests only (never a real secret).
func testKey() []byte { return bytes.Repeat([]byte{0x2a}, 32) }

func mustProtector(t *testing.T) *credentials.AESProtector {
	t.Helper()
	prot, err := credentials.NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	return prot
}

// syntheticRoles maps synthetic role ids (carried in the X-Test-Role header) to
// their v11 auth point lists. "super" is the v11 ["*"] marker; the rest model
// the three open_app points plus one unrelated point for the denial negative.
var syntheticRoles = map[string][]string{
	"super":      {"*"},
	"appReader":  {"open_app.read"},
	"appWriter":  {"open_app.update"},
	"appDeleter": {"open_app.delete"},
	"unrelated":  {"admin.read"},
}

// roleActorResolver implements openappapi.ActorResolver over the real
// permissions.DefaultCatalog: it reads the synthetic X-Test-Role header, maps it
// to a point list, and resolves that list through the real catalog into the
// *permissions.Set the HTTP adapter then checks with Set.Allows. An unknown or
// absent role resolves to an empty set (default deny). This is the same
// production seam a JWT+Casbin resolver fills; only the role lookup is synthetic.
type roleActorResolver struct {
	roles map[string][]string
	cat   *permissions.Catalog
}

func (r roleActorResolver) Resolve(c *gin.Context) (uint, *permissions.Set, error) {
	role := c.GetHeader("X-Test-Role")
	set, err := r.setFor(role)
	if err != nil {
		return 0, nil, err
	}
	return 0, set, nil
}

func (r roleActorResolver) setFor(role string) (*permissions.Set, error) {
	points, ok := r.roles[role]
	if !ok {
		return permissions.NewSet(), nil
	}
	set := permissions.NewSet()
	for _, p := range points {
		if p == "*" {
			set.Add(permissions.Wildcard)
			continue
		}
		pt, ok := r.cat.Point(p)
		if !ok {
			return nil, fmt.Errorf("openapp: unknown point %q", p)
		}
		for _, a := range pt.Actions {
			set.Add(a)
		}
	}
	return set, nil
}

// newRouter wires the real T15 HTTP adapter over the given credential service,
// with the real permissions catalog and the synthetic role resolver.
func newRouter(t *testing.T, svc openappapi.OpenAppService, roles map[string][]string) *gin.Engine {
	t.Helper()
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog: %v", err)
	}
	api := openappapi.NewOpenAppApi(svc, roleActorResolver{roles: roles, cat: cat})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	openappapi.InitOpenAppRouter(r.Group("/admin"), api)
	return r
}

// countingService wraps an openappapi.OpenAppService and counts every call, so
// the permission-rejection test can prove a denied request never reaches the
// service (and therefore never queries the store).
type countingService struct {
	inner openappapi.OpenAppService
	mu    sync.Mutex
	calls int
}

func (s *countingService) List(ctx context.Context, q credentials.ListQuery) (credentials.Page, error) {
	s.bump()
	return s.inner.List(ctx, q)
}
func (s *countingService) Create(ctx context.Context, in credentials.CreateInput) (*credentials.OpenApp, error) {
	s.bump()
	return s.inner.Create(ctx, in)
}
func (s *countingService) Detail(ctx context.Context, id uint64) (*credentials.OpenApp, error) {
	s.bump()
	return s.inner.Detail(ctx, id)
}
func (s *countingService) Update(ctx context.Context, id uint64, in credentials.UpdateInput) (*credentials.OpenApp, error) {
	s.bump()
	return s.inner.Update(ctx, id, in)
}
func (s *countingService) UpdateStatus(ctx context.Context, id uint64, status int8) (*credentials.OpenApp, error) {
	s.bump()
	return s.inner.UpdateStatus(ctx, id, status)
}
func (s *countingService) ResetSecret(ctx context.Context, id uint64) (*credentials.OpenApp, error) {
	s.bump()
	return s.inner.ResetSecret(ctx, id)
}
func (s *countingService) Delete(ctx context.Context, id uint64) error {
	s.bump()
	return s.inner.Delete(ctx, id)
}
func (s *countingService) bump() {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
}
func (s *countingService) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// doRequest drives one HTTP request through the router with an optional
// synthetic role header and body, and decodes the GVA envelope.
func doRequest(t *testing.T, r *gin.Engine, role, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func dataString(env envelope, key string) string {
	s, _ := env.Data[key].(string)
	return s
}

// TestD17 is the D17 domain entry for the open-app management integration. It
// runs the acceptance slices this package owns: G01 (create → mask → reset →
// delete), G02 (permission rejection never queries the store), G03 (version
// migration + synthetic app round-trip against an isolated MySQL 8.4), and G04
// (responses and logs never leak the plaintext secret).
func TestD17(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("create_then_mask_then_reset_then_delete", testD17G01)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("permission_rejection_does_not_query_store", testD17G02)
	})
	t.Run("G03", func(t *testing.T) {
		t.Run("version_migration_and_synthetic_app_roundtrip", testD17G03)
	})
	t.Run("G04", func(t *testing.T) {
		t.Run("secret_never_leaks", testD17G04)
	})
}

// testD17G01 verifies the v11 G1 flow over the real HTTP adapter + credentials
// service: POST create (201, one-shot plaintext) → store holds only the
// protected representation → GET detail returns SecretMask (never the
// plaintext) → POST reset-secret returns a new plaintext and the old secret is
// no longer recoverable → DELETE hard-deletes so a follow-up detail is 404.
func testD17G01(t *testing.T) {
	store := credentials.NewMemoryStore()
	prot := mustProtector(t)
	svc := credentials.New(store, credentials.NewMemoryCache(), nil, prot)
	r := newRouter(t, svc, syntheticRoles)

	w, env := doRequest(t, r, "super", http.MethodPost, "/admin/open-apps", `{"name":"app-one"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	secret := dataString(env, "app_secret")
	if secret == "" || secret == credentials.SecretMask {
		t.Fatalf("create: app_secret = %q, want one-shot plaintext", secret)
	}
	if dataString(env, "app_key") == "" {
		t.Fatal("create: app_key is empty")
	}

	// At rest: only the protected representation, never the plaintext.
	rows := store.Rows()
	if len(rows) != 1 {
		t.Fatalf("stored rows = %d, want 1", len(rows))
	}
	if rows[0].AppSecret == secret {
		t.Fatal("store holds the plaintext secret; protected storage violated")
	}
	revealed, err := prot.Reveal(context.Background(), rows[0].AppSecret)
	if err != nil {
		t.Fatalf("Reveal stored secret: %v", err)
	}
	if revealed != secret {
		t.Fatalf("Reveal(stored) = %q, want %q", revealed, secret)
	}

	// Read path masks.
	w, env = doRequest(t, r, "super", http.MethodGet, "/admin/open-apps/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "app_secret"); got != credentials.SecretMask {
		t.Fatalf("detail: app_secret = %q, want SecretMask", got)
	}

	// Reset-secret rotates.
	w, env = doRequest(t, r, "super", http.MethodPost, "/admin/open-apps/1/reset-secret", "")
	if w.Code != http.StatusOK {
		t.Fatalf("reset-secret: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	newSecret := dataString(env, "app_secret")
	if newSecret == "" || newSecret == credentials.SecretMask || newSecret == secret {
		t.Fatalf("reset-secret: app_secret = %q, want a fresh one-shot plaintext", newSecret)
	}
	rows = store.Rows()
	revealedNew, err := prot.Reveal(context.Background(), rows[0].AppSecret)
	if err != nil {
		t.Fatalf("Reveal after reset: %v", err)
	}
	if revealedNew != newSecret || revealedNew == secret {
		t.Fatal("old secret still recoverable after reset (取舍 7 violated)")
	}

	// Hard delete: a follow-up detail is 404.
	w, _ = doRequest(t, r, "super", http.MethodDelete, "/admin/open-apps/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	w, _ = doRequest(t, r, "super", http.MethodGet, "/admin/open-apps/1", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("detail after delete: status = %d, want 404 (hard delete)", w.Code)
	}
}

// testD17G02 proves 权限拒绝不查库 across the composition boundary: an actor
// holding only the unrelated admin.read point is refused 403 on every
// /admin/open-apps route, and the counting service proves zero service (hence
// zero store) calls happened.
func testD17G02(t *testing.T) {
	base := credentials.New(credentials.NewMemoryStore(), credentials.NewMemoryCache(), nil, mustProtector(t))
	counting := &countingService{inner: base}
	r := newRouter(t, counting, syntheticRoles)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/open-apps", ""},
		{http.MethodPost, "/admin/open-apps", `{"name":"x"}`},
		{http.MethodGet, "/admin/open-apps/1", ""},
		{http.MethodPut, "/admin/open-apps/1", `{"name":"x"}`},
		{http.MethodDelete, "/admin/open-apps/1", ""},
		{http.MethodPost, "/admin/open-apps/1/reset-secret", ""},
		{http.MethodPut, "/admin/open-apps/1/status", `{"status":0}`},
	}
	for _, tc := range cases {
		w, env := doRequest(t, r, "unrelated", tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if dataString(env, "error") != "forbidden" {
			t.Fatalf("%s %s: error = %q, want forbidden", tc.method, tc.path, dataString(env, "error"))
		}
	}
	if n := counting.count(); n != 0 {
		t.Fatalf("denied requests triggered %d service calls; want 0 (权限拒绝不查库)", n)
	}
}

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by
// OPENAPP_TEST_MYSQL_DSN (a database-level DSN for a disposable empty schema),
// and drops open_app + schema_migrations first so the test starts empty. It
// skips when the DSN is unset (the unit slice stays green without a MySQL) but
// fails — not skips — when the DSN is set and unreachable.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("OPENAPP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("OPENAPP_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑版本迁移与 GORM 对接断言")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS open_app`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
	return db
}

// testD17G03 closes the version-migration loop over real MySQL: the H02
// registration entry (schema/openapp.Migrations()) is applied through the F00
// version ledger, a replay applies nothing and does not drift the fingerprint,
// the ledger records version 20260920000101, and the migrated open_app table
// then serves the T15 HTTP adapter + credentials GORM store end-to-end — a
// synthetic app is created (201, one-shot plaintext), the at-rest app_secret is
// the protected representation (never the plaintext) and the read path masks.
func testD17G03(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	ledger := versionledger.New(versionledger.NewGormStore(db))

	n1, err := ledger.Up(ctx, schemaopenapp.Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("open_app") {
		t.Fatal("open_app table missing after first Up")
	}
	fp1, err := ledger.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay is a reentrant no-op with no schema drift.
	n2, err := ledger.Up(ctx, schemaopenapp.Migrations())
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}
	fp2, err := ledger.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}
	applied, err := ledger.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != schemaopenapp.Version {
		t.Fatalf("applied versions = %v, want [%d]", applied, schemaopenapp.Version)
	}

	// Wire the real credentials service over the migrated table, then the real
	// T15 HTTP adapter over the real permissions catalog (wildcard actor).
	prot := mustProtector(t)
	svc := credentials.New(credentials.NewGormStore(db), credentials.NewMemoryCache(), nil, prot)
	r := newRouter(t, svc, syntheticRoles)

	w, env := doRequest(t, r, "super", http.MethodPost, "/admin/open-apps", `{"name":"synthetic-app"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	secret := dataString(env, "app_secret")
	if secret == "" || secret == credentials.SecretMask {
		t.Fatalf("create: app_secret = %q, want one-shot plaintext", secret)
	}

	// At-rest in the migrated MySQL table: protected representation only.
	var stored struct {
		AppKey    string
		AppSecret string
		Status    int8
	}
	if err := db.Table("open_app").
		Select("app_key, app_secret, status").
		Where("id = ?", 1).
		Scan(&stored).Error; err != nil {
		t.Fatalf("read open_app row: %v", err)
	}
	if stored.AppSecret == secret {
		t.Fatal("MySQL open_app.app_secret holds the plaintext; protected storage violated")
	}
	if !strings.HasPrefix(stored.AppSecret, "v1:") {
		t.Fatalf("MySQL app_secret = %q, want the reversible v1: protected representation", stored.AppSecret)
	}
	revealed, err := prot.Reveal(ctx, stored.AppSecret)
	if err != nil {
		t.Fatalf("Reveal(stored): %v", err)
	}
	if revealed != secret {
		t.Fatalf("Reveal(stored) = %q, want %q", revealed, secret)
	}
	if stored.Status != credentials.StatusEnabled {
		t.Fatalf("stored status = %d, want enabled", stored.Status)
	}

	// Read path masks.
	w, env = doRequest(t, r, "super", http.MethodGet, "/admin/open-apps/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "app_secret"); got != credentials.SecretMask {
		t.Fatalf("detail: app_secret = %q, want SecretMask", got)
	}
}

// testD17G04 proves 响应与日志脱敏: every read/error path returns only the
// mask or a fixed machine code (never the plaintext secret), and gin's request
// logger — which writes the status/method/path only, never a body — produces
// output that never contains the one-shot plaintext. The logger is asserted
// non-empty so the check cannot pass vacuously.
func testD17G04(t *testing.T) {
	store := credentials.NewMemoryStore()
	prot := mustProtector(t)
	svc := credentials.New(store, credentials.NewMemoryCache(), nil, prot)
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog: %v", err)
	}
	api := openappapi.NewOpenAppApi(svc, roleActorResolver{roles: syntheticRoles, cat: cat})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	var buf bytes.Buffer
	r.Use(gin.LoggerWithWriter(&buf))
	openappapi.InitOpenAppRouter(r.Group("/admin"), api)

	_, env := doRequest(t, r, "super", http.MethodPost, "/admin/open-apps", `{"name":"app-one"}`)
	secret := dataString(env, "app_secret")
	if secret == "" || secret == credentials.SecretMask {
		t.Fatalf("create: app_secret = %q, want one-shot plaintext", secret)
	}

	readPaths := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/open-apps", ""},
		{http.MethodGet, "/admin/open-apps/1", ""},
		{http.MethodPut, "/admin/open-apps/1", `{"name":"renamed"}`},
		{http.MethodPut, "/admin/open-apps/1/status", `{"status":0}`},
	}
	for _, tc := range readPaths {
		w, _ := doRequest(t, r, "super", tc.method, tc.path, tc.body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d, want 200 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s %s: response leaked the plaintext secret", tc.method, tc.path)
		}
	}

	failPaths := []struct{ method, path, body string }{
		{http.MethodPost, "/admin/open-apps", `{"name":"x","bogus":1}`},
		{http.MethodGet, "/admin/open-apps/999999", ""},
		{http.MethodPut, "/admin/open-apps/abc/status", `{"status":0}`},
		{http.MethodPut, "/admin/open-apps/1/status", `{"status":9}`},
	}
	for _, tc := range failPaths {
		w, env := doRequest(t, r, "super", tc.method, tc.path, tc.body)
		if w.Code < 400 {
			t.Fatalf("%s %s: status = %d, want >=400 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s %s: error response leaked the plaintext secret", tc.method, tc.path)
		}
		if env.Code != 7 || env.Msg == "" || dataString(env, "error") == "" {
			t.Fatalf("%s %s: unexpected envelope %+v", tc.method, tc.path, env)
		}
	}

	// Reset-secret also surfaces a plaintext; exercise it so the logger sees it.
	doRequest(t, r, "super", http.MethodPost, "/admin/open-apps/1/reset-secret", "")

	if buf.Len() == 0 {
		t.Fatal("logger captured no output; log-desensitization assertion is vacuous")
	}
	if strings.Contains(buf.String(), secret) {
		t.Fatal("log output leaked the plaintext secret")
	}
}
