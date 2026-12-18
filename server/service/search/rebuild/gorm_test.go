// Regression tests for the GORM Provider adapter (gorm.go): the real Service
// is driven over the SQLite-backed GormProvider against the seven content
// tables, proving the SQL-level semantics the pure-logic tests model — the
// LIKE substring query with the portable `!` escape (`ESCAPE '!'`), the
// status=1 AND recycled_at IS NULL predicate push-down, and the
// fetchRowsForPage envelope projection with the per-module type_id/pic_thumb
// defaults. Only synthetic data in t.TempDir() is used; no network, MySQL or
// real data is involved.
package rebuild

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newGormTestDB opens a temp-file SQLite database with the seven content tables
// in their real column shapes (role/topic have no type_id, actor/role/website
// have no pic_thumb), so a GormProvider that selected a missing column would
// fail loudly instead of silently returning a zero value.
func newGormTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "rebuild.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	sqlDB.SetMaxOpenConns(8)

	extras := map[string][]string{
		"vod":     {"type_id", "sub", "pic_thumb"},
		"art":     {"type_id", "sub", "pic_thumb"},
		"manga":   {"type_id", "sub", "pic_thumb"},
		"topic":   {"sub", "pic_thumb"},
		"actor":   {"type_id"},
		"role":    {},
		"website": {"type_id", "sub"},
	}
	for _, name := range Modules {
		cols := []string{
			"id INTEGER PRIMARY KEY",
			"name TEXT NOT NULL DEFAULT ''",
			"en TEXT NOT NULL DEFAULT ''",
		}
		for _, c := range extras[name] {
			switch c {
			case "type_id":
				cols = append(cols, "type_id INTEGER NOT NULL DEFAULT 0")
			case "sub":
				cols = append(cols, "sub TEXT NOT NULL DEFAULT ''")
			case "pic_thumb":
				cols = append(cols, "pic_thumb TEXT NOT NULL DEFAULT ''")
			}
		}
		cols = append(cols,
			"pic TEXT NOT NULL DEFAULT ''",
			"remarks TEXT NOT NULL DEFAULT ''",
			"score REAL NOT NULL DEFAULT 0",
			"hits INTEGER NOT NULL DEFAULT 0",
			"updated_at DATETIME",
			"status INTEGER NOT NULL DEFAULT 0",
			"recycled_at DATETIME",
		)
		if err := db.Exec("CREATE TABLE " + name + " (" + strings.Join(cols, ", ") + ")").Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

// insertContent inserts one synthetic content row. Pass untyped nil for a NULL
// recycled_at; otherwise a time.Time.
func insertContent(t *testing.T, db *gorm.DB, table string, cols []string, vals ...any) {
	t.Helper()
	if len(cols) != len(vals) {
		t.Fatalf("insert %s: %d cols vs %d vals", table, len(cols), len(vals))
	}
	ph := make([]string, len(cols))
	for i := range ph {
		ph[i] = "?"
	}
	sql := "INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(ph, ", ") + ")"
	if err := db.Exec(sql, vals...).Error; err != nil {
		t.Fatalf("insert %s: %v", table, err)
	}
}

func TestGormProviderSearchFiltersAndMatches(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	p := NewGormProvider(db)
	recycled := day(1)

	insertContent(t, db, "vod",
		[]string{"id", "name", "updated_at", "status", "recycled_at"},
		1, "英雄联盟", day(10), int8(1), nil)
	insertContent(t, db, "vod",
		[]string{"id", "name", "updated_at", "status", "recycled_at"},
		2, "英雄下架", day(11), int8(0), nil)
	insertContent(t, db, "vod",
		[]string{"id", "name", "updated_at", "status", "recycled_at"},
		3, "英雄回收", day(12), int8(1), recycled)
	insertContent(t, db, "vod",
		[]string{"id", "name", "updated_at", "status", "recycled_at"},
		4, "无关内容", day(13), int8(1), nil)

	got, err := p.Search(ctx, MIDVod, MatchColumns("vod"), []string{LikePattern("英雄")})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	want := []Hit{{Mid: MIDVod, ID: 1, UpdatedAt: day(10), Status: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Search = %+v, want %+v", got, want)
	}

	// The visibility predicate must be pushed into the WHERE clause, and the
	// LIKE must use the portable `!` escape (never the backslash escape, which
	// is a MySQL 8.4 1064 syntax error).
	sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return p.searchQuery(tx, "vod", []string{"name"}, []string{"%x%"}).Find(&[]hitScan{})
	})
	for _, frag := range []string{"status = 1", "recycled_at IS NULL", "LIKE", "ESCAPE '!'"} {
		if !strings.Contains(sql, frag) {
			t.Fatalf("Search SQL missing %q: %s", frag, sql)
		}
	}
	if strings.Contains(sql, "ESCAPE '\\'") {
		t.Fatalf("Search SQL must not use the backslash escape (MySQL 8.4 1064): %s", sql)
	}
}

