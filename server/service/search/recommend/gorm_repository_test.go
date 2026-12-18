// GormRepository adapter tests. They exercise the production recommend
// GormRepository (the vod/art/manga LEFT JOIN content_quality_score +
// user_profile.prefer_types replacement for the in-memory memRepo) against an
// isolated temp-file SQLite database whose content_quality_score / user_profile
// / vod / art / manga tables are created from hand-built DDL mirroring the
// merged v11 migrations. `_txlock=immediate` makes writes serialise under
// SQLite; all data is synthetic and lives in t.TempDir() — no MySQL, network or
// real data is involved.
//
// The acceptance surface mirrors 04-search.md A5 + G06 (TestD04):
//   - G06: guest (no profile) → quality-score popular ranking; a member with a
//     profile → prefer_types Top-N; an invalid mid stays validation_failed
//     (422);
//   - the per-module extras v11 formatItem needs — vod year/area/duration,
//     art/manga author (+ remarks), manga serial — are backfilled on the
//     candidates.
package recommend

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// recommendDDL is the minimal synthetic schema for the GormRepository tests,
// mirroring the merged v11 column shapes the adapter reads. content_quality_score
// is reduced to (mid, rid, total_score); user_profile to (user_id, prefer_types);
// vod/art/manga carry the visibility columns plus each module's formatItem
// extras.
var recommendDDL = []string{
	`CREATE TABLE content_quality_score (
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		total_score REAL NOT NULL DEFAULT 0,
		PRIMARY KEY (mid, rid)
	)`,
	`CREATE TABLE user_profile (
		user_id INTEGER PRIMARY KEY,
		prefer_types TEXT
	)`,
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY,
		type_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		recycled_at DATETIME,
		name TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '',
		score REAL NOT NULL DEFAULT 0,
		year INTEGER NOT NULL DEFAULT 0,
		area TEXT NOT NULL DEFAULT '',
		duration TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE art (
		id INTEGER PRIMARY KEY,
		type_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		recycled_at DATETIME,
		name TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '',
		score REAL NOT NULL DEFAULT 0,
		remarks TEXT NOT NULL DEFAULT '',
		author TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE manga (
		id INTEGER PRIMARY KEY,
		type_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		recycled_at DATETIME,
		name TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '',
		score REAL NOT NULL DEFAULT 0,
		remarks TEXT NOT NULL DEFAULT '',
		author TEXT NOT NULL DEFAULT '',
		serial TEXT NOT NULL DEFAULT '0'
	)`,
}

// openRecommendDB opens a temp-file SQLite DB and creates the v11-shaped tables
// from the hand-built DDL above.
func openRecommendDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.TempDir() + "/recommend.db" + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, stmt := range recommendDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

// seedQuality inserts one content_quality_score row.
func seedQuality(t *testing.T, db *gorm.DB, mid, rid int, total float64) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO content_quality_score (mid, rid, total_score) VALUES (?, ?, ?)`,
		mid, rid, total,
	).Error; err != nil {
		t.Fatalf("seed quality (%d,%d): %v", mid, rid, err)
	}
}

