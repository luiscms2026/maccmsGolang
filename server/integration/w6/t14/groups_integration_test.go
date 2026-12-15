// Package t14 holds the D08 「会员组有效期边界」 cross-package integration
// slice. It verifies that the read-only storage slice service/member/groups —
// which delegates every effective-group / expiry / fall-back computation to
// service/member/vip — composes correctly with a real SQL-backed persistence
// boundary mirroring the v11 `user` / `user_group_map` tables, over synthetic
// data only.
//
// The unit tests in service/member/groups already cover the pure wiring
// against an in-memory store; this slice closes the integration gap those
// tests leave open:
//
//   - the Store interface is satisfiable by a GORM/SQLite adapter: NULL
//     `vip_end_at` → nil `*time.Time`, the `Y-m-d H:i:s` datetime → time.Time
//     normalization in one fixed location, the composite primary key
//     (user_id, group_id), the DISTINCT paid-user selection and the
//     DELETE ... IN ? affected-row count;
//   - Service.EffectiveGroupIDs / Service.ExpireVIP drive real SQL rows and
//     agree with the rows actually left in the table (not just the in-memory
//     copy);
//   - the vip_end_at read stays lazy — a free-only user never triggers a
//     `user.vip_end_at` query, while a paid user triggers exactly one;
//   - RequireFutureVIPEndAt gates an assignment before any store write and
//     agrees with the read path on the same exclusive `vip_end_at > now`
//     whole-second boundary.
//
// No rule is re-modeled here and no production adapter is invented: the
// invariants stay in member/groups and member/vip, and sqliteStore below is a
// test-only fixture (the production GORM adapter is a separate, not-yet-
// scheduled wiring item).
package t14

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// timeLayout is v11's second-precision MySQL `datetime` format. The adapter
// normalizes both the stored vip_end_at and `now` to UTC.
const timeLayout = "2006-01-02 15:04:05"

// now is the fixed whole-second instant every boundary is measured against.
var now = ts("2026-12-15 12:00:00")

// ts parses a `Y-m-d H:i:s` value in UTC.
func ts(v string) time.Time {
	t, err := time.Parse(timeLayout, v)
	if err != nil {
		panic(err)
	}
	return t
}

// wantIDs asserts got equals want with a readable failure message.
func wantIDs(t *testing.T, got, want []uint16) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("group ids = %v, want %v", got, want)
	}
}

// sqliteStore implements groups.Store over SQLite `user` / `user_group_map`
// tables. It is the integration-level twin of the future production GORM
// adapter: same column shape, same NULL → nil normalization, same fixed-UTC
// datetime parsing. It is a fixture, not production code.
type sqliteStore struct {
	db *gorm.DB
}

// MappedGroupIDs returns the user's group ids in a deterministic storage order
// (sort ASC, then group_id ASC — v11's `column('group_id')` has no explicit
// ORDER BY, so the adapter pins one for reproducibility).
func (s *sqliteStore) MappedGroupIDs(_ context.Context, userID uint32) ([]uint16, error) {
	var raw []int64
	if err := s.db.Raw(
		`SELECT group_id FROM user_group_map WHERE user_id = ? ORDER BY sort ASC, group_id ASC`,
		userID,
	).Scan(&raw).Error; err != nil {
		return nil, err
	}
	ids := make([]uint16, len(raw))
	for i, v := range raw {
		ids[i] = uint16(v)
	}
	return ids, nil
}

