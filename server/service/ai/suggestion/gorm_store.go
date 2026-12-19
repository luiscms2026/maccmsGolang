package suggestion

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	tags "github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
)

// TagSyncer applies the tag-set write-back when a `tag` suggestion is accepted
// (v11 TagService::sync, invoked from applyValue inside acceptLockedRow). It is
// given the in-flight transaction connection so the tag find-or-create and the
// content_tag row replacement commit or roll back atomically with the
// suggestion status change — mirroring v11, where TagService::sync runs on the
// same PDO connection as the surrounding Db::transaction.
type TagSyncer interface {
	// Sync replaces the tag set for (mid, rid) with names (v11
	// TagService::sync: find-or-create each name, then replace content_tag
	// rows with sort numbered from 1). It runs on db, the transaction
	// connection handed down by Transact.
	Sync(ctx context.Context, db *gorm.DB, mid int8, rid int32, names []string) error
}

// SlugFunc transliterates a normalized name into its lowercase hyphenated slug
// (v11 TagService::slugFor → Pinyin::slug). A nil SlugFunc, or one returning
// "", falls back to the deterministic hash slug `t-<sha1[:10]>` (v11 slugFor's
// fallback), so every name still lands a stable, unique slug. Production may
// inject a pinyin-backed function; until then the hash slug is correct and
// unique, just not human-readable.
type SlugFunc func(name string) string

// GormTagSyncer is the production TagSyncer, mirroring v11 TagService::sync /
// resolveIds / attachIds. It normalizes each name (trim + collapse whitespace,
// dropping empties), find-or-creates each tag row (slug with numeric-then-hash
// suffix retry on uk_slug conflicts; a uk_name conflict re-reads the winner
// with a locking read), de-duplicates by resolved tag_id (not by string —
// under utf8mb4_0900_ai_ci distinct strings like "A"/"a" resolve to one row),
// then replaces the content_tag rows for (mid, rid) with sort numbered from 1.
//
// All statements run on db, the in-flight transaction connection handed down by
// Transact, so tag + content_tag writes commit or roll back atomically with the
// suggestion status transition.
//
// NOTE: this deliberately re-implements the find-or-create/attach slice rather
// than reusing server/service/catalog/tags.Service — that package's Store
// boundary does not expose an in-flight *gorm.DB, and accept must write tags on
// the SAME transaction connection as the suggestion status change. The
// duplication is a known split risk to reconcile when the catalog/tags GORM
// adapter lands.
type GormTagSyncer struct {
	// Slug is the optional transliteration hook (see SlugFunc). Nil/empty
	// results fall back to the hash slug.
	Slug SlugFunc
	// Now produces the tag created_at timestamp (default time.Now).
	Now func() time.Time
}

var _ TagSyncer = (*GormTagSyncer)(nil)

func (g *GormTagSyncer) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Sync implements TagSyncer.
func (g *GormTagSyncer) Sync(ctx context.Context, db *gorm.DB, mid int8, rid int32, names []string) error {
	ids, err := g.resolveIDs(ctx, db, names)
	if err != nil {
		return err
	}
	return g.attachIDs(ctx, db, mid, rid, ids)
}

// resolveIDs mirrors v11 TagService::resolveIds: normalize (dropping empties),
// sort for a stable find-or-create lock order, find-or-create each name, then
// de-duplicate by resolved tag_id preserving the caller's first-seen order.
func (g *GormTagSyncer) resolveIDs(ctx context.Context, db *gorm.DB, names []string) ([]int32, error) {
	normalized := normalizeTagNames(names)

	// Sort the find-or-create order (v11 resolveIds): two concurrent syncs
	// creating the same new names in opposite order must acquire tag-table
	// locks in the same order to avoid a cross-wait deadlock.
	sorted := append([]string(nil), normalized...)
	sort.Strings(sorted)

	idByName := make(map[string]int32, len(sorted))
	for _, name := range sorted {
		if _, ok := idByName[name]; ok {
			continue
		}
		id, err := g.findOrCreateTagID(ctx, db, name)
		if err != nil {
			return nil, err
		}
		idByName[name] = id
	}

	return dedupeTagIDs(normalized, idByName), nil
}