func TestGormProviderSearchEscapesWildcards(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	p := NewGormProvider(db)

	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		1, "100%纯", day(1), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		2, "100x纯", day(2), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		3, "a_b", day(3), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		4, "axb", day(4), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		5, "a!b", day(5), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		6, "a%b", day(6), int8(1), nil)

	got, err := p.Search(ctx, MIDVod, []string{"name"}, []string{LikePattern("100%")})
	if err != nil {
		t.Fatalf("Search 100%%: %v", err)
	}
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("Search(100%%) = %+v, want only id=1 (%% must be escaped, not a wildcard)", got)
	}

	got, err = p.Search(ctx, MIDVod, []string{"name"}, []string{LikePattern("a_b")})
	if err != nil {
		t.Fatalf("Search a_b: %v", err)
	}
	if len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("Search(a_b) = %+v, want only id=3 (_ must be escaped, not a wildcard)", got)
	}

	// The `!` escape character itself is escaped as `!!`, so a literal `!` in
	// the keyword matches only the row that really contains it.
	got, err = p.Search(ctx, MIDVod, []string{"name"}, []string{LikePattern("a!b")})
	if err != nil {
		t.Fatalf("Search a!b: %v", err)
	}
	if len(got) != 1 || got[0].ID != 5 {
		t.Fatalf("Search(a!b) = %+v, want only id=5 (! must be escaped, not a wildcard)", got)
	}
}

func TestGormProviderSearchUnknownMidAndEmptyNoError(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	p := NewGormProvider(db)

	if got, err := p.Search(ctx, 99, []string{"name"}, []string{"%x%"}); err != nil || got != nil {
		t.Fatalf("Search unknown mid = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := p.Search(ctx, MIDVod, nil, nil); err != nil || got != nil {
		t.Fatalf("Search nil cols/patterns = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := p.Search(ctx, MIDVod, []string{"name"}, nil); err != nil || got != nil {
		t.Fatalf("Search nil patterns = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := p.Search(ctx, MIDVod, []string{"bogus_col"}, []string{"%x%"}); err != nil || got != nil {
		t.Fatalf("Search non-whitelisted col = (%+v, %v), want (nil, nil)", got, err)
	}
}

func TestGormProviderRowsReturnsEnvelopeColumns(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	p := NewGormProvider(db)
	recycled := day(1)

	insertContent(t, db, "vod",
		[]string{"id", "type_id", "name", "pic", "pic_thumb", "remarks", "score", "hits", "updated_at", "status", "recycled_at"},
		1, int16(7), "英雄", "http://pic/1.jpg", "http://thumb/1.jpg", "更新至第 12 集", 8.5, 100, day(10), int8(1), nil)
	insertContent(t, db, "vod",
		[]string{"id", "name", "updated_at", "status", "recycled_at"},
		2, "下架", day(11), int8(0), nil)
	insertContent(t, db, "vod",
		[]string{"id", "name", "updated_at", "status", "recycled_at"},
		3, "回收", day(12), int8(1), recycled)

	got, err := p.Rows(ctx, MIDVod, []int32{1, 2, 3})
	if err != nil {
		t.Fatalf("Rows: %v", err)
	}
	want := []Row{{
		Mid:       MIDVod,
		ID:        1,
		TypeID:    7,
		Name:      "英雄",
		Pic:       "http://pic/1.jpg",
		PicThumb:  "http://thumb/1.jpg",
		Remarks:   "更新至第 12 集",
		Score:     8.5,
		Hits:      100,
		UpdatedAt: day(10),
		Status:    1,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Rows = %+v, want %+v", got, want)
	}
}

func TestGormProviderRowsTypeIDAndPicThumbDefaults(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	p := NewGormProvider(db)

	// topic has no type_id column; actor has no pic_thumb column.
	insertContent(t, db, "topic",
		[]string{"id", "name", "pic_thumb", "updated_at", "status", "recycled_at"},
		1, "专题", "http://thumb/topic.jpg", day(1), int8(1), nil)
	insertContent(t, db, "actor",
		[]string{"id", "type_id", "name", "pic", "updated_at", "status", "recycled_at"},
		1, int16(9), "演员", "http://pic/actor.jpg", day(1), int8(1), nil)

	topicRows, err := p.Rows(ctx, MIDTopic, []int32{1})
	if err != nil {
		t.Fatalf("Rows topic: %v", err)
	}
	if len(topicRows) != 1 || topicRows[0].TypeID != 0 || topicRows[0].PicThumb != "http://thumb/topic.jpg" {
		t.Fatalf("topic row = %+v, want TypeID=0 (no column) and pic_thumb set", topicRows)
	}

	actorRows, err := p.Rows(ctx, MIDActor, []int32{1})
	if err != nil {
		t.Fatalf("Rows actor: %v", err)
	}
	if len(actorRows) != 1 || actorRows[0].TypeID != 9 || actorRows[0].PicThumb != "" {
		t.Fatalf("actor row = %+v, want TypeID=9 and PicThumb='' (no column)", actorRows)
	}

	// The Rows SELECT must omit the columns the module lacks.
	sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return p.rowsQuery(tx, "topic", MIDTopic, []int32{1}).Find(&[]rowScan{})
	})
	if strings.Contains(sql, "type_id") {
		t.Fatalf("topic Rows SQL must not select type_id: %s", sql)
	}
	if !strings.Contains(sql, "pic_thumb") {
		t.Fatalf("topic Rows SQL must select pic_thumb: %s", sql)
	}
	sql = db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return p.rowsQuery(tx, "actor", MIDActor, []int32{1}).Find(&[]rowScan{})
	})
	if strings.Contains(sql, "pic_thumb") {
		t.Fatalf("actor Rows SQL must not select pic_thumb: %s", sql)
	}
}

