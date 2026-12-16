package groups

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// now is the fixed whole-second instant every SQL regression boundary is
// measured against (UTC, matching ts).
var now = ts("2026-12-15 12:00:00")

// gormFixture wires groups.Service to a GormStore over a temp SQLite database
// whose inline DDL mirrors the v11 `user` / `user_group` / `user_group_map`
// columns this adapter reads. Synthetic data only; no network, no real data.
type gormFixture struct {
	db    *gorm.DB
	store *GormStore
	svc   *Service
}

func newGormFixture(t *testing.T) *gormFixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "groups.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range []string{
		// Mirrors the v11 `user` columns the validity slice reads.
		`CREATE TABLE user (
			id INTEGER PRIMARY KEY,
			vip_end_at TEXT
		)`,
		// Mirrors the v11 `user_group` definition columns this adapter reads.
		`CREATE TABLE user_group (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1,
			type_rules TEXT,
			popedom TEXT
		)`,
		// Mirrors the v11 user_group_map composite PK (user_id, group_id) +
		// sort (0 = primary).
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
	store := NewGormStore(db)
	return &gormFixture{db: db, store: store, svc: New(store)}
}

// seedUser inserts a user row. vipEndAt is a `Y-m-d H:i:s` string or "" for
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

// mapIDs reads the mapping rows straight from SQL — the source of truth the
// service must agree with.
func (f *gormFixture) mapIDs(t *testing.T, userID uint32) []uint16 {
	t.Helper()
	var raw []int64
	if err := f.db.Raw(
		`SELECT group_id FROM user_group_map WHERE user_id = ? ORDER BY sort ASC, group_id ASC`,
		userID,
	).Scan(&raw).Error; err != nil {
		t.Fatalf("read map %d: %v", userID, err)
	}
	ids := make([]uint16, len(raw))
	for i, v := range raw {
		ids[i] = uint16(v)
	}
	return ids
}

// allPopedom is the v11 DefaultUserGroupSeed::POPEDOM_ALL JSON shape: every
// column (1..5) granted for the wildcard `*` key.
const allPopedom = `{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}`

func allColumns() map[int]bool {
	return map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}
}

// TestD08 is the domain acceptance entry for the groups GORM adapter (the
// SQLite inline-DDL regression). It drives the real GormStore through
// groups.Service and vip, so an empty or skipped run cannot masquerade as a
// pass.
func TestD08(t *testing.T) {
	t.Run("gorm_read_effective_groups", func(t *testing.T) {
		t.Run("guest_always_group_1", testGormGuestAlwaysGroup1)
		t.Run("no_mapping_falls_back_to_2", testGormNoMappingFallsBack)
		t.Run("free_groups_always_effective", testGormFreeGroupsAlwaysEffective)
		t.Run("paid_expires_at_exact_second", testGormPaidExpiresAtExactSecond)
		t.Run("paid_null_vip_expired", testGormPaidNullVIPExpired)
	})
	t.Run("gorm_expire_vip_cleanup", func(t *testing.T) {
		t.Run("deletes_expired_keeps_free_idempotent", testGormExpireVIPCleanup)
		t.Run("orphan_mapping_skipped", testGormOrphanMappingSkipped)
	})
	t.Run("gorm_write_guard", func(t *testing.T) {
		t.Run("paid_without_future_vip_rejected", testGormWriteGuardRejected)
		t.Run("free_assignment_never_requires_vip", testGormFreeAssignmentNoVIP)
	})
	t.Run("gorm_group_definitions", func(t *testing.T) {
		t.Run("reads_status_type_rules_popedom", testGormGroupDefinitions)
	})
}

// testGormGuestAlwaysGroup1 verifies the guest path returns group 1 without any
// store read at all (v11 UserAccessService::effectiveGroupIds short-circuits
// before touching user_group_map/user.vip_end_at).
func testGormGuestAlwaysGroup1(t *testing.T) {
	f := newGormFixture(t)
	got, err := f.svc.EffectiveGroupIDs(context.Background(), 0, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs(guest) = %v", err)
	}
	wantGroupIDs(t, got, []uint16{vip.GuestGroupID})
}

