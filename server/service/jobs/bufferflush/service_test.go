package bufferflush

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---- fake valkey ----

type fakeValkey struct {
	mu      sync.Mutex
	strings map[string]string
	hashes  map[string]map[string]string
	expires map[string]time.Time
	now     func() time.Time
}

func newFakeValkey() *fakeValkey {
	return &fakeValkey{
		strings: map[string]string{},
		hashes:  map[string]map[string]string{},
		expires: map[string]time.Time{},
		now:     time.Now,
	}
}

// seedCounter puts a member→value into a live counter hash.
func (f *fakeValkey) seedCounter(name, field, member, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := buffer.CounterKey(name, field)
	if f.hashes[key] == nil {
		f.hashes[key] = map[string]string{}
	}
	f.hashes[key][member] = value
}

// seedFlushing puts a member→value into a flushing hash (simulating a crashed
// flush's RENAME target).
func (f *fakeValkey) seedFlushing(name, field, batchID, member, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := buffer.CounterFlushingKey(name, field, batchID)
	if f.hashes[key] == nil {
		f.hashes[key] = map[string]string{}
	}
	f.hashes[key][member] = value
}

func (f *fakeValkey) setNX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if exp, ok := f.expires[key]; ok && f.now().After(exp) {
		delete(f.strings, key)
		delete(f.expires, key)
	} else if _, ok := f.strings[key]; ok {
		return false, nil
	}
	f.strings[key] = value
	f.expires[key] = f.now().Add(ttl)
	return true, nil
}

func (f *fakeValkey) evalInt(_ context.Context, script string, keys []string, args ...any) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := keys[0]
	token, _ := args[0].(string)
	switch script {
	case renewLockScript:
		if f.strings[key] == token {
			f.expires[key] = f.now().Add(lockTTL)
			return 1, nil
		}
		return 0, nil
	case releaseLockScript:
		if f.strings[key] == token {
			delete(f.strings, key)
			delete(f.expires, key)
			return 1, nil
		}
		return 0, nil
	default:
		return 0, fmt.Errorf("fake: unexpected eval script")
	}
}

func (f *fakeValkey) getSet(_ context.Context, key, value string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old := f.strings[key]
	f.strings[key] = value
	return old, nil
}

func (f *fakeValkey) exists(_ context.Context, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.hashes[key]; ok {
		return true, nil
	}
	_, ok := f.strings[key]
	return ok, nil
}

func (f *fakeValkey) rename(_ context.Context, key, newKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h, ok := f.hashes[key]; ok {
		f.hashes[newKey] = h
		delete(f.hashes, key)
	}
	return nil
}

func (f *fakeValkey) hScanAll(_ context.Context, key string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string, len(f.hashes[key]))
	for k, v := range f.hashes[key] {
		out[k] = v
	}
	return out, nil
}

func (f *fakeValkey) hDel(_ context.Context, key string, fields ...string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.hashes[key]
	var n int64
	for _, field := range fields {
		if _, ok := h[field]; ok {
			delete(h, field)
			n++
		}
	}
	if len(h) == 0 {
		delete(f.hashes, key)
	}
	return n, nil
}

func (f *fakeValkey) scanMatch(_ context.Context, pattern string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := strings.TrimSuffix(pattern, "*")
	var out []string
	for k := range f.hashes {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (f *fakeValkey) set(_ context.Context, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.strings[key] = value
	return nil
}

func (f *fakeValkey) del(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.hashes, key)
	delete(f.strings, key)
	return nil
}

func (f *fakeValkey) counterMembers(name, field string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hashes[buffer.CounterKey(name, field)]
}

// flushingMembers returns the union of members across every flushing hash of
// (name, field) — the data a failed flush left behind.
func (f *fakeValkey) flushingMembers(name, field string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	prefix := buffer.CounterFlushingPattern(name, field)
	prefix = strings.TrimSuffix(prefix, "*")
	for k, h := range f.hashes {
		if strings.HasPrefix(k, prefix) {
			for m, v := range h {
				out[m] = v
			}
		}
	}
	return out
}

// ---- fake flusher ----

type fakeFlusher struct {
	name           string
	mu             sync.Mutex
	chunks         []map[string]map[string]uint32
	failsRemaining int
}

func (f *fakeFlusher) Name() string { return f.name }

func (f *fakeFlusher) UpsertChunk(_ context.Context, _ *gorm.DB, rows map[string]map[string]uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failsRemaining > 0 {
		f.failsRemaining--
		return errors.New("injected flush failure")
	}
	cp := make(map[string]map[string]uint32, len(rows))
	for m, fields := range rows {
		inner := make(map[string]uint32, len(fields))
		for k, v := range fields {
			inner[k] = v
		}
		cp[m] = inner
	}
	f.chunks = append(f.chunks, cp)
	return nil
}

func (f *fakeFlusher) totalRows() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.chunks {
		n += len(c)
	}
	return n
}

// ---- helpers ----

func openLogDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "bufferflush.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE buffer_flush_log (
		batch_id TEXT NOT NULL,
		chunk_no INTEGER NOT NULL,
		name TEXT NOT NULL,
		rows INTEGER NOT NULL DEFAULT 0,
		members TEXT,
		cleaned_at TEXT,
		created_at TEXT,
		PRIMARY KEY (batch_id, chunk_no)
	)`).Error; err != nil {
		t.Fatalf("create buffer_flush_log: %v", err)
	}
	return db
}

func testService(t *testing.T, flusher buffer.Flusher) (*Service, *fakeValkey, *gorm.DB) {
	t.Helper()
	db := openLogDB(t)
	r := buffer.NewRegistry([]buffer.Entry{{Name: "vod_hits", Fields: []string{"hits"}, Flusher: flusher}})
	vk := newFakeValkey()
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	vk.now = func() time.Time { return now }
	svc := newService(r, db, vk, "")
	svc.now = func() time.Time { return now }
	return svc, vk, db
}

func logCleanedCount(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM buffer_flush_log WHERE cleaned_at IS NOT NULL").Scan(&n).Error; err != nil {
		t.Fatalf("count cleaned: %v", err)
	}
	return n
}

func logUncleanedCount(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM buffer_flush_log WHERE cleaned_at IS NULL").Scan(&n).Error; err != nil {
		t.Fatalf("count uncleaned: %v", err)
	}
	return n
}

// ---- tests ----

// TestFlushHappyPath 锁定正向闭环：真实 RENAME 抽取 → 分块 → 业务 upsert +
// 台账同事务 → HDEL → cleaned，计数不丢。
func TestFlushHappyPath(t *testing.T) {
	f := &fakeFlusher{name: "vod_hits"}
	svc, vk, db := testService(t, f)

	vk.seedCounter("vod_hits", "hits", "1", "5")
	vk.seedCounter("vod_hits", "hits", "2", "3")

	res, err := svc.Flush(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if !res.Locked || res.Batches != 1 || res.Rows != 2 {
		t.Fatalf("result = %+v, want locked/1 batch/2 rows", res)
	}
	if f.totalRows() != 2 {
		t.Fatalf("flusher rows = %d, want 2", f.totalRows())
	}
	// counter hash drained (RENAME) and flushing hash deleted after full drain.
	if vk.counterMembers("vod_hits", "hits") != nil {
		t.Fatalf("counter hash not drained: %v", vk.counterMembers("vod_hits", "hits"))
	}
	if n := logCleanedCount(t, db); n != 1 {
		t.Fatalf("cleaned log rows = %d, want 1", n)
	}
}

// TestFlushChunking 锁定分块：chunkSize=2、5 个 member → 3 块、每块一条台账行。
func TestFlushChunking(t *testing.T) {
	f := &fakeFlusher{name: "vod_hits"}
	svc, vk, db := testService(t, f)
	svc.chunkSize = 2

	for i := 1; i <= 5; i++ {
		vk.seedCounter("vod_hits", "hits", strconv.Itoa(i), "1")
	}

	res, err := svc.Flush(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if res.Batches != 3 || res.Rows != 5 {
		t.Fatalf("result = %+v, want 3 batches/5 rows", res)
	}
	if n := logCleanedCount(t, db); n != 3 {
		t.Fatalf("cleaned log rows = %d, want 3", n)
	}
}

// TestFlushFailureRollbackRetry 锁定故障回滚 + 重试：事务失败回滚后计数不丢
// （flushing 哈希保留），重试成功且只写一次。
func TestFlushFailureRollbackRetry(t *testing.T) {
	f := &fakeFlusher{name: "vod_hits", failsRemaining: 1}
	svc, vk, db := testService(t, f)

	vk.seedCounter("vod_hits", "hits", "1", "7")

	if _, err := svc.Flush(context.Background(), "vod_hits"); err == nil {
		t.Fatal("first Flush error = nil, want injected failure")
	}
	// 事务回滚：无任何台账行（业务写入 + 台账一起回滚）。
	if n := logCleanedCount(t, db) + logUncleanedCount(t, db); n != 0 {
		t.Fatalf("log rows after failed flush = %d, want 0 (rolled back)", n)
	}
	// 计数未丢：member 仍在 flushing 哈希里（RENAME 已发生）。
	left := vk.flushingMembers("vod_hits", "hits")
	if left["1"] != "7" {
		t.Fatalf("flushing members after failed flush = %v, want member 1=7 preserved", left)
	}

	// 重试成功，且只写一次。
	res, err := svc.Flush(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("retry Flush: %v", err)
	}
	if !res.Locked || res.Rows != 1 {
		t.Fatalf("retry result = %+v, want 1 row", res)
	}
	if f.totalRows() != 1 {
		t.Fatalf("flusher rows = %d, want 1 (exactly once)", f.totalRows())
	}
}

// TestFlushIdempotentSecondFlush 锁定去重：成功刷写后再跑一次是空刷（0 批次、
// 不重复计数）。
func TestFlushIdempotentSecondFlush(t *testing.T) {
	f := &fakeFlusher{name: "vod_hits"}
	svc, vk, _ := testService(t, f)

	vk.seedCounter("vod_hits", "hits", "1", "9")
	if _, err := svc.Flush(context.Background(), "vod_hits"); err != nil {
		t.Fatalf("first Flush: %v", err)
	}
	res, err := svc.Flush(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("second Flush: %v", err)
	}
	if !res.Locked || res.Batches != 0 || res.Rows != 0 {
		t.Fatalf("second flush = %+v, want locked/0 batches/0 rows (idempotent)", res)
	}
	if f.totalRows() != 1 {
		t.Fatalf("flusher rows = %d, want 1 (no double count)", f.totalRows())
	}
}

// TestFlushCrashRecovery 锁定崩溃恢复：cleanup_at IS NULL 的台账行按 members 精确
// 重放 HDEL 并标记 cleaned，且不把已提交 member 重复计入。
func TestFlushCrashRecovery(t *testing.T) {
	f := &fakeFlusher{name: "vod_hits"}
	svc, vk, db := testService(t, f)

	// 崩溃点 B：member "1" 已提交到业务表、台账行 cleaned_at IS NULL，但 HDEL
	// 未做；member "2" 是新增量（尚未刷写）。
	vk.seedFlushing("vod_hits", "hits", "crashed-batch", "1", "5")
	if err := db.Exec(`INSERT INTO buffer_flush_log (batch_id, chunk_no, name, rows, members, cleaned_at, created_at)
		VALUES ('crashed-batch', 0, 'vod_hits', 1, '["1"]', NULL, '2026-09-22 00:00:00')`).Error; err != nil {
		t.Fatalf("seed uncleaned log: %v", err)
	}
	vk.seedCounter("vod_hits", "hits", "2", "3")

	res, err := svc.Flush(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	// 只刷写新 member "2"，已提交的 "1" 只补 HDEL 不重复计数。
	if res.Rows != 1 {
		t.Fatalf("rows = %d, want 1 (member 1 not re-flushed)", res.Rows)
	}
	if f.totalRows() != 1 {
		t.Fatalf("flusher rows = %d, want 1", f.totalRows())
	}
	if n := logUncleanedCount(t, db); n != 0 {
		t.Fatalf("uncleaned rows after recovery = %d, want 0", n)
	}
}

// TestFlushUnknownName 锁定未登记缓冲名 fail-closed（不动态拼接、不伪刷写）。
func TestFlushUnknownName(t *testing.T) {
	svc, _, _ := testService(t, &fakeFlusher{name: "vod_hits"})
	if _, err := svc.Flush(context.Background(), "art_hits"); !errors.Is(err, buffer.ErrUnknownName) {
		t.Fatalf("Flush(art_hits) = %v, want ErrUnknownName", err)
	}
}

// TestFlushAllSummaryReportsFailures 锁定 FlushAll 的 Summary 输出（check-command-2
// P1#4 修复）：单个 name 失败可见（「刷写异常」行）、成功空刷可区分（「0 个批次，
// 0 行」行），整体仍返回 nil（v11 buffer:flush-all exit 0 契约）。
func TestFlushAllSummaryReportsFailures(t *testing.T) {
	db := openLogDB(t)
	ok := &fakeFlusher{name: "vod_hits"}
	failing := &fakeFlusher{name: "art_hits", failsRemaining: 1}
	r := buffer.NewRegistry([]buffer.Entry{
		{Name: "vod_hits", Fields: []string{"hits"}, Flusher: ok},
		{Name: "art_hits", Fields: []string{"hits"}, Flusher: failing},
	})
	vk := newFakeValkey()
	vk.seedCounter("art_hits", "hits", "1", "5")
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	vk.now = func() time.Time { return now }
	svc := newService(r, db, vk, "")
	svc.now = func() time.Time { return now }

	res, err := svc.FlushAll(context.Background())
	if err != nil {
		t.Fatalf("FlushAll error = %v, want nil (per-name fault isolation)", err)
	}
	if res.Flushed != 1 {
		t.Fatalf("Flushed = %d, want 1 (only vod_hits)", res.Flushed)
	}
	summary := res.Summary()
	for _, want := range []string{
		"vod_hits：0 个批次，0 行",
		"art_hits：刷写异常，已跳过",
		"injected flush failure",
		"共处理 2 个缓冲名（1 个本次实际拿到锁）",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("Summary() = %q, want to contain %q", summary, want)
		}
	}
}

// TestFlushLockContention 锁定锁互斥：持锁期间第二刷写拿不到锁，直接跳过。
func TestFlushLockContention(t *testing.T) {
	f := &fakeFlusher{name: "vod_hits"}
	svc, vk, _ := testService(t, f)

	// 手动抢占锁。
	lockKey := buffer.LockKey("vod_hits")
	if _, err := vk.setNX(context.Background(), lockKey, "other-token", lockTTL); err != nil {
		t.Fatalf("pre-acquire lock: %v", err)
	}

	res, err := svc.Flush(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if res.Locked {
		t.Fatal("result.Locked = true, want false (lock held by another flusher)")
	}
	if f.totalRows() != 0 {
		t.Fatalf("flusher rows = %d, want 0 (did not flush under contention)", f.totalRows())
	}
}
