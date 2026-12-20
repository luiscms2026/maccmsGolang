package ai_suggestion

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	suggestion "github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// openMySQL connects to the isolated synthetic MySQL 8.4 instance. It is gated
// on AI_SUGGESTION_TEST_MYSQL_DSN exactly like the established OPENAPP_TEST_MYSQL_DSN
// pattern: unset → skip (the unit run has no external service); set but
// unreachable → fail (never silently pass). The DSN must point at an empty,
// disposable database; the test drops ai_suggestion and schema_migrations first
// so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("AI_SUGGESTION_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("AI_SUGGESTION_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放与索引断言")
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
	return db
}

// resetEmpty drops any prior ai_suggestion / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ai_suggestion`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayShapeAndConsumerBind is the D14 ai_suggestion schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates the ai_suggestion table (final v11
// shape with the merged confidence column), a second Up applies nothing and
// does not drift the schema fingerprint, the four non-unique indexes exist and
// none is unique, the merged confidence column is present, the real D14
// suggestion GORM store binds against the migrated table (insert + read-back
// round-trip), and RollbackLast drops the table again.
func TestEmptyDBReplayShapeAndConsumerBind(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single ai_suggestion migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("ai_suggestion") {
		t.Fatal("ai_suggestion table missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: the second Up applies nothing and the schema does not drift.
	n2, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}

	// Index verification: idx_content / idx_status / idx_created_at / idx_ai_task
	// exist in the live MySQL metadata and none of them is UNIQUE (v11 契约：无
	// DB 唯一约束，(mid,rid,type) 的 pending 查重是应用层行为).
	idxs, err := db.Migrator().GetIndexes("ai_suggestion")
	if err != nil {
		t.Fatalf("GetIndexes(ai_suggestion): %v", err)
	}
	wantIdx := map[string]bool{
		"idx_content":    false,
		"idx_status":     false,
		"idx_created_at": false,
		"idx_ai_task":    false,
	}
	for _, ix := range idxs {
		name := ix.Name()
		if _, ok := wantIdx[name]; ok {
			unique, _ := ix.Unique()
			if unique {
				t.Fatalf("index %s must not be unique (v11 契约：应用层查重)", name)
			}
			wantIdx[name] = true
		}
	}
	for name, found := range wantIdx {
		if !found {
			t.Errorf("index %s not found among %v", name, idxs)
		}
	}

	// Column verification: the merged confidence column is present (DECIMAL).
	cols, err := db.Migrator().ColumnTypes("ai_suggestion")
	if err != nil {
		t.Fatalf("ColumnTypes(ai_suggestion): %v", err)
	}
	names := make(map[string]string, len(cols))
	for _, c := range cols {
		names[c.Name()] = c.DatabaseTypeName()
	}
	if _, ok := names["confidence"]; !ok {
		t.Errorf("confidence column missing after Up; columns: %v", names)
	}
	if _, ok := names["generation_error"]; !ok {
		t.Errorf("generation_error column missing after Up; columns: %v", names)
	}

	// Consumer bind: the real D14 suggestion GORM store writes into and reads
	// back from the migrated table (InsertPending touches only ai_suggestion, no
	// content tables).
	store := suggestion.NewGormStore(db, nil)
	row, err := store.InsertPending(ctx, suggestion.PendingInput{
		Mid:           1,
		RID:           42,
		Type:          "summary",
		AITaskID:      7,
		PromptVersion: "pv-1",
		Model:         "synthetic-model",
		OriginalValue: "old blurb",
		CreatedAt:     "2026-12-20 00:00:00",
		UpdatedAt:     "2026-12-20 00:00:00",
	})
	if err != nil {
		t.Fatalf("InsertPending via suggestion store: %v", err)
	}
	if row.ID == 0 {
		t.Fatal("InsertPending returned zero id")
	}
	got, err := store.Find(ctx, row.ID)
	if err != nil {
		t.Fatalf("Find via suggestion store: %v", err)
	}
	if got == nil {
		t.Fatalf("Find(%d) = nil, want the inserted row", row.ID)
	}
	if got.Mid != 1 || got.RID != 42 || got.Type != "summary" || got.Status != suggestion.StatusPending || got.AITaskID != 7 || got.OriginalValue != "old blurb" {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if got.SuggestedValue != nil || got.GenerationError != nil || got.Confidence != nil {
		t.Fatalf("pending row should have NULL suggested_value/generation_error/confidence: %+v", got)
	}

	// Reversibility: RollbackLast removes the table and its version record.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("ai_suggestion") {
		t.Fatal("ai_suggestion table still present after RollbackLast")
	}
}
