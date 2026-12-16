// GormRepository adapter tests. They exercise the production
// contentqualitystore.GormRepository (the content_quality_score-table
// replacement for MemoryRepository) against an isolated temp-file SQLite
// database whose content_quality_score / vod / art / manga tables are created
// from hand-built DDL mirroring the merged v11 migrations
// (20260920000401_create_content_quality_score_table.php +
// 20261010190001_add_v10_scores_to_content_quality_score.php). `_txlock=immediate`
// makes writes serialise under SQLite; all data is synthetic and lives in
// t.TempDir() — no MySQL, network or real data is involved.
//
// The acceptance surface mirrors domains/02-vod.md A9 + G07: List / Distribution
// / Detail read the real (SQLite-backed) table and MarkRecommend confirms
// without any write; Names resolves vod/art/manga names in one IN query per mid.
package contentqualitystore

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/contentquality"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/quality"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// contentQualityDDL is the minimal synthetic schema for the GormRepository
// tests, mirroring the merged v11 column shapes. total_score and the v10
// score_* are decimal(5,2) (stored as REAL under SQLite); the six diagnostic
// sub-scores and is_cold_start are unsigned tinyint (INTEGER); ai_score is the
// nullable unsigned tinyint. vod/art/manga are reduced to the (id, name)
// columns the attachNames lookup reads.
var contentQualityDDL = []string{
	`CREATE TABLE content_quality_score (
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		score_completeness INTEGER NOT NULL DEFAULT 0,
		score_blurb INTEGER NOT NULL DEFAULT 0,
		score_cover INTEGER NOT NULL DEFAULT 0,
		score_resource INTEGER NOT NULL DEFAULT 0,
		score_duplicate INTEGER NOT NULL DEFAULT 0,
		score_audit INTEGER NOT NULL DEFAULT 0,
		total_score REAL NOT NULL DEFAULT 0,
		score_behavior REAL NOT NULL DEFAULT 0,
		score_interact REAL NOT NULL DEFAULT 0,
		score_complete REAL NOT NULL DEFAULT 0,
		score_fresh REAL NOT NULL DEFAULT 0,
		is_cold_start INTEGER NOT NULL DEFAULT 0,
		ai_score INTEGER,
		ai_score_updated_at TEXT,
		computed_at TEXT,
		created_at TEXT,
		updated_at TEXT,
		PRIMARY KEY (mid, rid)
	)`,
	`CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE art (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE manga (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
}

// openContentQualityDB opens a temp-file SQLite DB and creates the v11-shaped
// tables from the hand-built DDL above.
func openContentQualityDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.TempDir() + "/content_quality.db" + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, stmt := range contentQualityDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

// scoreRow is the raw insert shape for content_quality_score (column order
// pinned; timestamps left NULL like the v11 default).
func seedScore(t *testing.T, db *gorm.DB, mid uint8, rid uint32, total float64, cold uint8, completeness uint8) {
	t.Helper()
	err := db.Exec(
		`INSERT INTO content_quality_score
			(mid, rid, score_completeness, total_score, is_cold_start)
		 VALUES (?, ?, ?, ?, ?)`,
		mid, rid, completeness, total, cold,
	).Error
	if err != nil {
		t.Fatalf("seed score (%d,%d): %v", mid, rid, err)
	}
}

func seedName(t *testing.T, db *gorm.DB, table string, id uint32, name string) {
	t.Helper()
	if err := db.Exec("INSERT INTO "+table+" (id, name) VALUES (?, ?)", id, name).Error; err != nil {
		t.Fatalf("seed %s %d: %v", table, id, err)
	}
}

func midp(m int) *int { return &m }

// TestD02G07ContentQualityGormReadsAndMarkRecommendNoWrite is the domain-entry
// test for this adapter: the three read operations resolve against the real
// SQLite tables and MarkRecommend confirms without mutating storage.
func TestD02G07ContentQualityGormReadsAndMarkRecommendNoWrite(t *testing.T) {
	db := openContentQualityDB(t)
	repo := NewGormRepository(db)
	svc := contentquality.New(repo)
	ctx := context.Background()

	seedName(t, db, "vod", 11, "影片甲")
	seedName(t, db, "art", 22, "文章乙")
	seedName(t, db, "manga", 33, "漫画丙")
	// A vod row whose content was physically deleted: name must resolve to "".
	seedScore(t, db, quality.MIDVod, 11, 71.16, 0, 80)
	seedScore(t, db, quality.MIDVod, 12, 20, 1, 50) // cold start, deleted content
	seedScore(t, db, quality.MIDArt, 22, 55.5, 0, 60)
	seedScore(t, db, quality.MIDManga, 33, 90, 0, 100)

	// List reads the real table, filtered by mid (vod only).
	res, err := svc.ListRanking(ctx, contentquality.ListFilter{Mid: midp(quality.MIDVod)})
	if err != nil {
		t.Fatalf("ListRanking: %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("ListRanking total = %d, want 2 (vod rows only)", res.Total)
	}
	byRid := map[uint32]contentquality.Item{}
	for _, it := range res.Items {
		byRid[it.Rid] = it
	}
	if byRid[11].Name != "影片甲" {
		t.Fatalf("vod name = %q, want 影片甲", byRid[11].Name)
	}
	if byRid[12].Name != "" {
		t.Fatalf("deleted-content name = %q, want empty", byRid[12].Name)
	}

	// Distribution reads the real table over all mids (5 buckets).
	d, err := svc.Distribution(ctx, nil)
	if err != nil {
		t.Fatalf("Distribution: %v", err)
	}
	// vod 71.16→60-79, vod 20→20-39, art 55.5→40-59, manga 90→80-100.
	want := contentquality.Distribution{B0019: 0, B2039: 1, B4059: 1, B6079: 1, B80100: 1}
	if d != want {
		t.Fatalf("Distribution = %+v, want %+v", d, want)
	}

	// Detail reads the real table plus the name.
	got, err := svc.Detail(ctx, quality.MIDArt, 22)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if got.Name != "文章乙" || got.TotalScore != 55.5 || got.ScoreCompleteness != 60 {
		t.Fatalf("Detail = %+v, want art 22 with name 文章乙", got)
	}
	// A missing (mid, rid) is not_found.
	if _, err := svc.Detail(ctx, quality.MIDVod, 999); quality.ErrorCode(err) != quality.CodeNotFound {
		t.Fatalf("Detail(missing) code = %q, want not_found", quality.ErrorCode(err))
	}

	// MarkRecommend confirms without any write (issue #738).
	before := snapshotScoreRows(t, db)
	confirm, err := svc.MarkRecommend(ctx, quality.MIDVod, 11)
	if err != nil {
		t.Fatalf("MarkRecommend: %v", err)
	}
	if confirm != (quality.Confirm{Mid: quality.MIDVod, RID: 11}) {
		t.Fatalf("MarkRecommend = %+v, want {1 11}", confirm)
	}
	after := snapshotScoreRows(t, db)
	if before != after {
		t.Fatalf("MarkRecommend mutated storage:\nbefore=%v\nafter=%v", before, after)
	}
}

// TestNamesSingleInPerMid proves the attachNames contract: one IN query per mid
// (not N+1) by counting the SQL statements that hit the name tables while a
// ranking spans two mids.
func TestNamesSingleInPerMid(t *testing.T) {
	db := openContentQualityDB(t)
	repo := NewGormRepository(db)
	svc := contentquality.New(repo)

	seedName(t, db, "vod", 1, "v1")
	seedName(t, db, "vod", 2, "v2")
	seedName(t, db, "art", 3, "a3")
	seedScore(t, db, quality.MIDVod, 1, 10, 0, 0)
	seedScore(t, db, quality.MIDVod, 2, 20, 0, 0)
	seedScore(t, db, quality.MIDArt, 3, 30, 0, 0)

	nameQueries := countNameQueries(db)

	// A ranking over both mids must resolve names with exactly 2 name queries.
	res, err := svc.ListRanking(ctx0(), contentquality.ListFilter{})
	if err != nil {
		t.Fatalf("ListRanking: %v", err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(res.Items))
	}
	if n := nameQueries(); n != 2 {
		t.Fatalf("name-table queries = %d, want 2 (one IN per mid, not N+1)", n)
	}
}

// TestNamesUnknownMidAndDedupe covers the negative/edge branches: an unknown mid
// yields no names without error, and duplicate rids are collapsed into one IN
// value.
func TestNamesUnknownMidAndDedupe(t *testing.T) {
	db := openContentQualityDB(t)
	repo := NewGormRepository(db)
	ctx := context.Background()

	// Unknown mid: empty map, no error (v11 attachNames skips non-scored mids).
	got, err := repo.Names(ctx, 3, []int{1, 2})
	if err != nil {
		t.Fatalf("Names(unknown mid): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Names(unknown mid) = %v, want empty", got)
	}

	// Empty rids: empty map, no error.
	got, err = repo.Names(ctx, quality.MIDVod, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("Names(empty) = (%v, %v), want (empty, nil)", got, err)
	}

	// Duplicate rids resolve once; a missing content is absent from the map.
	seedName(t, db, "vod", 7, "seven")
	got, err = repo.Names(ctx, quality.MIDVod, []int{7, 7, 404})
	if err != nil {
		t.Fatalf("Names(dedupe): %v", err)
	}
	if len(got) != 1 || got[7] != "seven" {
		t.Fatalf("Names(dedupe) = %v, want {7:seven}", got)
	}
}

// TestGormRepositoryFindAndHasScoreRow exercises the two remaining Repository
// methods directly against the real table.
func TestGormRepositoryFindAndHasScoreRow(t *testing.T) {
	db := openContentQualityDB(t)
	repo := NewGormRepository(db)
	ctx := context.Background()

	seedScore(t, db, quality.MIDVod, 5, 40, 0, 70)

	if ok, err := repo.HasScoreRow(ctx, quality.MIDVod, 5); err != nil || !ok {
		t.Fatalf("HasScoreRow(existing) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := repo.HasScoreRow(ctx, quality.MIDVod, 6); err != nil || ok {
		t.Fatalf("HasScoreRow(missing) = (%v, %v), want (false, nil)", ok, err)
	}

	row, err := repo.Find(ctx, quality.MIDVod, 5)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row == nil || row.TotalScore != 40 || row.ScoreCompleteness != 70 {
		t.Fatalf("Find = %+v, want row (1,5) total 40 completeness 70", row)
	}
	row, err = repo.Find(ctx, quality.MIDVod, 999)
	if err != nil {
		t.Fatalf("Find(missing): %v", err)
	}
	if row != nil {
		t.Fatalf("Find(missing) = %+v, want nil", row)
	}
}

func ctx0() context.Context { return context.Background() }

// snapshotScoreRows returns every content_quality_score row plus its score
// columns as a string for before/after comparison (MarkRecommend must not
// write). It reads the full row, not just the key, so any mutation of any
// column is detected.
func snapshotScoreRows(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var rows []map[string]any
	if err := db.Table("content_quality_score").Order("mid, rid").Scan(&rows).Error; err != nil {
		t.Fatalf("snapshot rows: %v", err)
	}
	var sb strings.Builder
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("%v\n", r))
	}
	return sb.String()
}

// countNameQueries registers a query callback that counts SELECT statements
// referencing the vod/art/manga name tables, and returns a snapshot function.
func countNameQueries(db *gorm.DB) func() int {
	var (
		mu sync.Mutex
		n  int
	)
	db.Callback().Query().After("gorm:query").Register("contentqualitystore:count-name-query", func(tx *gorm.DB) {
		sql := strings.ToUpper(tx.Statement.SQL.String())
		for _, table := range []string{"VOD", "ART", "MANGA"} {
			if strings.Contains(sql, "FROM "+table) ||
				strings.Contains(sql, "FROM \""+table+"\"") ||
				strings.Contains(sql, "FROM `"+table+"`") {
				mu.Lock()
				n++
				mu.Unlock()
				return
			}
		}
	})
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}
