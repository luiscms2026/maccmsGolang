// Package contract1001 is the Q1001 cross-package contract regression for the
// D01 admin domain: 管理员列表 + 启停 (list + enable/disable) and the
// "rejection has no side effect" guarantee. It drives the REAL HTTP adapters
// (api/v1/cmsadmin.AdminApi) composed with the REAL orchestration slices
// (integration/cmsgrant.Manage for the permission-subset / target-subset /
// last-super guard, integration/cmsusers.Users for the disable-identity gate)
// over a real isolated SQLite database and casbin_rule table, exactly as an
// integrator would mount the /admin/admins route family.
//
// Scope audit (why these tests and not others):
//
//   - 管理员列表 GET /admin/admins was previously uncovered at any level: the
//     api/v1/cmsadmin unit tests never exercise List. This package is the first
//     black-box, cross-package coverage of pagination, name/status filtering,
//     the response whitelist (no password/random) and the admin.read denial.
//   - 管理员启停 was only covered one-way: disable (停) and the last-super /
//     target-subset negatives live in api/v1/cmsadmin/admins_test.go and
//     integration/cmsusers. The enable (启) path, the invalid-status-value
//     counter-example and the coarse admin.update permission denial on the
//     status route were uncovered. This package fills exactly those gaps and
//     re-asserts the full disable→enable cycle through the identity gate.
//   - 设置路由拒绝及无副作用 (config route rejection + no side effect) is
//     already owned by integration/cmsconfig (read/update cross-role matrix,
//     scope-point isolation, denial-no-side-effect, default-deny, envelope
//     contract) and integration/cmssettings (masking / idempotent replay). It
//     is intentionally NOT re-modelled here to avoid duplicating covered
//     scenarios.
//
// Everything runs with synthetic data only: no network, no real credentials.
package contract1001

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsgrant"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// readerRoleID is a non-super role holding only admin.read: it can list
	// admins but cannot change status (no admin.update).
	readerRoleID = 9527
	// updaterRoleID is a non-super role holding only admin.update: it can
	// change status but cannot list (no admin.read) — the list denial negative.
	updaterRoleID = 9529
)

// roleSetResolver reads a role's permission set from the real casbin_rule
// table (GVA's Casbin storage format), satisfying both cmsgrant.Resolver and
// the AdminApi's RoleSetResolver exactly as production wiring would through
// system.CasbinServiceApp.GetPolicyPathByAuthorityId.
type roleSetResolver struct{ db *gorm.DB }

func (r roleSetResolver) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
	type row struct{ V1, V2 string }
	var rows []row
	if err := r.db.WithContext(ctx).Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	infos := make([]request.CasbinInfo, 0, len(rows))
	for _, rw := range rows {
		infos = append(infos, request.CasbinInfo{Path: rw.V1, Method: rw.V2})
	}
	return permissions.FromCasbinInfos(infos), nil
}

// headerActor is the test stand-in for the production JWT+Casbin resolver: it
// reads the actor id from the X-Admin-Id header and resolves that admin's role
// to its Casbin permission set.
type headerActor struct {
	db       *gorm.DB
	resolver roleSetResolver
}

func (h headerActor) Resolve(c *gin.Context) (uint, *permissions.Set, error) {
	n, err := strconv.ParseUint(c.GetHeader("X-Admin-Id"), 10, 64)
	if err != nil || n == 0 {
		return 0, nil, errors.New("missing actor")
	}
	id := uint(n)
	var authorityID uint
	if err := h.db.WithContext(c.Request.Context()).
		Table("sys_users").
		Select("authority_id").
		Where("id = ? AND deleted_at IS NULL", id).
		Scan(&authorityID).Error; err != nil {
		return 0, nil, err
	}
	set, err := h.resolver.SetOf(c.Request.Context(), authorityID)
	if err != nil {
		return 0, nil, err
	}
	return id, set, nil
}

// fixture aggregates the handler + router + shared isolated SQLite database.
type fixture struct {
	db     *gorm.DB
	router *gin.Engine
	cat    *permissions.Catalog
}

