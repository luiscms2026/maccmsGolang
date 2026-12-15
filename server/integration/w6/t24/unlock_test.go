// Package t24_test holds the D09 content-unlock scope-rules integration tests
// (跨包验证). They drive the read-only service/trade/unlock module through the
// real GORM adapter (t24.Adapter) over isolated SQLite tables — art,
// vod_play_url, vod_down_url and manga_chapter — and assert that the
// coordinate-existence and scope verdicts match v11 ContentUnlockService's
// coordinatesExist / resolvePrice. No database, network, config or real data is
// touched; every row is synthetic.
package t24_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/w6/t24"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestD09 is the domain-09 integration entry (内容解锁范围规则): it wires the
// real unlock scope module over the real GORM tables and verifies the
// cross-package scope verdict end to end.
func TestD09(t *testing.T) {
	t.Run("ArtPageCount", testArtPageCount)
	t.Run("VodPlayDownRouting", testVodPlayDownRouting)
	t.Run("MangaChapterExistence", testMangaChapterExistence)
	t.Run("WholeContentBypass", testWholeContentBypass)
	t.Run("PerEpisodeScopeVerdict", testPerEpisodeScopeVerdict)
}

// perEpisodeType is a synthetic PointsType hook reporting "whole-content=false"
// (user.<mid>_points_type is false), i.e. priced per episode/page/chapter.
func perEpisodeType() unlock.PointsType { return func(string) bool { return false } }

// wholeType is a synthetic PointsType hook reporting "whole-content=true".
func wholeType() unlock.PointsType { return func(string) bool { return true } }

// mustExist asserts CoordinateExists returns want (and no error).
func mustExist(t *testing.T, svc *unlock.Service, mid, dim string, targetID uint32, sid, nid int, want bool) {
	t.Helper()
	got, err := svc.CoordinateExists(context.Background(), mid, dim, targetID, sid, nid)
	if err != nil {
		t.Fatalf("CoordinateExists(%s:%s, %d, %d, %d): %v", mid, dim, targetID, sid, nid, err)
	}
	if got != want {
		t.Fatalf("CoordinateExists(%s:%s, %d, %d, %d) = %v, want %v", mid, dim, targetID, sid, nid, got, want)
	}
}

