package content_quality_score

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip("MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	return db
}

func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{"DROP TABLE IF EXISTS content_quality_score", "DROP TABLE IF EXISTS schema_migrations"} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

func tableExists(db *gorm.DB) bool {
	var n int64
	_ = db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", "content_quality_score").Scan(&n).Error
	return n > 0
}

func TestEmptyDBReplayAndRollback(t *testing.T) {
	db := openMySQL(t)
	resetEmpty(t, db)
	svc := versionledger.New(versionledger.NewGormStore(db))
	ms := Migrations()

	if _, err := svc.Up(context.Background(), ms); err != nil {
		t.Fatalf("Up: %v", err)
	}
	if !tableExists(db) {
		t.Fatalf("table content_quality_score not created")
	}
	if _, err := svc.Up(context.Background(), ms); err != nil {
		t.Fatalf("second Up (idempotent) err: %v", err)
	}
	if _, err := svc.RollbackLast(context.Background(), ms); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if tableExists(db) {
		t.Fatalf("table content_quality_score still exists after rollback")
	}
	if _, err := svc.Up(context.Background(), ms); err != nil {
		t.Fatalf("re-Up after rollback: %v", err)
	}
	if !tableExists(db) {
		t.Fatalf("table content_quality_score not recreated after re-Up")
	}
}
