package ipblocksync

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/ipblock"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---------------------------------------------------------------------------
// in-memory valkey double
// ---------------------------------------------------------------------------

type fakeValkey struct {
	mu       sync.Mutex
	entries  map[string]string        // key -> JSON entry value
	ttl      map[string]time.Duration // key -> ttl (0 = no expiry)
	active   map[string]struct{}      // active-set members (id strings)
	keyTypes map[string]string        // overrides the reported TYPE of a key
	fail     map[string]error         // method -> injected error
}

func newFakeValkey() *fakeValkey {
	return &fakeValkey{
		entries:  make(map[string]string),
		ttl:      make(map[string]time.Duration),
		active:   make(map[string]struct{}),
		keyTypes: make(map[string]string),
		fail:     make(map[string]error),
	}
}

func (f *fakeValkey) err(method string) error {
	if f.fail == nil {
		return nil
	}
	return f.fail[method]
}

func (f *fakeValkey) Type(_ context.Context, key string) *redis.StatusCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("type"); err != nil {
		return redis.NewStatusResult("", err)
	}
	if t, ok := f.keyTypes[key]; ok {
		return redis.NewStatusResult(t, nil)
	}
	if key == ipblock.ActiveSetKey {
		if len(f.active) == 0 {
			return redis.NewStatusResult("none", nil)
		}
		return redis.NewStatusResult("set", nil)
	}
	if _, ok := f.entries[key]; ok {
		return redis.NewStatusResult("string", nil)
	}
	return redis.NewStatusResult("none", nil)
}

func (f *fakeValkey) Set(_ context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("set"); err != nil {
		return redis.NewStatusResult("", err)
	}
	f.entries[key] = stringVal(value)
	f.ttl[key] = expiration
	return redis.NewStatusResult("OK", nil)
}

func (f *fakeValkey) SAdd(_ context.Context, key string, members ...interface{}) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("sadd"); err != nil {
		return redis.NewIntResult(0, err)
	}
	var added int64
	for _, m := range members {
		id := stringVal(m)
		if _, ok := f.active[id]; !ok {
			f.active[id] = struct{}{}
			added++
		}
	}
	return redis.NewIntResult(added, nil)
}

func (f *fakeValkey) SRem(_ context.Context, key string, members ...interface{}) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("srem"); err != nil {
		return redis.NewIntResult(0, err)
	}
	var removed int64
	for _, m := range members {
		id := stringVal(m)
		if _, ok := f.active[id]; ok {
			delete(f.active, id)
			removed++
		}
	}
	return redis.NewIntResult(removed, nil)
}

func (f *fakeValkey) SMembers(_ context.Context, key string) *redis.StringSliceCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("smembers"); err != nil {
		return redis.NewStringSliceResult(nil, err)
	}
	if key != ipblock.ActiveSetKey {
		return redis.NewStringSliceResult(nil, nil)
	}
	out := make([]string, 0, len(f.active))
	for id := range f.active {
		out = append(out, id)
	}
	sort.Strings(out)
	return redis.NewStringSliceResult(out, nil)
}

func (f *fakeValkey) Del(_ context.Context, keys ...string) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("del"); err != nil {
		return redis.NewIntResult(0, err)
	}
	var n int64
	for _, k := range keys {
		if k == ipblock.ActiveSetKey {
			n += int64(len(f.active))
			f.active = make(map[string]struct{})
			continue
		}
		if _, ok := f.entries[k]; ok {
			delete(f.entries, k)
			delete(f.ttl, k)
			n++
		}
	}
	return redis.NewIntResult(n, nil)
}

// wipe simulates a Valkey restart: drop the entry keys and the index set.
func (f *fakeValkey) wipe(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		delete(f.entries, entryKey(id))
		delete(f.ttl, entryKey(id))
		delete(f.active, strconv.FormatInt(id, 10))
	}
}

func (f *fakeValkey) entry(id int64) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.entries[entryKey(id)]
	return v, ok
}

func (f *fakeValkey) entryTTL(id int64) (time.Duration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.ttl[entryKey(id)]
	return v, ok
}

