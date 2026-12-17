package accesslog

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// accesslogSchemaDDL is the minimal synthetic schema for the GormStore
// regression tests, mirroring the v11 access_log / user_access_log / visit
// shapes (created_at nullable; id unsigned bigint auto-increment).
var accesslogSchemaDDL = []string{
	`CREATE TABLE access_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		method TEXT NOT NULL,
		path TEXT NOT NULL,
		status_code INTEGER NOT NULL,
		ip TEXT NOT NULL,
		is_admin INTEGER NOT NULL DEFAULT 0,
		created_at TEXT
	)`,
	`CREATE TABLE user_access_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		user_name TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL DEFAULT '',
		mid INTEGER NOT NULL DEFAULT 0,
		rid INTEGER NOT NULL DEFAULT 0,
		ip TEXT NOT NULL DEFAULT '',
		ua TEXT NOT NULL DEFAULT '',
		anonymized INTEGER NOT NULL DEFAULT 0,
		created_at TEXT
	)`,
	`CREATE TABLE visit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		ip TEXT NOT NULL DEFAULT '',
		referer TEXT NOT NULL DEFAULT '',
		created_at TEXT
	)`,
}

func openAccessLogTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "accesslog.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range accesslogSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// grantAll is a deterministic Authorizer that grants every permission, used by
// the GormStore tests which exercise SQL semantics, not authorization.
type grantAll struct{}

func (grantAll) Assert(context.Context, Permission) error { return nil }

