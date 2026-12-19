package msgstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

var hex64Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// schemaDDL mirrors the final v11 `msg` shape (create_notify_tables + the
// 10B mail-codes alter: scene, varchar(64) code, expires_at, attempts,
// consumed_at) and the `user.mail_notify_pref` JSON column. SQLite treats
// VARCHAR(64) as TEXT affinity; the varchar(64) code width is what the alter
// widened to hold the sha256 hex.
var schemaDDL = []string{
	`CREATE TABLE msg (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 0,
		scene VARCHAR(20) NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		target VARCHAR(120) NOT NULL DEFAULT '',
		code VARCHAR(64) NOT NULL DEFAULT '',
		content VARCHAR(255) NOT NULL DEFAULT '',
		created_at TEXT NULL,
		expires_at TEXT NULL,
		attempts INTEGER NOT NULL DEFAULT 0,
		consumed_at TEXT NULL
	)`,
	`CREATE INDEX idx_target_code ON msg (target, code)`,
	`CREATE INDEX idx_user_time ON msg (user_id, created_at)`,
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		mail_notify_pref TEXT NULL
	)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "msg.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func timePtr(t time.Time) *time.Time { return &t }
func intPtr(i int) *int              { return &i }

type staticMailConfig struct{ cfg mail.Config }

func (c staticMailConfig) MailConfig(context.Context) (mail.Config, error) { return c.cfg, nil }

// mailCfg returns a synthetic mail scope: smtp driver, 300s TTL and a 3-attempt
// cap so the exhaustion acceptance is cheap and deterministic.
func mailCfg() mail.Config {
	return mail.Config{
		Driver:                "smtp",
		Host:                  "203.0.113.5",
		VerifyCodeTTLSeconds:  300,
		VerifyCodeMaxAttempts: 3,
		SiteName:              "合成站",
	}
}

func newMailService(store mail.Store, now time.Time, code string) *mail.Service {
	return mail.New(store, staticMailConfig{cfg: mailCfg()},
		mail.WithNow(func() time.Time { return now }),
		mail.WithCodeGenerator(func() string { return code }),
	)
}

// isOptedIn is the consumer-side default-receive rule (v11 NotifyMailBridge):
// no stored preference or an absent key means "receive"; an explicit false key
// means "do not receive".
func isOptedIn(pref map[string]bool, found bool, typ string) bool {
	if !found {
		return true
	}
	v, ok := pref[typ]
	if !ok {
		return true
	}
	return v
}