func TestGormProviderRowsEmptyAndUnknownMidNoError(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	p := NewGormProvider(db)

	if got, err := p.Rows(ctx, MIDVod, nil); err != nil || len(got) != 0 {
		t.Fatalf("Rows nil ids = (%+v, %v), want empty, nil", got, err)
	}
	if got, err := p.Rows(ctx, 99, []int32{1}); err != nil || got != nil {
		t.Fatalf("Rows unknown mid = (%+v, %v), want (nil, nil)", got, err)
	}
}

func TestGormProviderSearchPropagatesError(t *testing.T) {
	ctx := context.Background()
	// A database with no content tables: querying vod must surface the error.
	dsn := filepath.Join(t.TempDir(), "empty.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	p := NewGormProvider(db)

	if _, err := p.Search(ctx, MIDVod, []string{"name"}, []string{"%x%"}); err == nil {
		t.Fatal("Search against a missing table must return an error")
	}
	if _, err := p.Rows(ctx, MIDVod, []int32{1}); err == nil {
		t.Fatal("Rows against a missing table must return an error")
	}
}

// TestGormProviderServiceIntegration drives the real Service over the
// GormProvider: module=all LIKE union ordering plus the second-chance
// fetchRowsForPage visibility check and missing-id skip.
func TestGormProviderServiceIntegration(t *testing.T) {
	ctx := context.Background()
	db := newGormTestDB(t)
	svc := New(NewGormProvider(db))
	recycled := day(1)

	// vod: two visible hits on the same updated_at (id DESC tie-break), one
	// delisted, one recycled.
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		1, "英雄甲", day(10), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		2, "英雄乙", day(10), int8(1), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		3, "英雄下架", day(11), int8(0), nil)
	insertContent(t, db, "vod", []string{"id", "name", "updated_at", "status", "recycled_at"},
		4, "英雄回收", day(12), int8(1), recycled)
	// art: one visible hit, one older.
	insertContent(t, db, "art", []string{"id", "name", "updated_at", "status", "recycled_at"},
		10, "英雄漫画", day(9), int8(1), nil)

	ids, err := svc.QueryOrderedIDs(ctx, []string{"vod", "art"}, "英雄", 0)
	if err != nil {
		t.Fatalf("QueryOrderedIDs: %v", err)
	}
	want := []OrderedID{
		{Mid: MIDVod, ID: 2}, // day 10, mid 1, id 2 > 1
		{Mid: MIDVod, ID: 1},
		{Mid: MIDArt, ID: 10}, // day 9
	}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("QueryOrderedIDs = %v, want %v", ids, want)
	}

	rows, err := svc.FetchRowsForPage(ctx, []OrderedID{
		{Mid: MIDVod, ID: 3},  // stale: delisted -> dropped
		{Mid: MIDVod, ID: 2},  // visible
		{Mid: MIDVod, ID: 99}, // missing -> skipped, no error, no back-fill
		{Mid: MIDVod, ID: 4},  // stale: recycled -> dropped
		{Mid: MIDVod, ID: 1},  // visible
	})
	if err != nil {
		t.Fatalf("FetchRowsForPage: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != 2 || rows[1].ID != 1 {
		t.Fatalf("FetchRowsForPage = %+v, want visible ids [2 1] in caller order, missing/delisted skipped", rows)
	}
}
