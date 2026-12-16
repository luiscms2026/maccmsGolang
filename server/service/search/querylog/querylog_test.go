package querylog

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---- fakes ----

type memBuffer struct {
	mu     sync.Mutex
	counts map[string]uint32
	err    error
}

func newMemBuffer() *memBuffer { return &memBuffer{counts: map[string]uint32{}} }

func (b *memBuffer) Incr(_ context.Context, member string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	b.counts[member] += by
	return nil
}

func (b *memBuffer) member(m string) uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counts[m]
}

func (b *memBuffer) total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.counts)
}

type memSetNX struct {
	mu   sync.Mutex
	keys map[string]time.Time
	now  func() time.Time
	err  error
}

func newMemSetNX() *memSetNX {
	return &memSetNX{keys: map[string]time.Time{}, now: func() time.Time { return time.Now() }}
}

func (m *memSetNX) SetNX(_ context.Context, key, _ string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	if exp, ok := m.keys[key]; ok && m.now().Before(exp) {
		return false, nil
	}
	m.keys[key] = m.now().Add(ttl)
	return true, nil
}

func (m *memSetNX) has(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.keys[key]
	return ok
}

func (m *memSetNX) expiresAt(key string) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.keys[key]
	return t, ok
}

type fakeFlush struct {
	res     bufferflush.FlushResult
	err     error
	gotName string
}

func (f *fakeFlush) Flush(_ context.Context, name string) (bufferflush.FlushResult, error) {
	f.gotName = name
	return f.res, f.err
}

type fakeHotCache struct {
	called bool
	err    error
}

func (f *fakeHotCache) Invalidate(context.Context) error {
	f.called = true
	return f.err
}

func input(wd string, modules []string, lang string, userID int64, enabled bool, dedupe int) Input {
	return Input{Wd: wd, Modules: modules, Lang: lang, UserID: userID, Enabled: enabled, DedupeSec: dedupe}
}

// ---- recorder tests ----

func TestRecordDisabledAndEmptyLang(t *testing.T) {
	buf := newMemBuffer()
	rec := NewRecorder(buf, newMemSetNX())

	// query_log disabled: no Valkey write, no buffer write.
	if err := rec.Record(context.Background(), input("x", []string{"vod"}, "zh-Hans", 0, false, 120)); err != nil {
		t.Fatalf("Record(disabled) = %v, want nil", err)
	}
	// empty lang: no buffer write.
	if err := rec.Record(context.Background(), input("x", []string{"vod"}, "", 0, true, 120)); err != nil {
		t.Fatalf("Record(empty lang) = %v, want nil", err)
	}
	if buf.total() != 0 {
		t.Fatalf("buffer members = %d, want 0", buf.total())
	}
}

func TestRecordSingleModuleMid(t *testing.T) {
	buf := newMemBuffer()
	rec := NewRecorder(buf, newMemSetNX())

	if err := rec.Record(context.Background(), input("hello", []string{"manga"}, "zh-Hans", 7, true, 120)); err != nil {
		t.Fatalf("Record = %v", err)
	}
	want := "7|12|zh-Hans|hello" // manga → mid 12
	if got := buf.member(want); got != 1 {
		t.Fatalf("member %q count = %d, want 1 (members: %v)", want, got, buf.counts)
	}
}