// TestD04G06RecommendGormRepository is the domain-entry test for this adapter:
// the production GormRepository (not the in-memory memRepo) drives
// Service.List, so the guest popular ranking, the member prefer_types Top-N,
// the invalid-mid 422 and the per-module extras are all observed against the
// real SQLite tables.
func TestD04G06RecommendGormRepository(t *testing.T) {
	db := openRecommendDB(t)
	repo := NewGormRepository(db)
	svc := New(repo)
	ctx := context.Background()

	// vod rows: type 101 preferred, type 202 non-preferred, one invisible.
	seedVodRow(t, db, 1, 101, 1, nil, "pref-low", 40, 2024, "大陆", "45分钟", "已完结")
	seedVodRow(t, db, 2, 101, 1, nil, "pref-high", 70, 2025, "香港", "90分钟", "更新至第2集")
	seedVodRow(t, db, 3, 202, 1, nil, "non-pref", 99, 2023, "美国", "120分钟", "完结")
	seedVodRow(t, db, 4, 1, 0, nil, "draft", 999, 2026, "日本", "60分钟", "未上架")
	seedQuality(t, db, MIDVod, 1, 40)
	seedQuality(t, db, MIDVod, 2, 70)
	seedQuality(t, db, MIDVod, 3, 99)
	seedQuality(t, db, MIDVod, 4, 999)

	// member 7 prefers type 101 only.
	seedProfile(t, db, 7, `[{"type_id":101,"w":1}]`)

	t.Run("guest_popular_quality_ranking", func(t *testing.T) {
		got, err := svc.List(ctx, nil, 12, MIDVod)
		if err != nil {
			t.Fatalf("List(guest) error = %v", err)
		}
		ids := itemIDs(got)
		if want := []int32{3, 2, 1}; !equalInt32(ids, want) {
			t.Fatalf("List(guest) ids = %v, want %v (质量分热门榜，不可见内容不返回)", ids, want)
		}
		// The extras survive to the Item the HTTP adapter serializes.
		if got[0].ID != 3 || got[0].Year != 2023 || got[0].Area != "美国" ||
			got[0].Duration != "120分钟" || got[0].Remarks != "完结" {
			t.Fatalf("List(guest)[0] = %+v, want vod extras (year/area/duration/remarks) backfilled", got[0])
		}
	})

	t.Run("member_prefer_types_top_n", func(t *testing.T) {
		uid := int64(7)
		got, err := svc.List(ctx, &uid, 12, MIDVod)
		if err != nil {
			t.Fatalf("List(member) error = %v", err)
		}
		if ids := itemIDs(got); !equalInt32(ids, []int32{2, 1}) {
			t.Fatalf("List(member) ids = %v, want [2 1] (prefer_types Top-N, 排除非偏好分类)", ids)
		}
	})

	t.Run("mid_invalid_422_unchanged", func(t *testing.T) {
		for _, mid := range []int{0, 3, 99, -1} {
			if _, err := svc.List(ctx, nil, 12, mid); Code(err) != CodeValidationFailed {
				t.Fatalf("List(mid=%d) err = %v, want validation_failed (422 不变)", mid, err)
			}
		}
	})
}