func (f *fakeValkey) members() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.active))
	for id := range f.active {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func stringVal(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func fixedClock() func() time.Time {
	t, err := time.ParseInLocation(ipblock.DateTimeLayout, "2026-09-21 10:00:00", time.UTC)
	if err != nil {
		panic(err)
	}
	return func() time.Time { return t }
}

func newTestService(src Source, v *fakeValkey) *Service {
	return New(src, v, WithClock(fixedClock()))
}

func ctxbg() context.Context { return context.Background() }

// activeRow is a shorthand for an active (non-revoked, unexpired) block row.
func activeRow(id int64, cidr, source, expires string) ipblock.BlockRow {
	return ipblock.BlockRow{
		ID:        id,
		IPOrCIDR:  cidr,
		Reason:    "合成",
		Source:    source,
		CreatedBy: "i40sync",
		ExpiresAt: expires,
		CreatedAt: "2026-09-21 09:00:00",
	}
}

// ---------------------------------------------------------------------------
// tests
// ---------------------------------------------------------------------------

func TestSyncRebuildAfterWipe(t *testing.T) {
	src := NewMemorySource()
	src.Add(activeRow(1, "198.51.100.201", ipblock.SourceManual, ipblock.PermanentExpiresAt)) // permanent
	src.Add(activeRow(2, "198.51.100.202", ipblock.SourceAuto, "2026-09-21 11:00:00"))        // limited (3600s)
	revokedAt := "2026-09-21 09:30:00"
	src.Add(ipblock.BlockRow{ID: 3, IPOrCIDR: "198.51.100.203", Reason: "合成", Source: ipblock.SourceManual, CreatedBy: "i40sync", ExpiresAt: ipblock.PermanentExpiresAt, CreatedAt: "2026-09-21 09:00:00", RevokedAt: &revokedAt})
	src.Add(activeRow(4, "198.51.100.204", ipblock.SourceAuto, "2026-09-21 09:00:00")) // expired

	v := newFakeValkey()
	v.wipe(1, 2, 3, 4)

	res, err := newTestService(src, v).Sync(ctxbg())
	if err != nil {
		t.Fatalf("Sync err = %v, want nil", err)
	}
	if res.Activated != 2 || res.Removed != 0 {
		t.Fatalf("Sync result = %+v, want activated=2 removed=0", res)
	}

	// permanent entry present with no TTL.
	if _, ok := v.entry(1); !ok {
		t.Fatal("permanent entry missing after sync")
	}
	if ttl, ok := v.entryTTL(1); !ok || ttl != 0 {
		t.Fatalf("permanent entry TTL = %v (ok=%v), want 0 (no expiry)", ttl, ok)
	}

	// limited entry present with TTL in (0, 3600].
	if _, ok := v.entry(2); !ok {
		t.Fatal("limited entry missing after sync")
	}
	if ttl, ok := v.entryTTL(2); !ok || ttl <= 0 || ttl > 3600*time.Second {
		t.Fatalf("limited entry TTL = %v (ok=%v), want (0, 3600s]", ttl, ok)
	}

	// revoked / expired entries absent.
	if _, ok := v.entry(3); ok {
		t.Fatal("revoked entry still present after sync")
	}
	if _, ok := v.entry(4); ok {
		t.Fatal("expired entry still present after sync")
	}

	members := v.members()
	if len(members) != 2 || members[0] != "1" || members[1] != "2" {
		t.Fatalf("active set = %v, want [1 2]", members)
	}
}

func TestSyncRemovesStale(t *testing.T) {
	revokedAt := "2026-09-21 09:30:00"
	src := NewMemorySource()
	src.Add(ipblock.BlockRow{ID: 5, IPOrCIDR: "198.51.100.205", Reason: "x", Source: ipblock.SourceManual, CreatedBy: "i40sync", ExpiresAt: ipblock.PermanentExpiresAt, CreatedAt: "2026-09-21 09:00:00", RevokedAt: &revokedAt})

	v := newFakeValkey()
	// Simulate "revoke() 时 Valkey 摘除失败": the DB is revoked but the key and
	// index member remain, plus a bogus id never present in the DB.
	v.Set(ctxbg(), entryKey(5), `{"ip_or_cidr":"198.51.100.205","reason":"x","source":"manual"}`, 0)
	v.SAdd(ctxbg(), ipblock.ActiveSetKey, "5", "987654321")

	res, err := newTestService(src, v).Sync(ctxbg())
	if err != nil {
		t.Fatalf("Sync err = %v, want nil", err)
	}
	if res.Removed != 2 {
		t.Fatalf("Sync result = %+v, want removed=2", res)
	}
	if _, ok := v.entry(5); ok {
		t.Fatal("stale entry 5 still present after sync")
	}
	members := v.members()
	if len(members) != 0 {
		t.Fatalf("active set = %v, want empty", members)
	}
}

func TestSyncRepairsPollutedIndexType(t *testing.T) {
	src := NewMemorySource()
	src.Add(activeRow(9, "198.51.100.209", ipblock.SourceManual, ipblock.PermanentExpiresAt))

	v := newFakeValkey()
	v.keyTypes[ipblock.ActiveSetKey] = "string" // polluted: active_ids is not a set

	res, err := newTestService(src, v).Sync(ctxbg())
	if err != nil {
		t.Fatalf("Sync err = %v, want nil", err)
	}
	if res.Activated != 1 {
		t.Fatalf("Sync result = %+v, want activated=1", res)
	}
	// After repair the key is a set again (members present) and the entry is live.
	members := v.members()
	if len(members) != 1 || members[0] != "9" {
		t.Fatalf("active set = %v, want [9]", members)
	}
	if _, ok := v.entry(9); !ok {
		t.Fatal("permanent entry 9 missing after sync")
	}
}

func TestSyncIdempotent(t *testing.T) {
	src := NewMemorySource()
	src.Add(activeRow(6, "198.51.100.206", ipblock.SourceManual, ipblock.PermanentExpiresAt))
	src.Add(activeRow(7, "198.51.100.207", ipblock.SourceAuto, "2026-09-21 11:00:00"))

	v := newFakeValkey()
	svc := newTestService(src, v)

	if _, err := svc.Sync(ctxbg()); err != nil {
		t.Fatalf("first Sync err = %v", err)
	}
	firstMembers := v.members()
	firstTTL6, _ := v.entryTTL(6)
	firstTTL7, _ := v.entryTTL(7)

	if _, err := svc.Sync(ctxbg()); err != nil {
		t.Fatalf("second Sync err = %v", err)
	}
	if got := v.members(); !equalStrings(got, firstMembers) {
		t.Fatalf("members changed across idempotent runs: %v -> %v", firstMembers, got)
	}
	if ttl, _ := v.entryTTL(6); ttl != firstTTL6 {
		t.Fatalf("entry 6 TTL changed across runs: %v -> %v", firstTTL6, ttl)
	}
	if ttl, _ := v.entryTTL(7); ttl != firstTTL7 {
		t.Fatalf("entry 7 TTL changed across runs: %v -> %v", firstTTL7, ttl)
	}
}

func TestSyncValkeyUnavailableFailClosed(t *testing.T) {
	src := NewMemorySource()
	src.Add(activeRow(8, "198.51.100.208", ipblock.SourceManual, ipblock.PermanentExpiresAt))

	v := newFakeValkey()
	v.fail["type"] = errors.New("valkey down")

	res, err := newTestService(src, v).Sync(ctxbg())
	if err == nil {
		t.Fatalf("Sync err = nil, want non-nil (fail-closed); result = %+v", res)
	}
	if !strings.Contains(err.Error(), "valkey down") {
		t.Fatalf("Sync err = %v, want the underlying valkey failure surfaced", err)
	}

	// Write failure also surfaces (not swallowed).
	v2 := newFakeValkey()
	v2.fail["set"] = errors.New("write failed")
	if _, err := newTestService(src, v2).Sync(ctxbg()); err == nil {
		t.Fatal("Sync with set failure = nil, want non-nil")
	}

	// Nil dependencies fail closed.
	if _, err := New(nil, v, WithClock(fixedClock())).Sync(ctxbg()); err == nil {
		t.Fatal("Sync with nil source = nil, want non-nil")
	}
	if _, err := New(src, nil, WithClock(fixedClock())).Sync(ctxbg()); err == nil {
		t.Fatal("Sync with nil valkey = nil, want non-nil")
	}
}

func TestRunSummary(t *testing.T) {
	src := NewMemorySource()
	src.Add(activeRow(10, "198.51.100.210", ipblock.SourceManual, ipblock.PermanentExpiresAt))

	v := newFakeValkey()
	svc := newTestService(src, v)

	out, err := svc.Run(ctxbg())
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if !strings.Contains(out, "已同步：生效") || !strings.Contains(out, "摘除") {
		t.Fatalf("Run output = %q, want the v11 summary line", out)
	}

	// Failure path: no output, non-nil error.
	vFail := newFakeValkey()
	vFail.fail["smembers"] = errors.New("valkey down")
	if out, err := newTestService(src, vFail).Run(ctxbg()); err == nil || out != "" {
		t.Fatalf("Run failure = (out=%q, err=%v), want (\"\", non-nil)", out, err)
	}
}

func TestGormSourceActiveRows(t *testing.T) {
	db := openSyncTestDB(t)
	s := NewGormSource(db)
	ctx := ctxbg()
	now := "2026-09-21 10:00:00"

	seed := []ipblock.BlockRow{
		activeRow(1, "203.0.113.1", ipblock.SourceManual, ipblock.PermanentExpiresAt),
		activeRow(2, "203.0.113.2", ipblock.SourceAuto, "2026-09-21 11:00:00"),
		activeRow(3, "203.0.113.3", ipblock.SourceAuto, "2026-09-21 09:00:00"), // expired
	}
	revokedAt := "2026-09-21 09:30:00"
	seed = append(seed, ipblock.BlockRow{ID: 4, IPOrCIDR: "203.0.113.4", Reason: "r", Source: ipblock.SourceManual, CreatedBy: "t", ExpiresAt: ipblock.PermanentExpiresAt, CreatedAt: "2026-09-21 09:00:00", RevokedAt: &revokedAt})

	for _, r := range seed {
		row := r
		if err := db.WithContext(ctx).Table("ip_block").Create(&row).Error; err != nil {
			t.Fatalf("seed row %d: %v", row.ID, err)
		}
	}

	rows, err := s.ActiveRows(ctx, now)
	if err != nil {
		t.Fatalf("ActiveRows: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != 1 || rows[1].ID != 2 {
		t.Fatalf("ActiveRows = %+v, want ids [1 2]", rows)
	}
}

func openSyncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ipblocksync.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, ddl := range []string{
		`CREATE TABLE ip_block (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ip_or_cidr TEXT NOT NULL,
			reason TEXT NOT NULL,
			source TEXT NOT NULL,
			created_by TEXT NOT NULL DEFAULT 'system',
			expires_at TEXT NOT NULL,
			revoked_at TEXT,
			revoked_by TEXT,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX idx_expires_at ON ip_block (expires_at)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