func TestRecordModuleAllMidZero(t *testing.T) {
	buf := newMemBuffer()
	rec := NewRecorder(buf, newMemSetNX())

	if err := rec.Record(context.Background(), input("hello", []string{"vod", "art", "manga", "topic", "actor", "role", "website"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("Record = %v", err)
	}
	want := "0|0|zh-Hans|hello" // module=all → mid 0
	if got := buf.member(want); got != 1 {
		t.Fatalf("member %q count = %d, want 1 (members: %v)", want, got, buf.counts)
	}
}

func TestRecordUnknownSingleModuleSkipped(t *testing.T) {
	buf := newMemBuffer()
	rec := NewRecorder(buf, newMemSetNX())

	if err := rec.Record(context.Background(), input("hello", []string{"nope"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("Record = %v", err)
	}
	if buf.total() != 0 {
		t.Fatalf("buffer members = %d, want 0 (unknown module skipped)", buf.total())
	}
}

func TestRecordDedupeWindow(t *testing.T) {
	buf := newMemBuffer()
	dedupe := newMemSetNX()
	rec := NewRecorder(buf, dedupe)

	// Same (user_id=0, mid=1, wd="hello") twice within the window → one member
	// with count 1 (the second is skipped by the SET NX EX slot).
	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("first Record = %v", err)
	}
	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("second Record = %v", err)
	}
	if got := buf.member("0|1|zh-Hans|hello"); got != 1 {
		t.Fatalf("deduped member count = %d, want 1 (only one row within window)", got)
	}
	if !dedupe.has(DedupeKey(0, 1, "hello")) {
		t.Fatal("dedupe slot not present")
	}

	// A different wd is a different key → records independently.
	if err := rec.Record(context.Background(), input("world", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("different wd Record = %v", err)
	}
	if got := buf.member("0|1|zh-Hans|world"); got != 1 {
		t.Fatalf("different wd member count = %d, want 1", got)
	}
}

func TestRecordDedupeSecZeroFallsBackToDefault(t *testing.T) {
	buf := newMemBuffer()
	dedupe := newMemSetNX()
	base := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	dedupe.now = func() time.Time { return base }
	rec := NewRecorder(buf, dedupe)

	// DedupeSec <= 0 must resolve to DefaultDedupeSec (120s), not MinDedupeSec
	// (30s): v11 `query_log_dedupe_sec ?? 120` for an absent config.
	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 0, true, 0)); err != nil {
		t.Fatalf("Record = %v", err)
	}
	exp, ok := dedupe.expiresAt(DedupeKey(0, 1, "hello"))
	if !ok {
		t.Fatal("dedupe slot not present")
	}
	if got := exp.Sub(base); got != DefaultDedupeSec*time.Second {
		t.Fatalf("dedupe TTL = %v, want %v (DefaultDedupeSec)", got, DefaultDedupeSec*time.Second)
	}
}

func TestRecordDedupeDistinctByUserAndMid(t *testing.T) {
	buf := newMemBuffer()
	rec := NewRecorder(buf, newMemSetNX())

	// Same wd but different user_id → different dedupe key → both recorded.
	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 1, true, 120)); err != nil {
		t.Fatalf("Record user 1 = %v", err)
	}
	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 2, true, 120)); err != nil {
		t.Fatalf("Record user 2 = %v", err)
	}
	// Same user_id but different mid → different key → both recorded.
	if err := rec.Record(context.Background(), input("hello", []string{"art"}, "zh-Hans", 1, true, 120)); err != nil {
		t.Fatalf("Record art = %v", err)
	}
	if buf.member("1|1|zh-Hans|hello") != 1 || buf.member("2|1|zh-Hans|hello") != 1 || buf.member("1|2|zh-Hans|hello") != 1 {
		t.Fatalf("distinct-key members = %v, want three separate members", buf.counts)
	}
}

func TestRecordDedupeValkeyDownStillRecords(t *testing.T) {
	buf := newMemBuffer()
	dedupe := newMemSetNX()
	dedupe.err = errors.New("valkey down")
	rec := NewRecorder(buf, dedupe)

	// Valkey unavailable → claim optimistically and record (v11 catches the
	// RedisException and returns true).
	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("Record = %v", err)
	}
	if got := buf.member("0|1|zh-Hans|hello"); got != 1 {
		t.Fatalf("member count = %d, want 1 (record despite valkey down)", got)
	}
}

func TestRecordBufferErrorSurfaces(t *testing.T) {
	buf := newMemBuffer()
	buf.err = errors.New("buffer incr failed")
	rec := NewRecorder(buf, newMemSetNX())

	if err := rec.Record(context.Background(), input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)); err == nil {
		t.Fatal("Record = nil, want buffer error surfaced")
	}
}

