// Package bufferflush 的真实 MySQL + Valkey 集成回归（check-command-2 四项 P1
// 中「并发不丢计数」与「故障回滚/重试」的落库回归）。与 h04 的全链路装配不同，
// 本文件只验 bufferflush.Service 直连真实 MySQL 业务表 + 真实 Valkey 键的
// 行为，因此用独立的空库 DSN（BUFFER_TEST_MYSQL_DSN）与 VALKEY_ADDR 门控，保留
// 既有 H04 环境变量不变。
//
// 门控：BUFFER_TEST_MYSQL_DSN / VALKEY_ADDR 未设置 → skip（无外部服务的单测运行）；
// 设置但不可达 → fail（绝不静默通过）。BUFFER_TEST_MYSQL_DSN 指向一个独立空库，
// 测试先 DROP 相关表再重建，可重入、绝不碰真实业务数据。
package bufferflush

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// bufferMySQL opens the isolated synthetic MySQL 8.4 instance gated on
// BUFFER_TEST_MYSQL_DSN. The DSN points at an empty disposable database; the
// test drops vod/live/buffer_flush_log first so it is reentrant.
func bufferMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("BUFFER_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("BUFFER_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例")
	}
	if _, err := mysql.ParseDSN(dsn); err != nil {
		t.Fatalf("parse BUFFER_TEST_MYSQL_DSN: %v", err)
	}
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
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
	// 确保足够并发连接，让两个 flusher 真正在行锁上串行化而非在连接池上排队。
	sqlDB.SetMaxOpenConns(10)
	return db
}

// bufferValkey opens the isolated synthetic Valkey gated on VALKEY_ADDR, using
// a dedicated DB and FlushDB at the start so the run is self-isolated.
func bufferValkey(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR 未设置；需指向独立合成 Valkey 实例")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 14})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("valkey flushdb: %v", err)
	}
	return rdb
}

// bufferSchemaDDL is the minimal real-MySQL schema the hit flushers and the
// ledger touch. buffer_flush_log mirrors the versioned migration
// (Migrations().Up), vod/live carry the five counter columns the flusher
// reads/writes.
func bufferSchemaDDL() []string {
	ddl := []string{
		`CREATE TABLE vod (
			id INT UNSIGNED NOT NULL AUTO_INCREMENT,
			hits INT UNSIGNED NOT NULL DEFAULT 0,
			hits_day INT UNSIGNED NOT NULL DEFAULT 0,
			hits_week INT UNSIGNED NOT NULL DEFAULT 0,
			hits_month INT UNSIGNED NOT NULL DEFAULT 0,
			hits_at DATETIME NULL DEFAULT NULL,
			PRIMARY KEY (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE live (
			id INT UNSIGNED NOT NULL AUTO_INCREMENT,
			hits INT UNSIGNED NOT NULL DEFAULT 0,
			hits_day INT UNSIGNED NOT NULL DEFAULT 0,
			hits_week INT UNSIGNED NOT NULL DEFAULT 0,
			hits_month INT UNSIGNED NOT NULL DEFAULT 0,
			hits_at DATETIME NULL DEFAULT NULL,
			PRIMARY KEY (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, m := range Migrations() {
		ddl = append(ddl, m.Up...)
	}
	return ddl
}

// resetBufferSchema drops prior tables and recreates them, so the test starts
// from a genuinely empty database.
func resetBufferSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS vod`,
		`DROP TABLE IF EXISTS live`,
		`DROP TABLE IF EXISTS buffer_flush_log`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("drop: %v", err)
		}
	}
	for _, stmt := range bufferSchemaDDL() {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
}

