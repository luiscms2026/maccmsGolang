package access

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// now is the fixed whole-second instant every SQL regression boundary is
// measured against (UTC, matching ts).
var now = ts("2026-12-15 12:00:00")

// allPopedom is the v11 DefaultUserGroupSeed::POPEDOM_ALL JSON shape: every
// column (1..5) granted for the wildcard `*` key.
const allPopedom = `{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}`

// gormFixture wires access.Service to GormDefinitions + groups.GormStore over a
// temp SQLite database whose inline DDL mirrors the v11 `user` / `user_group` /
// `user_group_map` columns the content gate reads. Synthetic data only; no
// network, no real data.
type gormFixture struct {
	db   *gorm.DB
	defs *GormDefinitions
	svc  *Service
}

func newGormFixture(t *testing.T) *gormFixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "access.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE user (
			id INTEGER PRIMARY KEY,
			vip_end_at TEXT
		)`,
		`CREATE TABLE user_group (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1,
			type_rules TEXT,
			popedom TEXT
		)`,
		`CREATE TABLE user_group_map (
			user_id INTEGER NOT NULL,
			group_id INTEGER NOT NULL,
			sort INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (user_id, group_id)
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	defs := NewGormDefinitions(db)
	return &gormFixture{db: db, defs: defs, svc: New(defs, groups.New(groups.NewGormStore(db)))}
}