func TestDedupeKeyShape(t *testing.T) {
	// Key is stable, uses md5 of wd, and is independent of lang (lang is not
	// part of the dedupe identity, matching v11).
	k1 := DedupeKey(3, 1, "hello")
	k2 := DedupeKey(3, 1, "hello")
	k3 := DedupeKey(3, 1, "world")
	if k1 != k2 {
		t.Fatalf("DedupeKey not deterministic: %q vs %q", k1, k2)
	}
	if k1 == k3 {
		t.Fatalf("DedupeKey collides across different wd: %q", k1)
	}
	if want := "search-log-dedupe:3:1:" + md5Hex("hello"); k1 != want {
		t.Fatalf("DedupeKey = %q, want %q", k1, want)
	}
}

func TestSplitMemberKeepsPipeInKeyword(t *testing.T) {
	uid, mid, lang, kw, ok := splitMember("5|1|zh-Hans|a|b|c")
	if !ok || uid != 5 || mid != 1 || lang != "zh-Hans" || kw != "a|b|c" {
		t.Fatalf("splitMember = (%d,%d,%q,%q,%v), want keyword with pipes intact", uid, mid, lang, kw, ok)
	}
	if _, _, _, _, ok := splitMember("5|1|zh-Hans"); ok {
		t.Fatal("splitMember(3 parts) ok = true, want false")
	}
	if _, _, _, _, ok := splitMember("a|1|zh-Hans|kw"); ok {
		t.Fatal("splitMember(non-numeric user_id) ok = true, want false")
	}
}

// ---- flusher tests ----

func openQueryLogDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "querylog.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE search_query_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 1,
		keyword TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '',
		created_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create search_query_log: %v", err)
	}
	return db
}

func flushRows(t *testing.T, db *gorm.DB, f *Flusher, rows map[string]map[string]uint32) {
	t.Helper()
	if err := f.UpsertChunk(context.Background(), db, rows); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
}

func countLog(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM search_query_log").Scan(&n).Error; err != nil {
		t.Fatalf("count search_query_log: %v", err)
	}
	return n
}

func TestFlusherExpandsCountIntoRows(t *testing.T) {
	db := openQueryLogDB(t)
	f := NewFlusher()
	f.now = func() time.Time { return time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC) }

	flushRows(t, db, f, map[string]map[string]uint32{
		"0|1|zh-Hans|hello": {FieldCount: 2},
		"7|12|en|world":     {FieldCount: 1},
	})

	if got := countLog(t, db); got != 3 {
		t.Fatalf("rows = %d, want 3 (2 + 1 expanded)", got)
	}

	var rows []logRow
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find rows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("len rows = %d, want 3", len(rows))
	}
	// First two rows are the "hello" expansion.
	if rows[0].Keyword != "hello" || rows[0].Mid != 1 || rows[0].Lang != "zh-Hans" || rows[0].UserID != 0 {
		t.Fatalf("rows[0] = %+v, want hello/mid1/zh-Hans/user0", rows[0])
	}
	if rows[1].Keyword != "hello" {
		t.Fatalf("rows[1].Keyword = %q, want hello", rows[1].Keyword)
	}
	if rows[2].Keyword != "world" || rows[2].Mid != 12 || rows[2].UserID != 7 || rows[2].Lang != "en" {
		t.Fatalf("rows[2] = %+v, want world/mid12/user7/en", rows[2])
	}
}

func TestFlusherSkipsZeroAndMalformed(t *testing.T) {
	db := openQueryLogDB(t)
	f := NewFlusher()

	flushRows(t, db, f, map[string]map[string]uint32{
		"0|1|zh-Hans|keep":   {FieldCount: 1},
		"0|1|zh-Hans|zero":   {FieldCount: 0}, // zero count → skipped
		"malformed":          {FieldCount: 3}, // wrong shape → skipped
		"a|1|zh-Hans|x":      {FieldCount: 1}, // non-numeric user_id → skipped
		"1|notint|zh-Hans|x": {FieldCount: 1}, // non-numeric mid → skipped
	})

	if got := countLog(t, db); got != 1 {
		t.Fatalf("rows = %d, want 1 (only 'keep')", got)
	}
}

