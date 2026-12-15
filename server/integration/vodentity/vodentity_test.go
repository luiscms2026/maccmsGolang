package vodentity

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// dropOrder lists the vod tables child-first so DROP TABLE IF EXISTS never trips
// over the (unmodeled, so untested) foreign keys; in this schema there are none,
// but the order keeps triggers/children gone before their parents.
var dropOrder = []string{
	"vod_plot", "vod_down_url", "vod_down_source",
	"vod_play_url", "vod_play_source", "vod_person", "vod_i18n",
	"vod", "type", "fi_deadlock_counter",
}

// openMySQL opens a *gorm.DB over the isolated MySQL instance named by
// MYSQL_DSN. Unset DSN skips (env-gated integration); a set-but-unreachable DSN
// fails — a skipped run is never reported as a pass.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip("MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 实例")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// dropAll removes every table this slice creates, ignoring "unknown table".
func dropAll(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, name := range dropOrder {
		if err := db.Exec("DROP TABLE IF EXISTS `" + name + "`").Error; err != nil {
			t.Fatalf("drop %s: %v", name, err)
		}
	}
}

// createSchema drops and recreates the full v11 vod schema on the target
// database, so each test starts from an empty, authoritative table set.
func createSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	dropAll(t, db)
	for _, stmt := range schemaStatements {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema (%q): %v", stmt[:min(len(stmt), 40)], err)
		}
	}
	t.Cleanup(func() { dropAll(t, db) })
}