// seedMailMsg inserts one unconsumed email msg row directly through the store
// and returns its id.
func seedMailMsg(t *testing.T, store *MailStore, ctx context.Context, target, scene string, status int, created time.Time) int64 {
	t.Helper()
	id, err := store.InsertMessage(ctx, mail.Message{
		UserID: 0, Type: mail.TypeEmail, Scene: scene, Status: status,
		Target: target, Code: sha256Hex("x"), Content: "c",
		CreatedAt: created, ExpiresAt: nil, Attempts: 0, ConsumedAt: nil,
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	return id
}

// ——— TestD12 入口：msgstore GORM 适配器的 G07 回归（12-notify.md G7 的正反例） ———

func TestD12(t *testing.T) {
	t.Run("G07_msg_code_sha256_hex_not_plaintext", testG07CodeHash)
	t.Run("G07_verify_once_then_replay_fails", testG07VerifyOnceThenReplay)
	t.Run("G07_try_consume_concurrent_single_win", testG07TryConsumeConcurrent)
	t.Run("G07_attempts_exhausted_then_correct_fails_422", testG07AttemptsExhausted)
	t.Run("G07_list_logs_filter_pagination", testG07ListLogs)
	t.Run("G07_mail_notify_pref_missing_key_or_null_default_receive", testG07MailNotifyPref)
}

// testG07CodeHash: the stored msg.code is 64-char hex equal to sha256(plaintext)
// and never the plaintext (12-notify.md G7).
func testG07CodeHash(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc := newMailService(store, now, "123456")

	if err := svc.EnqueueVerificationCode(ctx, "a@example.test", mail.SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	var code string
	if err := db.Raw("SELECT code FROM msg LIMIT 1").Row().Scan(&code); err != nil {
		t.Fatalf("read code: %v", err)
	}
	if len(code) != 64 || !hex64Re.MatchString(code) {
		t.Fatalf("stored code %q is not 64-char hex", code)
	}
	if code == "123456" {
		t.Fatalf("stored code equals plaintext %q", code)
	}
	if code != sha256Hex("123456") {
		t.Fatalf("stored code %q != sha256(plaintext) %q", code, sha256Hex("123456"))
	}
}

// testG07VerifyOnceThenReplay: a correct plaintext verifies once (consuming the
// row), and the same plaintext afterwards returns mail_verify_code_invalid (422).
func testG07VerifyOnceThenReplay(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc := newMailService(store, now, "123456")

	if err := svc.EnqueueVerificationCode(ctx, "b@example.test", mail.SceneFindPassword); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}
	if err := svc.VerifyCode(ctx, "b@example.test", mail.SceneFindPassword, "123456"); err != nil {
		t.Fatalf("first VerifyCode: %v", err)
	}
	if err := svc.VerifyCode(ctx, "b@example.test", mail.SceneFindPassword, "123456"); !errors.Is(err, mail.ErrMailVerifyCodeInvalid) {
		t.Fatalf("replay VerifyCode err = %v, want mail_verify_code_invalid", err)
	}
	if mail.HTTPStatus(mail.ErrMailVerifyCodeInvalid) != 422 {
		t.Fatalf("HTTPStatus = %d, want 422", mail.HTTPStatus(mail.ErrMailVerifyCodeInvalid))
	}
}

// testG07TryConsumeConcurrent: N goroutines race the conditional consume; exactly
// one reports consumed=true and the row ends consumed (12-notify.md G7 one-time).
func testG07TryConsumeConcurrent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	id, err := store.InsertMessage(ctx, mail.Message{
		UserID: 0, Type: mail.TypeEmail, Scene: mail.SceneRegister, Status: 0,
		Target: "race@example.test", Code: sha256Hex("123456"), Content: "subj",
		CreatedAt: now, ExpiresAt: timePtr(now.Add(300 * time.Second)), Attempts: 0, ConsumedAt: nil,
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}

	const workers = 8
	results := make([]bool, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = store.TryConsume(ctx, id, now.Add(time.Minute))
		}(i)
	}
	wg.Wait()

	wins := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("TryConsume[%d]: %v", i, errs[i])
		}
		if results[i] {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent TryConsume wins = %d, want exactly 1", wins)
	}

	var consumedAt sql.NullString
	if err := db.Raw("SELECT consumed_at FROM msg WHERE id = ?", id).Row().Scan(&consumedAt); err != nil {
		t.Fatalf("read consumed_at: %v", err)
	}
	if !consumedAt.Valid {
		t.Fatal("consumed_at still NULL after concurrent consume")
	}

	// A second consume of the now-consumed row reports false (one-time guard).
	again, err := store.TryConsume(ctx, id, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("TryConsume on consumed row: %v", err)
	}
	if again {
		t.Fatal("TryConsume on an already-consumed row returned true, want false")
	}
}

// testG07AttemptsExhausted: wrong plaintexts drive attempts to the cap (3), the
// row is consumed, and then even the correct plaintext fails with
// mail_verify_code_invalid (422).
func testG07AttemptsExhausted(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc := newMailService(store, now, "123456")

	if err := svc.EnqueueVerificationCode(ctx, "c@example.test", mail.SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	const maxAttempts = 3 // mailCfg().VerifyCodeMaxAttempts
	for i := 0; i < maxAttempts; i++ {
		if err := svc.VerifyCode(ctx, "c@example.test", mail.SceneRegister, "000000"); !errors.Is(err, mail.ErrMailVerifyCodeInvalid) {
			t.Fatalf("wrong attempt %d err = %v, want mail_verify_code_invalid", i, err)
		}
	}

	var attempts int
	var consumedAt sql.NullString
	if err := db.Raw("SELECT attempts, consumed_at FROM msg WHERE target = ?", "c@example.test").Row().Scan(&attempts, &consumedAt); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if attempts != maxAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, maxAttempts)
	}
	if !consumedAt.Valid {
		t.Fatal("consumed_at = NULL at attempt cap, want non-NULL")
	}

	err := svc.VerifyCode(ctx, "c@example.test", mail.SceneRegister, "123456")
	if !errors.Is(err, mail.ErrMailVerifyCodeInvalid) {
		t.Fatalf("correct plaintext after exhaustion err = %v, want 422 mail_verify_code_invalid", err)
	}
	if mail.HTTPStatus(err) != 422 {
		t.Fatalf("HTTPStatus = %d, want 422", mail.HTTPStatus(err))
	}
}