// seedUser inserts a user row; vipEndAt is a `Y-m-d H:i:s` string or "" for
// NULL.
func (f *gormFixture) seedUser(t *testing.T, id uint32, vipEndAt string) {
	t.Helper()
	var v any
	if vipEndAt != "" {
		v = vipEndAt
	}
	if err := f.db.Exec(`INSERT INTO user (id, vip_end_at) VALUES (?, ?)`, id, v).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

// seedGroup inserts a user_group definition row. typeRules/popedom are JSON
// text; "" means NULL.
func (f *gormFixture) seedGroup(t *testing.T, id uint16, status int, typeRules, popedom string) {
	t.Helper()
	var tr, po any
	if typeRules != "" {
		tr = typeRules
	}
	if popedom != "" {
		po = popedom
	}
	if err := f.db.Exec(
		`INSERT INTO user_group (id, status, type_rules, popedom) VALUES (?, ?, ?, ?)`,
		id, status, tr, po,
	).Error; err != nil {
		t.Fatalf("seed group %d: %v", id, err)
	}
}

// seedMap inserts a user_group_map row.
func (f *gormFixture) seedMap(t *testing.T, userID uint32, groupID uint16, sort int) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (?, ?, ?)`,
		userID, groupID, sort,
	).Error; err != nil {
		t.Fatalf("seed map %d/%d: %v", userID, groupID, err)
	}
}

// seedTightenedGroups mirrors access_test.go's tightenedGroups() over SQL rows:
//
//	group 1 (guest):   play (col 3) on free types 1,2
//	group 2 (default): play on free types 1,2 and member type 50
//	group 3 (VIP):     play on paid type 100 only
func (f *gormFixture) seedTightenedGroups(t *testing.T) {
	t.Helper()
	f.seedGroup(t, 1, 1, `[1,2]`, `{"1":{"3":true},"2":{"3":true}}`)
	f.seedGroup(t, 2, 1, `[1,2,50]`, `{"1":{"3":true},"2":{"3":true},"50":{"3":true}}`)
	f.seedGroup(t, 3, 1, `[100]`, `{"100":{"3":true}}`)
}

// TestD08 is the domain acceptance entry for the content-gate GORM adapter (the
// SQLite inline-DDL regression). It drives the real GormDefinitions through
// access.Service + groups.Service, so an empty or skipped run cannot masquerade
// as a pass.
func TestD08(t *testing.T) {
	t.Run("gorm_definitions_read", func(t *testing.T) {
		t.Run("reads_status_type_rules_popedom", testGormDefinitionsRead)
		t.Run("empty_ids_empty_result", testGormDefinitionsEmpty)
		t.Run("missing_table_error_propagates", testGormDefinitionsError)
	})
	t.Run("gorm_content_gate", func(t *testing.T) {
		t.Run("guest_paid_category_denied", testGormGuestPaidDenied)
		t.Run("paid_vip_expires_next_request", testGormPaidExpiresNextRequest)
		t.Run("free_group_always_readable", testGormFreeGroupReadable)
		t.Run("no_mapping_falls_back_to_group2", testGormNoMappingFallback)
	})
}

// testGormDefinitionsRead verifies the definition read over real SQL rows:
// status/type_rules/popedom are parsed back into the Group shape, a disabled
// group keeps status 0, and unknown ids are simply absent.
func testGormDefinitionsRead(t *testing.T) {
	f := newGormFixture(t)

	f.seedGroup(t, 1, 1, `["*"]`, allPopedom)
	f.seedGroup(t, 4, 1, `[1,2]`, `{"1":{"3":true}}`)
	f.seedGroup(t, 5, 0, `["*"]`, allPopedom)

	got, err := f.defs.Get(context.Background(), []uint16{1, 4, 5, 99})
	if err != nil {
		t.Fatalf("Get = %v", err)
	}
	if _, ok := got[99]; ok {
		t.Fatalf("Get must not include unknown id 99: %#v", got)
	}

	// Group 1 (all-open seed): wildcard rule + wildcard all-on popedom.
	g1 := got[1]
	if g1.ID != 1 || g1.Status != 1 {
		t.Fatalf("group 1 = %+v, want id 1 status 1", g1)
	}
	if !reflect.DeepEqual(g1.Rules, []Key{WildcardKey}) {
		t.Fatalf("group 1 rules = %+v, want [wildcard]", g1.Rules)
	}
	if !reflect.DeepEqual(g1.Popedom, map[Key]map[int]bool{WildcardKey: allColumns()}) {
		t.Fatalf("group 1 popedom = %+v, want wildcard all-on", g1.Popedom)
	}

	// Group 4 (tightened): concrete type rules + concrete popedom key.
	g4 := got[4]
	if !reflect.DeepEqual(g4.Rules, []Key{TypeKey(1), TypeKey(2)}) {
		t.Fatalf("group 4 rules = %+v, want [1 2]", g4.Rules)
	}
	if !reflect.DeepEqual(g4.Popedom, map[Key]map[int]bool{TypeKey(1): {3: true}}) {
		t.Fatalf("group 4 popedom = %+v, want type 1 play-only", g4.Popedom)
	}

	// Group 5 (disabled): status 0 preserved.
	if g5 := got[5]; g5.Status != 0 {
		t.Fatalf("group 5 status = %d, want 0 (disabled)", g5.Status)
	}
}

// testGormDefinitionsEmpty verifies the empty-ids short-circuit returns an
// empty (non-nil) result without touching the table.
func testGormDefinitionsEmpty(t *testing.T) {
	f := newGormFixture(t)
	got, err := f.defs.Get(context.Background(), nil)
	if err != nil {
		t.Fatalf("Get(nil) = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Get(nil) = %#v, want empty", got)
	}
}

// testGormDefinitionsError is the SQL-level fault injection: dropping the table
// out from under the adapter must surface the real storage error, not silently
// return an empty definition set.
func testGormDefinitionsError(t *testing.T) {
	f := newGormFixture(t)
	if err := f.db.Exec(`DROP TABLE user_group`).Error; err != nil {
		t.Fatalf("drop user_group: %v", err)
	}
	if _, err := f.defs.Get(context.Background(), []uint16{1}); err == nil {
		t.Fatal("Get after drop = nil, want non-nil")
	}
}

// testGormGuestPaidDenied is acceptance 1: a guest (userID 0) is always group
// 1, which does not cover the paid type 100, so the gate denies — while the
// same guest still reads the free type 1.
func testGormGuestPaidDenied(t *testing.T) {
	f := newGormFixture(t)
	f.seedTightenedGroups(t)

	ctx := context.Background()
	got, err := f.svc.IsAllowed(ctx, 0, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(guest, paid) = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(guest, 100, play) = true, want false (paid category denied)")
	}

	got, err = f.svc.IsAllowed(ctx, 0, 1, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(guest, free) = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(guest, 1, play) = false, want true (free category open)")
	}
}

// testGormPaidExpiresNextRequest is acceptance 2: the same paid member is
// allowed while vip_end_at is strictly future, and denied the very next
// request once vip_end_at reaches now (exclusive boundary).
func testGormPaidExpiresNextRequest(t *testing.T) {
	f := newGormFixture(t)
	f.seedTightenedGroups(t)
	f.seedUser(t, 7, "2026-12-15 12:00:01") // future → active
	f.seedMap(t, 7, vip.DefaultGroupID, 0)
	f.seedMap(t, 7, 3, 1) // paid VIP

	ctx := context.Background()
	got, err := f.svc.IsAllowed(ctx, 7, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(active vip) = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(active vip, 100, play) = false, want true")
	}

	// vip_end_at now equals now: the paid group expires.
	if err := f.db.Exec(`UPDATE user SET vip_end_at = ? WHERE id = ?`, "2026-12-15 12:00:00", 7).Error; err != nil {
		t.Fatalf("update vip_end_at: %v", err)
	}
	got, err = f.svc.IsAllowed(ctx, 7, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(expired vip) = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(expired vip, 100, play) = true, want false")
	}

	// The free type via group 2 stays readable after expiry.
	got, err = f.svc.IsAllowed(ctx, 7, 50, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(expired vip, free) = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(expired vip, 50, play) = false, want true")
	}
}

// testGormFreeGroupReadable is acceptance 3: a default member (group 2 only)
// with no vip_end_at can still read the member type 50 — free groups are
// effective regardless of vip_end_at (nil included).
func testGormFreeGroupReadable(t *testing.T) {
	f := newGormFixture(t)
	f.seedTightenedGroups(t)
	f.seedUser(t, 8, "") // no vip set
	f.seedMap(t, 8, vip.DefaultGroupID, 0)

	ctx := context.Background()
	got, err := f.svc.IsAllowed(ctx, 8, 50, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(free member) = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(free member, 50, play) = false, want true")
	}

	got, err = f.svc.IsAllowed(ctx, 8, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(free member, paid) = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(free member, 100, play) = true, want false")
	}
}

// testGormNoMappingFallback verifies a signed-in user with no user_group_map
// row falls back to group 2, getting the default member grants but not the
// paid category.
func testGormNoMappingFallback(t *testing.T) {
	f := newGormFixture(t)
	f.seedTightenedGroups(t)
	f.seedUser(t, 42, "")

	ctx := context.Background()
	got, err := f.svc.IsAllowed(ctx, 42, 50, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(no-mapping) = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(no-mapping, 50, play) = false, want true (group 2 fallback)")
	}

	got, err = f.svc.IsAllowed(ctx, 42, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(no-mapping, paid) = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(no-mapping, 100, play) = true, want false")
	}
}