func seedAccessLogRow(t *testing.T, db *gorm.DB, method, path string, status int, ip string, isAdmin bool, createdAt *string) {
	t.Helper()
	res := db.Exec(
		`INSERT INTO access_log (method, path, status_code, ip, is_admin, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		method, path, status, ip, isAdmin, createdAt,
	)
	if res.Error != nil {
		t.Fatalf("seed access_log: %v", res.Error)
	}
}

// TestGormStore covers the GormStore adapter against a synthetic SQLite schema,
// proving the SQL the production MySQL adapter runs (filters, id-DESC
// pagination, string-datetime range, LIKE escaping with ESCAPE '!', batched
// all-delete).
func TestGormStore(t *testing.T) {
	t.Run("access_log_list", func(t *testing.T) {
		db := openAccessLogTestDB(t)
		ctx := context.Background()
		seedAccessLogRow(t, db, "GET", "/api/pv", 200, "10.0.0.1", false, strp("2026-12-01 08:00:00"))
		seedAccessLogRow(t, db, "POST", "/admin/config", 403, "10.0.0.2", true, strp("2026-12-02 09:00:00"))
		seedAccessLogRow(t, db, "GET", "/admin/admins", 500, "10.0.0.3", true, strp("2026-12-03 10:00:00"))

		svc := NewAccessLogService(NewGormStore(db), grantAll{})
		pg, err := svc.List(ctx, AccessLogQuery{StatusCode: intp(200)})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].Method != "GET" || pg.Items[0].IsAdmin {
			t.Fatalf("status_code=200 = %+v, want 1 GET non-admin row", pg.Items)
		}

		// range filter over created_at strings: the date-only `to` bound compares
		// as midnight, so 12-03 10:00:00 is excluded — only id 2 (12-02 09:00:00)
		// is inside [12-02 00:00:00, 12-03 00:00:00].
		pg, err = svc.List(ctx, AccessLogQuery{From: "2026-12-02", To: "2026-12-03"})
		if err != nil {
			t.Fatalf("range List: %v", err)
		}
		if pg.Total != 1 {
			t.Fatalf("range total = %d, want 1", pg.Total)
		}

		// null created_at scans as ""
		seedAccessLogRow(t, db, "DELETE", "/x", 204, "10.0.0.9", false, nil)
		pg, err = svc.List(ctx, AccessLogQuery{Method: "DELETE"})
		if err != nil {
			t.Fatalf("null created_at List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].CreatedAt != "" {
			t.Fatalf("null created_at row = %+v, want CreatedAt empty", pg.Items[0])
		}
	})

	t.Run("user_access_log_list_and_delete", func(t *testing.T) {
		db := openAccessLogTestDB(t)
		ctx := context.Background()
		for _, u := range []struct {
			uid  int64
			name string
			act  string
			ip   string
			anon int
			cat  *string
		}{
			{0, "", "login_fail", "1.2.3.4", 0, strp("2026-12-01 08:00:00")},
			{7, "alice", "login", "5.6.7.8", 0, strp("2026-12-02 09:00:00")},
			{8, "bob", "play", "9.10.11.12", 1, nil},
			{9, "carol", "play", "13.14.15.16", 0, strp("2026-12-04 10:00:00")},
			{10, "dave", "play", "17.18.19.20", 0, strp("2026-12-05 10:00:00")},
		} {
			if err := db.Exec(
				`INSERT INTO user_access_log (user_id, user_name, action, ip, anonymized, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
				u.uid, u.name, u.act, u.ip, u.anon, u.cat,
			).Error; err != nil {
				t.Fatalf("seed user_access_log: %v", err)
			}
		}

		svc := NewUserAccessLogService(NewGormStore(db), grantAll{}, nil)

		// ip LIKE (escaped) filter
		pg, err := svc.List(ctx, UserAccessLogQuery{IP: "5.6.7"})
		if err != nil {
			t.Fatalf("ip List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].UserID != 7 {
			t.Fatalf("ip LIKE total = %d, want 1 (uid 7)", pg.Total)
		}

		// action filter
		pg, err = svc.List(ctx, UserAccessLogQuery{Action: "play"})
		if err != nil {
			t.Fatalf("action List: %v", err)
		}
		if pg.Total != 3 {
			t.Fatalf("action=play total = %d, want 3", pg.Total)
		}

		// null created_at stays nil
		pg, err = svc.List(ctx, UserAccessLogQuery{UserID: int64p(8)})
		if err != nil {
			t.Fatalf("null created_at List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].CreatedAt != nil {
			t.Fatalf("null created_at row = %+v, want nil CreatedAt", pg.Items[0])
		}

		// literal `_` in user_name matches itself (ESCAPE '!'), not a wildcard.
		db.Exec(`INSERT INTO user_access_log (user_id, user_name, action, ip) VALUES (11, 'a_b', 'login', '1.1.1.1')`)
		db.Exec(`INSERT INTO user_access_log (user_id, user_name, action, ip) VALUES (12, 'aXb', 'login', '1.1.1.2')`)
		pg, err = svc.List(ctx, UserAccessLogQuery{UserName: "a_b"})
		if err != nil {
			t.Fatalf("literal underscore List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].UserID != 11 {
			t.Fatalf("user_name=a_b total = %d, want 1 (uid 11)", pg.Total)
		}

		// literal `%` in user_name matches itself, not a wildcard.
		db.Exec(`INSERT INTO user_access_log (user_id, user_name, action, ip) VALUES (13, 'a%b', 'login', '1.1.1.3')`)
		pg, err = svc.List(ctx, UserAccessLogQuery{UserName: "a%b"})
		if err != nil {
			t.Fatalf("literal percent List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].UserID != 13 {
			t.Fatalf("user_name=a%%b total = %d, want 1 (uid 13)", pg.Total)
		}

		// literal `!` (the explicit ESCAPE char) matches itself, not an escape.
		db.Exec(`INSERT INTO user_access_log (user_id, user_name, action, ip) VALUES (14, 'a!b', 'login', '1.1.1.4')`)
		pg, err = svc.List(ctx, UserAccessLogQuery{UserName: "a!b"})
		if err != nil {
			t.Fatalf("literal bang List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].UserID != 14 {
			t.Fatalf("user_name=a!b total = %d, want 1 (uid 14)", pg.Total)
		}

		// delete by ids
		n, err := svc.Delete(ctx, DeleteTarget{IDs: []int64{1, 2}})
		if err != nil || n != 2 {
			t.Fatalf("delete ids = %d/%v, want 2", n, err)
		}

		// batched all-delete (batchSize 2 over the remaining rows)
		gstore := &GormStore{db: db, batchSize: 2}
		n, err = NewUserAccessLogService(gstore, grantAll{}, nil).Delete(ctx, DeleteTarget{All: true})
		if err != nil || n != 7 {
			t.Fatalf("batched delete-all = %d/%v, want 7", n, err)
		}
		var remaining int64
		db.Table("user_access_log").Count(&remaining)
		if remaining != 0 {
			t.Fatalf("remaining rows = %d, want 0", remaining)
		}
	})

	t.Run("visit_list_and_delete", func(t *testing.T) {
		db := openAccessLogTestDB(t)
		ctx := context.Background()
		rows := []struct {
			uid     int64
			ip      string
			referer string
			cat     *string
		}{
			{0, "10.0.0.1", "http://a.example/x", strp("2026-12-01 08:00:00")},
			{5, "10.0.0.2", "https://b.example/y", strp("2026-12-03 09:00:00")},
			{0, "10.0.0.3", "", strp("2026-12-05 10:00:00")},
			{0, "10.0.0.4", "https://c.example/%E4%B8%AD", strp("2026-12-05 11:00:00")},
		}
		for _, r := range rows {
			if err := db.Exec(
				`INSERT INTO visit (user_id, ip, referer, created_at) VALUES (?, ?, ?, ?)`,
				r.uid, r.ip, r.referer, r.cat,
			).Error; err != nil {
				t.Fatalf("seed visit: %v", err)
			}
		}

		now := func() time.Time { return timeDate(2026, 12, 6) }
		svc := NewVisitService(NewGormStore(db), grantAll{}, now)

		// referer OR LIKE prefix match
		pg, err := svc.List(ctx, VisitQuery{Referer: "a.example", RefererSet: true})
		if err != nil {
			t.Fatalf("referer List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].ID != 1 {
			t.Fatalf("referer total = %d, want 1 (id 1)", pg.Total)
		}

		// literal %-encoded referer prefix match (ESCAPE '!')
		pg, err = svc.List(ctx, VisitQuery{Referer: "https://c.example/%E4", RefererSet: true})
		if err != nil {
			t.Fatalf("percent referer List: %v", err)
		}
		if pg.Total != 1 || pg.Items[0].ID != 4 {
			t.Fatalf("percent referer total = %d, want 1 (id 4)", pg.Total)
		}

		// empty referer key → only http(s)://-prefixed referers (ids 1,2,4).
		pg, err = svc.List(ctx, VisitQuery{Referer: "", RefererSet: true})
		if err != nil {
			t.Fatalf("empty referer List: %v", err)
		}
		if pg.Total != 3 {
			t.Fatalf("empty referer total = %d, want 3 (ids 1,2,4)", pg.Total)
		}

		// days filter → since
		pg, err = svc.List(ctx, VisitQuery{Days: intp(2)})
		if err != nil {
			t.Fatalf("days List: %v", err)
		}
		if pg.Total != 2 || pg.Items[0].ID != 4 || pg.Items[1].ID != 3 {
			t.Fatalf("days=2 total = %d, want 2 (ids 4,3)", pg.Total)
		}

		// delete all
		n, err := svc.Delete(ctx, DeleteTarget{All: true})
		if err != nil || n != 4 {
			t.Fatalf("delete-all visit = %d/%v, want 4", n, err)
		}
	})
}

func timeDate(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 15, 0, 0, 0, time.Local)
}
