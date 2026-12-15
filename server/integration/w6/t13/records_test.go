// Package t13 is the D08 「用户记录类型与对象键」 cross-package integration
// slice. It validates the read-only module server/service/member/records from
// outside that package, wiring the two DB-backed existence hooks the slice
// deliberately left to the integration layer:
//
//   - PageExists — "does art rid have page nid" (v11 ArtPublicService::page),
//   - ChapterExists — "does manga rid have source-line sid / chapter nid"
//     (v11 MangaPublicService::chapter),
//
// against synthetic SQLite tables through a real GORM adapter. The records
// package itself is side-effect free and only returns the normalized object
// key; its own unit tests exercise every rule with synthetic closures. This
// package does not re-model those rules — it proves the slice composes
// correctly with a real database:
//
//   - an art/manga play record passes the existence check only when the
//     adapter's query actually finds the row, and maps a missing row to the
//     v11 not_found machine code;
//   - a database error from the adapter propagates unchanged (the slice never
//     swallows it);
//   - the normalized object keys, applied to a uk_user_obj unique index, fold
//     the same logical object into one row while keeping per-line play rows
//     distinct.
//
// The SQLite tables here are test fixtures only; they stand in for the art /
// manga detail lookups the production GORM adapter will perform. The
// user_record INSERT ... ON CONFLICT used in the last subtest is a fixture
// demonstrating uk_user_obj semantics, not the slice's own persistence
// (position/duration clamping, the touch microsecond counter, the write rate
// limit and the vod download paywall remain in their owning slices).
package t13

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture holds the synthetic SQLite database and the records.Service wired to
// GORM-backed existence adapters.
type fixture struct {
	db  *gorm.DB
	svc *records.Service
}

// newFixture opens a temp-file SQLite DB and creates the three synthetic
// tables this package needs: art_pages / manga_chapters back the existence
// hooks, and user_record carries the uk_user_obj unique index used to prove
// the object-key semantics. All data is synthetic; the file lives in
// t.TempDir() and is removed automatically.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "records.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmts := []string{
		`CREATE TABLE art_pages (rid INTEGER NOT NULL, nid INTEGER NOT NULL, PRIMARY KEY (rid, nid))`,
		`CREATE TABLE manga_chapters (rid INTEGER NOT NULL, sid INTEGER NOT NULL, nid INTEGER NOT NULL, PRIMARY KEY (rid, sid, nid))`,
		`CREATE TABLE user_record (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			mid INTEGER NOT NULL,
			type INTEGER NOT NULL,
			rid INTEGER NOT NULL,
			sid INTEGER NOT NULL,
			nid INTEGER NOT NULL,
			touch INTEGER NOT NULL DEFAULT 0,
			UNIQUE (user_id, mid, type, rid, sid, nid)
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return &fixture{db: db, svc: records.New(pageExists(db), chapterExists(db))}
}

// pageExists adapts the GORM handle to records.PageExists: it counts rows in
// art_pages, so found is true only when the synthetic row exists.
func pageExists(db *gorm.DB) records.PageExists {
	return func(ctx context.Context, rid, nid uint32) (bool, error) {
		var n int64
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM art_pages WHERE rid = ? AND nid = ?`, rid, nid,
		).Scan(&n).Error; err != nil {
			return false, err
		}
		return n > 0, nil
	}
}