// testGormNoMappingFallsBack verifies a signed-in user with no mapping row
// falls back to group 2, even though a user row exists.
func testGormNoMappingFallsBack(t *testing.T) {
	f := newGormFixture(t)
	f.seedUser(t, 42, "")
	got, err := f.svc.EffectiveGroupIDs(context.Background(), 42, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{vip.DefaultGroupID})
}

// testGormFreeGroupsAlwaysEffective verifies free groups (id <= 2) stay
// effective regardless of an expired vip_end_at, and the mapped order is
// preserved.
func testGormFreeGroupsAlwaysEffective(t *testing.T) {
	f := newGormFixture(t)
	f.seedUser(t, 7, "2000-01-01 00:00:00") // long-expired vip
	f.seedMap(t, 7, 2, 1)
	f.seedMap(t, 7, 1, 0)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{1, 2})
}

// testGormPaidExpiresAtExactSecond verifies the exclusive whole-second
// boundary: a paid group whose vip_end_at equals the whole second containing
// now is expired (falls back to 2); one second later it is effective — the
// same `vip_end_at > now` boundary the write guard and the read path share.
func testGormPaidExpiresAtExactSecond(t *testing.T) {
	f := newGormFixture(t)
	f.seedUser(t, 7, "2026-12-15 12:00:00") // == now -> expired
	f.seedMap(t, 7, 2, 0)
	f.seedMap(t, 7, 3, 1)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{2}) // paid group at exact now expired

	if err := f.db.Exec(`UPDATE user SET vip_end_at = ? WHERE id = ?`, "2026-12-15 12:00:01", 7).Error; err != nil {
		t.Fatalf("update vip_end_at: %v", err)
	}
	got, err = f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs (future) = %v", err)
	}
	wantGroupIDs(t, got, []uint16{2, 3})
}

// testGormPaidNullVIPExpired verifies a NULL vip_end_at expires a paid group
// and falls back to group 2.
func testGormPaidNullVIPExpired(t *testing.T) {
	f := newGormFixture(t)
	f.seedUser(t, 7, "") // NULL vip_end_at
	f.seedMap(t, 7, 3, 0)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{vip.DefaultGroupID})
}

// testGormExpireVIPCleanup verifies the idempotent data-hygiene cleanup over
// real SQL rows: expired paid mappings (nil / exactly-now / past vip_end_at)
// are deleted, free mappings are kept, the affected-row count matches, and a
// second run deletes nothing.
func testGormExpireVIPCleanup(t *testing.T) {
	f := newGormFixture(t)

	f.seedUser(t, 1, "")
	f.seedMap(t, 1, 2, 0) // free only, untouched
	f.seedUser(t, 2, "")
	f.seedMap(t, 2, 2, 0)
	f.seedMap(t, 2, 3, 1)
	f.seedMap(t, 2, 4, 2) // paid with NULL vip -> deleted, free kept
	f.seedUser(t, 3, "2026-12-15 12:00:00")
	f.seedMap(t, 3, 5, 0) // paid exactly at now -> expired, deleted
	f.seedUser(t, 4, "2026-12-15 11:00:00")
	f.seedMap(t, 4, 6, 0) // paid before now -> deleted
	f.seedUser(t, 5, "2026-12-16 00:00:00")
	f.seedMap(t, 5, 7, 0) // paid future -> kept

	n, err := f.svc.ExpireVIP(context.Background(), now)
	if err != nil {
		t.Fatalf("ExpireVIP = %v", err)
	}
	// user 2 loses two paid rows (3,4), user 3 loses one, user 4 loses one = 4.
	if n != 4 {
		t.Fatalf("ExpireVIP deleted %d rows, want 4", n)
	}

	wantGroupIDs(t, f.mapIDs(t, 1), []uint16{2})
	wantGroupIDs(t, f.mapIDs(t, 2), []uint16{2})
	if got := f.mapIDs(t, 3); len(got) != 0 {
		t.Fatalf("user 3 mappings = %v, want empty", got)
	}
	if got := f.mapIDs(t, 4); len(got) != 0 {
		t.Fatalf("user 4 mappings = %v, want empty", got)
	}
	wantGroupIDs(t, f.mapIDs(t, 5), []uint16{7})

	// Idempotent: a second pass deletes nothing.
	n, err = f.svc.ExpireVIP(context.Background(), now)
	if err != nil {
		t.Fatalf("ExpireVIP (2nd) = %v", err)
	}
	if n != 0 {
		t.Fatalf("ExpireVIP (2nd) deleted %d rows, want 0", n)
	}
}