// seedType inserts one synthetic vod category (mid=1) into the reduced `type`
// view the vod write path reads.
func seedType(t *testing.T, db *gorm.DB, id, mid, pid uint16) {
	t.Helper()
	if err := db.Exec("INSERT INTO `type` (id, mid, pid) VALUES (?, ?, ?)", id, mid, pid).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

func u16(v uint16) *uint16  { return &v }
func strp(v string) *string { return &v }

// postCommitRecorder counts the non-transactional post-commit side effects so
// the tests can assert they fire exactly once per committed save and never on a
// rolled-back save.
type postCommitRecorder struct{ bump, index, hook int }

func (r *postCommitRecorder) sink() entity.PostCommit {
	return entity.PostCommit{
		BumpDomain: func(_ context.Context, _ string) { r.bump++ },
		SyncIndex:  func(_ context.Context, _ string, _ uint32) { r.index++ },
		AfterSave:  func(_ context.Context, _ *entity.Vod) { r.hook++ },
	}
}

// fullInput returns a synthetic create input exercising every split table:
// play/down sources, plots, persons and i18n.
func fullInput() entity.VodInput {
	status := 1
	return entity.VodInput{
		TypeID: u16(1),
		Name:   strp("合成测试片"),
		Status: &status,
		PlaySources: json.RawMessage(`[
			{"sid":1,"flag":"m3u8","note":"高清","urls":[
				{"nid":1,"name":"第1集","url":"https://synthetic.example/1.m3u8"},
				{"nid":2,"name":"第2集","url":"https://synthetic.example/2.m3u8"}]}
		]`),
		DownSources: json.RawMessage(`[
			{"sid":1,"flag":"http","urls":[
				{"nid":1,"name":"第1集","url":"https://synthetic.example/1.mp4"}]}
		]`),
		Plots: json.RawMessage(`[
			{"name":"第1集","detail":"合成剧情正文"},
			{"name":"第2集","detail":"第二集剧情"}]`),
		Persons: []entity.Person{
			{Role: 1, Name: "演员甲", Sort: 1},
			{Role: 2, Name: "导演乙", Sort: 1},
		},
		I18n: []entity.I18nEntry{
			{Lang: "en", Name: "Synthetic Film", Sub: "S", Source: "manual", Status: 1},
		},
	}
}

// countRows returns the number of rows in the given table.
func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM `" + table + "`").Scan(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestD02 is the domain-02 entry for this slice. Each sub-test runs against the
// real MySQL schema built by createSchema, so `go test -run '^TestD02$'`
// selects them rather than silently matching zero tests.
func TestD02(t *testing.T) {
	db := openMySQL(t)

	t.Run("G01", func(t *testing.T) {
		t.Run("mysql_create_persists_all_split_tables", func(t *testing.T) { testCreatePersistsAllSplitTables(t, db) })
		t.Run("deadlock_retry_fires_postcommit_once", func(t *testing.T) { testDeadlockRetryFiresPostcommitOnce(t, db) })
		t.Run("resave_full_replaces_split_tables", func(t *testing.T) { testResaveFullReplacesSplitTables(t, db) })
		t.Run("split_table_failure_rolls_back_whole_transaction", func(t *testing.T) { testSplitTableFailureRollsBackWholeTransaction(t, db) })
	})
}

// testCreatePersistsAllSplitTables is the 建片 acceptance: a full create with
// every split table persists all child rows on real InnoDB, and the
// `pic_screenshot` JSON column is written as NULL (not an empty string — the
// wave9 R03 P1 regression an SQLite schema could not catch).
func testCreatePersistsAllSplitTables(t *testing.T, db *gorm.DB) {
	createSchema(t, db)
	seedType(t, db, 1, 1, 0)
	rec := &postCommitRecorder{}
	svc := entity.New(db, rec.sink())

	detail, err := svc.Create(context.Background(), fullInput())
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	if detail.ID == 0 {
		t.Fatal("Create returned id 0, want a real assigned id")
	}

	if n := countRows(t, db, "vod"); n != 1 {
		t.Fatalf("vod rows = %d, want 1", n)
	}
	// The R03 P1 fix: pic_screenshot must be NULL on the JSON column, never ''.
	var nullShot int64
	if err := db.Raw("SELECT COUNT(*) FROM `vod` WHERE id = ? AND pic_screenshot IS NULL", detail.ID).Scan(&nullShot).Error; err != nil {
		t.Fatalf("read pic_screenshot: %v", err)
	}
	if nullShot != 1 {
		t.Fatalf("pic_screenshot IS NULL rows = %d, want 1", nullShot)
	}

	want := map[string]int64{
		"vod_play_source": 1,
		"vod_play_url":    2,
		"vod_down_source": 1,
		"vod_down_url":    1,
		"vod_plot":        2,
		"vod_person":      2,
		"vod_i18n":        1,
	}
	for table, n := range want {
		if got := countRows(t, db, table); got != n {
			t.Fatalf("%s rows = %d, want %d", table, got, n)
		}
	}
	if rec.bump != 1 || rec.index != 1 || rec.hook != 1 {
		t.Fatalf("post-commit side effects = %+v, want 1/1/1", rec)
	}
}

// testDeadlockRetryFiresPostcommitOnce is the 重放 acceptance: a synthetic
// MySQL deadlock (error 1213) on the first persist attempt is retried by the
// service's DeadlockRetry, and the post-commit side effects fire exactly once —
// never once per retry attempt.
func testDeadlockRetryFiresPostcommitOnce(t *testing.T, db *gorm.DB) {
	createSchema(t, db)
	seedType(t, db, 1, 1, 0)

	// Fire-once deadlock trigger: increments the MyISAM counter (which survives
	// the InnoDB rollback) and signals 1213 only on the first insert.
	if err := db.Exec(`CREATE TRIGGER fi_deadlock_vod BEFORE INSERT ON vod FOR EACH ROW
BEGIN
	UPDATE fi_deadlock_counter SET n = n + 1 WHERE id = 1;
	IF (SELECT n FROM fi_deadlock_counter WHERE id = 1) = 1 THEN
		SIGNAL SQLSTATE '40001' SET MYSQL_ERRNO = 1213, MESSAGE_TEXT = 'injected deadlock';
	END IF;
END`).Error; err != nil {
		t.Fatalf("create deadlock trigger: %v", err)
	}
	if err := db.Exec("INSERT INTO fi_deadlock_counter (id, n) VALUES (1, 0)").Error; err != nil {
		t.Fatalf("seed deadlock counter: %v", err)
	}

	rec := &postCommitRecorder{}
	svc := entity.New(db, rec.sink())

	detail, err := svc.Create(context.Background(), fullInput())
	if err != nil {
		t.Fatalf("Create after deadlock retry = %v, want nil", err)
	}
	if detail.ID == 0 {
		t.Fatal("Create returned id 0, want a real assigned id")
	}

	// The trigger must have fired twice (once signalling, once passing).
	var n int
	if err := db.Raw("SELECT n FROM fi_deadlock_counter WHERE id = 1").Scan(&n).Error; err != nil {
		t.Fatalf("read deadlock counter: %v", err)
	}
	if n != 2 {
		t.Fatalf("deadlock counter = %d, want 2 (one signal + one pass)", n)
	}
	// Post-commit must fire exactly once despite the retried persist.
	if rec.bump != 1 || rec.index != 1 || rec.hook != 1 {
		t.Fatalf("post-commit side effects = %+v, want 1/1/1 (not once per retry)", rec)
	}
}

// testResaveFullReplacesSplitTables is the replay-as-re-save acceptance: saving
// an existing vod with a different play_sources list full-replaces the old
// source/url rows (delete-then-insert) rather than appending, and the post-commit
// side effects fire once per committed save.
func testResaveFullReplacesSplitTables(t *testing.T, db *gorm.DB) {
	createSchema(t, db)
	seedType(t, db, 1, 1, 0)
	rec := &postCommitRecorder{}
	svc := entity.New(db, rec.sink())

	detail, err := svc.Create(context.Background(), fullInput())
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	if n := countRows(t, db, "vod_play_source"); n != 1 {
		t.Fatalf("play sources after create = %d, want 1", n)
	}
	if n := countRows(t, db, "vod_play_url"); n != 2 {
		t.Fatalf("play urls after create = %d, want 2", n)
	}

	updateIn := entity.VodInput{
		PlaySources: json.RawMessage(`[
			{"sid":9,"flag":"mp4","urls":[
				{"nid":1,"name":"第1集","url":"https://synthetic.example/9.mp4"}]}
		]`),
	}
	if _, err := svc.Update(context.Background(), detail.ID, updateIn); err != nil {
		t.Fatalf("Update = %v, want nil", err)
	}

	if n := countRows(t, db, "vod_play_source"); n != 1 {
		t.Fatalf("play sources after update = %d, want 1 (replaced, not appended)", n)
	}
	if n := countRows(t, db, "vod_play_url"); n != 1 {
		t.Fatalf("play urls after update = %d, want 1", n)
	}
	// Re-read the single surviving source row and assert it is the new one.
	type srcRow struct {
		SID  int    `gorm:"column:sid"`
		Flag string `gorm:"column:flag"`
	}
	var row srcRow
	if err := db.Raw("SELECT sid, flag FROM vod_play_source WHERE vod_id = ?", detail.ID).Scan(&row).Error; err != nil {
		t.Fatalf("read play source row: %v", err)
	}
	if row.SID != 9 || row.Flag != "mp4" {
		t.Fatalf("play source after update = (sid=%d, flag=%q), want (9, mp4)", row.SID, row.Flag)
	}

	if rec.bump != 2 || rec.index != 2 || rec.hook != 2 {
		t.Fatalf("post-commit side effects = %+v, want 2/2/2 (once per committed save)", rec)
	}
}

// testSplitTableFailureRollsBackWholeTransaction is the 拆表失败回滚 acceptance:
// a failure injected on a split-table insert (vod_plot, written after the play
// and down source rows) rolls back the entire transaction — the main table and
// every child row already written — and fires no post-commit side effect.
func testSplitTableFailureRollsBackWholeTransaction(t *testing.T, db *gorm.DB) {
	createSchema(t, db)
	seedType(t, db, 1, 1, 0)

	// A non-deadlock failure (SQLSTATE 45000, errno 1644) is not retried by
	// DeadlockRetry and must propagate after the transaction rolls back.
	if err := db.Exec(`CREATE TRIGGER fi_fail_plot BEFORE INSERT ON vod_plot FOR EACH ROW
	SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'injected split-table failure'`).Error; err != nil {
		t.Fatalf("create plot-failure trigger: %v", err)
	}

	rec := &postCommitRecorder{}
	svc := entity.New(db, rec.sink())

	if _, err := svc.Create(context.Background(), fullInput()); err == nil {
		t.Fatal("Create succeeded despite injected split-table failure, want error")
	}

	// Every table written before and at the failure point must be empty.
	for _, table := range []string{
		"vod", "vod_play_source", "vod_play_url",
		"vod_down_source", "vod_down_url", "vod_plot",
	} {
		if n := countRows(t, db, table); n != 0 {
			t.Fatalf("%s rows = %d after rollback, want 0", table, n)
		}
	}
	if rec.bump != 0 || rec.index != 0 || rec.hook != 0 {
		t.Fatalf("post-commit side effects fired on a rolled-back save: %+v", rec)
	}
}
