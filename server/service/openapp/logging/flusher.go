package logging

import (
	"context"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"gorm.io/gorm"
)

// OpenAppLogFlusher implements buffer.Flusher for the open_app_log buffer (v11
// app/common/buffer/flusher/OpenAppLogFlusher.php). open_app_log is an
// append-only log (no updated_at column), so a flush expands each member's
// "count" into that many INSERT rows rather than merging a counter column;
// created_at is the flush moment, an approximation of the real call moment
// (the CounterBuffer count model drops the per-incr timestamp by design — the
// v11 documented difference, worst-case ~buffer interval + queue latency).
type OpenAppLogFlusher struct {
	now func() time.Time
}

// NewOpenAppLogFlusher returns an open_app_log Flusher. created_at uses
// time.Now; tests may override the unexported now field.
func NewOpenAppLogFlusher() *OpenAppLogFlusher {
	return &OpenAppLogFlusher{now: time.Now}
}

// Name implements buffer.Flusher.
func (f *OpenAppLogFlusher) Name() string { return BufferName }

// UpsertChunk implements buffer.Flusher. rows maps member => field => count.
// It decodes each member (dropping any not produced by LogCall's member
// encoding), clamps each column to its v11 width, and batch-inserts "count"
// rows per member through the caller's transaction (so the business write and
// the buffer_flush_log ledger row commit atomically). A member with count<=0 is
// skipped; a member whose dimensions no longer parse is dropped defensively
// without failing the chunk. The write is a pure append: there is no
// updated_at column and no update path.
func (f *OpenAppLogFlusher) UpsertChunk(ctx context.Context, tx *gorm.DB, rows map[string]map[string]uint32) error {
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

	data := make([]openAppLogRow, 0, len(rows))
	for _, m := range members {
		count := rows[m][FieldCount]
		if count == 0 {
			continue
		}
		e, ok := splitMember(m)
		if !ok {
			continue
		}
		row := openAppLogRow{
			AppID:      e.AppID,
			AppKey:     truncateRunes(e.AppKey, maxAppKeyLen),
			Method:     truncateRunes(e.Method, maxMethodLen),
			Path:       truncateRunes(e.Path, maxPathLen),
			StatusCode: e.StatusCode,
			IP:         truncateRunes(e.IP, maxIPLen),
			CreatedAt:  now,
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

// openAppLogRow is the GORM row shape for open_app_log, matching the v11
// migration 20260920000102_create_open_app_log_table.php. It is unexported:
// the table is written only through this flusher and cleaned by LogPruner.
// There is deliberately no UpdatedAt field — open_app_log is append-only (v11
// OpenAppLogFlusher writes only created_at; spec 17-open.md §B/§H2).
type openAppLogRow struct {
	ID         uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	AppID      uint64    `gorm:"column:app_id;index:idx_app_id_created_at,priority:1"`
	AppKey     string    `gorm:"column:app_key;size:64"`
	Method     string    `gorm:"column:method;size:10"`
	Path       string    `gorm:"column:path;size:255"`
	StatusCode uint16    `gorm:"column:status_code"`
	IP         string    `gorm:"column:ip;size:45"`
	CreatedAt  time.Time `gorm:"column:created_at;index:idx_app_id_created_at,priority:2;index:idx_created_at"`
}

// TableName pins the model to v11's open_app_log table name.
func (openAppLogRow) TableName() string { return "open_app_log" }

// Entry returns the buffer registry entry for open_app_log, ready to be merged
// into the shared buffer registry by the integrator (the D16
// bufferflush.DefaultRegistry currently lists only the delivered hit counters
// and search_query_log is wired the same way by the sibling search/querylog
// package).
func Entry() buffer.Entry {
	return buffer.Entry{Name: BufferName, Fields: []string{FieldCount}, Flusher: NewOpenAppLogFlusher()}
}

// Registry returns a buffer.Registry containing only the open_app_log entry,
// for standalone use (tests, or an integrator building a dedicated flush
// service for this buffer).
func Registry() *buffer.Registry {
	return buffer.NewRegistry([]buffer.Entry{Entry()})
}