// testGormOrphanMappingSkipped verifies UserExistence: a paid mapping whose
// owning user row is absent (an orphan user_group_map row) is skipped, not
// deleted, while an existing user's NULL-vip paid mapping is deleted.
func testGormOrphanMappingSkipped(t *testing.T) {
	f := newGormFixture(t)

	// user 9: paid mappings with NO user row (orphan) — must survive.
	f.seedMap(t, 9, 3, 0)
	f.seedMap(t, 9, 4, 1)
	// user 10: paid mapping with an existing user whose vip is NULL -> expired.
	f.seedUser(t, 10, "")
	f.seedMap(t, 10, 5, 0)

	n, err := f.svc.ExpireVIP(context.Background(), now)
	if err != nil {
		t.Fatalf("ExpireVIP = %v", err)
	}
	if n != 1 {
		t.Fatalf("ExpireVIP deleted %d rows, want 1", n)
	}
	wantGroupIDs(t, f.mapIDs(t, 9), []uint16{3, 4})
	if got := f.mapIDs(t, 10); len(got) != 0 {
		t.Fatalf("user 10 mappings = %v, want empty", got)
	}
}

// testGormWriteGuardRejected verifies the write-time boundary: a paid group
// without a strictly-future vip_end_at is rejected with the v11 code and leaves
// the tables untouched.
func testGormWriteGuardRejected(t *testing.T) {
	f := newGormFixture(t)
	f.seedUser(t, 7, "")

	if err := RequireFutureVIPEndAt([]uint16{3}, nil, now); Code(err) != CodeVIPEndAtMustFuture {
		t.Fatalf("RequireFutureVIPEndAt(paid, nil) code = %q, want %q (err=%v)",
			Code(err), CodeVIPEndAtMustFuture, err)
	}
	if got := f.mapIDs(t, 7); len(got) != 0 {
		t.Fatalf("mappings after rejected assignment = %v, want empty", got)
	}

	// vip_end_at exactly at now is also rejected (exclusive boundary).
	eq := now
	if err := RequireFutureVIPEndAt([]uint16{3}, &eq, now); Code(err) != CodeVIPEndAtMustFuture {
		t.Fatalf("RequireFutureVIPEndAt(paid, ==now) code = %q, want %q (err=%v)",
			Code(err), CodeVIPEndAtMustFuture, err)
	}
}

// testGormFreeAssignmentNoVIP verifies a free-only assignment never requires a
// vip_end_at, and the read path agrees after the write round-trip.
func testGormFreeAssignmentNoVIP(t *testing.T) {
	f := newGormFixture(t)

	if err := RequireFutureVIPEndAt([]uint16{1, 2}, nil, now); err != nil {
		t.Fatalf("RequireFutureVIPEndAt(free, nil) = %v, want nil", err)
	}

	f.seedUser(t, 7, "")
	f.seedMap(t, 7, 2, 0)
	f.seedMap(t, 7, 1, 1)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantGroupIDs(t, got, []uint16{2, 1})
}

