package annex

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	jobannex "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// annexSchemaDDL is the SQLite-compatible rendering of the v11 annex table (the
// production MySQL DDL lives in service/jobs/annex migrations.go). The nullable
// columns hash/mid/rid/created_at mirror v11's NULL semantics.
var annexSchemaDDL = []string{
	`CREATE TABLE annex (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		disk TEXT NOT NULL DEFAULT 'oss',
		path TEXT NOT NULL DEFAULT '',
		hash TEXT,
		size INTEGER NOT NULL DEFAULT 0,
		mime TEXT NOT NULL DEFAULT '',
		ext TEXT NOT NULL DEFAULT '',
		original_name TEXT NOT NULL DEFAULT '',
		mid INTEGER,
		rid INTEGER,
		created_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_hash ON annex (hash)`,
	`CREATE INDEX idx_path ON annex (path)`,
	`CREATE INDEX idx_mid_rid ON annex (mid, rid)`,
	`CREATE INDEX idx_mid_created ON annex (mid, created_at)`,
}

func openAnnexTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "annex.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, s := range annexSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create annex schema (%q): %v", s, err)
		}
	}
	return db
}

// seedRows inserts the given records directly via the lister's db (the GormLister
// is read-only), returning them with their assigned ids in the same order.
func seedRows(t *testing.T, db *gorm.DB, rows ...jobannex.Record) []jobannex.Record {
	t.Helper()
	out := make([]jobannex.Record, 0, len(rows))
	for _, r := range rows {
		row := annexRow{
			Disk:         r.Disk,
			Path:         r.Path,
			Size:         r.Size,
			MIME:         r.MIME,
			Ext:          r.Ext,
			OriginalName: r.OriginalName,
		}
		if r.Hash != "" {
			row.Hash = &r.Hash
		}
		if r.MID != jobannex.MidNone {
			row.MID = &r.MID
		}
		if r.RID != 0 {
			row.RID = &r.RID
		}
		if !r.CreatedAt.IsZero() {
			s := r.CreatedAt.Format(createdLayout)
			row.CreatedAt = &s
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed row %q: %v", r.Path, err)
		}
		r.ID = row.ID
		out = append(out, r)
	}
	return out
}