// chapterExists adapts the GORM handle to records.ChapterExists: it counts
// rows in manga_chapters.
func chapterExists(db *gorm.DB) records.ChapterExists {
	return func(ctx context.Context, rid, sid, nid uint32) (bool, error) {
		var n int64
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM manga_chapters WHERE rid = ? AND sid = ? AND nid = ?`,
			rid, sid, nid,
		).Scan(&n).Error; err != nil {
			return false, err
		}
		return n > 0, nil
	}
}

func (f *fixture) seedArtPage(t *testing.T, rid, nid uint32) {
	t.Helper()
	if err := f.db.Exec(`INSERT INTO art_pages (rid, nid) VALUES (?, ?)`, rid, nid).Error; err != nil {
		t.Fatalf("seed art_pages(%d,%d): %v", rid, nid, err)
	}
}

func (f *fixture) seedMangaChapter(t *testing.T, rid, sid, nid uint32) {
	t.Helper()
	if err := f.db.Exec(`INSERT INTO manga_chapters (rid, sid, nid) VALUES (?, ?, ?)`, rid, sid, nid).Error; err != nil {
		t.Fatalf("seed manga_chapters(%d,%d,%d): %v", rid, sid, nid, err)
	}
}

// upsertRecord inserts the object key under user_id, bumping touch on a
// uk_user_obj collision — the SQLite analogue of the v11 single INSERT ... ON
// DUPLICATE KEY UPDATE that uk_user_obj exists to make atomic.
func (f *fixture) upsertRecord(t *testing.T, userID uint32, k records.ObjectKey) {
	t.Helper()
	err := f.db.Exec(`
		INSERT INTO user_record (user_id, mid, type, rid, sid, nid)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, mid, type, rid, sid, nid) DO UPDATE SET touch = touch + 1`,
		userID, k.MID, k.Type, k.RID, k.SID, k.NID,
	).Error
	if err != nil {
		t.Fatalf("upsertRecord(%d, %+v): %v", userID, k, err)
	}
}

func (f *fixture) countRecords(t *testing.T, userID uint32) int64 {
	t.Helper()
	var n int64
	if err := f.db.Raw(`SELECT count(*) FROM user_record WHERE user_id = ?`, userID).Scan(&n).Error; err != nil {
		t.Fatalf("countRecords(%d): %v", userID, err)
	}
	return n
}

func ctx() context.Context { return context.Background() }

// TestD08 is the D08 domain entry for this integration slice. It is the
// slice-level cross-package integration (not the full-stack TestD08 in
// 08-member.md, which needs the MySQL+Valkey+替身 stack); it runs against
// synthetic SQLite fixtures only.
func TestD08(t *testing.T) {
	t.Run("art_play_consults_db_page_exists", testArtPlayConsultsDBPageExists)
	t.Run("art_play_missing_page_not_found", testArtPlayMissingPageNotFound)
	t.Run("manga_play_consults_db_chapter_exists", testMangaPlayConsultsDBChapterExists)
	t.Run("manga_play_missing_chapter_not_found", testMangaPlayMissingChapterNotFound)
	t.Run("existence_hook_db_error_propagates", testExistenceHookDBErrorPropagates)
	t.Run("uk_user_obj_folds_same_object_to_one_row", testUKUserObjFoldsSameObjectToOneRow)
	t.Run("uk_user_obj_keeps_distinct_play_sid_rows", testUKUserObjKeepsDistinctPlaySidRows)
}

// testArtPlayConsultsDBPageExists wires a real art_pages row and verifies the
// slice consults the GORM adapter: the play key is normalized (sid forced to 0,
// nid kept as the page number) only when the adapter finds the page.
func testArtPlayConsultsDBPageExists(t *testing.T) {
	f := newFixture(t)
	f.seedArtPage(t, 10, 3)

	got, err := f.svc.NormalizeKey(ctx(), records.Write{
		MID: records.MIDArt, Type: records.TypePlay, RID: 10, SID: 8, NID: 3,
	})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	want := records.ObjectKey{MID: records.MIDArt, Type: records.TypePlay, RID: 10, NID: 3}
	if got != want {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, want)
	}
}

// testArtPlayMissingPageNotFound is the DB-backed negative path: a page the
// adapter cannot find maps to ErrPageNotFound and the v11 not_found code.
func testArtPlayMissingPageNotFound(t *testing.T) {
	f := newFixture(t)

	_, err := f.svc.NormalizeKey(ctx(), records.Write{
		MID: records.MIDArt, Type: records.TypePlay, RID: 10, NID: 3,
	})
	if !errors.Is(err, records.ErrPageNotFound) {
		t.Fatalf("NormalizeKey() err = %v, want ErrPageNotFound", err)
	}
	if got := records.Code(err); got != records.CodeNotFound {
		t.Fatalf("Code() = %q, want %q", got, records.CodeNotFound)
	}
}

// testMangaPlayConsultsDBChapterExists verifies the manga branch against a
// real manga_chapters row: sid/nid are kept and the chapter existence check is
// performed through the GORM adapter.
func testMangaPlayConsultsDBChapterExists(t *testing.T) {
	f := newFixture(t)
	f.seedMangaChapter(t, 5, 2, 17)

	got, err := f.svc.NormalizeKey(ctx(), records.Write{
		MID: records.MIDManga, Type: records.TypePlay, RID: 5, SID: 2, NID: 17,
	})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	want := records.ObjectKey{MID: records.MIDManga, Type: records.TypePlay, RID: 5, SID: 2, NID: 17}
	if got != want {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, want)
	}
}

// testMangaPlayMissingChapterNotFound is the manga negative path against the
// DB adapter.
func testMangaPlayMissingChapterNotFound(t *testing.T) {
	f := newFixture(t)

	_, err := f.svc.NormalizeKey(ctx(), records.Write{
		MID: records.MIDManga, Type: records.TypePlay, RID: 5, SID: 2, NID: 17,
	})
	if !errors.Is(err, records.ErrChapterNotFound) {
		t.Fatalf("NormalizeKey() err = %v, want ErrChapterNotFound", err)
	}
	if got := records.Code(err); got != records.CodeNotFound {
		t.Fatalf("Code() = %q, want %q", got, records.CodeNotFound)
	}
}

// testExistenceHookDBErrorPropagates proves the slice does not swallow a real
// database failure: after the backing table is dropped the adapter returns a
// "no such table" error, which surfaces verbatim (and is not mapped to a
// records sentinel code).
func testExistenceHookDBErrorPropagates(t *testing.T) {
	f := newFixture(t)
	if err := f.db.Exec(`DROP TABLE art_pages`).Error; err != nil {
		t.Fatalf("drop art_pages: %v", err)
	}

	_, err := f.svc.NormalizeKey(ctx(), records.Write{
		MID: records.MIDArt, Type: records.TypePlay, RID: 10, NID: 3,
	})
	if err == nil {
		t.Fatal("NormalizeKey() err = nil, want DB error from adapter")
	}
	if errors.Is(err, records.ErrPageNotFound) {
		t.Fatalf("DB error must not be misread as ErrPageNotFound: %v", err)
	}
	if got := records.Code(err); got != "" {
		t.Fatalf("Code(db error) = %q, want \"\" (not a records sentinel)", got)
	}
}

// testUKUserObjFoldsSameObjectToOneRow applies the normalized keys to a real
// uk_user_obj unique index: two collect writes that differ only in stray
// sid/nid normalize to the same object key and therefore upsert into a single
// row instead of two.
func testUKUserObjFoldsSameObjectToOneRow(t *testing.T) {
	f := newFixture(t)
	const userID uint32 = 7

	a, err := f.svc.NormalizeKey(ctx(), records.Write{MID: records.MIDVod, Type: records.TypeCollect, RID: 42, SID: 0, NID: 0})
	if err != nil {
		t.Fatalf("NormalizeKey(a) err = %v", err)
	}
	b, err := f.svc.NormalizeKey(ctx(), records.Write{MID: records.MIDVod, Type: records.TypeCollect, RID: 42, SID: 9, NID: 9})
	if err != nil {
		t.Fatalf("NormalizeKey(b) err = %v", err)
	}
	if a != b {
		t.Fatalf("collect keys must fold to the same object key: %+v vs %+v", a, b)
	}

	f.upsertRecord(t, userID, a)
	f.upsertRecord(t, userID, b)
	if n := f.countRecords(t, userID); n != 1 {
		t.Fatalf("uk_user_obj after two same-object collects = %d rows, want 1", n)
	}
}

// testUKUserObjKeepsDistinctPlaySidRows is the counter-case: for vod play, sid
// is part of the object key, so two writes on the same rid but different
// source lines stay two distinct rows under uk_user_obj.
func testUKUserObjKeepsDistinctPlaySidRows(t *testing.T) {
	f := newFixture(t)
	const userID uint32 = 7

	a, err := f.svc.NormalizeKey(ctx(), records.Write{MID: records.MIDVod, Type: records.TypePlay, RID: 1, SID: 1, NID: 3})
	if err != nil {
		t.Fatalf("NormalizeKey(a) err = %v", err)
	}
	b, err := f.svc.NormalizeKey(ctx(), records.Write{MID: records.MIDVod, Type: records.TypePlay, RID: 1, SID: 2, NID: 3})
	if err != nil {
		t.Fatalf("NormalizeKey(b) err = %v", err)
	}
	if a == b {
		t.Fatalf("vod play keys must differ by sid: %+v", a)
	}

	f.upsertRecord(t, userID, a)
	f.upsertRecord(t, userID, b)
	if n := f.countRecords(t, userID); n != 2 {
		t.Fatalf("uk_user_obj after two distinct-sid plays = %d rows, want 2", n)
	}
}