// newFixture opens a temp-file SQLite database, creates the four real content
// tables coordinatesExist reads, seeds synthetic rows and returns the *gorm.DB
// plus the adapter. All data is synthetic; the file lives in t.TempDir().
func newFixture(t *testing.T) (*gorm.DB, *t24.Adapter) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "unlock.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	sqlDB.SetMaxOpenConns(4)

	for _, stmt := range []string{
		`CREATE TABLE art (id INTEGER PRIMARY KEY, title TEXT, note TEXT, content TEXT)`,
		`CREATE TABLE vod_play_url (id INTEGER PRIMARY KEY, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL, nid INTEGER NOT NULL)`,
		`CREATE TABLE vod_down_url (id INTEGER PRIMARY KEY, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL, nid INTEGER NOT NULL)`,
		`CREATE TABLE manga_chapter (id INTEGER PRIMARY KEY, manga_id INTEGER NOT NULL, sid INTEGER NOT NULL, nid INTEGER NOT NULL)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	mustExec(t, db, `INSERT INTO art (id, title, note, content) VALUES (?, ?, ?, ?)`, 1, "a$$$b$$$c", "", nil)
	mustExec(t, db, `INSERT INTO art (id, title, note, content) VALUES (?, ?, ?, ?)`, 2, "", "x$$$y", "p$$$q$$$r$$$s")
	mustExec(t, db, `INSERT INTO art (id, title, note, content) VALUES (?, ?, ?, ?)`, 3, nil, nil, nil)

	// vod_play_url: vod 100 has (1,1),(1,2),(2,1); vod 101 has (2,1).
	mustExec(t, db, `INSERT INTO vod_play_url (vod_id, sid, nid) VALUES (?, ?, ?)`, 100, 1, 1)
	mustExec(t, db, `INSERT INTO vod_play_url (vod_id, sid, nid) VALUES (?, ?, ?)`, 100, 1, 2)
	mustExec(t, db, `INSERT INTO vod_play_url (vod_id, sid, nid) VALUES (?, ?, ?)`, 100, 2, 1)
	mustExec(t, db, `INSERT INTO vod_play_url (vod_id, sid, nid) VALUES (?, ?, ?)`, 101, 2, 1)

	// vod_down_url: vod 100 has (1,1),(1,3) — deliberately different from the
	// play rows so the play/down routing is observable.
	mustExec(t, db, `INSERT INTO vod_down_url (vod_id, sid, nid) VALUES (?, ?, ?)`, 100, 1, 1)
	mustExec(t, db, `INSERT INTO vod_down_url (vod_id, sid, nid) VALUES (?, ?, ?)`, 100, 1, 3)

	// manga_chapter: manga 200 has (1,1),(1,2),(2,5).
	mustExec(t, db, `INSERT INTO manga_chapter (manga_id, sid, nid) VALUES (?, ?, ?)`, 200, 1, 1)
	mustExec(t, db, `INSERT INTO manga_chapter (manga_id, sid, nid) VALUES (?, ?, ?)`, 200, 1, 2)
	mustExec(t, db, `INSERT INTO manga_chapter (manga_id, sid, nid) VALUES (?, ?, ?)`, 200, 2, 5)

	return db, t24.NewAdapter(db)
}

func mustExec(t *testing.T, db *gorm.DB, sql string, args ...any) {
	t.Helper()
	if err := db.Exec(sql, args...).Error; err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// testArtPageCount verifies the art branch of the real adapter: page count is
// derived from the live title/note/content columns ($$$ separators), nid is
// ignored, and empty/missing rows yield 0 pages.
func testArtPageCount(t *testing.T) {
	_, a := newFixture(t)
	svc := a.ServiceFor(unlock.MidArt, unlock.DimensionView, perEpisodeType())

	// id=1: title "a$$$b$$$c" -> 3 pages.
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 1, 1, 0, true)
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 1, 3, 0, true)
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 1, 4, 0, false)

	// id=2: content "p$$$q$$$r$$$s" -> 4 pages (max over title/note/content).
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 2, 4, 0, true)
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 2, 5, 0, false)

	// nid is ignored for art: only the page number (sid) matters.
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 1, 2, 99, true)

	// id=3: all page fields NULL/empty -> 0 pages.
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 3, 1, 0, false)

	// Missing art row -> false.
	mustExist(t, svc, unlock.MidArt, unlock.DimensionView, 999, 1, 0, false)
}

// testVodPlayDownRouting verifies the core cross-module routing: vod:play is
// wired to vod_play_url and vod:down to vod_down_url, and the two never share
// a table (the distinct seed rows make a mis-wiring observable).
func testVodPlayDownRouting(t *testing.T) {
	_, a := newFixture(t)
	play := a.ServiceFor(unlock.MidVod, unlock.DimensionPlay, perEpisodeType())
	down := a.ServiceFor(unlock.MidVod, unlock.DimensionDown, perEpisodeType())

	// play consults vod_play_url.
	mustExist(t, play, unlock.MidVod, unlock.DimensionPlay, 100, 1, 1, true)
	mustExist(t, play, unlock.MidVod, unlock.DimensionPlay, 100, 1, 2, true)
	mustExist(t, play, unlock.MidVod, unlock.DimensionPlay, 100, 1, 3, false) // only down has (100,1,3)
	mustExist(t, play, unlock.MidVod, unlock.DimensionPlay, 100, 2, 1, true)
	mustExist(t, play, unlock.MidVod, unlock.DimensionPlay, 101, 2, 1, true)

	// down consults vod_down_url.
	mustExist(t, down, unlock.MidVod, unlock.DimensionDown, 100, 1, 1, true)
	mustExist(t, down, unlock.MidVod, unlock.DimensionDown, 100, 1, 3, true)
	mustExist(t, down, unlock.MidVod, unlock.DimensionDown, 100, 1, 2, false) // only play has (100,1,2)
	mustExist(t, down, unlock.MidVod, unlock.DimensionDown, 100, 2, 1, false) // down has no sid=2 for vod 100
}

// testMangaChapterExistence verifies the manga branch of the real adapter over
// manga_chapter, including the sid<1 / nid<1 short-circuits.
func testMangaChapterExistence(t *testing.T) {
	_, a := newFixture(t)
	svc := a.ServiceFor(unlock.MidManga, unlock.DimensionView, perEpisodeType())

	mustExist(t, svc, unlock.MidManga, unlock.DimensionView, 200, 1, 1, true)
	mustExist(t, svc, unlock.MidManga, unlock.DimensionView, 200, 1, 2, true)
	mustExist(t, svc, unlock.MidManga, unlock.DimensionView, 200, 2, 5, true)
	mustExist(t, svc, unlock.MidManga, unlock.DimensionView, 200, 2, 6, false)

	// sid<1 / nid<1 short-circuit before any table is consulted.
	mustExist(t, svc, unlock.MidManga, unlock.DimensionView, 200, 0, 1, false)
	mustExist(t, svc, unlock.MidManga, unlock.DimensionView, 200, 1, 0, false)
}

// testWholeContentBypass verifies that a whole-content Service (and vod:view,
// which is never per-episode) bypasses the wired adapter entirely: a coordinate
// with no backing row still passes.
func testWholeContentBypass(t *testing.T) {
	_, a := newFixture(t)

	svc := a.ServiceFor(unlock.MidVod, unlock.DimensionPlay, wholeType())
	mustExist(t, svc, unlock.MidVod, unlock.DimensionPlay, 100, 1, 999, true)

	perEp := a.ServiceFor(unlock.MidVod, unlock.DimensionView, perEpisodeType())
	mustExist(t, perEp, unlock.MidVod, unlock.DimensionView, 100, 7, 8, true)
}

// testPerEpisodeScopeVerdict composes the read-only pre-unlock decision an
// integrator performs over a real episode row: resolve the price, normalize the
// coordinate and check its existence against the live table — all through the
// wired Service.
func testPerEpisodeScopeVerdict(t *testing.T) {
	_, a := newFixture(t)
	svc := a.ServiceFor(unlock.MidVod, unlock.DimensionPlay, perEpisodeType())

	// A per-episode vod whose play dimension prices from points_play.
	row := unlock.PriceRow{Points: 100, PointsPlay: 30, PointsDown: 40}

	if got := svc.ResolvePrice(unlock.MidVod, unlock.DimensionPlay, row); got != 30 {
		t.Fatalf("ResolvePrice(vod, play) = %d, want 30", got)
	}
	if s, n := svc.Coordinates(unlock.MidVod, unlock.DimensionPlay, 1, 2); s != 1 || n != 2 {
		t.Fatalf("Coordinates(vod, play, 1, 2) = (%d,%d), want (1,2)", s, n)
	}
	// (100,1,2) exists in the real vod_play_url table -> purchasable.
	mustExist(t, svc, unlock.MidVod, unlock.DimensionPlay, 100, 1, 2, true)

	// A coordinate absent from vod_play_url blocks the unlock.
	mustExist(t, svc, unlock.MidVod, unlock.DimensionPlay, 100, 1, 99, false)
}