// TestGormListerPaginatesAndFiltersByMidRid is the acceptance "分页按 mid/rid
// 过滤" over the production GormLister: mid and rid filters narrow the result,
// pagination caps the page, total is the filtered count, and rows come back id
// descending (v11 adminList order('id','desc')).
func TestGormListerPaginatesAndFiltersByMidRid(t *testing.T) {
	db := openAnnexTestDB(t)
	lister := NewGormLister(db)
	ctx := context.Background()

	seedRows(t, db,
		jobannex.Record{Disk: "s3", Path: "p1", Hash: "h1", Size: 1, MIME: "t", Ext: "txt", MID: jobannex.MidVod, RID: 5, CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p2", Hash: "h2", Size: 1, MIME: "t", Ext: "txt", MID: jobannex.MidVod, RID: 6, CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p3", Hash: "h3", Size: 1, MIME: "t", Ext: "txt", MID: jobannex.MidArt, RID: 5, CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p4", Hash: "h4", Size: 1, MIME: "t", Ext: "txt", MID: jobannex.MidNone, RID: 0, CreatedAt: fixedNow},
	)

	mid := int32(jobannex.MidVod)
	rows, total, err := lister.List(ctx, ListFilter{MID: &mid}, 1, 100)
	if err != nil {
		t.Fatalf("List(mid): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("mid filter: total=%d rows=%d, want 2/2", total, len(rows))
	}
	for _, r := range rows {
		if r.MID != jobannex.MidVod {
			t.Fatalf("mid filter leaked row %+v", r)
		}
	}

	rid := int64(5)
	rows, total, err = lister.List(ctx, ListFilter{RID: &rid}, 1, 100)
	if err != nil {
		t.Fatalf("List(rid): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("rid filter: total=%d rows=%d, want 2/2", total, len(rows))
	}

	// Combined mid+rid narrows to one row.
	rows, total, err = lister.List(ctx, ListFilter{MID: &mid, RID: &rid}, 1, 100)
	if err != nil {
		t.Fatalf("List(mid+rid): %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Path != "p1" {
		t.Fatalf("mid+rid filter: total=%d rows=%v, want 1/p1", total, rows)
	}
}

func TestGormListerPaginatesIdDescending(t *testing.T) {
	db := openAnnexTestDB(t)
	lister := NewGormLister(db)
	ctx := context.Background()

	seedRows(t, db,
		jobannex.Record{Disk: "s3", Path: "a", Hash: "h1", Size: 1, MIME: "t", Ext: "txt", CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "b", Hash: "h2", Size: 1, MIME: "t", Ext: "txt", CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "c", Hash: "h3", Size: 1, MIME: "t", Ext: "txt", CreatedAt: fixedNow},
	)

	rows, total, err := lister.List(ctx, ListFilter{}, 1, 2)
	if err != nil {
		t.Fatalf("List page 1: %v", err)
	}
	if total != 3 || len(rows) != 2 {
		t.Fatalf("page 1: total=%d rows=%d, want 3/2", total, len(rows))
	}
	if rows[0].Path != "c" || rows[1].Path != "b" {
		t.Fatalf("page 1 order = %v/%v, want c/b (id DESC)", rows[0].Path, rows[1].Path)
	}

	rows, _, err = lister.List(ctx, ListFilter{}, 2, 2)
	if err != nil {
		t.Fatalf("List page 2: %v", err)
	}
	if len(rows) != 1 || rows[0].Path != "a" {
		t.Fatalf("page 2 = %v, want [a]", rows)
	}
}

func TestGormListerReferencedExtKeywordTypeFilters(t *testing.T) {
	db := openAnnexTestDB(t)
	lister := NewGormLister(db)
	ctx := context.Background()

	seedRows(t, db,
		jobannex.Record{Disk: "s3", Path: "uploads/cover.jpg", Hash: "h1", Size: 1, MIME: "image/jpeg", Ext: "jpg", OriginalName: "Cover.jpg", MID: jobannex.MidVod, RID: 1, CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "uploads/movie.mp4", Hash: "h2", Size: 1, MIME: "video/mp4", Ext: "mp4", OriginalName: "movie.mp4", MID: jobannex.MidNone, RID: 0, CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "uploads/legacy.jpg", Hash: "", Size: 1, MIME: "image/jpeg", Ext: "jpg", OriginalName: "legacy", MID: jobannex.MidLegacyUpload, RID: 0, CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "uploads/100percent.txt", Hash: "h3", Size: 1, MIME: "text/plain", Ext: "txt", OriginalName: "100%percent", MID: jobannex.MidNone, RID: 0, CreatedAt: fixedNow},
	)

	// referenced=1 → mid IS NOT NULL (includes LegacyUpload=37).
	ref := true
	rows, total, err := lister.List(ctx, ListFilter{Referenced: &ref}, 1, 100)
	if err != nil {
		t.Fatalf("List(referenced): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("referenced=1: total=%d rows=%d, want 2/2", total, len(rows))
	}

	// referenced=0 → mid IS NULL (only the two unreferenced rows).
	ref = false
	rows, total, err = lister.List(ctx, ListFilter{Referenced: &ref}, 1, 100)
	if err != nil {
		t.Fatalf("List(unreferenced): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("referenced=0: total=%d rows=%d, want 2/2", total, len(rows))
	}

	// ext filter.
	ext := "mp4"
	rows, total, err = lister.List(ctx, ListFilter{Ext: &ext}, 1, 100)
	if err != nil {
		t.Fatalf("List(ext): %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Ext != "mp4" {
		t.Fatalf("ext filter: total=%d rows=%v, want mp4", total, rows)
	}

	// type filter: image → jpg/jpeg/png/gif/webp only.
	typ := "image"
	rows, total, err = lister.List(ctx, ListFilter{Type: &typ}, 1, 100)
	if err != nil {
		t.Fatalf("List(type=image): %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("type=image: total=%d rows=%d, want 2/2", total, len(rows))
	}

	// keyword filter matches literally (the "100%" row's original_name contains
	// a literal % that must not act as a wildcard).
	kw := "100%percent"
	rows, total, err = lister.List(ctx, ListFilter{Keyword: &kw}, 1, 100)
	if err != nil {
		t.Fatalf("List(keyword): %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Path != "uploads/100percent.txt" {
		t.Fatalf("keyword filter: total=%d rows=%v, want the 100%% row", total, rows)
	}
}

// TestGormListerKeywordSQLUsesPortableEscape locks the MySQL-8.4 P1 fix: the
// keyword filter must issue `ESCAPE '!'`, never `ESCAPE '\'` (which MySQL 8.4
// rejects as a 1064 syntax error inside a string literal), and must escape the
// LIKE wildcards %/_ and the escape char ! as literals.
func TestGormListerKeywordSQLUsesPortableEscape(t *testing.T) {
	db := openAnnexTestDB(t)
	lister := NewGormLister(db)

	kw := "a!b%c_d"
	sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return lister.applyFilters(tx.Model(&annexRow{}), ListFilter{Keyword: &kw}).Find(&[]annexRow{})
	})
	for _, frag := range []string{"LIKE", "ESCAPE '!'"} {
		if !strings.Contains(sql, frag) {
			t.Fatalf("keyword SQL missing %q: %s", frag, sql)
		}
	}
	if strings.Contains(sql, "ESCAPE '\\'") {
		t.Fatalf("keyword SQL must not use the backslash escape (MySQL 8.4 1064): %s", sql)
	}
}

// TestGormListerKeywordMatchesLiterals locks the escape semantics: `%`/`_`/`!`
// and a literal backslash are matched literally under ESCAPE '!', never as
// wildcards (the SQLite regression for the MySQL-8.4 escape fix).
func TestGormListerKeywordMatchesLiterals(t *testing.T) {
	db := openAnnexTestDB(t)
	lister := NewGormLister(db)
	ctx := context.Background()

	seedRows(t, db,
		jobannex.Record{Disk: "s3", Path: "p/pct%", Hash: "h1", Size: 1, MIME: "t", Ext: "txt", OriginalName: "one", CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p/und_", Hash: "h2", Size: 1, MIME: "t", Ext: "txt", OriginalName: "two", CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p/bang!", Hash: "h3", Size: 1, MIME: "t", Ext: "txt", OriginalName: "three", CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p/back\\slash", Hash: "h4", Size: 1, MIME: "t", Ext: "txt", OriginalName: "four", CreatedAt: fixedNow},
		jobannex.Record{Disk: "s3", Path: "p/plainXplain", Hash: "h5", Size: 1, MIME: "t", Ext: "txt", OriginalName: "five", CreatedAt: fixedNow},
	)

	for _, tc := range []struct{ kw, wantPath string }{
		{"pct%", "p/pct%"},
		{"und_", "p/und_"},
		{"bang!", "p/bang!"},
		{"back\\slash", "p/back\\slash"},
	} {
		rows, total, err := lister.List(ctx, ListFilter{Keyword: &tc.kw}, 1, 100)
		if err != nil {
			t.Fatalf("keyword %q: %v", tc.kw, err)
		}
		if total != 1 || len(rows) != 1 || rows[0].Path != tc.wantPath {
			t.Fatalf("keyword %q: total=%d rows=%v, want %s", tc.kw, total, rows, tc.wantPath)
		}
	}

	// A nonexistent literal returns zero rows (no wildcard expansion).
	kw := "no_such_literal!"
	rows, total, err := lister.List(ctx, ListFilter{Keyword: &kw}, 1, 100)
	if err != nil {
		t.Fatalf("keyword %q: %v", kw, err)
	}
	if total != 0 || len(rows) != 0 {
		t.Fatalf("keyword %q: total=%d rows=%d, want 0/0", kw, total, len(rows))
	}
}

func TestGormListerNullMapping(t *testing.T) {
	db := openAnnexTestDB(t)
	lister := NewGormLister(db)
	ctx := context.Background()

	seeded := seedRows(t, db,
		jobannex.Record{Disk: "s3", Path: "p1", Hash: "", Size: 1, MIME: "", Ext: "", MID: jobannex.MidNone, RID: 0, CreatedAt: fixedNow},
	)
	rows, total, err := lister.List(ctx, ListFilter{}, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("total=%d rows=%d, want 1/1", total, len(rows))
	}
	r := rows[0]
	if r.Hash != "" || r.MID != jobannex.MidNone || r.RID != 0 {
		t.Fatalf("NULL not folded back: %+v", r)
	}
	if !r.CreatedAt.Equal(fixedNow) {
		t.Fatalf("CreatedAt = %v, want %v", r.CreatedAt, fixedNow)
	}
	if r.ID != seeded[0].ID {
		t.Fatalf("ID = %d, want %d", r.ID, seeded[0].ID)
	}
}