// testG07ListLogs: target/scene/status/from-to filters and id DESC pagination
// over the real table, plus the email-channel filter (a type=1 SMS row must be
// excluded).
func testG07ListLogs(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// ids 1..4 in insertion order; the ListLogs contract orders them id DESC.
	seedMailMsg(t, store, ctx, "a@x.test", mail.SceneRegister, 0, now)
	seedMailMsg(t, store, ctx, "b@x.test", mail.SceneRegister, 1, now.Add(time.Second))
	seedMailMsg(t, store, ctx, "a@x.test", mail.SceneFindPassword, 0, now.Add(2*time.Second))
	seedMailMsg(t, store, ctx, "a@x.test", mail.SceneRegister, 1, now.Add(3*time.Second))

	// A type=1 SMS row must never surface through the email-channel ListLogs.
	smsStore := NewSMSStore(db)
	if _, err := smsStore.Insert(ctx, sms.MsgRow{
		UserID: 0, Type: sms.TypeSMS, Scene: sms.SceneRegister, Status: sms.StatusPending,
		Target: "a@x.test", Code: sha256Hex("s"), Content: "sms", CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("Insert sms row: %v", err)
	}

	// Target filter: three a@x.test rows, newest first.
	rows, total, err := store.ListLogs(ctx, mail.LogQuery{Target: "a@x.test", Limit: 100})
	if err != nil {
		t.Fatalf("ListLogs(target): %v", err)
	}
	if total != 3 || len(rows) != 3 {
		t.Fatalf("target filter total=%d items=%d, want 3/3", total, len(rows))
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].ID <= rows[i].ID {
			t.Fatalf("not id DESC: %d then %d", rows[i-1].ID, rows[i].ID)
		}
	}
	if rows[0].ID != 4 {
		t.Fatalf("newest id = %d, want 4", rows[0].ID)
	}

	// Status filter: status=1 rows only.
	rows, total, err = store.ListLogs(ctx, mail.LogQuery{Status: intPtr(1), Limit: 100})
	if err != nil {
		t.Fatalf("ListLogs(status): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("status filter total=%d items=%d, want 2/2", total, len(rows))
	}

	// Scene filter: find_password only.
	rows, total, err = store.ListLogs(ctx, mail.LogQuery{Scene: mail.SceneFindPassword, Limit: 100})
	if err != nil {
		t.Fatalf("ListLogs(scene): %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Scene != mail.SceneFindPassword {
		t.Fatalf("scene filter total=%d items=%d, want 1/1 find_password", total, len(rows))
	}

	// Pagination over the full (unfiltered, email-only) set: page 1 -> ids 4,3;
	// page 2 -> 2,1.
	rows, total, err = store.ListLogs(ctx, mail.LogQuery{Offset: 0, Limit: 2})
	if err != nil {
		t.Fatalf("ListLogs(page1): %v", err)
	}
	if total != 4 || len(rows) != 2 || rows[0].ID != 4 || rows[1].ID != 3 {
		t.Fatalf("page1 total=%d ids=%v, want 4 [4 3]", total, []int64{rows[0].ID, rows[1].ID})
	}
	rows, _, err = store.ListLogs(ctx, mail.LogQuery{Offset: 2, Limit: 2})
	if err != nil {
		t.Fatalf("ListLogs(page2): %v", err)
	}
	if len(rows) != 2 || rows[0].ID != 2 || rows[1].ID != 1 {
		t.Fatalf("page2 ids=%v, want [2 1]", []int64{rows[0].ID, rows[1].ID})
	}

	// From/To range: only the newest two rows (created at +2s and +3s).
	from := now.Add(2 * time.Second)
	to := now.Add(3 * time.Second)
	rows, total, err = store.ListLogs(ctx, mail.LogQuery{From: &from, To: &to, Limit: 100})
	if err != nil {
		t.Fatalf("ListLogs(from/to): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("from/to filter total=%d items=%d, want 2/2", total, len(rows))
	}
}

// testG07MailNotifyPref: user.mail_notify_pref NULL, a missing key, an explicit
// false key, and a missing member all resolve per the default-receive rule.
func testG07MailNotifyPref(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)

	if err := db.Exec("INSERT INTO user (id) VALUES (?)", 1).Error; err != nil { // NULL pref
		t.Fatalf("seed user 1: %v", err)
	}
	if err := db.Exec("INSERT INTO user (id, mail_notify_pref) VALUES (?, ?)", 2, `{"comment.reply": false, "order": true}`).Error; err != nil {
		t.Fatalf("seed user 2: %v", err)
	}
	// user 3 intentionally missing.

	// NULL column -> found=true (member exists, empty map) -> default receive.
	pref, found, err := store.FindUserMailPref(ctx, 1)
	if err != nil || !found || len(pref) != 0 {
		t.Fatalf("NULL pref: found=%v len=%d err=%v, want found=true empty map", found, len(pref), err)
	}
	if !isOptedIn(pref, found, "comment.reply") {
		t.Fatal("NULL pref must default to receive")
	}

	// Present object: explicit false key is honoured; an absent key defaults to
	// receive.
	pref, found, err = store.FindUserMailPref(ctx, 2)
	if err != nil || !found {
		t.Fatalf("user 2 pref: found=%v err=%v, want found=true", found, err)
	}
	if pref["comment.reply"] != false || pref["order"] != true {
		t.Fatalf("user 2 pref = %v, want {comment.reply:false, order:true}", pref)
	}
	if !isOptedIn(pref, true, "system.activity") {
		t.Fatal("missing key must default to receive")
	}
	if isOptedIn(pref, true, "comment.reply") {
		t.Fatal("explicit false key must NOT receive")
	}

	// Missing member -> found=false -> default receive.
	pref, found, err = store.FindUserMailPref(ctx, 999)
	if err != nil || found {
		t.Fatalf("missing member: found=%v err=%v, want found=false", found, err)
	}
	if !isOptedIn(pref, found, "comment.reply") {
		t.Fatal("missing member must default to receive")
	}

	// Update round-trips.
	if err := store.UpdateUserMailPref(ctx, 2, map[string]bool{"comment.reply": true, "order": false}); err != nil {
		t.Fatalf("UpdateUserMailPref: %v", err)
	}
	pref, found, err = store.FindUserMailPref(ctx, 2)
	if err != nil || !found || pref["comment.reply"] != true || pref["order"] != false {
		t.Fatalf("after update pref=%v found=%v err=%v, want {comment.reply:true, order:false}", pref, found, err)
	}

	// UpdateUserMailPref on a missing member is a no-op (v11 silent ignore).
	if err := store.UpdateUserMailPref(ctx, 999, map[string]bool{"order": false}); err != nil {
		t.Fatalf("UpdateUserMailPref on missing member: %v", err)
	}
	if _, found, err := store.FindUserMailPref(ctx, 999); err != nil || found {
		t.Fatalf("missing member after update: found=%v err=%v, want found=false", found, err)
	}
}

// ——— P1 回归：parseTime 必须同时接受 v11 字面量与 parseTime=true 的 RFC3339 ———

// TestParseTimeTextAcceptsBothFormats locks the datetime read path (the S41203
// P1): the production MySQL dialector (parseTime=true) scans DATETIME columns
// as time.Time, which database/sql re-formats to RFC3339/RFC3339Nano when the
// destination is a string field; the SQLite regression schema returns the bare
// v11 'Y-m-d H:i:s' literal. Both must parse to the same instant.
func TestParseTimeTextAcceptsBothFormats(t *testing.T) {
	want := time.Date(2026, 12, 16, 4, 23, 35, 0, time.UTC)

	cases := []struct {
		name string
		in   string
		want time.Time
	}{
		{"v11 literal", "2026-12-16 04:23:35", want},
		{"rfc3339 z", "2026-12-16T04:23:35Z", want},
		{"rfc3339 nano z", "2026-12-16T04:23:35.000000000Z", want},
		{"rfc3339 local offset", "2026-12-16T12:23:35+08:00", want},
		{"rfc3339 nano local offset", "2026-12-16T12:23:35.123456789+08:00", want.Add(123456789)},
		{"empty", "", time.Time{}},
		{"unparseable", "not a time", time.Time{}},
	}
	for _, tc := range cases {
		got := parseTimeText(tc.in)
		if !got.Equal(tc.want) {
			t.Errorf("%s: parseTimeText(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}

	// sql.NullString wrappers: NULL -> zero/nil, valid -> parsed.
	if got := parseTime(sql.NullString{}); !got.IsZero() {
		t.Fatalf("parseTime(NULL) = %v, want zero", got)
	}
	if got := parseTimePtr(sql.NullString{}); got != nil {
		t.Fatalf("parseTimePtr(NULL) = %v, want nil", got)
	}
	if got := parseTimePtr(sql.NullString{String: "2026-12-16T04:23:35Z", Valid: true}); got == nil || !got.Equal(want) {
		t.Fatalf("parseTimePtr(rfc3339) = %v, want %v", got, want)
	}
}

// TestFindLatestUnconsumedParsesRFC3339 drives the P1 fix at the store level: a
// row seeded with RFC3339 datetime text (what the production parseTime=true
// read produces) must come back with a non-nil, correctly-instant ExpiresAt and
// CreatedAt — otherwise the mail service would treat the code as never-expiring
// (nil ExpiresAt skips the expiry check) and the sms service would treat it as
// always-expired (zero ExpiresAt).
func TestFindLatestUnconsumedParsesRFC3339(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	expiresWant := time.Date(2026, 12, 16, 12, 5, 0, 0, time.FixedZone("", 8*3600)).UTC()
	createdWant := time.Date(2026, 12, 16, 12, 0, 0, 0, time.FixedZone("", 8*3600)).UTC()

	if err := db.Exec(
		`INSERT INTO msg (user_id, type, scene, status, target, code, content, created_at, expires_at, attempts, consumed_at)
		 VALUES (0, 0, 'register', 0, 'rfc@x.test', ?, 'c', '2026-12-16T12:00:00+08:00', '2026-12-16T12:05:00+08:00', 0, NULL)`,
		sha256Hex("123456"),
	).Error; err != nil {
		t.Fatalf("seed rfc3339 row: %v", err)
	}

	store := NewMailStore(db)
	row, found, err := store.FindLatestUnconsumed(ctx, "rfc@x.test", mail.SceneRegister, mail.TypeEmail)
	if err != nil || !found {
		t.Fatalf("FindLatestUnconsumed found=%v err=%v, want found=true", found, err)
	}
	if row.ExpiresAt == nil || !row.ExpiresAt.Equal(expiresWant) {
		t.Fatalf("ExpiresAt = %v, want %v", row.ExpiresAt, expiresWant)
	}
	if !row.CreatedAt.Equal(createdWant) {
		t.Fatalf("CreatedAt = %v, want %v", row.CreatedAt, createdWant)
	}

	// The sms (type=1) lookup of the same RFC3339 text must not error on the
	// RFC3339 scan path; the seeded row is type=0 so nothing is found.
	smsStore := NewSMSStore(db)
	if _, found, err := smsStore.FindLatestUnconsumed(ctx, "rfc@x.test", mail.SceneRegister); err != nil || found {
		t.Fatalf("sms FindLatestUnconsumed found=%v err=%v, want found=false err=nil", found, err)
	}
}

// ——— P1 回归：TryIncrementAttempts 达上限不得因 SET 求值顺序提前触发 ———

// TestTryIncrementAttemptsCapBoundary drives the attempt counter one step at a
// time against the store and asserts the exact attempts/consumed_at at every
// step, locking the S41203 P1 fix (MySQL left-to-right SET evaluation must not
// consume one attempt early; SQLite old-value evaluation must not consume one
// attempt late). With max=3 the row is consumed exactly when attempts reaches 3.
func TestTryIncrementAttemptsCapBoundary(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	id, err := store.InsertMessage(ctx, mail.Message{
		UserID: 0, Type: mail.TypeEmail, Scene: mail.SceneRegister, Status: 0,
		Target: "cap@example.test", Code: sha256Hex("123456"), Content: "subj",
		CreatedAt: now, ExpiresAt: timePtr(now.Add(300 * time.Second)), Attempts: 0, ConsumedAt: nil,
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}

	const max = 3
	for i := 1; i <= max; i++ {
		applied, err := store.TryIncrementAttempts(ctx, id, max, now)
		if err != nil {
			t.Fatalf("TryIncrementAttempts[%d]: %v", i, err)
		}
		if !applied {
			t.Fatalf("TryIncrementAttempts[%d] applied=false, want true", i)
		}

		var attempts int
		var consumedAt sql.NullString
		if err := db.Raw("SELECT attempts, consumed_at FROM msg WHERE id = ?", id).Row().Scan(&attempts, &consumedAt); err != nil {
			t.Fatalf("read row: %v", err)
		}
		if attempts != i {
			t.Fatalf("after %d increments attempts = %d, want %d", i, attempts, i)
		}
		if i < max && consumedAt.Valid {
			t.Fatalf("attempt %d: consumed_at already set (premature consume)", i)
		}
		if i == max && !consumedAt.Valid {
			t.Fatalf("attempt %d (cap): consumed_at still NULL, want set", i)
		}
	}

	// After the cap the row is consumed; a further increment reports applied=false.
	applied, err := store.TryIncrementAttempts(ctx, id, max, now)
	if err != nil {
		t.Fatalf("TryIncrementAttempts on consumed row: %v", err)
	}
	if applied {
		t.Fatal("TryIncrementAttempts on an already-consumed row returned true, want false")
	}
}

// ——— mail.Store 其余方法回归（MarkSent/MarkFailed/ConsumeUnconsumed） ———

// TestMailStoreTransitions exercises ConsumeUnconsumed, MarkSent and MarkFailed
// (prefix + 255-rune truncation) directly against the real table.
func TestMailStoreTransitions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewMailStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	id1 := seedMailMsg(t, store, ctx, "t@example.test", mail.SceneRegister, 0, now)
	id2 := seedMailMsg(t, store, ctx, "t@example.test", mail.SceneRegister, 0, now)

	// ConsumeUnconsumed invalidates both unconsumed rows for (target, scene, type).
	if err := store.ConsumeUnconsumed(ctx, "t@example.test", mail.SceneRegister, mail.TypeEmail, now.Add(time.Minute)); err != nil {
		t.Fatalf("ConsumeUnconsumed: %v", err)
	}
	if _, found, err := store.FindLatestUnconsumed(ctx, "t@example.test", mail.SceneRegister, mail.TypeEmail); err != nil || found {
		t.Fatalf("after ConsumeUnconsumed found=%v err=%v, want found=false", found, err)
	}

	// MarkSent sets status=1.
	if err := store.MarkSent(ctx, id1); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	var status int
	if err := db.Raw("SELECT status FROM msg WHERE id = ?", id1).Row().Scan(&status); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != 1 {
		t.Fatalf("status = %d, want 1", status)
	}

	// MarkFailed prefixes "[failed] " and truncates to 255 runes.
	long := strings.Repeat("x", 300)
	if err := store.MarkFailed(ctx, id2, "boom "+long); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	var content string
	if err := db.Raw("SELECT content FROM msg WHERE id = ?", id2).Row().Scan(&content); err != nil {
		t.Fatalf("read content: %v", err)
	}
	if len([]rune(content)) != 255 {
		t.Fatalf("content rune length = %d, want 255", len([]rune(content)))
	}
	if content[:9] != "[failed] " {
		t.Fatalf("content prefix = %q, want [failed] ", content[:9])
	}
}

// ——— SMS Store 适配器回归 ———

// TestSMSStoreInvalidateOldCodesAndFindLatest: a new code invalidates the prior
// unconsumed (target, scene, type=1) row, and FindLatestUnconsumed then returns
// only the newest unconsumed row.
func TestSMSStoreInvalidateOldCodesAndFindLatest(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewSMSStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	id1, err := store.Insert(ctx, sms.MsgRow{
		UserID: 0, Type: sms.TypeSMS, Scene: sms.SceneRegister, Status: sms.StatusPending,
		Target: "13800138000", Code: sha256Hex("111111"), Content: "c1",
		CreatedAt: now, ExpiresAt: now.Add(300 * time.Second), Attempts: 0,
	})
	if err != nil {
		t.Fatalf("Insert id1: %v", err)
	}

	row, found, err := store.FindLatestUnconsumed(ctx, "13800138000", sms.SceneRegister)
	if err != nil || !found || row.ID != id1 {
		t.Fatalf("FindLatestUnconsumed = %+v found=%v err=%v, want id1", row, found, err)
	}

	if err := store.InvalidateOldCodes(ctx, "13800138000", sms.SceneRegister, now.Add(time.Minute)); err != nil {
		t.Fatalf("InvalidateOldCodes: %v", err)
	}

	// id1 is now consumed; no unconsumed row remains.
	if _, found, err := store.FindLatestUnconsumed(ctx, "13800138000", sms.SceneRegister); err != nil || found {
		t.Fatalf("after invalidate found=%v err=%v, want found=false", found, err)
	}

	id2, err := store.Insert(ctx, sms.MsgRow{
		UserID: 0, Type: sms.TypeSMS, Scene: sms.SceneRegister, Status: sms.StatusPending,
		Target: "13800138000", Code: sha256Hex("222222"), Content: "c2",
		CreatedAt: now, ExpiresAt: now.Add(300 * time.Second), Attempts: 0,
	})
	if err != nil {
		t.Fatalf("Insert id2: %v", err)
	}
	row, found, err = store.FindLatestUnconsumed(ctx, "13800138000", sms.SceneRegister)
	if err != nil || !found || row.ID != id2 || row.Code != sha256Hex("222222") {
		t.Fatalf("FindLatestUnconsumed after id2 = %+v found=%v err=%v, want id2", row, found, err)
	}

	// The stored code is the sha256 hash, never the plaintext.
	var rawCode string
	if err := db.Raw("SELECT code FROM msg WHERE id = ?", id2).Row().Scan(&rawCode); err != nil {
		t.Fatalf("read code: %v", err)
	}
	if rawCode != sha256Hex("222222") || rawCode == "222222" || !hex64Re.MatchString(rawCode) {
		t.Fatalf("sms code = %q, want sha256 hex not plaintext", rawCode)
	}
}

// TestSMSStoreTransitions: MarkConsumed, SetAttempts (with and without consume),
// MarkSent and MarkFailed against the real table.
func TestSMSStoreTransitions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewSMSStore(db)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	id, err := store.Insert(ctx, sms.MsgRow{
		UserID: 0, Type: sms.TypeSMS, Scene: sms.SceneBind, Status: sms.StatusPending,
		Target: "13800138001", Code: sha256Hex("333333"), Content: "c",
		CreatedAt: now, ExpiresAt: now.Add(300 * time.Second), Attempts: 0,
	})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}

	// SetAttempts without consume bumps the counter and leaves consumed_at NULL.
	if err := store.SetAttempts(ctx, id, 1, false, now); err != nil {
		t.Fatalf("SetAttempts(1,false): %v", err)
	}
	row, found, err := store.FindLatestUnconsumed(ctx, "13800138001", sms.SceneBind)
	if err != nil || !found || row.Attempts != 1 || row.ConsumedAt != nil {
		t.Fatalf("after SetAttempts(1,false) row=%+v found=%v err=%v", row, found, err)
	}

	// SetAttempts with consume writes attempts and consumed_at in one UPDATE.
	if err := store.SetAttempts(ctx, id, 2, true, now); err != nil {
		t.Fatalf("SetAttempts(2,true): %v", err)
	}
	if _, found, err := store.FindLatestUnconsumed(ctx, "13800138001", sms.SceneBind); err != nil || found {
		t.Fatalf("after consume found=%v err=%v, want found=false", found, err)
	}
	var attempts int
	var consumedAt sql.NullString
	if err := db.Raw("SELECT attempts, consumed_at FROM msg WHERE id = ?", id).Row().Scan(&attempts, &consumedAt); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if attempts != 2 || !consumedAt.Valid {
		t.Fatalf("attempts=%d consumed_at.Valid=%v, want 2/true", attempts, consumedAt.Valid)
	}

	// MarkSent sets status=1.
	if err := store.MarkSent(ctx, id); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	var status int
	if err := db.Raw("SELECT status FROM msg WHERE id = ?", id).Row().Scan(&status); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != 1 {
		t.Fatalf("status = %d, want 1", status)
	}

	// MarkFailed overwrites content.
	if err := store.MarkFailed(ctx, id, "[failed] boom"); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	var content string
	if err := db.Raw("SELECT content FROM msg WHERE id = ?", id).Row().Scan(&content); err != nil {
		t.Fatalf("read content: %v", err)
	}
	if content != "[failed] boom" {
		t.Fatalf("content = %q, want [failed] boom", content)
	}
}