func TestFlusherTruncatesKeyword(t *testing.T) {
	db := openQueryLogDB(t)
	f := NewFlusher()

	rs := make([]rune, 200)
	for i := range rs {
		rs[i] = '界'
	}
	longKw := string(rs)

	flushRows(t, db, f, map[string]map[string]uint32{
		"0|1|zh-Hans|" + longKw: {FieldCount: 1},
	})

	var row logRow
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("first row: %v", err)
	}
	if got := len([]rune(row.Keyword)); got != maxKeywordRunes {
		t.Fatalf("keyword rune len = %d, want %d (truncated)", got, maxKeywordRunes)
	}
}

func TestFlusherKeywordWithPipeRoundTrips(t *testing.T) {
	db := openQueryLogDB(t)
	f := NewFlusher()

	// The recorder never truncates pipes out; the member encoding keeps them.
	flushRows(t, db, f, map[string]map[string]uint32{
		"0|1|zh-Hans|a|b": {FieldCount: 1},
	})

	var row logRow
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("first row: %v", err)
	}
	if row.Keyword != "a|b" {
		t.Fatalf("keyword = %q, want %q", row.Keyword, "a|b")
	}
}

// TestEndToEndDedupeThenFlush locks the acceptance: the same key within the
// dedupe window lands only one row after a flush, and the hot aggregation over
// the flushed rows counts it once.
func TestEndToEndDedupeThenFlush(t *testing.T) {
	buf := newMemBuffer()
	dedupe := newMemSetNX()
	rec := NewRecorder(buf, dedupe)

	in := input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)
	if err := rec.Record(context.Background(), in); err != nil {
		t.Fatalf("Record 1: %v", err)
	}
	if err := rec.Record(context.Background(), in); err != nil {
		t.Fatalf("Record 2: %v", err)
	}

	// Drive the buffer through the real Flusher into sqlite (the D16
	// bufferflush.Service drains the same member=>count shape, so this is the
	// observable write of one drained chunk).
	db := openQueryLogDB(t)
	rows := map[string]map[string]uint32{}
	buf.mu.Lock()
	for m, c := range buf.counts {
		rows[m] = map[string]uint32{FieldCount: c}
	}
	buf.mu.Unlock()
	flushRows(t, db, NewFlusher(), rows)

	if got := countLog(t, db); got != 1 {
		t.Fatalf("rows after dedupe+flush = %d, want 1", got)
	}
}