func seedBufferVod(t *testing.T, db *gorm.DB, id, hits int) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO vod (id, hits, hits_day, hits_week, hits_month, hits_at) VALUES (?, ?, 0, 0, 0, NULL)`,
		id, hits,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// TestBufferFlushConcurrentNoLostCount 是 check-command-2 P1#1 的真实 MySQL 回归：
// vod_hits 与 vod_hits_total 各持不同 name 锁却写同一 vod 行。用外部事务持
// vod.id=1 的行锁确定性制造快照重叠——两个 flusher 的 SELECT ... FOR UPDATE 都
// 阻塞在锁上，释放后按行锁串行化、各自读到最新提交值，最终 100+7+5=112，绝不丢计数
// （旧实现读-改-写无行锁，两个 flusher 都读到 100，最终只保留 105 或 107）。
func TestBufferFlushConcurrentNoLostCount(t *testing.T) {
	db := bufferMySQL(t)
	rdb := bufferValkey(t)
	resetBufferSchema(t, db)
	ctx := context.Background()
	seedBufferVod(t, db, 1, 100)

	cb := buffer.NewCounterBuffer(DefaultRegistry(), rdb, "")
	if err := cb.Incr(ctx, "vod_hits", "1", "hits", 7); err != nil {
		t.Fatalf("incr vod_hits: %v", err)
	}
	if err := cb.Incr(ctx, "vod_hits_total", "1", "hits", 5); err != nil {
		t.Fatalf("incr vod_hits_total: %v", err)
	}
	svc := New(DefaultRegistry(), db, rdb, "")

	// 外部事务持 vod.id=1 的行锁，强制两个 flusher 进入「读已提交值之前」的窗口。
	lockTx := db.Begin()
	if err := lockTx.Exec(`SELECT hits FROM vod WHERE id = 1 FOR UPDATE`).Error; err != nil {
		t.Fatalf("hold row lock: %v", err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); _, errs[0] = svc.Flush(ctx, "vod_hits") }()
	go func() { defer wg.Done(); _, errs[1] = svc.Flush(ctx, "vod_hits_total") }()

	// 给两个 flusher 足够时间推进到阻塞的 SELECT ... FOR UPDATE。
	time.Sleep(500 * time.Millisecond)
	if err := lockTx.Commit().Error; err != nil {
		t.Fatalf("release row lock: %v", err)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Flush[%d] error = %v, want nil", i, err)
		}
	}

	var hits uint32
	if err := db.Raw(`SELECT hits FROM vod WHERE id = 1`).Scan(&hits).Error; err != nil {
		t.Fatalf("read hits: %v", err)
	}
	if hits != 112 {
		t.Fatalf("vod 1 hits = %d, want 112 (concurrent flush must not lose count)", hits)
	}
}

// TestBufferFlushFaultRollbackRetry 是 check-command-2 P1#4 的真实 MySQL 回归：
// 故障注入把业务表临时 rename 走，让真实事务内的业务写入失败 → 业务行与台账一起
// 回滚、计数不丢；恢复后重试成功且只写一次，二次刷写幂等（不再用 fake Flusher /
// fake Valkey 证明回滚+重试）。
func TestBufferFlushFaultRollbackRetry(t *testing.T) {
	db := bufferMySQL(t)
	rdb := bufferValkey(t)
	resetBufferSchema(t, db)
	ctx := context.Background()
	seedBufferVod(t, db, 1, 100)

	cb := buffer.NewCounterBuffer(DefaultRegistry(), rdb, "")
	if err := cb.Incr(ctx, "vod_hits", "1", "hits", 7); err != nil {
		t.Fatalf("incr vod_hits: %v", err)
	}
	svc := New(DefaultRegistry(), db, rdb, "")

	var before int64
	if err := db.Raw(`SELECT COUNT(*) FROM buffer_flush_log`).Scan(&before).Error; err != nil {
		t.Fatalf("count buffer_flush_log: %v", err)
	}

	// 故障注入：业务表临时 rename 走，让真实事务内的业务写入失败。
	if err := db.Exec(`RENAME TABLE vod TO vod_backup`).Error; err != nil {
		t.Fatalf("rename vod away: %v", err)
	}
	if _, err := svc.Flush(ctx, "vod_hits"); err == nil {
		t.Fatal("Flush with missing vod table = nil, want real transaction failure")
	}
	if err := db.Exec(`RENAME TABLE vod_backup TO vod`).Error; err != nil {
		t.Fatalf("restore vod: %v", err)
	}

	// 事务已回滚：业务行不变，且这次失败刷写没有留下任何台账行。
	var hits uint32
	if err := db.Raw(`SELECT hits FROM vod WHERE id = 1`).Scan(&hits).Error; err != nil {
		t.Fatalf("read hits after rollback: %v", err)
	}
	if hits != 100 {
		t.Fatalf("vod 1 hits after failed flush = %d, want 100 (rolled back)", hits)
	}
	var after int64
	if err := db.Raw(`SELECT COUNT(*) FROM buffer_flush_log`).Scan(&after).Error; err != nil {
		t.Fatalf("count buffer_flush_log: %v", err)
	}
	if after != before {
		t.Fatalf("buffer_flush_log rows = %d, want %d (failed transaction must roll back its ledger row)", after, before)
	}

	// 重试成功：计数不丢，且只写一次。
	res, err := svc.Flush(ctx, "vod_hits")
	if err != nil {
		t.Fatalf("retry Flush: %v", err)
	}
	if !res.Locked || res.Rows != 1 {
		t.Fatalf("retry result = %+v, want locked/1 row", res)
	}
	if err := db.Raw(`SELECT hits FROM vod WHERE id = 1`).Scan(&hits).Error; err != nil {
		t.Fatalf("read hits after retry: %v", err)
	}
	if hits != 107 {
		t.Fatalf("vod 1 hits after retry = %d, want 107 (exactly once)", hits)
	}

	// 二次刷写幂等：空刷不重复计数。
	res2, err := svc.Flush(ctx, "vod_hits")
	if err != nil {
		t.Fatalf("second Flush: %v", err)
	}
	if !res2.Locked || res2.Rows != 0 {
		t.Fatalf("second result = %+v, want locked/0 rows (idempotent)", res2)
	}
	if err := db.Raw(`SELECT hits FROM vod WHERE id = 1`).Scan(&hits).Error; err != nil {
		t.Fatalf("read hits after second flush: %v", err)
	}
	if hits != 107 {
		t.Fatalf("vod 1 hits after second flush = %d, want 107 (no double count)", hits)
	}
}