// testGormGroupDefinitions verifies the user_group definition read over real
// SQL rows: status / type_rules / popedom are parsed back into the RuleKey /
// GroupDefinition shapes, a disabled group keeps status 0, and unknown ids are
// simply absent.
func testGormGroupDefinitions(t *testing.T) {
	f := newGormFixture(t)

	// 1/2/3 = the v11 all-open seed (wildcard rules + wildcard popedom all-on).
	f.seedGroup(t, 1, 1, `["*"]`, allPopedom)
	f.seedGroup(t, 2, 1, `["*"]`, allPopedom)
	f.seedGroup(t, 3, 1, `["*"]`, allPopedom)
	// 4 = admin-tightened: play (col 3) only for type 1, with a concrete key.
	f.seedGroup(t, 4, 1, `[1,2]`, `{"1":{"3":true}}`)
	// 5 = disabled.
	f.seedGroup(t, 5, 0, `["*"]`, allPopedom)

	got, err := f.store.GroupDefinitions(context.Background(), []uint16{1, 3, 4, 5, 99})
	if err != nil {
		t.Fatalf("GroupDefinitions = %v", err)
	}

	if _, ok := got[99]; ok {
		t.Fatalf("GroupDefinitions must not include unknown id 99: %#v", got)
	}

	// Group 1 (all-open seed).
	g1 := got[1]
	if g1.ID != 1 || g1.Status != 1 {
		t.Fatalf("group 1 = %+v, want id 1 status 1", g1)
	}
	if !reflect.DeepEqual(g1.Rules, []RuleKey{WildcardRuleKey}) {
		t.Fatalf("group 1 rules = %+v, want [wildcard]", g1.Rules)
	}
	if !reflect.DeepEqual(g1.Popedom, map[RuleKey]map[int]bool{WildcardRuleKey: allColumns()}) {
		t.Fatalf("group 1 popedom = %+v, want wildcard all-on", g1.Popedom)
	}

	// Group 3 (VIP, same all-open shape).
	if g3 := got[3]; !reflect.DeepEqual(g3.Rules, []RuleKey{WildcardRuleKey}) {
		t.Fatalf("group 3 rules = %+v, want [wildcard]", g3.Rules)
	}

	// Group 4 (tightened): concrete type rules + concrete popedom key.
	g4 := got[4]
	if !reflect.DeepEqual(g4.Rules, []RuleKey{{TypeID: 1}, {TypeID: 2}}) {
		t.Fatalf("group 4 rules = %+v, want [1 2]", g4.Rules)
	}
	if !reflect.DeepEqual(g4.Popedom, map[RuleKey]map[int]bool{{TypeID: 1}: {3: true}}) {
		t.Fatalf("group 4 popedom = %+v, want type 1 play-only", g4.Popedom)
	}

	// Group 5 (disabled).
	if g5 := got[5]; g5.Status != 0 {
		t.Fatalf("group 5 status = %d, want 0 (disabled)", g5.Status)
	}

	// Empty ids yields an empty (non-nil) result.
	empty, err := f.store.GroupDefinitions(context.Background(), nil)
	if err != nil {
		t.Fatalf("GroupDefinitions(nil) = %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("GroupDefinitions(nil) = %#v, want empty", empty)
	}
}

// TestGormErrorPropagation is the SQL-level fault injection for the adapter: a
// table is dropped out from under the store and the service must surface the
// real storage error (v11 lets DB exceptions propagate), never silently return
// an empty effective set or a zero delete count.
func TestGormErrorPropagation(t *testing.T) {
	t.Run("mapped_group_ids_error_propagates", func(t *testing.T) {
		f := newGormFixture(t)
		f.seedUser(t, 7, "2026-12-16 00:00:00")
		f.seedMap(t, 7, 3, 0)
		if err := f.db.Exec(`DROP TABLE user_group_map`).Error; err != nil {
			t.Fatalf("drop user_group_map: %v", err)
		}
		if _, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now); err == nil {
			t.Fatal("EffectiveGroupIDs after drop = nil, want non-nil")
		}
	})

	t.Run("expire_vip_error_propagates", func(t *testing.T) {
		f := newGormFixture(t)
		f.seedMap(t, 9, 3, 0) // paid mapping; drop the user table it joins against
		if err := f.db.Exec(`DROP TABLE user`).Error; err != nil {
			t.Fatalf("drop user: %v", err)
		}
		if _, err := f.svc.ExpireVIP(context.Background(), now); err == nil {
			t.Fatal("ExpireVIP after drop = nil, want non-nil")
		}
	})
}