// attachIDs mirrors v11 TagService::attachIds: remove content_tag rows whose
// tag_id is no longer in the set, then upsert each remaining tag_id with a
// continuous sort numbered from 1.
func (g *GormTagSyncer) attachIDs(ctx context.Context, db *gorm.DB, mid int8, rid int32, tagIDs []int32) error {
	var existing []int32
	if err := db.WithContext(ctx).Raw("SELECT tag_id FROM content_tag WHERE mid = ? AND rid = ?", mid, rid).Scan(&existing).Error; err != nil {
		return err
	}
	if toRemove := difference(existing, tagIDs); len(toRemove) > 0 {
		if err := db.WithContext(ctx).
			Where("mid = ? AND rid = ? AND tag_id IN ?", mid, rid, toRemove).
			Delete(&contentTagRow{}).Error; err != nil {
			return err
		}
	}
	for i, tagID := range tagIDs {
		row := contentTagRow{Mid: mid, RID: rid, TagID: tagID, Sort: int16(i + 1)}
		if err := db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "mid"}, {Name: "rid"}, {Name: "tag_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"sort"}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// findOrCreateTagID mirrors v11 TagService::findOrCreateTagId: return the
// existing tag id, or insert a new row with slug-conflict resolution. A uk_name
// conflict (a concurrent sync won the race) re-reads the winner with a locking
// read instead of erroring.
func (g *GormTagSyncer) findOrCreateTagID(ctx context.Context, db *gorm.DB, name string) (int32, error) {
	if name == "" || utf8.RuneCountInString(name) > tagNameMaxLength {
		return 0, fmt.Errorf("suggestion: invalid tag name %q", name)
	}

	var existing struct{ ID int32 }
	if err := db.WithContext(ctx).Raw("SELECT id FROM tag WHERE name = ?", name).Scan(&existing).Error; err != nil {
		return 0, err
	}
	if existing.ID != 0 {
		return existing.ID, nil
	}

	base := g.slugFor(name)
	for attempt := 0; attempt <= slugSuffixAttempts; attempt++ {
		slug := base
		if attempt > 0 {
			slug = slugWithSuffix(base, strconv.Itoa(attempt+1))
		}
		id, err := g.insertTagRow(ctx, db, name, slug)
		if err == nil {
			return id, nil
		}
		nameDup, slugDup := tagDupKind(err)
		if nameDup {
			return g.readWinner(ctx, db, name, err)
		}
		if slugDup {
			continue
		}
		return 0, err
	}

	for attempt := 0; attempt < slugSuffixAttempts; attempt++ {
		slug := slugWithHashSuffix(base, name+"#"+strconv.Itoa(attempt))
		id, err := g.insertTagRow(ctx, db, name, slug)
		if err == nil {
			return id, nil
		}
		nameDup, slugDup := tagDupKind(err)
		if nameDup {
			return g.readWinner(ctx, db, name, err)
		}
		if slugDup {
			continue
		}
		return 0, err
	}
	return 0, errors.New("suggestion: tag slug retry exhausted")
}

// readWinner re-reads the tag that won a uk_name race with a locking (current)
// read. Under REPEATABLE READ the transaction snapshot would not see the row
// that just caused the 1062, so a plain SELECT would return nothing — v11
// findOrCreateTagId uses lock(true) here for the same reason. The model-based
// query (not Raw, which ignores clause.Locking) makes GORM emit a real
// `SELECT ... FOR UPDATE` current read on the MySQL dialector.
func (g *GormTagSyncer) readWinner(ctx context.Context, db *gorm.DB, name string, cause error) (int32, error) {
	var winner tagRow
	err := db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("name = ?", name).Take(&winner).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, cause
	}
	if err != nil {
		return 0, err
	}
	return winner.ID, nil
}

func (g *GormTagSyncer) insertTagRow(ctx context.Context, db *gorm.DB, name, slug string) (int32, error) {
	row := tagRow{Name: name, Slug: slug, UseCount: 0, CreatedAt: g.now().UTC().Format(DateTimeLayout)}
	if err := db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// slugFor mirrors v11 TagService::slugFor: the injected transliteration, or the
// hash-slug fallback `t-<sha1[:10]>` when it produces nothing.
func (g *GormTagSyncer) slugFor(name string) string {
	slug := ""
	if g.Slug != nil {
		slug = g.Slug(name)
	}
	if slug == "" {
		slug = "t-" + sha1Hex(name)[:10]
	}
	return truncateRunes(slug, slugMaxLength)
}

// Column/behaviour bounds mirroring v11 TagService constants.
const (
	// slugMaxLength mirrors TagService::SLUG_MAX_LENGTH (tag.slug column width).
	slugMaxLength = 60
	// tagNameMaxLength mirrors TagService::NAME_MAX_LENGTH (tag.name width after
	// issue #545 widen; the suggestion accept truncates to 100 anyway).
	tagNameMaxLength = 255
	// slugSuffixAttempts mirrors TagService::SLUG_SUFFIX_ATTEMPTS.
	slugSuffixAttempts = 20
)

func slugWithSuffix(base, suffix string) string {
	suffix = "-" + suffix
	keep := slugMaxLength - utf8.RuneCountInString(suffix)
	if keep < 1 {
		keep = 1
	}
	return truncateRunes(base, keep) + suffix
}

func slugWithHashSuffix(base, seed string) string {
	return slugWithSuffix(base, sha1Hex(seed)[:8])
}

func sha1Hex(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// difference returns the ids in all that are not in keep (v11 array_diff).
func difference(all, keep []int32) []int32 {
	keepSet := make(map[int32]struct{}, len(keep))
	for _, id := range keep {
		keepSet[id] = struct{}{}
	}
	out := make([]int32, 0, len(all))
	for _, id := range all {
		if _, ok := keepSet[id]; !ok {
			out = append(out, id)
		}
	}
	return out
}

// normalizeTagNames mirrors v11 resolveIds' name normalization: trim + collapse
// whitespace (tags.NormalizeName), dropping the empties.
func normalizeTagNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if v := tags.NormalizeName(name); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// dedupeTagIDs de-duplicates names by their resolved tag_id, preserving the
// first-seen order in names. Under the DB's collation distinct strings can map
// to one tag_id, and a string-level de-dup would leave two rows with the same
// tag_id and a non-contiguous sort.
func dedupeTagIDs(names []string, idByName map[string]int32) []int32 {
	out := make([]int32, 0, len(names))
	seen := make(map[int32]struct{}, len(names))
	for _, name := range names {
		id := idByName[name]
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// tagDupKind classifies a tag INSERT error into a uk_name conflict, a uk_slug
// conflict, or neither. MySQL reports the 1062 with the constraint name in the
// message (v11 TagService::isSlugConflict); SQLite reports the column
// (tag.name / tag.slug).
func tagDupKind(err error) (nameDup, slugDup bool) {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		if me.Number != 1062 {
			return false, false
		}
		return strings.Contains(me.Message, "uk_name"), strings.Contains(me.Message, "uk_slug")
	}
	msg := err.Error()
	return strings.Contains(msg, "tag.name") || strings.Contains(msg, "uk_name"),
		strings.Contains(msg, "tag.slug") || strings.Contains(msg, "uk_slug")
}

// tagRow is the GORM model for the `tag` table (v11 20260910000003 +
// 20260911000001 uk_slug + 20261008054501 name widen). Only the columns the
// tag write-back touches are modelled.
type tagRow struct {
	ID        int32  `gorm:"column:id;primaryKey;autoIncrement"`
	Name      string `gorm:"column:name"`
	Slug      string `gorm:"column:slug"`
	UseCount  int32  `gorm:"column:use_count"`
	CreatedAt string `gorm:"column:created_at"`
}

func (tagRow) TableName() string { return "tag" }

// contentTagRow is the GORM model for the `content_tag` table (v11
// 20260910000003): PK (mid, rid, tag_id), sort numbered from 1.
type contentTagRow struct {
	Mid   int8  `gorm:"column:mid;primaryKey"`
	RID   int32 `gorm:"column:rid;primaryKey"`
	TagID int32 `gorm:"column:tag_id;primaryKey"`
	Sort  int16 `gorm:"column:sort"`
}

func (contentTagRow) TableName() string { return "content_tag" }

// GormStore adapts Repository to a *gorm.DB over the v11 `ai_suggestion` table
// (migration 20260920000801 plus the 20261006000201 confidence ALTER) and the
// three content tables `vod`/`art`/`manga` (plus `tag`/`content_tag` via the
// production GormTagSyncer).
//
// Concurrency model, mirroring v11 AiSuggestionService:
//   - Transact runs the callback inside one transaction wrapped in the shared
//     deadlock retry (v11 app/common/util/DeadlockRetry, up to 3 attempts on
//     MySQL 1213 / SQLSTATE 40001).
//   - LockRow locks the suggestion row with SELECT ... FOR UPDATE (clause.Locking
//     on MySQL; the SQLite dialector strips it, serializing writers through the
//     file write lock + `_txlock=immediate` in tests).
//   - UpdateStatus is one raw conditional UPDATE (`WHERE id=? AND status=<from>`)
//     whose RowsAffected is the mutex — never a read-then-write — so the status
//     transition is belt-and-suspenders even while the row lock is held.
//   - There is deliberately no unique index on ai_suggestion (v11 契约明示
//     "同一 (mid,rid,type) 只一条 pending 是应用层查重，无事务/行锁"), so
//     FindPending is a plain read and the race window is reproduced faithfully.
//
// The content/tag tables' schema is owned by the D02/D03 migrations, not here;
// EnsureSchema only creates ai_suggestion. Tests build minimal synthetic
// content + tag + content_tag tables in SQLite.
type GormStore struct {
	db   *gorm.DB
	tags TagSyncer
	now  func() time.Time
}

// NewGormStore returns a GormStore backed by db. A nil tags wires the
// production GormTagSyncer (hash-slug fallback), so tag suggestions are
// acceptable out of the box; supply a GormTagSyncer{Slug: pinyinFunc} to get
// transliterated slugs.
func NewGormStore(db *gorm.DB, tags TagSyncer) *GormStore {
	if tags == nil {
		tags = &GormTagSyncer{}
	}
	return &GormStore{db: db, tags: tags, now: time.Now}
}

// SetNow overrides the content-table updated_at clock (test hook; same
// package). The suggestion status timestamps come from the Service, not here.
func (s *GormStore) SetNow(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// nowString formats the adapter clock in the v11 `Y-m-d H:i:s` layout (UTC,
// matching the Service's own UTC clock).
func (s *GormStore) nowString() string { return s.now().UTC().Format(DateTimeLayout) }

var _ Repository = (*GormStore)(nil)

// EnsureSchema creates the ai_suggestion table if missing (dialect-aware,
// reentrant). It is the adapter's bootstrap hook; the integrator calls it once
// before wiring the Service. Content/tag tables are NOT created here.
func (s *GormStore) EnsureSchema(ctx context.Context) error {
	if s.db.Dialector.Name() == "sqlite" {
		for _, stmt := range aiSuggestionDDLSqlite {
			if err := s.db.WithContext(ctx).Exec(stmt).Error; err != nil {
				return err
			}
		}
		return nil
	}
	return s.db.WithContext(ctx).Exec(aiSuggestionDDLMySQL).Error
}

// aiSuggestionDDLMySQL is the reentrant MySQL 8.4 DDL for ai_suggestion,
// merging the base migration 20260920000801 with the 20261006000201 confidence
// ALTER. original_value/suggested_value are MEDIUMTEXT (16777215), confidence
// is DECIMAL(4,3) NULL. No unique key — the pending de-duplication is
// application-layer (idx_content accelerates it, it is not a constraint).
const aiSuggestionDDLMySQL = `CREATE TABLE IF NOT EXISTS ai_suggestion (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '建议 ID',
  mid TINYINT UNSIGNED NOT NULL COMMENT '内容模块 1=vod 2=art 12=manga',
  rid INT UNSIGNED NOT NULL COMMENT '内容行 ID -> vod/art/manga.id',
  type VARCHAR(20) NOT NULL COMMENT '建议类型 tag/summary/seo_title/seo_description/title/body/type_id',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=pending 1=accepted 2=rejected 3=reverted',
  ai_task_id BIGINT UNSIGNED NOT NULL COMMENT '-> ai_task.id',
  prompt_version VARCHAR(40) NOT NULL COMMENT 'config.ai.prompt_version 快照',
  model VARCHAR(100) NOT NULL COMMENT 'config.ai.model 快照',
  original_value MEDIUMTEXT NOT NULL COMMENT '入队时目标字段当前值快照',
  suggested_value MEDIUMTEXT NULL DEFAULT NULL COMMENT 'AI 建议值，NULL=尚未回填',
  generation_error TEXT NULL DEFAULT NULL COMMENT 'ai_task 失败原因',
  confidence DECIMAL(4,3) NULL DEFAULT NULL COMMENT 'type=type_id 时置信度 0..1',
  processed_by INT UNSIGNED NULL DEFAULT NULL COMMENT '采纳/驳回管理员 id',
  processed_at DATETIME NULL DEFAULT NULL COMMENT '采纳/驳回时间',
  reverted_by INT UNSIGNED NULL DEFAULT NULL COMMENT '撤销管理员 id',
  reverted_at DATETIME NULL DEFAULT NULL COMMENT '撤销时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '入队时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后状态变化时间',
  PRIMARY KEY (id),
  KEY idx_content (mid, rid, type),
  KEY idx_status (status),
  KEY idx_created_at (created_at),
  KEY idx_ai_task (ai_task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 标注/SEO 建议'`

// aiSuggestionDDLSqlite is the SQLite equivalent (same column shape; TEXT for
// text/mediumtext, REAL for decimal, separate CREATE INDEX statements).
var aiSuggestionDDLSqlite = []string{
	`CREATE TABLE IF NOT EXISTS ai_suggestion (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		type TEXT NOT NULL,
		status INTEGER NOT NULL DEFAULT 0,
		ai_task_id INTEGER NOT NULL,
		prompt_version TEXT NOT NULL,
		model TEXT NOT NULL,
		original_value TEXT NOT NULL,
		suggested_value TEXT,
		generation_error TEXT,
		confidence REAL,
		processed_by INTEGER,
		processed_at TEXT,
		reverted_by INTEGER,
		reverted_at TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_content ON ai_suggestion (mid, rid, type)`,
	`CREATE INDEX IF NOT EXISTS idx_status ON ai_suggestion (status)`,
	`CREATE INDEX IF NOT EXISTS idx_created_at ON ai_suggestion (created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_ai_task ON ai_suggestion (ai_task_id)`,
}

// suggestionRow is the GORM scan/insert shape of ai_suggestion. Pointer fields
// mirror the nullable columns; Status is the raw tinyint. TableName pins the
// table (GORM's default naming would derive ai_suggestion_rows otherwise).
type suggestionRow struct {
	ID              int64    `gorm:"column:id;primaryKey"`
	Mid             int64    `gorm:"column:mid"`
	RID             int64    `gorm:"column:rid"`
	Type            string   `gorm:"column:type"`
	Status          Status   `gorm:"column:status"`
	AITaskID        int64    `gorm:"column:ai_task_id"`
	PromptVersion   string   `gorm:"column:prompt_version"`
	Model           string   `gorm:"column:model"`
	OriginalValue   string   `gorm:"column:original_value"`
	SuggestedValue  *string  `gorm:"column:suggested_value"`
	GenerationError *string  `gorm:"column:generation_error"`
	Confidence      *float64 `gorm:"column:confidence"`
	ProcessedBy     *int64   `gorm:"column:processed_by"`
	ProcessedAt     *string  `gorm:"column:processed_at"`
	RevertedBy      *int64   `gorm:"column:reverted_by"`
	RevertedAt      *string  `gorm:"column:reverted_at"`
	CreatedAt       string   `gorm:"column:created_at"`
	UpdatedAt       string   `gorm:"column:updated_at"`
}

// TableName pins the model to v11's ai_suggestion table name.
func (suggestionRow) TableName() string { return "ai_suggestion" }

// toSuggestion projects a stored row into the domain Suggestion (the shared
// pointer fields are handed over without copy — the row is freshly scanned and
// never aliased to a stored value). The datetime columns are normalized back to
// the v11 'Y-m-d H:i:s' literal: the production parseTime=true MySQL dialector
// scans a DATETIME into a string column as RFC3339/RFC3339Nano text, and
// revokeWindowClosed parses processed_at with DateTimeLayout, so the read-back
// must round-trip the stored wall-clock (same pattern as cjstore/collectstore).
func toSuggestion(r *suggestionRow) *Suggestion {
	if r == nil {
		return nil
	}
	return &Suggestion{
		ID:              r.ID,
		Mid:             r.Mid,
		RID:             r.RID,
		Type:            r.Type,
		Status:          r.Status,
		AITaskID:        r.AITaskID,
		PromptVersion:   r.PromptVersion,
		Model:           r.Model,
		OriginalValue:   r.OriginalValue,
		SuggestedValue:  r.SuggestedValue,
		GenerationError: r.GenerationError,
		Confidence:      r.Confidence,
		ProcessedBy:     r.ProcessedBy,
		ProcessedAt:     normalizeStrPtr(r.ProcessedAt),
		RevertedBy:      r.RevertedBy,
		RevertedAt:      normalizeStrPtr(r.RevertedAt),
		CreatedAt:       normalizeDateTime(r.CreatedAt),
		UpdatedAt:       normalizeDateTime(r.UpdatedAt),
	}
}

// normalizeDateTime converts one scanned string datetime to the fixed-width v11
// literal. The SQLite / parseTime=false read returns the literal already; the
// production parseTime=true MySQL dialector returns RFC3339/RFC3339Nano text,
// which is rendered back in its own location so the original wall-clock
// round-trips. A blank or otherwise unparseable value is returned unchanged.
func normalizeDateTime(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(DateTimeLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(DateTimeLayout)
		}
	}
	return s
}

func normalizeStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := normalizeDateTime(*p)
	return &v
}

// Find implements Repository. A missing row returns (nil, nil).
func (s *GormStore) Find(ctx context.Context, id int64) (*Suggestion, error) {
	var row suggestionRow
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toSuggestion(&row), nil
}

// FindPending implements Repository: the highest-id pending row for
// (mid, rid, type), or (nil, nil) when none — the application-layer
// de-duplication check (there is deliberately no unique index).
func (s *GormStore) FindPending(ctx context.Context, mid, rid int64, typ string) (*Suggestion, error) {
	var row suggestionRow
	err := s.db.WithContext(ctx).
		Where("mid = ? AND rid = ? AND type = ? AND status = ?", mid, rid, typ, StatusPending).
		Order("id DESC").
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toSuggestion(&row), nil
}

// List implements Repository: one page of rows matching q, ordered updated_at
// DESC, id DESC. Mid/RID/Type/Status filters are applied only when set (nil
// means "no filter", matching the Service's ListQuery resolution).
func (s *GormStore) List(ctx context.Context, q ListQuery) (Page, error) {
	base := s.db.WithContext(ctx).Model(&suggestionRow{})
	if q.Mid != nil {
		base = base.Where("mid = ?", *q.Mid)
	}
	if q.RID != nil {
		base = base.Where("rid = ?", *q.RID)
	}
	if q.Type != nil {
		base = base.Where("type = ?", *q.Type)
	}
	if q.Status != nil {
		base = base.Where("status = ?", *q.Status)
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return Page{}, err
	}

	page := q.Page
	if page < 1 {
		page = 1
	}
	perPage := q.PerPage
	if perPage < 1 {
		return Page{Items: []Suggestion{}, Total: int(total)}, nil
	}

	var rows []suggestionRow
	err := base.Order("updated_at DESC, id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error
	if err != nil {
		return Page{}, err
	}
	items := make([]Suggestion, 0, len(rows))
	for i := range rows {
		items = append(items, *toSuggestion(&rows[i]))
	}
	return Page{Items: items, Total: int(total)}, nil
}

// InsertPending implements Repository: it registers one pending row and returns
// it with its assigned id. suggested_value / generation_error / confidence and
// the processing columns stay NULL (the lazy backfill is a separate slice).
func (s *GormStore) InsertPending(ctx context.Context, in PendingInput) (*Suggestion, error) {
	row := suggestionRow{
		Mid:           in.Mid,
		RID:           in.RID,
		Type:          in.Type,
		Status:        StatusPending,
		AITaskID:      in.AITaskID,
		PromptVersion: in.PromptVersion,
		Model:         in.Model,
		OriginalValue: in.OriginalValue,
		CreatedAt:     in.CreatedAt,
		UpdatedAt:     in.UpdatedAt,
	}
	err := s.db.WithContext(ctx).
		Select("mid", "rid", "type", "status", "ai_task_id", "prompt_version", "model", "original_value", "created_at", "updated_at").
		Create(&row).Error
	if err != nil {
		return nil, err
	}
	return toSuggestion(&row), nil
}

// ContentValue implements Repository: the non-transactional content read used
// by Enqueue to snapshot original_value and check content existence.
func (s *GormStore) ContentValue(ctx context.Context, mid, rid int64, typ string) (string, bool, error) {
	return contentValue(s.db.WithContext(ctx), mid, rid, typ)
}

// Transact implements Repository: fn runs inside one transaction wrapped in the
// shared deadlock retry. The gormTx it receives locks rows FOR UPDATE on MySQL
// and performs guarded conditional status updates, so the content write + status
// transition commit atomically.
func (s *GormStore) Transact(ctx context.Context, fn func(tx Tx) error) error {
	return runWithDeadlockRetry(ctx, s.db, func(db *gorm.DB) error {
		return fn(&gormTx{db: db, ctx: ctx, tags: s.tags, now: s.now})
	})
}

// gormTx is the Tx view into an in-flight gorm transaction.
type gormTx struct {
	db   *gorm.DB
	ctx  context.Context
	tags TagSyncer
	now  func() time.Time
}

// LockRow implements Tx: SELECT ... FOR UPDATE of the suggestion row. On MySQL
// clause.Locking emits FOR UPDATE; the SQLite dialector strips it (SQLite has
// no row-level locking, serializing writers through its own write lock).
func (t *gormTx) LockRow(id int64) (*Suggestion, error) {
	var row suggestionRow
	err := t.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toSuggestion(&row), nil
}

// ContentValue implements Tx.
func (t *gormTx) ContentValue(mid, rid int64, typ string) (string, bool, error) {
	return contentValue(t.db, mid, rid, typ)
}

// WriteValue implements Tx: it overwrites the content value for (mid, rid,
// type). For tag it delegates to the TagSyncer (v11 TagService::sync) on the
// transaction connection; for type_id it writes the integer column; every other
// type writes its content column verbatim. The caller (Service.acceptLocked)
// has already applied the summary/tag truncation.
func (t *gormTx) WriteValue(mid, rid int64, typ, value string) error {
	if IsTag(typ) {
		if t.tags == nil {
			return errors.New("suggestion: tag write requires a wired TagSyncer")
		}
		return t.tags.Sync(t.ctx, t.db, int8(mid), int32(rid), splitTagNames(value))
	}

	col, ok := contentColumn(typ)
	if !ok {
		return nil // defensive: a non-tag type with no column has nothing to write
	}
	table := tableFor(mid)
	if table == "" {
		return ErrNotFound
	}
	ts := t.now().UTC().Format(DateTimeLayout)
	if typ == TypeTypeID {
		typeID, _ := strconv.ParseInt(value, 10, 64)
		return t.db.Exec("UPDATE "+table+" SET "+col+" = ?, updated_at = ? WHERE id = ?", typeID, ts, rid).Error
	}
	return t.db.Exec("UPDATE "+table+" SET "+col+" = ?, updated_at = ? WHERE id = ?", value, ts, rid).Error
}

// UpdateStatus implements Tx: one guarded conditional status transition
// (`UPDATE ... WHERE id=? AND status=<from>`). matched=false means the row no
// longer has status `from` (a 0-row conditional update). For a reverted target
// it writes reverted_by/reverted_at; otherwise processed_by/processed_at.
func (t *gormTx) UpdateStatus(id int64, from Status, u StatusUpdate) (bool, error) {
	var by any
	if u.By != nil {
		by = *u.By
	}
	var res *gorm.DB
	if u.To == StatusReverted {
		res = t.db.Exec(
			"UPDATE ai_suggestion SET status = ?, reverted_by = ?, reverted_at = ?, updated_at = ? WHERE id = ? AND status = ?",
			int8(u.To), by, u.At, u.At, id, int8(from),
		)
	} else {
		res = t.db.Exec(
			"UPDATE ai_suggestion SET status = ?, processed_by = ?, processed_at = ?, updated_at = ? WHERE id = ? AND status = ?",
			int8(u.To), by, u.At, u.At, id, int8(from),
		)
	}
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// ValueMatches implements Tx. For a tag it resolves the suggested names against
// the tag table using the database's own collation (read-only — it never
// creates a row) and compares the resolved id list against the current
// content_tag ids ordered by sort; this makes revoke ignore only the
// accept-side normalizations (per-name trim/whitespace-collapse, the 100-char
// truncation and the collation de-duplication) while still catching any real
// edit — including the utf8mb4_0900_ai_ci equivalence classes a Go-side
// emulation could not reproduce (ø=o, ł=l, đ=d, æ=ae). For every other type it
// is valuesEqual(current, adoptValue(typ, suggested)).
func (t *gormTx) ValueMatches(mid, rid int64, typ, suggested string) (bool, error) {
	if IsTag(typ) {
		want, missing, err := resolveExistingTagIDs(t.db, splitTagNames(adoptValue(TypeTag, suggested)))
		if err != nil {
			return false, err
		}
		if missing {
			// A suggested name no longer resolves to a tag row; after accept all
			// names existed, so the tag dictionary changed → treat as stale.
			return false, nil
		}
		got, err := currentTagIDs(t.db, mid, rid)
		if err != nil {
			return false, err
		}
		return equalInt32Slice(want, got), nil
	}

	current, ok, err := contentValue(t.db, mid, rid, typ)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	return valuesEqual(current, adoptValue(typ, suggested)), nil
}

// resolveExistingTagIDs is the read-only projection of "what accept wrote" for
// the revoke guard: it normalizes names and resolves each to its existing tag
// id via `SELECT id FROM tag WHERE name = ?` — the database's own collation
// decides equivalence, so distinct spellings that share a tag row collapse to
// one id. It returns the ids in the same order the syncer would attach them
// (first-seen normalized order, de-duplicated by id). missing is true when a
// normalized name has no tag row (id 0); it never inserts.
func resolveExistingTagIDs(db *gorm.DB, names []string) (ids []int32, missing bool, err error) {
	normalized := normalizeTagNames(names)
	idByName := make(map[string]int32, len(normalized))
	for _, name := range normalized {
		if _, ok := idByName[name]; ok {
			continue
		}
		var id int32
		if err := db.Raw("SELECT id FROM tag WHERE name = ?", name).Scan(&id).Error; err != nil {
			return nil, false, err
		}
		idByName[name] = id
	}
	ids = make([]int32, 0, len(normalized))
	seen := make(map[int32]struct{}, len(normalized))
	for _, name := range normalized {
		id := idByName[name]
		if id == 0 {
			missing = true
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, missing, nil
}

// currentTagIDs returns the content_tag ids attached to (mid, rid) ordered by
// sort ascending — the persisted form of the tag set the revoke guard compares
// against.
func currentTagIDs(db *gorm.DB, mid, rid int64) ([]int32, error) {
	var ids []int32
	err := db.Raw("SELECT tag_id FROM content_tag WHERE mid = ? AND rid = ? ORDER BY sort ASC", mid, rid).Scan(&ids).Error
	return ids, err
}

func equalInt32Slice(a, b []int32) bool {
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

// splitTagNames mirrors v11 applyValue's tag split: an empty value yields no
// names; otherwise split on commas and trim each item (v11
// `array_map('trim', explode(',', $value))`). Each name is then normalized by
// the TagSyncer.
func splitTagNames(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	names := make([]string, 0, len(parts))
	for _, p := range parts {
		names = append(names, strings.TrimSpace(p))
	}
	return names
}

// contentValue reads the current content value for (mid, rid, type) on an
// already-context-bound db. ok=false means the content row does not exist
// (v11 currentValue() returns null for a deleted/recycled-missing row, which
// the service maps to not_found) — distinct from "exists with an empty value".
func contentValue(db *gorm.DB, mid, rid int64, typ string) (string, bool, error) {
	if IsTag(typ) {
		table := tableFor(mid)
		if table == "" {
			return "", false, nil
		}
		var exists int64
		if err := db.Raw("SELECT COUNT(*) FROM "+table+" WHERE id = ?", rid).Scan(&exists).Error; err != nil {
			return "", false, err
		}
		if exists == 0 {
			return "", false, nil
		}
		names, err := tagNames(db, mid, rid)
		if err != nil {
			return "", false, err
		}
		return strings.Join(names, ","), true, nil
	}

	col, ok := contentColumn(typ)
	if !ok {
		return "", false, nil
	}
	table := tableFor(mid)
	if table == "" {
		return "", false, nil
	}
	if typ == TypeTypeID {
		var v sql.NullInt64
		err := db.Raw("SELECT "+col+" FROM "+table+" WHERE id = ?", rid).Row().Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return strconv.FormatInt(v.Int64, 10), true, nil
	}
	var v sql.NullString
	err := db.Raw("SELECT "+col+" FROM "+table+" WHERE id = ?", rid).Row().Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v.String, true, nil
}

// tagNames returns the tag names attached to (mid, rid) ordered by content_tag
// sort ascending (v11 tagString).
func tagNames(db *gorm.DB, mid, rid int64) ([]string, error) {
	var names []string
	err := db.Raw(
		"SELECT t.name FROM content_tag ct JOIN tag t ON ct.tag_id = t.id WHERE ct.mid = ? AND ct.rid = ? ORDER BY ct.sort ASC",
		mid, rid,
	).Scan(&names).Error
	return names, err
}

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// runWithDeadlockRetry runs work inside a single transaction and retries the
// whole transaction up to deadlockRetryLimit times when it fails with a
// retryable deadlock / serialization failure (MySQL 1213 / SQLSTATE 40001),
// mirroring v11 app/common/util/DeadlockRetry::run. GormStore is always
// constructed from a plain *gorm.DB (never an in-flight tx), so — unlike v11's
// PDO inTransaction guard — there is no outer rollback to silently mask and the
// retry is always safe. The backoff wait is context-aware: a cancelled context
// stops the retry loop immediately.
func runWithDeadlockRetry(ctx context.Context, db *gorm.DB, work func(tx *gorm.DB) error) error {
	for attempt := 1; ; attempt++ {
		err := db.WithContext(ctx).Transaction(work)
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(deadlockBackoff(attempt)):
		}
	}
}

// isDeadlock reports whether err is a retryable InnoDB deadlock (MySQL error
// 1213) or serialization failure (SQLSTATE 40001), reading the structured
// MySQL error info rather than matching the message string (v11
// DeadlockRetry::isDeadlock).
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213 || string(me.SQLState[:]) == "40001"
	}
	return false
}

// deadlockBackoff returns the v11 retry backoff: a random 5-20ms sleep scaled
// by the attempt number (v11 usleep(random_int(5000, 20000) * attempt)).
func deadlockBackoff(attempt int) time.Duration {
	us := (5000 + rand.IntN(15001)) * attempt
	return time.Duration(us) * time.Microsecond
}