// newFixture wires the full production path: real AdminApi, real cmsgrant.Manage
// and real cmsusers.Users over the real catalog and an isolated SQLite DB.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "contract1001.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	for _, s := range []string{
		`CREATE TABLE sys_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			username TEXT,
			password TEXT,
			enable INTEGER NOT NULL DEFAULT 1,
			authority_id INTEGER NOT NULL DEFAULT 888
		)`,
		`CREATE TABLE casbin_rule (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ptype TEXT,
			v0 TEXT,
			v1 TEXT,
			v2 TEXT,
			v3 TEXT,
			v4 TEXT,
			v5 TEXT
		)`,
	} {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}
	resolver := roleSetResolver{db: db}
	manage := cmsgrant.New(db, cat, resolver)
	users := cmsusers.New(db, identity.NewMapIndex(), identity.NewMapCache())
	api := cmsadmin.NewAdminApi(db, manage, headerActor{db: db, resolver: resolver}, users, resolver)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	cmsadmin.InitAdminRouter(r.Group("/admin"), api)
	return &fixture{db: db, router: r, cat: cat}
}

func seedUser(t *testing.T, db *gorm.DB, username string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, "x", enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

func seedRules(t *testing.T, db *gorm.DB, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if err := db.Exec(`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`, r[0], r[1], r[2]).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

func seedSuperRole(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedRules(t, db, permissions.NewSet(permissions.Wildcard).
		ToCasbinRules(strconv.FormatUint(uint64(superadmin.SuperAdminAuthorityID), 10)))
}

func seedRole(t *testing.T, db *gorm.DB, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	seedRules(t, db, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

func seedSuper(t *testing.T, db *gorm.DB, username string) uint {
	t.Helper()
	return seedUser(t, db, username, superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)
}

func rowEnable(t *testing.T, db *gorm.DB, id uint) int {
	t.Helper()
	var enable int
	if err := db.Raw(`SELECT enable FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&enable).Error; err != nil {
		t.Fatalf("rowEnable(%d): %v", id, err)
	}
	return enable
}

// envelope is the GVA code/data/msg body.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// adminItem is the whitelisted admin view (v11 ADMIN_FIELDS minus
// password/random): only non-sensitive identity columns are exposed.
type adminItem struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Status      int    `json:"status"`
	AuthorityID uint   `json:"authority_id"`
}

// doAs performs an HTTP request as the given actor id and decodes the envelope.
func doAs(t *testing.T, r *gin.Engine, method, path, actorID, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if actorID != "" {
		req.Header.Set("X-Admin-Id", actorID)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// decodeList extracts the paginated admin list payload from an envelope.
func decodeList(t *testing.T, env envelope) ([]adminItem, int64) {
	t.Helper()
	raw, ok := env.Data["list"]
	if !ok {
		t.Fatalf("response data has no list: %#v", env.Data)
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal list: %v", err)
	}
	var items []adminItem
	if err := json.Unmarshal(b, &items); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	total, ok := env.Data["total"].(float64)
	if !ok {
		t.Fatalf("response data has no numeric total: %#v", env.Data)
	}
	return items, int64(total)
}

// requireForbidden asserts the GVA forbidden envelope (HTTP 403, code=7,
// data.error=forbidden) and returns the recorder for further checks.
func requireForbidden(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

// TestD01 is the D01 domain entry for this contract. It runs the two
// acceptance slices this package owns: the admin list (分页/筛选/白名单/权限)
// and the admin enable/disable cycle (启停 + 失败反例 + 无副作用).
func TestD01(t *testing.T) {
	t.Run("admin_list", func(t *testing.T) {
		t.Run("paginates_desc_and_reports_total", testAdminListPaginates)
		t.Run("filters_by_name", testAdminListFiltersByName)
		t.Run("filters_by_status_v11_mapping", testAdminListFiltersByStatus)
		t.Run("whitelist_omits_password", testAdminListWhitelistOmitsPassword)
		t.Run("empty_result_zero_total", testAdminListEmptyResult)
		t.Run("denied_without_admin_read_403", testAdminListDeniedWithoutRead)
	})
	t.Run("admin_status", func(t *testing.T) {
		t.Run("disable_then_reenable_cycle", testAdminStatusDisableThenReenable)
		t.Run("invalid_status_value_422_no_side_effect", testAdminStatusInvalidValueNoSideEffect)
		t.Run("denied_without_admin_update_403_no_side_effect", testAdminStatusDeniedWithoutUpdateNoSideEffect)
	})
}

// testAdminListPaginates verifies GET /admin/admins pagination: page/per_page
// limits the rows (ordered id DESC) and total always reports the full count.
func testAdminListPaginates(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "lister-super")

	ids := make([]uint, 0, 5)
	for i := 1; i <= 5; i++ {
		ids = append(ids, seedUser(t, f.db, "page-user-"+strconv.Itoa(i), superadmin.EnableNormal, readerRoleID))
	}

	actorID := strconv.FormatUint(uint64(actor), 10)

	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins?page=1&per_page=2", actorID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("page 1: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	items, total := decodeList(t, env)
	if total != 6 { // 5 seeded + the actor
		t.Fatalf("page 1 total = %d, want 6", total)
	}
	if len(items) != 2 {
		t.Fatalf("page 1 len = %d, want 2", len(items))
	}
	// id DESC: the two highest seeded ids come first.
	if items[0].ID != ids[4] || items[1].ID != ids[3] {
		t.Fatalf("page 1 ids = [%d %d], want [%d %d]", items[0].ID, items[1].ID, ids[4], ids[3])
	}

	w, env = doAs(t, f.router, http.MethodGet, "/admin/admins?page=3&per_page=2", actorID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("page 3: expected 200, got %d", w.Code)
	}
	items, total = decodeList(t, env)
	if total != 6 {
		t.Fatalf("page 3 total = %d, want 6", total)
	}
	if len(items) != 2 {
		t.Fatalf("page 3 len = %d, want 2", len(items))
	}
	// id DESC: page 3 (offset 4) is the lowest seeded id then the actor id.
	if items[0].ID != ids[0] || items[1].ID != actor {
		t.Fatalf("page 3 ids = [%d %d], want [%d %d]", items[0].ID, items[1].ID, ids[0], actor)
	}

	// A page beyond the range returns 200 with an empty list and the full total.
	w, env = doAs(t, f.router, http.MethodGet, "/admin/admins?page=4&per_page=2", actorID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("page 4: expected 200, got %d", w.Code)
	}
	items, total = decodeList(t, env)
	if total != 6 {
		t.Fatalf("page 4 total = %d, want 6", total)
	}
	if len(items) != 0 {
		t.Fatalf("page 4 len = %d, want 0 (6 rows / 2 per page = 3 pages)", len(items))
	}
}

// testAdminListFiltersByName verifies the name query performs a substring
// (LIKE %name%) filter on the whitelisted username column.
func testAdminListFiltersByName(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "lister-super")

	seedUser(t, f.db, "alice-editor", superadmin.EnableNormal, readerRoleID)
	seedUser(t, f.db, "bob-editor", superadmin.EnableNormal, readerRoleID)
	seedUser(t, f.db, "carol", superadmin.EnableNormal, readerRoleID)

	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins?name=editor", strconv.FormatUint(uint64(actor), 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("filter by name: expected 200, got %d", w.Code)
	}
	items, total := decodeList(t, env)
	if total != 2 || len(items) != 2 {
		t.Fatalf("name=editor: total=%d len=%d, want 2/2", total, len(items))
	}
	for _, it := range items {
		if !strings.Contains(it.Name, "editor") {
			t.Fatalf("name filter leaked %q", it.Name)
		}
	}
}

// testAdminListFiltersByStatus verifies the v11 status filter mapping: status=0
// (禁用) selects enable=2 (frozen) rows and status=1 (正常) selects enable=1.
func testAdminListFiltersByStatus(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "lister-super")

	frozen := seedUser(t, f.db, "frozen-one", superadmin.EnableFrozen, readerRoleID)
	normal := seedUser(t, f.db, "normal-one", superadmin.EnableNormal, readerRoleID)

	actorID := strconv.FormatUint(uint64(actor), 10)

	// status=0 → only the frozen admin (and any other frozen row).
	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins?status=0", actorID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=0: expected 200, got %d", w.Code)
	}
	items, _ := decodeList(t, env)
	if len(items) != 1 || items[0].ID != frozen {
		t.Fatalf("status=0: got %v, want only frozen-one (%d)", items, frozen)
	}
	if items[0].Status != 0 {
		t.Fatalf("status=0: item status = %d, want 0", items[0].Status)
	}

	// status=1 → only the enabled admins (actor + normal-one).
	w, env = doAs(t, f.router, http.MethodGet, "/admin/admins?status=1", actorID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=1: expected 200, got %d", w.Code)
	}
	items, total := decodeList(t, env)
	if total != 2 {
		t.Fatalf("status=1: total = %d, want 2", total)
	}
	for _, it := range items {
		if it.Status != 1 {
			t.Fatalf("status=1: item %q status = %d, want 1", it.Name, it.Status)
		}
		if it.ID == frozen {
			t.Fatalf("status=1 must not return frozen row %d", frozen)
		}
	}
	_ = normal
}

// testAdminListWhitelistOmitsPassword verifies the response whitelist: every
// list item carries only id/name/status/authority_id and never the password or
// random columns (v11 ADMIN_FIELDS 不含 password/random).
func testAdminListWhitelistOmitsPassword(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "lister-super")
	seedUser(t, f.db, "victim", superadmin.EnableNormal, readerRoleID)

	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins", strconv.FormatUint(uint64(actor), 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	rawList, ok := env.Data["list"].([]any)
	if !ok {
		t.Fatalf("list is not an array: %#v", env.Data["list"])
	}
	if len(rawList) == 0 {
		t.Fatal("expected non-empty list")
	}
	for i, raw := range rawList {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("item %d is not an object: %#v", i, raw)
		}
		for _, forbidden := range []string{"password", "random"} {
			if _, present := m[forbidden]; present {
				t.Fatalf("item %d leaks forbidden field %q: %#v", i, forbidden, m)
			}
		}
		for _, allowed := range []string{"id", "name", "status", "authority_id"} {
			if _, present := m[allowed]; !present {
				t.Fatalf("item %d missing whitelisted field %q: %#v", i, allowed, m)
			}
		}
	}
}

// testAdminListEmptyResult verifies a filter matching nothing returns 200 with
// an empty list and total 0 (not an error).
func testAdminListEmptyResult(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "lister-super")
	seedUser(t, f.db, "someone", superadmin.EnableNormal, readerRoleID)

	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins?name=no-such-admin", strconv.FormatUint(uint64(actor), 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("empty filter: expected 200, got %d", w.Code)
	}
	items, total := decodeList(t, env)
	if total != 0 || len(items) != 0 {
		t.Fatalf("empty filter: total=%d len=%d, want 0/0", total, len(items))
	}
}

// testAdminListDeniedWithoutRead is the failure counter-example for the list
// route: an admin holding admin.update but NOT admin.read is refused 403 with
// the forbidden envelope, while a reader role on the same action succeeds.
func testAdminListDeniedWithoutRead(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, updaterRoleID, "admin.update")
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")

	updater := seedUser(t, f.db, "updater-only", superadmin.EnableNormal, updaterRoleID)
	reader := seedUser(t, f.db, "reader-only", superadmin.EnableNormal, readerRoleID)

	// 拒绝：只有 admin.update、无 admin.read。
	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins", strconv.FormatUint(uint64(updater), 10), "")
	requireForbidden(t, w, env)

	// 允许：同一动作，持 admin.read 的角色成功。
	w, _ = doAs(t, f.router, http.MethodGet, "/admin/admins", strconv.FormatUint(uint64(reader), 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("reader list: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
}

// testAdminStatusDisableThenReenable is the full 启停 cycle through the
// identity gate: a super-admin disables (停) a non-super admin (200, enable
// frozen, the disabled admin's next request is refused 401), then re-enables
// (启) them (200, enable normal, identity restored to 200). This exercises the
// previously-uncovered enable path and the AdminApi ↔ cmsusers.Users ↔
// identity.Service composition.
func testAdminStatusDisableThenReenable(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "operator-super")
	target := seedUser(t, f.db, "worker", superadmin.EnableNormal, readerRoleID)

	actorID := strconv.FormatUint(uint64(actor), 10)
	targetID := strconv.FormatUint(uint64(target), 10)
	statusPath := "/admin/admins/" + targetID + "/status"

	// 停：超管禁用非超管 → 200，enable=2（冻结）。
	w, _ := doAs(t, f.router, http.MethodPut, statusPath, actorID, `{"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("disable: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if got := rowEnable(t, f.db, target); got != superadmin.EnableFrozen {
		t.Fatalf("disable: enable = %d, want %d", got, superadmin.EnableFrozen)
	}

	// 被禁用者旧身份立即拒绝（identity gate 现查 enable，不主动撤销 token）。
	w, env := doAs(t, f.router, http.MethodGet, "/admin/admins", targetID, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled identity list: expected 401, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || env.Data["error"] != "unauthorized" {
		t.Fatalf("disabled identity envelope = %#v, want unauthorized", env)
	}

	// 启：超管重新启用 → 200，enable=1（正常）。
	w, _ = doAs(t, f.router, http.MethodPut, statusPath, actorID, `{"status":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reenable: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if got := rowEnable(t, f.db, target); got != superadmin.EnableNormal {
		t.Fatalf("reenable: enable = %d, want %d", got, superadmin.EnableNormal)
	}

	// 身份恢复：被重新启用的管理员可再次通过 identity gate。
	w, _ = doAs(t, f.router, http.MethodGet, "/admin/admins", targetID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("reenabled identity list: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
}

// testAdminStatusInvalidValueNoSideEffect is the failure counter-example for
// the status route: an out-of-contract status value (2, -1) or a non-numeric
// body is refused 422 validation_failed and the target stays enabled — no
// write, no side effect.
func testAdminStatusInvalidValueNoSideEffect(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "operator-super")
	target := seedUser(t, f.db, "worker", superadmin.EnableNormal, readerRoleID)

	actorID := strconv.FormatUint(uint64(actor), 10)
	statusPath := "/admin/admins/" + strconv.FormatUint(uint64(target), 10) + "/status"

	for _, body := range []string{`{"status":2}`, `{"status":-1}`, `{"status":"x"}`} {
		w, env := doAs(t, f.router, http.MethodPut, statusPath, actorID, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid status %s: expected 422, got %d (body %s)", body, w.Code, w.Body.String())
		}
		if env.Data["error"] != "validation_failed" {
			t.Fatalf("invalid status %s: error = %#v, want validation_failed", body, env.Data["error"])
		}
		if got := rowEnable(t, f.db, target); got != superadmin.EnableNormal {
			t.Fatalf("invalid status %s must have no side effect: enable = %d, want %d", body, got, superadmin.EnableNormal)
		}
	}
}

// testAdminStatusDeniedWithoutUpdateNoSideEffect is the coarse-permission
// failure counter-example for the status route: a role with admin.read but NOT
// admin.update is refused 403 and the target's enable value is unchanged.
func testAdminStatusDeniedWithoutUpdateNoSideEffect(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedRole(t, f.db, f.cat, readerRoleID, "admin.read")
	actor := seedSuper(t, f.db, "operator-super")
	reader := seedUser(t, f.db, "reader-only", superadmin.EnableNormal, readerRoleID)
	target := seedUser(t, f.db, "victim", superadmin.EnableNormal, readerRoleID)

	w, env := doAs(t, f.router, http.MethodPut,
		"/admin/admins/"+strconv.FormatUint(uint64(target), 10)+"/status",
		strconv.FormatUint(uint64(reader), 10), `{"status":0}`)
	requireForbidden(t, w, env)
	if got := rowEnable(t, f.db, target); got != superadmin.EnableNormal {
		t.Fatalf("denied status must have no side effect: enable = %d, want %d", got, superadmin.EnableNormal)
	}

	// 对照：超管同一动作成功（允许/拒绝纯由角色决定）。
	w, _ = doAs(t, f.router, http.MethodPut,
		"/admin/admins/"+strconv.FormatUint(uint64(target), 10)+"/status",
		strconv.FormatUint(uint64(actor), 10), `{"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("super disable victim: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if got := rowEnable(t, f.db, target); got != superadmin.EnableFrozen {
		t.Fatalf("super disable victim: enable = %d, want %d", got, superadmin.EnableFrozen)
	}
}
