package suggestion

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	mysqldriver "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// contentTablesDDL is the minimal synthetic schema for the three content tables
// the adapter reads/writes (vod/art/manga), reduced to the columns the
// ai_suggestion slice touches (name/blurb/seo_title/seo_des/content/type_id/
// updated_at). All data is synthetic; the file lives in t.TempDir().
var contentTablesDDL = []string{
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '',
		seo_title TEXT NOT NULL DEFAULT '',
		seo_des TEXT NOT NULL DEFAULT '',
		content TEXT,
		type_id INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT
	)`,
	`CREATE TABLE art (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '',
		seo_title TEXT NOT NULL DEFAULT '',
		seo_des TEXT NOT NULL DEFAULT '',
		content TEXT,
		type_id INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT
	)`,
	`CREATE TABLE manga (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '',
		seo_title TEXT NOT NULL DEFAULT '',
		seo_des TEXT NOT NULL DEFAULT '',
		content TEXT,
		type_id INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT
	)`,
}

// openSQLite opens an in-memory-file SQLite db with the synthetic content + tag
// schema. _txlock=immediate makes a write transaction take the reserved lock up
// front, which turns SQLite's otherwise-deferred errors into busy waits and
// makes concurrent-transaction tests deterministic.
func openSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	return openSQLiteWithTagCollation(t, "")
}

// openSQLiteWithTagCollation is openSQLite with an explicit tag.name collation
// (e.g. "NOCASE") to emulate the production utf8mb4_0900_ai_ci name collation,
// which SQLite's BINARY default does not reproduce ("Solo"/"solo" would stay
// two distinct rows under BINARY, so the tag_id de-dup collapse would not
// happen).
func openSQLiteWithTagCollation(t *testing.T, nameCollation string) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "suggestion.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	for _, stmt := range contentTablesDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec content ddl: %v", err)
		}
	}
	for _, stmt := range tagTablesDDLFor(nameCollation) {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec tag ddl: %v", err)
		}
	}
	return db
}

// tagTablesDDLFor returns the minimal synthetic tag + content_tag schema (v11
// 20260910000003 taxonomy tables + 20260911000001 uk_slug), reduced to the
// columns the tag write-back touches. uk_name / uk_slug are the unique
// constraints the production GormTagSyncer resolves against. nameCollation,
// when non-empty, is applied to tag.name (e.g. "NOCASE").
func tagTablesDDLFor(nameCollation string) []string {
	nameType := "TEXT NOT NULL"
	if nameCollation != "" {
		nameType = "TEXT NOT NULL COLLATE " + nameCollation
	}
	return []string{
		`CREATE TABLE tag (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name ` + nameType + `,
			slug TEXT NOT NULL DEFAULT '',
			use_count INTEGER NOT NULL DEFAULT 0,
			created_at TEXT
		)`,
		`CREATE UNIQUE INDEX uk_name ON tag (name)`,
		`CREATE UNIQUE INDEX uk_slug ON tag (slug)`,
		`CREATE TABLE content_tag (
			mid INTEGER NOT NULL,
			rid INTEGER NOT NULL,
			tag_id INTEGER NOT NULL,
			sort INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (mid, rid, tag_id)
		)`,
	}
}

// newGormStore opens SQLite and returns a GormStore with the production
// GormTagSyncer wired (NewGormStore's nil default), then runs EnsureSchema.
func newGormStore(t *testing.T) (*GormStore, *gorm.DB) {
	t.Helper()
	return newGormStoreWith(t, nil)
}

// newGormStoreWith is newGormStore with an explicit TagSyncer (nil = production
// default).
func newGormStoreWith(t *testing.T, syncer TagSyncer) (*GormStore, *gorm.DB) {
	t.Helper()
	db := openSQLite(t)
	store := NewGormStore(db, syncer)
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return store, db
}

// newGormService builds a Service backed by a GormStore with a fixed clock.
func newGormService(t *testing.T, clk *clock) (*Service, *GormStore, *gorm.DB) {
	t.Helper()
	store, db := newGormStore(t)
	store.SetNow(func() time.Time { return clk.t })
	svc := New(store, func() Config { return enabledCfg() }, &fakeSubmitter{}, &recordingInvalidator{})
	svc.now = clk.now
	return svc, store, db
}

// seedContentRow inserts one content row into the table for mid.
func seedContentRow(t *testing.T, db *gorm.DB, mid, rid int64, fields map[string]string) {
	t.Helper()
	table := tableFor(mid)
	if table == "" {
		t.Fatalf("seedContentRow: unknown mid %d", mid)
	}
	typeID := fields["type_id"]
	if typeID == "" {
		typeID = "0"
	}
	err := db.Exec(
		"INSERT INTO "+table+" (id, name, blurb, seo_title, seo_des, content, type_id, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, '')",
		rid, fields["name"], fields["blurb"], fields["seo_title"], fields["seo_des"], fields["content"], typeID,
	).Error
	if err != nil {
		t.Fatalf("seedContentRow(%s, %d): %v", table, rid, err)
	}
}

// seedReadySuggestion inserts a pending, backfilled (ready) suggestion row and
// returns its id. It bypasses Enqueue, simulating a done AI task.
func seedReadySuggestion(t *testing.T, db *gorm.DB, mid, rid int64, typ, original, suggested string) int64 {
	t.Helper()
	row := suggestionRow{
		Mid:            mid,
		RID:            rid,
		Type:           typ,
		Status:         StatusPending,
		AITaskID:       1,
		PromptVersion:  "v1",
		Model:          "fake-model",
		OriginalValue:  original,
		SuggestedValue: &suggested,
		CreatedAt:      "2026-01-15 12:00:00",
		UpdatedAt:      "2026-01-15 12:00:00",
	}
	err := db.Select("mid", "rid", "type", "status", "ai_task_id", "prompt_version", "model", "original_value", "suggested_value", "created_at", "updated_at").
		Create(&row).Error
	if err != nil {
		t.Fatalf("seedReadySuggestion: %v", err)
	}
	return row.ID
}

// contentField reads one content column for assertions; ok=false when the row
// is absent.
func contentField(t *testing.T, db *gorm.DB, mid, rid int64, col string) (string, bool) {
	t.Helper()
	table := tableFor(mid)
	var v sql.NullString
	err := db.Raw("SELECT "+col+" FROM "+table+" WHERE id = ?", rid).Row().Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("contentField: %v", err)
	}
	return v.String, true
}

// tagNamesFor returns the comma-joined content_tag names for (mid, rid) in sort
// order, for tag write-back assertions.
func tagNamesFor(t *testing.T, db *gorm.DB, mid, rid int64) string {
	t.Helper()
	names, err := tagNames(db, mid, rid)
	if err != nil {
		t.Fatalf("tagNamesFor: %v", err)
	}
	return strings.Join(names, ",")
}

// tagCount returns the number of rows in the tag table.
func tagCount(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM tag").Scan(&n).Error; err != nil {
		t.Fatalf("tagCount: %v", err)
	}
	return n
}

// mustFindRow fetches a formatted row by id through the service's repository
// read (so ConfirmToken is populated), for assertions.
func mustFindRow(t *testing.T, svc *Service, id int64) *Suggestion {
	t.Helper()
	row, err := svc.repo.Find(context.Background(), id)
	if err != nil {
		t.Fatalf("Find(%d): %v", id, err)
	}
	if row == nil {
		t.Fatalf("Find(%d) = nil", id)
	}
	return svc.formatRow(row)
}

func TestGormEnsureSchemaIdempotent(t *testing.T) {
	store, db := newGormStore(t)
	// EnsureSchema was already called in newGormStore; calling it again must not
	// error (reentrant).
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("second EnsureSchema: %v", err)
	}
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM ai_suggestion").Scan(&count).Error; err != nil {
		t.Fatalf("count ai_suggestion: %v", err)
	}
	if count != 0 {
		t.Fatalf("ai_suggestion rows = %d, want 0 (empty, reentrant create)", count)
	}
}

func TestGormListFiltersAndPaginates(t *testing.T) {
	svc, _, db := newGormService(t, &clock{t: t0})

	seedReadySuggestion(t, db, midVod, 1, TypeSummary, "a", "new-a")
	seedReadySuggestion(t, db, midVod, 2, TypeSummary, "b", "new-b")
	seedReadySuggestion(t, db, midVod, 3, TypeSummary, "c", "new-c")
	seedReadySuggestion(t, db, midVod, 4, TypeSeoTitle, "d", "new-d")

	// rid 3 becomes accepted; deterministic updated_at ordering otherwise.
	if err := db.Exec("UPDATE ai_suggestion SET status = ? WHERE rid = ?", int8(StatusAccepted), 3).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE ai_suggestion SET updated_at = ? WHERE rid = ?", "2026-01-15 12:00:01", 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE ai_suggestion SET updated_at = ? WHERE rid = ?", "2026-01-15 12:00:03", 3).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE ai_suggestion SET updated_at = ? WHERE rid = ?", "2026-01-15 12:00:04", 4).Error; err != nil {
		t.Fatal(err)
	}
	// rid 2 stays 12:00:00 (oldest).

	// Default status = pending → 3 rows (rid 1,2,4).
	page, err := svc.List(context.Background(), Query{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("pending list total=%d items=%d, want 3", page.Total, len(page.Items))
	}
	// ordered updated_at DESC: rid 4, 1, 2.
	if page.Items[0].RID != 4 || page.Items[1].RID != 1 || page.Items[2].RID != 2 {
		t.Fatalf("order = [%d %d %d], want [4 1 2]", page.Items[0].RID, page.Items[1].RID, page.Items[2].RID)
	}
	for _, it := range page.Items {
		if it.ConfirmToken != ConfirmToken(it) {
			t.Fatalf("list item %d confirm_token not populated", it.ID)
		}
	}

	// type filter: summary + all statuses → rid 1,2,3.
	summaryType := TypeSummary
	page, err = svc.List(context.Background(), Query{Type: &summaryType, Status: "all", Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List type filter: %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("summary total = %d, want 3", page.Total)
	}

	// status filter: accepted → 1 row (rid 3).
	page, err = svc.List(context.Background(), Query{Status: "accepted", Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List accepted: %v", err)
	}
	if page.Total != 1 || page.Items[0].RID != 3 {
		t.Fatalf("accepted total=%d item=%v, want [rid 3]", page.Total, page.Items[0].RID)
	}

	// pagination: pending, per_page=2, page=2 → 1 row (rid 2).
	page, err = svc.List(context.Background(), Query{Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("List page 2: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 1 || page.Items[0].RID != 2 {
		t.Fatalf("page2 total=%d items=%v, want total 3 and [rid 2]", page.Total, page.Items)
	}
}

func TestGormEnqueueDedupsAndSkipsMissingContent(t *testing.T) {
	svc, store, db := newGormService(t, &clock{t: t0})
	ctx := context.Background()

	seedContentRow(t, db, midVod, 7, map[string]string{"blurb": "原始7", "name": "片名7"})
	seedContentRow(t, db, midVod, 8, map[string]string{"blurb": "原始8", "name": "片名8"})

	// First enqueue: rid 7,8,7 (deduped within the call) → 2 enqueued, 0 skipped.
	res, err := svc.Enqueue(ctx, midVod, TypeSummary, []int64{7, 8, 7})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if len(res.Enqueued) != 2 || len(res.Skipped) != 0 {
		t.Fatalf("enqueued=%v skipped=%v, want 2 enqueued / 0 skipped", res.Enqueued, res.Skipped)
	}

	// The pending row snapshots the content value at enqueue time.
	row, err := store.Find(ctx, res.Enqueued[0])
	if err != nil || row == nil {
		t.Fatalf("Find(%d) = (%v, %v)", res.Enqueued[0], row, err)
	}
	if row.Status != StatusPending || row.SuggestedValue != nil {
		t.Fatalf("pending row status=%v suggested=%v, want pending / nil", row.Status, row.SuggestedValue)
	}

	// Re-enqueue the same (mid, rid, type): application-layer de-dup (no UK).
	res2, err := svc.Enqueue(ctx, midVod, TypeSummary, []int64{7})
	if err != nil {
		t.Fatalf("second Enqueue: %v", err)
	}
	if len(res2.Enqueued) != 0 || len(res2.Skipped) != 1 || res2.Skipped[0].Reason != ReasonPendingExists {
		t.Fatalf("second enqueue = enqueued %v skipped %v, want 0 / 1 pending_exists", res2.Enqueued, res2.Skipped)
	}

	// A rid whose content is gone is skipped content_not_found.
	res3, err := svc.Enqueue(ctx, midVod, TypeSummary, []int64{999})
	if err != nil {
		t.Fatalf("third Enqueue: %v", err)
	}
	if len(res3.Enqueued) != 0 || len(res3.Skipped) != 1 || res3.Skipped[0].Reason != ReasonContentNotFound {
		t.Fatalf("third enqueue = enqueued %v skipped %v, want 0 / 1 content_not_found", res3.Enqueued, res3.Skipped)
	}
}

func TestGormAcceptWritesContentAndTruncates(t *testing.T) {
	svc, _, db := newGormService(t, &clock{t: t0})

	long := strings.Repeat("长", 300)
	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "原始简介", "name": "旧标题"})
	sid := seedReadySuggestion(t, db, midVod, rid, TypeSummary, "原始简介", long)

	row, err := svc.Accept(context.Background(), sid, int64Ptr(7))
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if row.Status != StatusAccepted {
		t.Fatalf("status = %v, want accepted", row.Status)
	}
	if row.ProcessedBy == nil || *row.ProcessedBy != 7 {
		t.Fatalf("processed_by = %v, want 7", row.ProcessedBy)
	}
	if row.ProcessedAt == nil || *row.ProcessedAt != t0.Format(DateTimeLayout) {
		t.Fatalf("processed_at = %v, want %s", row.ProcessedAt, t0.Format(DateTimeLayout))
	}

	blurb, ok := contentField(t, db, midVod, rid, "blurb")
	if !ok || blurb != strings.Repeat("长", 255) {
		t.Fatalf("blurb len = %d (ok=%v), want 255 runes of 长", len([]rune(blurb)), ok)
	}
}

// TestGormAcceptTagSyncsContentTag exercises the production GormTagSyncer (not a
// test double): accept a tag suggestion and assert the find-or-create +
// content_tag write-back landed real rows.
func TestGormAcceptTagSyncsContentTag(t *testing.T) {
	svc, _, db := newGormService(t, &clock{t: t0})

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "", "动作, 科幻")

	row, err := svc.Accept(context.Background(), sid, int64Ptr(1))
	if err != nil {
		t.Fatalf("Accept tag: %v", err)
	}
	if row.Status != StatusAccepted {
		t.Fatalf("status = %v, want accepted", row.Status)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "动作,科幻" {
		t.Fatalf("content_tag names = %q, want %q", got, "动作,科幻")
	}
	if n := tagCount(t, db); n != 2 {
		t.Fatalf("tag rows = %d, want 2 (动作, 科幻)", n)
	}
}

// TestGormAcceptTagSyncNormalizesDedups pins the production syncer's name
// normalization and tag_id de-duplication (not string de-dup).
func TestGormAcceptTagSyncNormalizesDedups(t *testing.T) {
	svc, _, db := newGormService(t, &clock{t: t0})

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "", "动作, 科幻, 动作,  科幻 ")

	if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
		t.Fatalf("Accept tag: %v", err)
	}
	// "动作"/"科幻" each appear twice (once with surrounding spaces), so they
	// must resolve to a single tag_id each and sort must stay 1,2.
	if got := tagNamesFor(t, db, midVod, rid); got != "动作,科幻" {
		t.Fatalf("content_tag names = %q, want %q", got, "动作,科幻")
	}
	if n := tagCount(t, db); n != 2 {
		t.Fatalf("tag rows = %d, want 2", n)
	}
}

// TestGormTagSyncerSlugConflictResolution pins the uk_slug numeric-suffix retry:
// two distinct names whose transliteration collides must still get distinct
// slugs.
func TestGormTagSyncerSlugConflictResolution(t *testing.T) {
	// Force every name to transliterate to the same slug "dup".
	syncer := &GormTagSyncer{Slug: func(string) string { return "dup" }}
	_, db := newGormStoreWith(t, syncer)

	ctx := context.Background()
	if err := syncer.Sync(ctx, db, int8(midVod), int32(7), []string{"alpha", "beta"}); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	var slugs []string
	if err := db.Raw("SELECT slug FROM tag ORDER BY id").Scan(&slugs).Error; err != nil {
		t.Fatal(err)
	}
	if len(slugs) != 2 {
		t.Fatalf("tags = %d, want 2", len(slugs))
	}
	if slugs[0] == slugs[1] {
		t.Fatalf("slugs = %v, want distinct (numeric suffix resolved the collision)", slugs)
	}
	if slugs[0] != "dup" || slugs[1] != "dup-2" {
		t.Fatalf("slugs = %v, want [dup dup-2]", slugs)
	}
}

// TestGormTagSyncerReplacesExtras pins the remove-extras step: sync replaces the
// content_tag set for (mid,rid), deleting rows whose tag_id dropped out.
func TestGormTagSyncerReplacesExtras(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	// Pre-seed two tags (动作, 旧标签) attached to (vod, 7).
	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('动作', 'a'), ('旧标签', 'b')").Error; err != nil {
		t.Fatal(err)
	}
	var ids []int32
	if err := db.Raw("SELECT id FROM tag ORDER BY id").Scan(&ids).Error; err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("seed tags = %d, want 2", len(ids))
	}
	if err := db.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, 1), (?, ?, ?, 2)", midVod, 7, ids[0], midVod, 7, ids[1]).Error; err != nil {
		t.Fatal(err)
	}

	// Sync just ["科幻"]: 动作 and 旧标签 must be removed, 科幻 created and set.
	if err := store.tags.Sync(ctx, db, int8(midVod), int32(7), []string{"科幻"}); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	if got := tagNamesFor(t, db, midVod, 7); got != "科幻" {
		t.Fatalf("content_tag names = %q, want %q", got, "科幻")
	}
	if n := tagCount(t, db); n != 3 {
		t.Fatalf("tag rows = %d, want 3 (动作/旧标签 kept, 科幻 created)", n)
	}
}

// TestGormTagSyncerReorderUpdatesSort exercises the upsert-update path: a tag
// that stays in the set but moves position must have its sort renumbered via
// ON CONFLICT (not a fresh INSERT, which would hit the PK).
func TestGormTagSyncerReorderUpdatesSort(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('A', 'a'), ('B', 'b')").Error; err != nil {
		t.Fatal(err)
	}
	var ids []int32
	if err := db.Raw("SELECT id FROM tag ORDER BY id").Scan(&ids).Error; err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("seed tags = %d, want 2", len(ids))
	}
	// Attach [A, B] at sort 1, 2.
	if err := db.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, 1), (?, ?, ?, 2)", midVod, 7, ids[0], midVod, 7, ids[1]).Error; err != nil {
		t.Fatal(err)
	}

	// Re-sync as [B, A]: B must move to sort 1 and A to sort 2 (both already
	// exist, so this is the ON CONFLICT update path, not an insert).
	if err := store.tags.Sync(ctx, db, int8(midVod), int32(7), []string{"B", "A"}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got := tagNamesFor(t, db, midVod, 7); got != "B,A" {
		t.Fatalf("content_tag names = %q, want %q", got, "B,A")
	}
	if n := tagCount(t, db); n != 2 {
		t.Fatalf("tag rows = %d, want 2 (no duplicates)", n)
	}
}

func TestGormConcurrentAcceptSingleWinner(t *testing.T) {
	svc, _, db := newGormService(t, &clock{t: t0})

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "原始", "name": "片名"})
	sid := seedReadySuggestion(t, db, midVod, rid, TypeSummary, "原始", "并发新简介")

	const n = 8
	results := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = svc.Accept(context.Background(), sid, nil)
		}(i)
	}
	wg.Wait()

	wins, loses := 0, 0
	for _, err := range results {
		switch Code(err) {
		case "":
			wins++
		case "ai_suggestion_not_pending":
			loses++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 || loses != n-1 {
		t.Fatalf("wins=%d loses=%d, want exactly 1 winner and %d losers", wins, loses, n-1)
	}
	if blurb, _ := contentField(t, db, midVod, rid, "blurb"); blurb != "并发新简介" {
		t.Fatalf("blurb = %q, want the winner's value written exactly once", blurb)
	}
}

func TestGormBatchAcceptTokenTamperZeroWrites(t *testing.T) {
	svc, _, db := newGormService(t, &clock{t: t0})

	seedContentRow(t, db, midVod, 7, map[string]string{"blurb": "旧A", "name": "A"})
	seedContentRow(t, db, midVod, 8, map[string]string{"blurb": "旧B", "name": "B"})
	sidA := seedReadySuggestion(t, db, midVod, 7, TypeSummary, "旧A", "新A")
	sidB := seedReadySuggestion(t, db, midVod, 8, TypeSummary, "旧B", "新B")

	tokenA := mustFindRow(t, svc, sidA).ConfirmToken
	tokenB := mustFindRow(t, svc, sidB).ConfirmToken
	// Tamper B's token: flip the first hex nibble while staying a hex digit.
	tampered := tokenB
	if tampered[0] == 'a' {
		tampered = "b" + tampered[1:]
	} else {
		tampered = "a" + tampered[1:]
	}
	if tampered == tokenB {
		t.Fatal("tampered token must differ from the original")
	}

	_, err := svc.BatchAccept(context.Background(), []BatchItem{
		{ID: sidA, ConfirmToken: tokenA},
		{ID: sidB, ConfirmToken: tampered},
	}, 2, int64Ptr(1))
	if Code(err) != "ai_suggestion_batch_confirm_stale" {
		t.Fatalf("batch err = %v, want ai_suggestion_batch_confirm_stale", err)
	}

	// Zero writes: both rows still pending and content untouched.
	if row := mustFindRow(t, svc, sidA); row.Status != StatusPending {
		t.Fatalf("A status = %v, must stay pending", row.Status)
	}
	if row := mustFindRow(t, svc, sidB); row.Status != StatusPending {
		t.Fatalf("B status = %v, must stay pending", row.Status)
	}
	if blurb, _ := contentField(t, db, midVod, 7, "blurb"); blurb != "旧A" {
		t.Fatalf("A blurb = %q, must be untouched", blurb)
	}
	if blurb, _ := contentField(t, db, midVod, 8, "blurb"); blurb != "旧B" {
		t.Fatalf("B blurb = %q, must be untouched", blurb)
	}
}

func TestGormRevokeWithinWindowRestoresOriginal(t *testing.T) {
	clk := &clock{t: t0}
	svc, _, db := newGormService(t, clk)

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "原始简介", "name": "片名"})
	sid := seedReadySuggestion(t, db, midVod, rid, TypeSummary, "原始简介", "AI 新简介")

	if _, err := svc.Accept(context.Background(), sid, int64Ptr(1)); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if blurb, _ := contentField(t, db, midVod, rid, "blurb"); blurb != "AI 新简介" {
		t.Fatalf("blurb after accept = %q, want AI 新简介", blurb)
	}

	clk.advance(30 * time.Minute) // still inside the 60-minute window

	row, err := svc.Revoke(context.Background(), sid, int64Ptr(9))
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if row.Status != StatusReverted {
		t.Fatalf("status = %v, want reverted", row.Status)
	}
	if row.RevertedBy == nil || *row.RevertedBy != 9 {
		t.Fatalf("reverted_by = %v, want 9", row.RevertedBy)
	}
	if blurb, _ := contentField(t, db, midVod, rid, "blurb"); blurb != "原始简介" {
		t.Fatalf("blurb = %q, want restored 原始简介", blurb)
	}
}

func TestGormTransactRollsBackOnError(t *testing.T) {
	store, db := newGormStore(t)
	ctx := context.Background()

	sid := seedReadySuggestion(t, db, midVod, 7, TypeSummary, "old", "new")

	err := store.Transact(ctx, func(tx Tx) error {
		if _, err := tx.UpdateStatus(sid, StatusPending, StatusUpdate{To: StatusAccepted, At: "2026-01-15 12:00:00"}); err != nil {
			return err
		}
		return errors.New("forced rollback")
	})
	if err == nil {
		t.Fatal("want forced rollback error")
	}

	// The conditional update inside the transaction must have been rolled back.
	var status int8
	if err := db.Raw("SELECT status FROM ai_suggestion WHERE id = ?", sid).Scan(&status).Error; err != nil {
		t.Fatal(err)
	}
	if Status(status) != StatusPending {
		t.Fatalf("status = %v, want pending after rollback", Status(status))
	}
}

func TestIsDeadlock(t *testing.T) {
	if !isDeadlock(&mysql.MySQLError{Number: 1213, Message: "Deadlock found"}) {
		t.Fatal("MySQL 1213 must be deadlock")
	}
	if !isDeadlock(&mysql.MySQLError{Number: 1213, SQLState: [5]byte{'4', '0', '0', '0', '1'}, Message: "Deadlock found when trying to get lock"}) {
		t.Fatal("SQLSTATE 40001 must be deadlock")
	}
	if !isDeadlock(&mysql.MySQLError{Number: 0, SQLState: [5]byte{'4', '0', '0', '0', '1'}, Message: "serialization failure"}) {
		t.Fatal("SQLSTATE 40001 alone must be deadlock")
	}
	if isDeadlock(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}) {
		t.Fatal("MySQL 1062 must not be deadlock")
	}
	if isDeadlock(&mysql.MySQLError{Number: 1062, SQLState: [5]byte{'2', '3', '0', '0', '0'}, Message: "Duplicate entry"}) {
		t.Fatal("MySQL 1062 (SQLSTATE 23000) must not be deadlock")
	}
	if isDeadlock(errors.New("plain error")) {
		t.Fatal("plain error must not be deadlock")
	}
}

func TestTagDupKind(t *testing.T) {
	if name, slug := tagDupKind(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'x' for key 'tag.uk_name'"}); !name || slug {
		t.Fatalf("uk_name: name=%v slug=%v", name, slug)
	}
	if name, slug := tagDupKind(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'x' for key 'tag.uk_slug'"}); name || !slug {
		t.Fatalf("uk_slug: name=%v slug=%v", name, slug)
	}
	if name, slug := tagDupKind(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}); name || slug {
		t.Fatalf("other 1062: name=%v slug=%v, want neither", name, slug)
	}
	// SQLite surfaces the column name.
	if name, slug := tagDupKind(errors.New("UNIQUE constraint failed: tag.name")); !name || slug {
		t.Fatalf("sqlite name: name=%v slug=%v", name, slug)
	}
	if name, slug := tagDupKind(errors.New("UNIQUE constraint failed: tag.slug")); name || !slug {
		t.Fatalf("sqlite slug: name=%v slug=%v", name, slug)
	}
	if name, slug := tagDupKind(errors.New("no such table")); name || slug {
		t.Fatalf("plain error: name=%v slug=%v, want neither", name, slug)
	}
}

func TestRunWithDeadlockRetryRetries(t *testing.T) {
	_, db := newGormStore(t)
	ctx := context.Background()

	calls := 0
	err := runWithDeadlockRetry(ctx, db, func(tx *gorm.DB) error {
		calls++
		if calls == 1 {
			return &mysql.MySQLError{Number: 1213, Message: "Deadlock found"}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("runWithDeadlockRetry = %v, want nil after retry", err)
	}
	if calls != 2 {
		t.Fatalf("attempts = %d, want 2 (first deadlock + one retry)", calls)
	}
}

func TestRunWithDeadlockRetryNoRetryOnPlainError(t *testing.T) {
	_, db := newGormStore(t)
	ctx := context.Background()

	calls := 0
	err := runWithDeadlockRetry(ctx, db, func(tx *gorm.DB) error {
		calls++
		return errors.New("not a deadlock")
	})
	if err == nil {
		t.Fatal("want non-nil error")
	}
	if calls != 1 {
		t.Fatalf("attempts = %d, want 1 (plain error is not retried)", calls)
	}
}

func TestRunWithDeadlockRetryRespectsCancellation(t *testing.T) {
	_, db := newGormStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	err := runWithDeadlockRetry(ctx, db, func(tx *gorm.DB) error {
		calls++
		if calls == 1 {
			cancel() // cancelled during the deadlock backoff window
			return &mysql.MySQLError{Number: 1213, Message: "Deadlock found"}
		}
		return nil
	})
	if err == nil {
		t.Fatal("want context cancellation error")
	}
	if calls != 1 {
		t.Fatalf("attempts = %d, want 1 (cancelled during backoff stops the retry)", calls)
	}
}

// TestGormTagTypeContentValueRoundTrip pins the tag read path (existence gate +
// content_tag join) used by Enqueue/Revoke.
func TestGormTagTypeContentValueRoundTrip(t *testing.T) {
	_, db := newGormStore(t)

	seedContentRow(t, db, midVod, 7, map[string]string{"blurb": "x", "name": "n"})
	// No tags yet → value "", ok true (content exists).
	v, ok, err := contentValue(db, midVod, 7, TypeTag)
	if err != nil || !ok || v != "" {
		t.Fatalf("ContentValue(no tags) = (%q, %v, %v), want (\"\", true, nil)", v, ok, err)
	}
	// Missing content row → ok false.
	if _, ok, _ := contentValue(db, midVod, 999, TypeTag); ok {
		t.Fatal("ContentValue(missing content) ok=true, want false")
	}
}

// TestGormTypeIDContentValue pins the integer-column read (decimal string).
func TestGormTypeIDContentValue(t *testing.T) {
	_, db := newGormStore(t)

	seedContentRow(t, db, midVod, 7, map[string]string{"type_id": "5", "name": "n"})
	v, ok, err := contentValue(db, midVod, 7, TypeTypeID)
	if err != nil || !ok || v != "5" {
		t.Fatalf("ContentValue(type_id) = (%q, %v, %v), want (\"5\", true, nil)", v, ok, err)
	}
}

// TestGormRevokeTagRestoresOriginalTagSet pins the tag revoke path: accept a
// tag suggestion, then revoke inside the window and assert the original tag set
// is written back via the production syncer.
func TestGormRevokeTagRestoresOriginalTagSet(t *testing.T) {
	clk := &clock{t: t0}
	svc, _, db := newGormService(t, clk)

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	// Original tag set = 动作 (pre-seeded).
	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('动作', 'a')").Error; err != nil {
		t.Fatal(err)
	}
	var origID int32
	if err := db.Raw("SELECT id FROM tag WHERE name = '动作'").Scan(&origID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, 1)", midVod, rid, origID).Error; err != nil {
		t.Fatal(err)
	}

	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "动作", "科幻")

	if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
		t.Fatalf("Accept tag: %v", err)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "科幻" {
		t.Fatalf("after accept tag = %q, want 科幻", got)
	}

	clk.advance(30 * time.Minute)
	row, err := svc.Revoke(context.Background(), sid, nil)
	if err != nil {
		t.Fatalf("Revoke tag: %v", err)
	}
	if row.Status != StatusReverted {
		t.Fatalf("status = %v, want reverted", row.Status)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "动作" {
		t.Fatalf("after revoke tag = %q, want restored 动作", got)
	}
}

// TestGormTagSyncerReadWinnerEmitsForUpdateOnMySQL pins the P1 fix: the uk_name
// race re-read must be a real locking read. GORM ignores clause.Locking on Raw
// queries, so readWinner must use a model-based query (Take) for the MySQL
// dialector to emit `SELECT ... FOR UPDATE`. A DryRun session (no live
// connection) makes the generated SQL observable.
func TestGormTagSyncerReadWinnerEmitsForUpdateOnMySQL(t *testing.T) {
	dry, err := gorm.Open(mysqldriver.New(mysqldriver.Config{
		DSN:                       "test:test@tcp(127.0.0.1:3306)/test",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open dry-run mysql: %v", err)
	}

	var captured strings.Builder
	_ = dry.Callback().Query().After("gorm:query").Register("suggestion:capture_readwinner", func(tx *gorm.DB) {
		captured.WriteString(tx.Statement.SQL.String())
		captured.WriteString(";")
	})

	syncer := &GormTagSyncer{}
	tx := dry.Session(&gorm.Session{DryRun: true})
	if _, err := syncer.readWinner(context.Background(), tx, "动作", errors.New("dup")); err != nil {
		t.Fatalf("readWinner dry-run: %v", err)
	}
	if !strings.Contains(strings.ToUpper(captured.String()), "FOR UPDATE") {
		t.Fatalf("readWinner must emit FOR UPDATE, got: %q", captured.String())
	}
}

// TestGormRevokeTagWithNormalizedValueRestoresOriginal pins the value-stale
// fix: a tag suggestion whose suggested_value differs from the persisted form
// only by per-name normalization (here "动作, 科幻" → persisted "动作,科幻")
// must still revoke inside the window. The revoke guard resolves names through
// the database (Tx.ValueMatches), so accept-side normalization is not mistaken
// for a manual edit.
func TestGormRevokeTagWithNormalizedValueRestoresOriginal(t *testing.T) {
	clk := &clock{t: t0}
	svc, _, db := newGormService(t, clk)

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	// Original tag set = 旧标签 (pre-seeded).
	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('旧标签', 'old')").Error; err != nil {
		t.Fatal(err)
	}
	var origID int32
	if err := db.Raw("SELECT id FROM tag WHERE name = '旧标签'").Scan(&origID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, 1)", midVod, rid, origID).Error; err != nil {
		t.Fatal(err)
	}

	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "旧标签", "动作, 科幻")

	if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
		t.Fatalf("Accept tag: %v", err)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "动作,科幻" {
		t.Fatalf("after accept tag = %q, want 动作,科幻", got)
	}

	clk.advance(30 * time.Minute)
	row, err := svc.Revoke(context.Background(), sid, nil)
	if err != nil {
		t.Fatalf("Revoke tag with normalized value: %v", err)
	}
	if row.Status != StatusReverted {
		t.Fatalf("status = %v, want reverted", row.Status)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "旧标签" {
		t.Fatalf("after revoke tag = %q, want restored 旧标签", got)
	}
}

// TestGormRevokeTagCaseEquivalentRestoresOriginal reproduces the production
// utf8mb4_0900_ai_ci case-insensitive name collapse in SQLite (tag.name COLLATE
// NOCASE): a tag suggestion "Solo, solo" resolves to a single tag row "Solo",
// so revoke must compare against the collation-collapsed id set (the database
// decides equivalence, not a Go emulation) and still roll back original_value
// inside the window.
func TestGormRevokeTagCaseEquivalentRestoresOriginal(t *testing.T) {
	db := openSQLiteWithTagCollation(t, "NOCASE")
	store := NewGormStore(db, nil)
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	clk := &clock{t: t0}
	store.SetNow(func() time.Time { return clk.t })
	svc := New(store, func() Config { return enabledCfg() }, &fakeSubmitter{}, &recordingInvalidator{})
	svc.now = clk.now

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	// Original tag set = 旧标签 (pre-seeded).
	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('旧标签', 'old')").Error; err != nil {
		t.Fatal(err)
	}
	var origID int32
	if err := db.Raw("SELECT id FROM tag WHERE name = '旧标签'").Scan(&origID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, 1)", midVod, rid, origID).Error; err != nil {
		t.Fatal(err)
	}

	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "旧标签", "Solo, solo")

	if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
		t.Fatalf("Accept tag: %v", err)
	}
	// NOCASE: "Solo" and "solo" must collapse to one tag row (the find-or-create
	// in sorted order creates "Solo" first, "solo" resolves to it).
	if got := tagNamesFor(t, db, midVod, rid); got != "Solo" {
		t.Fatalf("after accept tag = %q, want %q (case-collapsed)", got, "Solo")
	}
	if n := tagCount(t, db); n != 2 {
		t.Fatalf("tag rows = %d, want 2 (旧标签 + one collapsed Solo)", n)
	}

	clk.advance(30 * time.Minute)
	row, err := svc.Revoke(context.Background(), sid, nil)
	if err != nil {
		t.Fatalf("Revoke tag with case-equivalent names: %v", err)
	}
	if row.Status != StatusReverted {
		t.Fatalf("status = %v, want reverted", row.Status)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "旧标签" {
		t.Fatalf("after revoke tag = %q, want restored 旧标签", got)
	}
}

// TestGormRevokeTagCaseEquivalentReversedOrder covers the reverse spelling order
// ("solo, Solo"): the find-or-create lock order still creates "Solo" first, but
// revoke must not depend on which spelling the caller listed first.
func TestGormRevokeTagCaseEquivalentReversedOrder(t *testing.T) {
	db := openSQLiteWithTagCollation(t, "NOCASE")
	store := NewGormStore(db, nil)
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	clk := &clock{t: t0}
	store.SetNow(func() time.Time { return clk.t })
	svc := New(store, func() Config { return enabledCfg() }, &fakeSubmitter{}, &recordingInvalidator{})
	svc.now = clk.now

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('旧标签', 'old')").Error; err != nil {
		t.Fatal(err)
	}
	var origID int32
	if err := db.Raw("SELECT id FROM tag WHERE name = '旧标签'").Scan(&origID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, 1)", midVod, rid, origID).Error; err != nil {
		t.Fatal(err)
	}

	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "旧标签", "solo, Solo")

	if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
		t.Fatalf("Accept tag: %v", err)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "Solo" {
		t.Fatalf("after accept tag = %q, want %q (case-collapsed)", got, "Solo")
	}

	clk.advance(30 * time.Minute)
	if _, err := svc.Revoke(context.Background(), sid, nil); err != nil {
		t.Fatalf("Revoke tag (reversed order): %v", err)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "旧标签" {
		t.Fatalf("after revoke tag = %q, want restored 旧标签", got)
	}
}

// TestResolveExistingTagIDsReadOnlyAndCollation pins the revoke guard's read-only
// resolution: it must resolve names through the database collation (so
// "Solo"/"solo" collapse to one id under NOCASE), never create rows, and report
// missing=true when a name has no tag row.
func TestResolveExistingTagIDsReadOnlyAndCollation(t *testing.T) {
	db := openSQLiteWithTagCollation(t, "NOCASE")
	if err := db.Exec("INSERT INTO tag (name, slug) VALUES ('Solo', 'solo')").Error; err != nil {
		t.Fatal(err)
	}
	var soloID int32
	if err := db.Raw("SELECT id FROM tag WHERE name = 'Solo'").Scan(&soloID).Error; err != nil {
		t.Fatal(err)
	}

	// Case-equivalent spellings collapse to one id (DB collation decides).
	ids, missing, err := resolveExistingTagIDs(db, []string{"Solo", "solo"})
	if err != nil {
		t.Fatalf("resolveExistingTagIDs: %v", err)
	}
	if missing {
		t.Fatal("missing = true, want false (both names resolve)")
	}
	if len(ids) != 1 || ids[0] != soloID {
		t.Fatalf("ids = %v, want [%d]", ids, soloID)
	}

	// A name without a tag row → missing=true, and no rows are created.
	before := tagCount(t, db)
	_, missing, err = resolveExistingTagIDs(db, []string{"不存在"})
	if err != nil {
		t.Fatalf("resolveExistingTagIDs(missing name): %v", err)
	}
	if !missing {
		t.Fatal("missing = false, want true (name has no tag row)")
	}
	if after := tagCount(t, db); after != before {
		t.Fatalf("tag rows changed %d → %d, want no creation", before, after)
	}
}

// TestGormRevokeTagStillDetectsRealEdit pins the guard's order-sensitivity and
// edit detection: removing or reordering a tag after accept must surface
// ai_suggestion_value_stale (the guard only ignores accept-side normalization,
// never a genuine change).
func TestGormRevokeTagStillDetectsRealEdit(t *testing.T) {
	clk := &clock{t: t0}
	svc, _, db := newGormService(t, clk)

	rid := int64(7)
	seedContentRow(t, db, midVod, rid, map[string]string{"blurb": "简介", "name": "片名"})
	sid := seedReadySuggestion(t, db, midVod, rid, TypeTag, "", "动作, 科幻")
	if _, err := svc.Accept(context.Background(), sid, nil); err != nil {
		t.Fatalf("Accept tag: %v", err)
	}

	// A manual edit: swap the sort order of the two tags.
	if err := db.Exec("UPDATE content_tag SET sort = 3 - sort WHERE mid = ? AND rid = ?", midVod, rid).Error; err != nil {
		t.Fatal(err)
	}
	if got := tagNamesFor(t, db, midVod, rid); got != "科幻,动作" {
		t.Fatalf("manual reorder = %q, want 科幻,动作", got)
	}

	clk.advance(30 * time.Minute)
	if _, err := svc.Revoke(context.Background(), sid, nil); Code(err) != "ai_suggestion_value_stale" {
		t.Fatalf("revoke after manual reorder err = %v, want ai_suggestion_value_stale", err)
	}
}

// TestNormalizeDateTime pins the read-back normalization for the production
// parseTime=true MySQL dialector: a DATETIME scanned into a string column comes
// back as RFC3339/RFC3339Nano text, and must be rendered back to the v11
// 'Y-m-d H:i:s' literal so revokeWindowClosed's DateTimeLayout parse succeeds.
func TestNormalizeDateTime(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2026-01-15 12:00:00", "2026-01-15 12:00:00"},            // already literal
		{"2026-01-15T12:00:00Z", "2026-01-15 12:00:00"},           // RFC3339 UTC
		{"2026-01-15T12:00:00+08:00", "2026-01-15 12:00:00"},      // RFC3339 offset
		{"2026-01-15T12:00:00.123456789Z", "2026-01-15 12:00:00"}, // RFC3339Nano
		{"", ""},                     // blank stays blank
		{"not-a-time", "not-a-time"}, // unparseable unchanged
	}
	for _, c := range cases {
		if got := normalizeDateTime(c.in); got != c.want {
			t.Errorf("normalizeDateTime(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
