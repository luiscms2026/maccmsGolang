// Regression tests for the GORM Repository adapter (store.go): the real
// follow.Service is driven over the real SQLite-backed Store against the actual
// user_follow / user tables, replacing the in-memory fixture of the wave-6
// cross-package slice (integration/w6/t53) with the persistence boundary that
// slice declared as 待联调. Only synthetic data in t.TempDir() is used.
package follow

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newGormService opens a temp-file SQLite database, creates the minimal `user`
// and `user_follow` tables (only the columns this slice touches, mirroring
// database/migrations/20260910000008_create_user_tables.php:142), and returns
// the real Service wired to the GORM Store adapter plus the recording counter
// sink (defined in follow_test.go).
func newGormService(t *testing.T, users ...int64) (*Service, *gorm.DB, *recordingCounters) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "follow.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	// The read slice joins user_follow to `user` for name/nick_name/portrait
	// (v11 FollowService::list()'s field selection), so the fixture user table
	// carries those columns in addition to id.
	if err := db.Exec(`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		nick_name TEXT NOT NULL DEFAULT '',
		portrait TEXT NOT NULL DEFAULT ''
	)`).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE user_follow (
			user_id INTEGER NOT NULL,
			follow_uid INTEGER NOT NULL,
			status INTEGER NOT NULL DEFAULT 1,
			mutual INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME,
			PRIMARY KEY (user_id, follow_uid)
		)
	`).Error; err != nil {
		t.Fatalf("create user_follow: %v", err)
	}
	for _, u := range users {
		if err := db.Exec(`INSERT INTO user (id) VALUES (?)`, u).Error; err != nil {
			t.Fatalf("seed user %d: %v", u, err)
		}
	}

	counters := &recordingCounters{}
	return New(NewStore(db), counters), db, counters
}

// readFollowRows loads the persisted user_follow rows in (user_id, follow_uid)
// order so assertions reflect the real database, not in-memory state.
func readFollowRows(t *testing.T, db *gorm.DB) []userFollowRow {
	t.Helper()
	var rows []userFollowRow
	if err := db.Order("user_id, follow_uid").Find(&rows).Error; err != nil {
		t.Fatalf("read user_follow: %v", err)
	}
	return rows
}

// TestGormStoreUserExists exercises the GORM UserExists through Service.Follow:
// a missing target maps to ErrNotFound (v11 not_found).
func TestGormStoreUserExists(t *testing.T) {
	svc, _, _ := newGormService(t, 1)

	if _, err := svc.Follow(context.Background(), 1, 2); Code(err) != CodeNotFound {
		t.Fatalf("Follow(missing target) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

// TestGormStoreMutualConcurrentReplay reproduces the D11 G2 acceptance over the
// real GORM adapter: two members A,B; A→B and B→A run concurrently, each
// replayed twice (4 calls); the persisted result is exactly two active mutual
// rows (status=1, mutual=1), both sides' counters +1 only (replays do not
// double count), no deadlock error, and A's unfollow resets both rows' mutual
// to 0 while keeping both rows (soft-cancel).
func TestGormStoreMutualConcurrentReplay(t *testing.T) {
	const a, b = int64(1), int64(2)
	svc, db, counters := newGormService(t, a, b)

	var wg sync.WaitGroup
	errs := make([]error, 4)
	res := make([]*Result, 4)
	wg.Add(4)
	go func() { defer wg.Done(); res[0], errs[0] = svc.Follow(context.Background(), a, b) }()
	go func() { defer wg.Done(); res[1], errs[1] = svc.Follow(context.Background(), a, b) }()
	go func() { defer wg.Done(); res[2], errs[2] = svc.Follow(context.Background(), b, a) }()
	go func() { defer wg.Done(); res[3], errs[3] = svc.Follow(context.Background(), b, a) }()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Follow[%d] error = %v (no deadlock expected)", i, err)
		}
	}

	transitions := 0
	for _, r := range res {
		if r.NewlyActive {
			transitions++
		}
	}
	if transitions != 2 {
		t.Fatalf("NewlyActive count = %d, want exactly 2 (one per direction)", transitions)
	}

	rows := readFollowRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("user_follow rows = %+v, want exactly 2", rows)
	}
	for _, r := range rows {
		if r.Status != int8(StatusActive) || r.Mutual != 1 {
			t.Fatalf("row %+v must be active (status=1) and mutual=1", r)
		}
		if r.CreatedAt == "" {
			t.Fatalf("row %+v created_at must be persisted", r)
		}
	}

	calls := counters.snapshot()
	if len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want exactly 2 (+1 per direction)", calls)
	}

	// A unfollows: a real transition, and both rows' mutual reset to 0.
	wasActive, err := svc.Unfollow(context.Background(), a, b)
	if err != nil {
		t.Fatalf("Unfollow() error = %v", err)
	}
	if !wasActive {
		t.Fatal("Unfollow() = false, want true (real transition)")
	}

	rows = readFollowRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("after unfollow rows = %+v, want 2 (soft-cancel keeps both rows)", rows)
	}
	byPair := map[[2]int64]userFollowRow{}
	for _, r := range rows {
		byPair[[2]int64{r.UserID, r.FollowUID}] = r
	}
	a2b := byPair[[2]int64{a, b}]
	b2a := byPair[[2]int64{b, a}]
	if a2b.Status != int8(StatusCancelled) || a2b.Mutual != 0 {
		t.Fatalf("(A,B) = %+v, want cancelled non-mutual", a2b)
	}
	if b2a.Status != int8(StatusActive) || b2a.Mutual != 0 {
		t.Fatalf("(B,A) = %+v, want active but mutual reset to 0", b2a)
	}

	// wave6 R16 P2#2: the real transition must also emit the -1 counter delta
	// (follow_count -1 on A, fans_count -1 on B). The same-package memRepo test
	// asserts this, but the GORM adapter path only asserted the +1 follows here.
	calls = counters.snapshot()
	if len(calls) != 3 {
		t.Fatalf("counter calls after unfollow = %+v, want 3 (two +1 then one -1)", calls)
	}
	if calls[2] != (counterCall{userID: a, targetID: b, delta: -1}) {
		t.Fatalf("unfollow counter = %+v, want {%d %d delta:-1}", calls[2], a, b)
	}
}

// TestGormStoreDuplicateFollowInMutual closes the R16 P2#6 gap over the real
// GORM adapter: after a mutual pair is established, a duplicate follow returns
// mutual=true and NewlyActive=false, and must not double count (still exactly
// two +1 counter calls and two active mutual rows in the database).
func TestGormStoreDuplicateFollowInMutual(t *testing.T) {
	const a, b = int64(1), int64(2)
	svc, db, counters := newGormService(t, a, b)

	if _, err := svc.Follow(context.Background(), a, b); err != nil {
		t.Fatalf("A→B error = %v", err)
	}
	if _, err := svc.Follow(context.Background(), b, a); err != nil {
		t.Fatalf("B→A error = %v", err)
	}

	res, err := svc.Follow(context.Background(), a, b)
	if err != nil {
		t.Fatalf("duplicate A→B error = %v", err)
	}
	if !res.Mutual {
		t.Fatalf("duplicate follow Mutual = false, want true (still mutual)")
	}
	if res.NewlyActive {
		t.Fatalf("duplicate follow NewlyActive = true, want false")
	}

	if calls := counters.snapshot(); len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want still exactly 2 (no double count)", calls)
	}

	rows := readFollowRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want exactly 2", rows)
	}
	for _, r := range rows {
		if r.Status != int8(StatusActive) || r.Mutual != 1 {
			t.Fatalf("row %+v must be active and mutual", r)
		}
	}
}

// TestIsDeadlock covers the classification that gates the deadlock retry loop
// (store.go isDeadlock, mirroring v11 DeadlockRetry::isDeadlock): only MySQL
// error 1213 or SQLSTATE 40001 is retryable. Everything else — including a
// wrapped duplicate-key 1062 and a plain non-MySQL error — must return false so
// a single failure is never silently retried or swallowed.
func TestIsDeadlock(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"mysql 1213", &mysql.MySQLError{Number: 1213}, true},
		{"mysql sqlstate 40001", &mysql.MySQLError{Number: 0, SQLState: [5]byte{'4', '0', '0', '0', '1'}}, true},
		{"mysql 1213 wrapped", fmt.Errorf("tx: %w", &mysql.MySQLError{Number: 1213}), true},
		{"mysql duplicate key 1062", &mysql.MySQLError{Number: 1062}, false},
		{"plain error", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		if got := isDeadlock(tc.err); got != tc.want {
			t.Errorf("%s: isDeadlock(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}

// TestDeadlockBackoffBounds pins the v11 backoff contract (DeadlockRetry
// usleep(random_int(5000,20000) * attempt)): a random 5–20ms scaled by the
// attempt number.
func TestDeadlockBackoffBounds(t *testing.T) {
	for attempt := 1; attempt <= deadlockRetryLimit; attempt++ {
		min := time.Duration(5000*attempt) * time.Microsecond
		max := time.Duration(20000*attempt) * time.Microsecond
		for range 50 {
			got := deadlockBackoff(attempt)
			if got < min || got > max {
				t.Fatalf("deadlockBackoff(%d) = %v, want in [%v, %v]", attempt, got, min, max)
			}
		}
	}
}

// TestRunWithDeadlockRetryRetriesThenSucceeds exercises the retry loop against
// a real transaction: the first two attempts fail with a retryable MySQL 1213,
// the third succeeds, and the callback must have been invoked exactly three
// times with no error surfaced.
func TestRunWithDeadlockRetryRetriesThenSucceeds(t *testing.T) {
	_, db, _ := newGormService(t)

	attempts := 0
	err := runWithDeadlockRetry(context.Background(), db, func(tx *gorm.DB) error {
		attempts++
		if attempts < deadlockRetryLimit {
			return &mysql.MySQLError{Number: 1213, Message: "Deadlock found when trying to get lock; try restarting transaction"}
		}
		return tx.Exec(`INSERT INTO user (id) VALUES (?)`, attempts).Error
	})
	if err != nil {
		t.Fatalf("runWithDeadlockRetry() error = %v, want nil after retry", err)
	}
	if attempts != deadlockRetryLimit {
		t.Fatalf("attempts = %d, want %d", attempts, deadlockRetryLimit)
	}

	var count int64
	if err := db.Raw(`SELECT COUNT(*) FROM user`).Scan(&count).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 1 {
		t.Fatalf("user count = %d, want 1 (only the final attempt committed)", count)
	}
}

// TestRunWithDeadlockRetryExhaustsLimit verifies the retry ceiling: when every
// attempt fails with a retryable deadlock, the error is surfaced as-is after
// exactly deadlockRetryLimit attempts (v11 DeadlockRetry RETRY_LIMIT=3).
func TestRunWithDeadlockRetryExhaustsLimit(t *testing.T) {
	_, db, _ := newGormService(t)

	attempts := 0
	err := runWithDeadlockRetry(context.Background(), db, func(tx *gorm.DB) error {
		attempts++
		return &mysql.MySQLError{Number: 1213, Message: "Deadlock"}
	})
	if err == nil {
		t.Fatal("runWithDeadlockRetry() error = nil, want the deadlock error")
	}
	if attempts != deadlockRetryLimit {
		t.Fatalf("attempts = %d, want %d", attempts, deadlockRetryLimit)
	}
	if !isDeadlock(err) {
		t.Fatalf("returned error = %v, want a retryable deadlock", err)
	}
}

// seedFollowRow persists one user_follow row directly through the GORM model
// (fromRow), so read-slice tests can seed cancelled rows and mutual flags
// without exercising the write path.
func seedFollowRow(t *testing.T, db *gorm.DB, r Row) {
	t.Helper()
	if err := db.Create(fromRow(&r)).Error; err != nil {
		t.Fatalf("seed follow row %+v: %v", r, err)
	}
}

// seedUserProfile attaches a name/nick_name/portrait to a fixture user for the
// read-slice list join.
func seedUserProfile(t *testing.T, db *gorm.DB, id int64, name, nickName, portrait string) {
	t.Helper()
	if err := db.Exec(`UPDATE user SET name=?, nick_name=?, portrait=? WHERE id=?`,
		name, nickName, portrait, id).Error; err != nil {
		t.Fatalf("seed user profile %d: %v", id, err)
	}
}

// TestGormStoreListFollowingFollowers drives the read slice over the real GORM
// adapter (SQLite): the list join selects name/nick_name/portrait, only
// status=1 rows are returned, and the following/followers directions are
// distinct.
func TestGormStoreListFollowingFollowers(t *testing.T) {
	svc, db, _ := newGormService(t, 1, 2, 3, 4)
	seedUserProfile(t, db, 2, "alice", "Alice", "p2.jpg")
	seedUserProfile(t, db, 3, "bob", "Bob", "p3.jpg")
	seedUserProfile(t, db, 4, "carol", "Carol", "p4.jpg")

	// 1 follows 2 and 3 (active); 1 unfollowed 4 (cancelled).
	seedFollowRow(t, db, active(1, 2, false, "2026-12-15 22:00:01"))
	seedFollowRow(t, db, active(1, 3, false, "2026-12-15 22:00:02"))
	seedFollowRow(t, db, cancelled(1, 4, "2026-12-15 23:00:00"))
	// 2 follows 1 (so 1 has one fan).
	seedFollowRow(t, db, active(2, 1, false, "2026-12-15 22:00:03"))

	page, err := svc.Following(context.Background(), 1, 1, 20)
	if err != nil {
		t.Fatalf("Following() error = %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("Following() total/len = %d/%d, want 2/2 (cancelled excluded)", page.Total, len(page.Items))
	}
	// created_at desc: 3 (..02) then 2 (..01).
	if page.Items[0].UserID != 3 || page.Items[1].UserID != 2 {
		t.Fatalf("Following() order = %+v, want [3 2]", page.Items)
	}
	if page.Items[0].Name != "bob" || page.Items[0].NickName != "Bob" || page.Items[0].Portrait != "p3.jpg" {
		t.Fatalf("Following()[0] profile = %+v, want bob/Bob/p3.jpg", page.Items[0])
	}

	fans, err := svc.Followers(context.Background(), 1, 1, 20)
	if err != nil {
		t.Fatalf("Followers() error = %v", err)
	}
	if fans.Total != 1 || len(fans.Items) != 1 || fans.Items[0].UserID != 2 {
		t.Fatalf("Followers() = %+v, want exactly [{2}]", fans.Items)
	}
}

// TestGormStoreMutualStatus drives Mutual/Status/counts over the real GORM
// adapter and confirms the status=0 (cancelled) negative example is excluded
// from every boolean and aggregate.
func TestGormStoreMutualStatus(t *testing.T) {
	svc, db, _ := newGormService(t, 1, 2, 3)
	seedFollowRow(t, db, active(1, 2, true, "2026-12-15 22:00:01"))
	seedFollowRow(t, db, active(2, 1, true, "2026-12-15 22:00:01"))
	seedFollowRow(t, db, cancelled(1, 3, "2026-12-15 22:00:02")) // 1 unfollowed 3

	mutual, err := svc.Mutual(context.Background(), 1, 2)
	if err != nil || !mutual {
		t.Fatalf("Mutual(1,2) = %v, %v; want true, nil", mutual, err)
	}

	rel, err := svc.Status(context.Background(), 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Following || rel.Mutual {
		t.Fatalf("Status(1,cancelled 3) = %+v, want following=false mutual=false", rel)
	}

	// Viewer 1 counts: follows only 2 (3 cancelled) → following_count=1; fans=1 (2).
	rel, err = svc.Status(context.Background(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rel.FollowingCount != 1 || rel.FansCount != 1 {
		t.Fatalf("Status(1,2) counts = %d/%d, want 1/1", rel.FollowingCount, rel.FansCount)
	}

	// Missing target: list → ErrNotFound; mutual/status → false, not error.
	if _, err := svc.Following(context.Background(), 999, 1, 20); Code(err) != CodeNotFound {
		t.Fatalf("Following(missing) code = %q, want %q", Code(err), CodeNotFound)
	}
	if got, err := svc.Mutual(context.Background(), 1, 999); err != nil || got {
		t.Fatalf("Mutual(missing) = %v, %v; want false, nil", got, err)
	}
}

// TestD11 is the follow package's D11 domain entry for the read/query slice,
// exercising the full service→GORM path (the write slice's mutual concurrency
// is covered by the same-package and integration/w6/t53 tests).
func TestD11(t *testing.T) {
	t.Run("G02/query_following_followers_only_status1", TestGormStoreListFollowingFollowers)
	t.Run("G02/query_mutual_status_bools_and_counts", TestGormStoreMutualStatus)
}