// TestEndToEndRefreshProducesCorrectHotAggregation locks the second acceptance
// half: after Record + Flush (what RefreshHotWords drains into the table), the
// hot aggregation over the flushed rows counts each keyword correctly.
func TestEndToEndRefreshProducesCorrectHotAggregation(t *testing.T) {
	buf := newMemBuffer()
	rec := NewRecorder(buf, newMemSetNX())

	// "alpha" once; "beta" twice under different users (so dedupe does not
	// collapse them).
	if err := rec.Record(context.Background(), input("alpha", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
		t.Fatalf("Record alpha: %v", err)
	}
	if err := rec.Record(context.Background(), input("beta", []string{"vod"}, "zh-Hans", 1, true, 120)); err != nil {
		t.Fatalf("Record beta u1: %v", err)
	}
	if err := rec.Record(context.Background(), input("beta", []string{"vod"}, "zh-Hans", 2, true, 120)); err != nil {
		t.Fatalf("Record beta u2: %v", err)
	}

	// Drain the buffer through the real Flusher into sqlite.
	db := openQueryLogDB(t)
	rows := map[string]map[string]uint32{}
	buf.mu.Lock()
	for m, c := range buf.counts {
		rows[m] = map[string]uint32{FieldCount: c}
	}
	buf.mu.Unlock()
	flushRows(t, db, NewFlusher(), rows)

	// Read the flushed rows back and aggregate through the hot slice — the
	// same path hotWords() runs after the refresh invalidates its cache.
	var logs []logRow
	if err := db.Order("id").Find(&logs).Error; err != nil {
		t.Fatalf("find flushed rows: %v", err)
	}
	hotRows := make([]hot.LogRow, 0, len(logs))
	for _, l := range logs {
		hotRows = append(hotRows, hot.LogRow{Keyword: l.Keyword, CreatedAt: l.CreatedAt})
	}
	got := hot.Aggregate(hotRows, 10)
	if len(got) != 2 {
		t.Fatalf("aggregate = %#v, want 2 distinct keywords", got)
	}
	byKeyword := map[string]int{}
	for _, w := range got {
		byKeyword[w.Keyword] = w.Count
	}
	if byKeyword["alpha"] != 1 || byKeyword["beta"] != 2 {
		t.Fatalf("aggregate counts = %v, want alpha=1 beta=2", byKeyword)
	}
}

// ---- refresher tests ----

func TestRefreshHotWordsFlushesAndInvalidates(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: true, Batches: 2, Rows: 9}}
	hot := &fakeHotCache{}
	r := NewRefresher(fl, hot)

	res, err := r.RefreshHotWords(context.Background())
	if err != nil {
		t.Fatalf("RefreshHotWords = %v", err)
	}
	if fl.gotName != BufferName {
		t.Fatalf("flushed name = %q, want %q", fl.gotName, BufferName)
	}
	if res.Locked != true || res.Batches != 2 || res.Rows != 9 {
		t.Fatalf("result = %+v, want passthrough", res)
	}
	if !hot.called {
		t.Fatal("hot cache not invalidated")
	}
}

func TestRefreshHotWordsInvalidatesEvenWhenLockedFalse(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: false}}
	hot := &fakeHotCache{}
	r := NewRefresher(fl, hot)

	res, err := r.RefreshHotWords(context.Background())
	if err != nil {
		t.Fatalf("RefreshHotWords = %v", err)
	}
	if res.Locked {
		t.Fatal("Locked = true, want false passthrough")
	}
	if !hot.called {
		t.Fatal("hot cache not invalidated on locked=false (v11 bumps unconditionally)")
	}
}

func TestRefreshHotWordsFlushErrorPropagatesAndSkipsInvalidate(t *testing.T) {
	fl := &fakeFlush{err: errors.New("flush failed")}
	hot := &fakeHotCache{}
	r := NewRefresher(fl, hot)

	if _, err := r.RefreshHotWords(context.Background()); err == nil {
		t.Fatal("RefreshHotWords = nil, want flush error")
	}
	if hot.called {
		t.Fatal("hot cache invalidated despite flush error")
	}
}

func TestRefreshHotWordsSwallowsInvalidateError(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: true, Rows: 1}}
	hot := &fakeHotCache{err: errors.New("cache down")}
	r := NewRefresher(fl, hot)

	res, err := r.RefreshHotWords(context.Background())
	if err != nil {
		t.Fatalf("RefreshHotWords = %v, want nil (cache failure swallowed)", err)
	}
	if !res.Locked {
		t.Fatal("Locked = false, want true")
	}
	if !hot.called {
		t.Fatal("hot cache invalidate not attempted")
	}
}

func TestRefreshHotWordsNilFlushFailsClosed(t *testing.T) {
	r := NewRefresher(nil, &fakeHotCache{})
	if _, err := r.RefreshHotWords(context.Background()); err == nil {
		t.Fatal("RefreshHotWords(nil flush) = nil, want error")
	}
}

func TestRefreshHotWordsNilHotFailsClosedBeforeFlush(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: true, Rows: 1}}
	r := NewRefresher(fl, nil)

	if _, err := r.RefreshHotWords(context.Background()); err != errNilHot {
		t.Fatalf("RefreshHotWords(nil hot) err = %v, want errNilHot", err)
	}
	if fl.gotName != "" {
		t.Fatalf("flush was called (name=%q) despite nil hot; want fail-closed before draining", fl.gotName)
	}
}