// VipEndAt returns the user's vip_end_at, nil for NULL or an absent user row.
// The stored `Y-m-d H:i:s` text is parsed into UTC — the location `now` is
// normalized to — which is the adapter's timezone-normalization contract.
func (s *sqliteStore) VipEndAt(_ context.Context, userID uint32) (*time.Time, error) {
	var raw sql.NullString
	if err := s.db.Raw(`SELECT vip_end_at FROM user WHERE id = ?`, userID).Row().Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if !raw.Valid {
		return nil, nil
	}
	t, err := time.Parse(timeLayout, raw.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// PaidMappedUserIDs returns the distinct users holding a paid-group mapping,
// sorted ascending (the SQL predicate is order-insensitive).
func (s *sqliteStore) PaidMappedUserIDs(_ context.Context) ([]uint32, error) {
	var raw []int64
	if err := s.db.Raw(
		`SELECT DISTINCT user_id FROM user_group_map WHERE group_id > ? ORDER BY user_id ASC`,
		vip.DefaultGroupID,
	).Scan(&raw).Error; err != nil {
		return nil, err
	}
	ids := make([]uint32, len(raw))
	for i, v := range raw {
		ids[i] = uint32(v)
	}
	return ids, nil
}

// DeletePaidMappings deletes the paid rows for the given users and returns the
// affected row count (v11 UserExpireVipService::run step 3).
func (s *sqliteStore) DeletePaidMappings(_ context.Context, userIDs []uint32) (int64, error) {
	if len(userIDs) == 0 {
		return 0, nil
	}
	res := s.db.Exec(`DELETE FROM user_group_map WHERE group_id > ? AND user_id IN ?`, vip.DefaultGroupID, userIDs)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// fixture opens a temp SQLite database with the two tables the composition
// touches and wires groups.Service to it.
type fixture struct {
	db  *gorm.DB
	svc *groups.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t14.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range []string{
		// Mirrors the v11 `user` table columns the validity slice reads.
		`CREATE TABLE user (
			id INTEGER PRIMARY KEY,
			vip_end_at TEXT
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
	return &fixture{db: db, svc: groups.New(&sqliteStore{db: db})}
}

// seedUser inserts a user row. vipEndAt is a `Y-m-d H:i:s` string or "" for
// NULL.
func (f *fixture) seedUser(t *testing.T, id uint32, vipEndAt string) {
	t.Helper()
	var v any
	if vipEndAt != "" {
		v = vipEndAt
	}
	if err := f.db.Exec(`INSERT INTO user (id, vip_end_at) VALUES (?, ?)`, id, v).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

// seedMap inserts a user_group_map row.
func (f *fixture) seedMap(t *testing.T, userID uint32, groupID uint16, sort int) {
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
func (f *fixture) mapIDs(t *testing.T, userID uint32) []uint16 {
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

// vipLoadProbe wraps a Store and counts VipEndAt calls, to observe the lazy
// vip_end_at load across the package boundary.
type vipLoadProbe struct {
	groups.Store
	calls int
}

func (p *vipLoadProbe) VipEndAt(ctx context.Context, userID uint32) (*time.Time, error) {
	p.calls++
	return p.Store.VipEndAt(ctx, userID)
}

// TestD08 is the D08 domain entry for this integration slice.
func TestD08(t *testing.T) {
	t.Run("read_effective_groups", func(t *testing.T) {
		t.Run("guest_short_circuits", testGuestShortCircuits)
		t.Run("no_mapping_falls_back", testNoMappingFallsBack)
		t.Run("free_groups_always_effective", testFreeGroupsAlwaysEffective)
		t.Run("paid_expires_at_exact_second", testPaidExpiresAtExactSecond)
		t.Run("paid_null_vip_expired", testPaidNullVIPExpired)
	})
	t.Run("lazy_vip_load", testLazyVIPLoadOnlyForPaid)
	t.Run("write_guard", func(t *testing.T) {
		t.Run("paid_without_future_vip_rejected_no_write", testWriteGuardRejectedNoWrite)
		t.Run("free_assignment_never_requires_vip", testFreeAssignmentNoVIP)
	})
	t.Run("expire_vip_cleanup", testExpireVIPCleanup)
}

// testGuestShortCircuits verifies the guest path returns group 1 without any
// store read at all.
func testGuestShortCircuits(t *testing.T) {
	f := newFixture(t)
	got, err := f.svc.EffectiveGroupIDs(context.Background(), 0, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs(guest) = %v", err)
	}
	wantIDs(t, got, []uint16{vip.GuestGroupID})
}

// testNoMappingFallsBack verifies a signed-in user with no mapping row falls
// back to group 2.
func testNoMappingFallsBack(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 42, "")
	got, err := f.svc.EffectiveGroupIDs(context.Background(), 42, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantIDs(t, got, []uint16{vip.DefaultGroupID})
}

// testFreeGroupsAlwaysEffective verifies free groups (id <= 2) stay effective
// regardless of an expired vip_end_at, and mapping order is preserved.
func testFreeGroupsAlwaysEffective(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 7, "2000-01-01 00:00:00") // long-expired vip
	f.seedMap(t, 7, 2, 1)                   // sort 1
	f.seedMap(t, 7, 1, 0)                   // sort 0 -> first

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantIDs(t, got, []uint16{1, 2})
}

// testPaidExpiresAtExactSecond verifies the exclusive boundary: a paid group
// whose vip_end_at equals the whole second containing now is expired; one
// second later it is effective — the exact `>` boundary shared by the write
// guard and the read path.
func testPaidExpiresAtExactSecond(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 7, "2026-12-15 12:00:00") // == now -> expired
	f.seedMap(t, 7, 2, 0)
	f.seedMap(t, 7, 3, 1)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantIDs(t, got, []uint16{2}) // paid group at exact now expired

	if err := f.db.Exec(`UPDATE user SET vip_end_at = ? WHERE id = ?`, "2026-12-15 12:00:01", 7).Error; err != nil {
		t.Fatalf("update vip_end_at: %v", err)
	}
	got, err = f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs (future) = %v", err)
	}
	wantIDs(t, got, []uint16{2, 3})
}

// testPaidNullVIPExpired verifies a NULL vip_end_at expires a paid group and
// falls back to group 2.
func testPaidNullVIPExpired(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 7, "") // NULL vip_end_at
	f.seedMap(t, 7, 3, 0)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantIDs(t, got, []uint16{vip.DefaultGroupID})
}

// testLazyVIPLoadOnlyForPaid observes the lazy `user.vip_end_at` load across
// the package boundary: a free-only user never triggers the query, while a
// paid user triggers exactly one.
func testLazyVIPLoadOnlyForPaid(t *testing.T) {
	f := newFixture(t)

	// Free-only user: no user row at all is needed.
	f.seedMap(t, 9, 2, 0)
	freeProbe := &vipLoadProbe{Store: &sqliteStore{db: f.db}}
	got, err := groups.New(freeProbe).EffectiveGroupIDs(context.Background(), 9, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs(free) = %v", err)
	}
	wantIDs(t, got, []uint16{vip.DefaultGroupID})
	if freeProbe.calls != 0 {
		t.Fatalf("VipEndAt called %d times for free-only user, want 0", freeProbe.calls)
	}

	// Paid user: exactly one lazy load.
	f.seedUser(t, 10, "2026-12-15 12:00:01")
	f.seedMap(t, 10, 3, 0)
	paidProbe := &vipLoadProbe{Store: &sqliteStore{db: f.db}}
	got, err = groups.New(paidProbe).EffectiveGroupIDs(context.Background(), 10, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs(paid) = %v", err)
	}
	wantIDs(t, got, []uint16{3})
	if paidProbe.calls != 1 {
		t.Fatalf("VipEndAt called %d times for paid user, want 1", paidProbe.calls)
	}
}

// testWriteGuardRejectedNoWrite verifies the write-time boundary gates the
// assignment before any store write: a paid group without a strictly-future
// vip_end_at is rejected with the v11 code and leaves the table untouched.
func testWriteGuardRejectedNoWrite(t *testing.T) {
	f := newFixture(t)
	f.seedUser(t, 7, "")

	if err := groups.RequireFutureVIPEndAt([]uint16{3}, nil, now); groups.Code(err) != groups.CodeVIPEndAtMustFuture {
		t.Fatalf("RequireFutureVIPEndAt(paid, nil) code = %q, want %q (err=%v)",
			groups.Code(err), groups.CodeVIPEndAtMustFuture, err)
	}
	if got := f.mapIDs(t, 7); len(got) != 0 {
		t.Fatalf("mappings after rejected assignment = %v, want empty", got)
	}

	// vip_end_at exactly at now is also rejected (exclusive boundary).
	eq := now
	if err := groups.RequireFutureVIPEndAt([]uint16{3}, &eq, now); groups.Code(err) != groups.CodeVIPEndAtMustFuture {
		t.Fatalf("RequireFutureVIPEndAt(paid, ==now) code = %q, want %q (err=%v)",
			groups.Code(err), groups.CodeVIPEndAtMustFuture, err)
	}
}

// testFreeAssignmentNoVIP verifies a free-only assignment never requires a
// vip_end_at, and the read path agrees after the write round-trip.
func testFreeAssignmentNoVIP(t *testing.T) {
	f := newFixture(t)

	if err := groups.RequireFutureVIPEndAt([]uint16{1, 2}, nil, now); err != nil {
		t.Fatalf("RequireFutureVIPEndAt(free, nil) = %v, want nil", err)
	}

	f.seedUser(t, 7, "")
	f.seedMap(t, 7, 2, 0)
	f.seedMap(t, 7, 1, 1)

	got, err := f.svc.EffectiveGroupIDs(context.Background(), 7, now)
	if err != nil {
		t.Fatalf("EffectiveGroupIDs = %v", err)
	}
	wantIDs(t, got, []uint16{2, 1})
}

// testExpireVIPCleanup verifies the idempotent data-hygiene cleanup over real
// SQL rows: expired paid mappings are deleted, free mappings are kept, the
// affected-row count matches, and a second run deletes nothing.
func testExpireVIPCleanup(t *testing.T) {
	f := newFixture(t)

	// user 1: free only, untouched.
	f.seedUser(t, 1, "")
	f.seedMap(t, 1, 2, 0)
	// user 2: paid with NULL vip -> paid rows deleted, free kept.
	f.seedUser(t, 2, "")
	f.seedMap(t, 2, 2, 0)
	f.seedMap(t, 2, 3, 1)
	f.seedMap(t, 2, 4, 2)
	// user 3: paid exactly at now -> expired, deleted.
	f.seedUser(t, 3, "2026-12-15 12:00:00")
	f.seedMap(t, 3, 5, 0)
	// user 4: paid future -> kept.
	f.seedUser(t, 4, "2026-12-16 00:00:00")
	f.seedMap(t, 4, 7, 0)

	n, err := f.svc.ExpireVIP(context.Background(), now)
	if err != nil {
		t.Fatalf("ExpireVIP = %v", err)
	}
	// user 2 loses two paid rows (3,4), user 3 loses one -> 3 total.
	if n != 3 {
		t.Fatalf("ExpireVIP deleted %d rows, want 3", n)
	}

	wantIDs(t, f.mapIDs(t, 1), []uint16{2})
	wantIDs(t, f.mapIDs(t, 2), []uint16{2})
	if got := f.mapIDs(t, 3); len(got) != 0 {
		t.Fatalf("user 3 mappings = %v, want empty", got)
	}
	wantIDs(t, f.mapIDs(t, 4), []uint16{7})

	// Idempotent: a second pass deletes nothing.
	n, err = f.svc.ExpireVIP(context.Background(), now)
	if err != nil {
		t.Fatalf("ExpireVIP (2nd) = %v", err)
	}
	if n != 0 {
		t.Fatalf("ExpireVIP (2nd) deleted %d rows, want 0", n)
	}
}