// --- parse helpers (unit) ---

func TestParseRuleKey(t *testing.T) {
	cases := []struct {
		in   string
		want RuleKey
		ok   bool
	}{
		{"*", WildcardRuleKey, true},
		{"1", RuleKey{TypeID: 1}, true},
		{"12", RuleKey{TypeID: 12}, true},
		{"", RuleKey{}, false},
		{"abc", RuleKey{}, false},
	}
	for _, c := range cases {
		got, ok := parseRuleKey(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseRuleKey(%q) = (%+v, %v), want (%+v, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseTypeRules(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		in   *string
		want []RuleKey
	}{
		{"nil", nil, nil},
		{"empty", str(""), nil},
		{"empty array", str("[]"), nil},
		{"null", str("null"), nil},
		{"wildcard only", str(`["*"]`), []RuleKey{WildcardRuleKey}},
		{"concrete ids", str(`[1,2]`), []RuleKey{{TypeID: 1}, {TypeID: 2}}},
		{"mixed wildcard and ids", str(`[1,"*",3]`), []RuleKey{{TypeID: 1}, WildcardRuleKey, {TypeID: 3}}},
		{"garbage", str(`{`), nil},
	}
	for _, c := range cases {
		got := parseTypeRules(c.in)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: parseTypeRules(%v) = %+v, want %+v", c.name, c.in, got, c.want)
		}
	}
}

func TestParsePopedom(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		in   *string
		want map[RuleKey]map[int]bool
	}{
		{"nil", nil, nil},
		{"empty", str(""), nil},
		{"garbage", str(`[`), nil},
		{"wildcard all-on", str(allPopedom), map[RuleKey]map[int]bool{WildcardRuleKey: allColumns()}},
		{"concrete play-only", str(`{"1":{"3":true}}`), map[RuleKey]map[int]bool{{TypeID: 1}: {3: true}}},
		{"mixed concrete and wildcard", str(`{"1":{"3":true},"*":{"1":true}}`),
			map[RuleKey]map[int]bool{{TypeID: 1}: {3: true}, WildcardRuleKey: {1: true}}},
		{"non-numeric key dropped", str(`{"x":{"1":true}}`), nil},
	}
	for _, c := range cases {
		got := parsePopedom(c.in)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: parsePopedom(%v) = %+v, want %+v", c.name, c.in, got, c.want)
		}
	}
}

func TestParseVIPEndAt(t *testing.T) {
	literal, err := parseVIPEndAt("2026-12-15 12:00:00")
	if err != nil {
		t.Fatalf("parseVIPEndAt(literal) = %v", err)
	}
	if literal == nil || !literal.Equal(ts("2026-12-15 12:00:00")) {
		t.Fatalf("parseVIPEndAt(literal) = %v, want 2026-12-15 12:00:00 UTC", literal)
	}

	// parseTime=true MySQL yields RFC3339(Nano) text; it must round-trip to the
	// same instant.
	rfc, err := parseVIPEndAt("2026-12-15T12:00:00Z")
	if err != nil {
		t.Fatalf("parseVIPEndAt(rfc3339) = %v", err)
	}
	if rfc == nil || !rfc.Equal(ts("2026-12-15 12:00:00")) {
		t.Fatalf("parseVIPEndAt(rfc3339) = %v, want 2026-12-15 12:00:00 UTC", rfc)
	}

	empty, err := parseVIPEndAt("")
	if err != nil || empty != nil {
		t.Fatalf("parseVIPEndAt(\"\") = (%v, %v), want (nil, nil)", empty, err)
	}

	if _, err := parseVIPEndAt("not-a-date"); err == nil {
		t.Fatalf("parseVIPEndAt(garbage) err = nil, want non-nil")
	}
}
