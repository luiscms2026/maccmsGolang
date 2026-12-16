package querylog

import (
	"context"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"gorm.io/gorm"
)

// Flusher implements buffer.Flusher for the search_query_log buffer (v11
// app/common/buffer/flusher/SearchQueryLogFlusher.php). search_query_log is an
// append-only log, so a flush expands each member's "count" into that many
// INSERT rows rather than merging a counter column; created_at is the flush
// moment, an approximation of the real search moment (the CounterBuffer count
// model drops the per-incr timestamp by design — v11's documented difference).
type Flusher struct {
	now func() time.Time
}

// NewFlusher returns a search_query_log Flusher. created_at uses time.Now;
// tests may override the unexported now field.
func NewFlusher() *Flusher {
	return &Flusher{now: time.Now}
}

// Name implements buffer.Flusher.
func (f *Flusher) Name() string { return BufferName }

// UpsertChunk implements buffer.Flusher. rows maps member => field => count.
// It decodes each member (dropping any not produced by the Recorder's member
// encoding), truncates keyword to the column width, and batch-inserts "count"
// rows per member through the caller's transaction (so the business write and
// the buffer_flush_log ledger row commit atomically). A member with count<=0 or
// an unknown field is skipped; a member whose dimensions no longer parse is
// dropped defensively without failing the chunk.
func (f *Flusher) UpsertChunk(ctx context.Context, tx *gorm.DB, rows map[string]map[string]uint32) error {
	if len(rows) == 0 {
		return nil
	}

	now := f.now()
	// Deterministic member order keeps the INSERT stable and reproducible
	// (v11 BufferFlushService sorts members with SORT_STRING; the orchestrator
	// does the same, but this defensive sort also holds when a caller drives
	// the flusher directly).
	members := make([]string, 0, len(rows))
	for m := range rows {
		members = append(members, m)
	}
	sort.Strings(members)

	data := make([]logRow, 0, len(rows))
	for _, m := range members {
		count := rows[m][FieldCount]
		if count == 0 {
			continue
		}
		userID, mid, lang, keyword, ok := splitMember(m)
		if !ok {
			continue
		}
		row := logRow{
			UserID:    uint32(userID),
			Mid:       uint8(mid),
			Keyword:   truncateRunes(keyword, maxKeywordRunes),
			Lang:      lang,
			CreatedAt: now,
		}
		for i := uint32(0); i < count; i++ {
			data = append(data, row)
		}
	}
	if len(data) == 0 {
		return nil
	}

	// Batch INSERT of all rows in one statement (v11 Db::name(...)->insertAll).
	return tx.WithContext(ctx).Create(&data).Error
}

// logRow is the GORM row shape for search_query_log, matching the v11
// migration 20260910000013_create_search_seo_ai_tables.php. It is unexported:
// the table is written only through this flusher; other packages read it
// through the hot package's Repository.
type logRow struct {
	ID        uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    uint32    `gorm:"column:user_id"`
	Mid       uint8     `gorm:"column:mid"`
	Keyword   string    `gorm:"column:keyword;size:128"`
	Lang      string    `gorm:"column:lang;size:12"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName overrides the GORM default to search_query_log.
func (logRow) TableName() string { return "search_query_log" }

// Entry returns the buffer registry entry for search_query_log, ready to be
// merged into the shared buffer registry by the integrator (the D16
// bufferflush.DefaultRegistry currently lists only the delivered hit counters).
func Entry() buffer.Entry {
	return buffer.Entry{Name: BufferName, Fields: []string{FieldCount}, Flusher: NewFlusher()}
}

// Registry returns a buffer.Registry containing only the search_query_log
// entry, for standalone use (tests, or an integrator building a dedicated
// flush service for this buffer).
func Registry() *buffer.Registry {
	return buffer.NewRegistry([]buffer.Entry{Entry()})
}