// TestGormRepositoryCandidatesBackfillAndLeftJoin covers the per-module extras
// and the LEFT JOIN NULL total_score semantics directly on Candidates.
func TestGormRepositoryCandidatesBackfillAndLeftJoin(t *testing.T) {
	db := openRecommendDB(t)
	repo := NewGormRepository(db)
	ctx := context.Background()

	seedArtRow(t, db, 10, 5, 1, nil, "文章", 8.5, "备注A", "作者甲")
	seedQuality(t, db, MIDArt, 10, 55.5)

	seedMangaRow(t, db, 20, 6, 1, nil, "漫画", 9.1, "更新至12话", "作者乙", "更新至12话")
	seedQuality(t, db, MIDManga, 20, 90)

	// A vod WITHOUT a content_quality_score row: LEFT JOIN must surface it with
	// TotalScore 0 (not drop it, and not error on the NULL total_score).
	seedVodRow(t, db, 30, 7, 1, nil, "无分片", 0, 2022, "大陆", "30分钟", "无")
	// And a vod WITH a score.
	seedVodRow(t, db, 31, 7, 1, nil, "有分片", 0, 2021, "大陆", "30分钟", "有")
	seedQuality(t, db, MIDVod, 31, 10)

	t.Run("vod_extras", func(t *testing.T) {
		cands, err := repo.Candidates(ctx, MIDVod, nil)
		if err != nil {
			t.Fatalf("Candidates(vod): %v", err)
		}
		byID := candidatesByID(cands)
		c := byID[31]
		if c.Year != 2021 || c.Area != "大陆" || c.Duration != "30分钟" || c.Remarks != "有" {
			t.Fatalf("vod candidate = %+v, want year/area/duration/remarks backfilled", c)
		}
		if c.Author != "" || c.Serial != "" {
			t.Fatalf("vod candidate has author/serial %q/%q, want empty (vod 无这两列)", c.Author, c.Serial)
		}
	})

	t.Run("art_extras", func(t *testing.T) {
		cands, err := repo.Candidates(ctx, MIDArt, nil)
		if err != nil {
			t.Fatalf("Candidates(art): %v", err)
		}
		c := candidatesByID(cands)[10]
		if c.Author != "作者甲" || c.Remarks != "备注A" {
			t.Fatalf("art candidate = %+v, want author/remarks backfilled", c)
		}
		if c.Year != 0 || c.Area != "" || c.Duration != "" || c.Serial != "" {
			t.Fatalf("art candidate has vod/manga-only extras %+v, want zero", c)
		}
	})

	t.Run("manga_extras", func(t *testing.T) {
		cands, err := repo.Candidates(ctx, MIDManga, nil)
		if err != nil {
			t.Fatalf("Candidates(manga): %v", err)
		}
		c := candidatesByID(cands)[20]
		if c.Author != "作者乙" || c.Serial != "更新至12话" || c.Remarks != "更新至12话" {
			t.Fatalf("manga candidate = %+v, want author/serial/remarks backfilled", c)
		}
	})

	t.Run("left_join_null_total_score_is_zero", func(t *testing.T) {
		cands, err := repo.Candidates(ctx, MIDVod, nil)
		if err != nil {
			t.Fatalf("Candidates(vod): %v", err)
		}
		byID := candidatesByID(cands)
		if _, ok := byID[30]; !ok {
			t.Fatalf("candidate 30 (no quality row) missing, want LEFT JOIN to keep it")
		}
		if byID[30].TotalScore != 0 {
			t.Fatalf("candidate 30 TotalScore = %v, want 0 (LEFT JOIN NULL → 0)", byID[30].TotalScore)
		}
		if byID[31].TotalScore != 10 {
			t.Fatalf("candidate 31 TotalScore = %v, want 10", byID[31].TotalScore)
		}
	})

	t.Run("type_filter_and_recycled_flag", func(t *testing.T) {
		recycled := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		seedVodRow(t, db, 40, 99, 1, &recycled, "回收片", 0, 2020, "大陆", "30分钟", "回收")
		seedQuality(t, db, MIDVod, 40, 50)

		cands, err := repo.Candidates(ctx, MIDVod, []int16{99})
		if err != nil {
			t.Fatalf("Candidates(vod, type 99): %v", err)
		}
		if len(cands) != 1 || cands[0].ID != 40 {
			t.Fatalf("Candidates(type 99) = %+v, want only id 40", cands)
		}
		// The adapter returns the raw row (visibility is the service's job);
		// RecycledAt must be populated so VisibleTopN can exclude it.
		if cands[0].RecycledAt == nil {
			t.Fatalf("candidate 40 RecycledAt = nil, want non-nil (raw row keeps the recycle flag)")
		}
		// The service-side filter then excludes the recycled row.
		if items := VisibleTopN(cands, 12); len(items) != 0 {
			t.Fatalf("VisibleTopN(recycled) = %+v, want empty", items)
		}
	})
}

// TestGormRepositoryPreferTypeIDs covers the positive and negative branches of
// user_profile.prefer_types parsing.
func TestGormRepositoryPreferTypeIDs(t *testing.T) {
	db := openRecommendDB(t)
	repo := NewGormRepository(db)
	ctx := context.Background()

	t.Run("valid_json_dedupe_and_positive_only", func(t *testing.T) {
		seedProfile(t, db, 1, `[{"type_id":10,"w":0.5},{"type_id":10,"w":0.3},{"type_id":0,"w":0.1},{"type_id":20,"w":0.4}]`)
		got, err := repo.PreferTypeIDs(ctx, 1)
		if err != nil {
			t.Fatalf("PreferTypeIDs: %v", err)
		}
		if want := []int16{10, 20}; !equalInt16(got, want) {
			t.Fatalf("PreferTypeIDs = %v, want %v (去重 + 跳过非正 type_id)", got, want)
		}
	})

	t.Run("non_object_entry_skipped", func(t *testing.T) {
		seedProfile(t, db, 2, `[{"type_id":30},"junk",{"type_id":40}]`)
		got, err := repo.PreferTypeIDs(ctx, 2)
		if err != nil {
			t.Fatalf("PreferTypeIDs: %v", err)
		}
		if want := []int16{30, 40}; !equalInt16(got, want) {
			t.Fatalf("PreferTypeIDs = %v, want %v (非对象条目跳过)", got, want)
		}
	})

	t.Run("no_profile_row_empty", func(t *testing.T) {
		got, err := repo.PreferTypeIDs(ctx, 999)
		if err != nil {
			t.Fatalf("PreferTypeIDs: %v", err)
		}
		if got != nil && len(got) != 0 {
			t.Fatalf("PreferTypeIDs(no row) = %v, want empty", got)
		}
	})

	t.Run("null_and_invalid_json_empty", func(t *testing.T) {
		// Explicit NULL.
		if err := db.Exec(`INSERT INTO user_profile (user_id, prefer_types) VALUES (?, NULL)`, 6).Error; err != nil {
			t.Fatalf("seed null profile: %v", err)
		}
		seedProfile(t, db, 3, `not-json`)
		seedProfile(t, db, 4, `{"type_id":1}`) // object, not array
		seedProfile(t, db, 5, ``)              // empty string
		for _, id := range []int64{3, 4, 5, 6} {
			got, err := repo.PreferTypeIDs(ctx, id)
			if err != nil {
				t.Fatalf("PreferTypeIDs(%d): %v", id, err)
			}
			if got != nil && len(got) != 0 {
				t.Fatalf("PreferTypeIDs(%d) = %v, want empty (null/非数组)", id, got)
			}
		}
	})
}

// TestGormRepositoryErrorPropagation is the fault-injection negative case: a
// storage failure must surface as an error (mapping to an internal 500 at the
// HTTP layer), never as a silent empty list that would fake a passing popular
// fallback. Dropping the backing table is the reversible injection.
func TestGormRepositoryErrorPropagation(t *testing.T) {
	db := openRecommendDB(t)
	repo := NewGormRepository(db)
	ctx := context.Background()

	if err := db.Exec(`DROP TABLE vod`).Error; err != nil {
		t.Fatalf("drop vod: %v", err)
	}
	if _, err := repo.Candidates(ctx, MIDVod, nil); err == nil {
		t.Fatal("Candidates after DROP TABLE = nil error, want a propagated DB error")
	}

	if err := db.Exec(`DROP TABLE user_profile`).Error; err != nil {
		t.Fatalf("drop user_profile: %v", err)
	}
	if _, err := repo.PreferTypeIDs(ctx, 1); err == nil {
		t.Fatal("PreferTypeIDs after DROP TABLE = nil error, want a propagated DB error")
	}
}

func seedVodRow(t *testing.T, db *gorm.DB, id, typeID, status int, recycledAt *time.Time, name string, score float64, year int, area, duration, remarks string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO vod (id, type_id, status, recycled_at, name, pic, score, year, area, duration, remarks)
		 VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?)`,
		id, typeID, status, recycledAt, name, score, year, area, duration, remarks,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

func seedArtRow(t *testing.T, db *gorm.DB, id, typeID, status int, recycledAt *time.Time, name string, score float64, remarks, author string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO art (id, type_id, status, recycled_at, name, pic, score, remarks, author)
		 VALUES (?, ?, ?, ?, ?, '', ?, ?, ?)`,
		id, typeID, status, recycledAt, name, score, remarks, author,
	).Error; err != nil {
		t.Fatalf("seed art %d: %v", id, err)
	}
}

func seedMangaRow(t *testing.T, db *gorm.DB, id, typeID, status int, recycledAt *time.Time, name string, score float64, remarks, author, serial string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO manga (id, type_id, status, recycled_at, name, pic, score, remarks, author, serial)
		 VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, ?)`,
		id, typeID, status, recycledAt, name, score, remarks, author, serial,
	).Error; err != nil {
		t.Fatalf("seed manga %d: %v", id, err)
	}
}

func seedProfile(t *testing.T, db *gorm.DB, userID int64, preferTypes string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO user_profile (user_id, prefer_types) VALUES (?, ?)`,
		userID, preferTypes,
	).Error; err != nil {
		t.Fatalf("seed profile %d: %v", userID, err)
	}
}

func itemIDs(items []Item) []int32 {
	ids := make([]int32, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids
}

func candidatesByID(cands []Candidate) map[int32]Candidate {
	m := make(map[int32]Candidate, len(cands))
	for _, c := range cands {
		m[c.ID] = c
	}
	return m
}

func equalInt32(a, b []int32) bool {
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

func equalInt16(a, b []int16) bool {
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
