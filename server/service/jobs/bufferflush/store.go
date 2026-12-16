// Package bufferflush implements the D16 shared buffer-flush orchestrator
// (v11 app/common/buffer/BufferFlushService.php): lock → RENAME drain →
// chunk → business-table upsert + buffer_flush_log in one transaction per
// chunk → HDEL → mark cleaned → release lock, plus the crash recovery that
// makes the flush exactly-once. The sibling service/jobs/buffer package owns
// the registry, the write side (CounterBuffer) and the Flusher interface.
//
// The "truth lives only in MySQL" recovery rule from v11 is preserved: the
// Valkey side carries no TTL'd cleanup manifest — every chunk's member list is
// recorded in buffer_flush_log.members (JSON) with a NULL cleaned_at until the
// Valkey HDEL is done, so a crash between "committed" and "HDEL'd" is repaired
// on the next flush(name) by re-HDELing exactly those members and marking
// cleaned_at. HDEL of an already-deleted member is a safe no-op, so the replay
// never double-counts.
package bufferflush

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// flushLogRow is the buffer_flush_log row shape (v11
// 20260911000003_create_buffer_flush_log.php): composite primary key
// (batch_id, chunk_no), the JSON member list used for crash-recovery HDEL, and
// cleaned_at (NULL until the Valkey side is cleaned).
type flushLogRow struct {
	BatchID   string  `gorm:"column:batch_id;primaryKey"`
	ChunkNo   int     `gorm:"column:chunk_no;primaryKey"`
	Name      string  `gorm:"column:name"`
	Rows      int     `gorm:"column:rows"`
	Members   string  `gorm:"column:members"` // JSON array of member strings
	CleanedAt *string `gorm:"column:cleaned_at"`
	CreatedAt string  `gorm:"column:created_at"`
}

// TableName pins the table to v11's buffer_flush_log.
func (flushLogRow) TableName() string { return "buffer_flush_log" }

// logStore is the buffer_flush_log persistence surface. The GORM adapter uses
// the caller's transaction so the ledger row and the business upsert commit
// atomically (v11 Db::transaction wraps both).
type logStore struct {
	db *gorm.DB
}

// newLogStore returns a logStore backed by db.
func newLogStore(db *gorm.DB) *logStore { return &logStore{db: db} }

// insert writes one chunk's ledger row within tx.
func (s *logStore) insert(ctx context.Context, tx *gorm.DB, batchID string, chunkNo int, name string, members []string, now time.Time) error {
	encoded, err := json.Marshal(members)
	if err != nil {
		return err
	}
	row := flushLogRow{
		BatchID:   batchID,
		ChunkNo:   chunkNo,
		Name:      name,
		Rows:      len(members),
		Members:   string(encoded),
		CreatedAt: now.UTC().Format("2006-01-02 15:04:05"),
	}
	return tx.WithContext(ctx).Create(&row).Error
}

// markCleaned sets cleaned_at on one (batch_id, chunk_no) row — the HDEL is
// done, the chunk is fully settled.
func (s *logStore) markCleaned(ctx context.Context, batchID string, chunkNo int, now time.Time) error {
	return s.db.WithContext(ctx).Model(&flushLogRow{}).
		Where("batch_id = ? AND chunk_no = ?", batchID, chunkNo).
		Update("cleaned_at", now.UTC().Format("2006-01-02 15:04:05")).Error
}

// maxChunkNo returns the highest chunk_no already recorded for batchID, and
// whether any row exists. v11 nextChunkNo() counts first because think-orm's
// max() returns 0 (not null) on an empty set, which would otherwise mistake a
// fresh batch for one that already committed chunk 0.
func (s *logStore) maxChunkNo(ctx context.Context, batchID string) (exists bool, max int, err error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&flushLogRow{}).
		Where("batch_id = ?", batchID).Count(&count).Error; err != nil {
		return false, 0, err
	}
	if count == 0 {
		return false, 0, nil
	}
	var m int
	if err := s.db.WithContext(ctx).Raw(
		"SELECT COALESCE(MAX(chunk_no), 0) FROM buffer_flush_log WHERE batch_id = ?", batchID,
	).Scan(&m).Error; err != nil {
		return true, 0, err
	}
	return true, m, nil
}

// uncleanedRows returns every (batch_id, chunk_no, members) row for name whose
// business data committed but whose Valkey HDEL is not yet done
// (cleaned_at IS NULL). This is the crash-recovery source of truth.
func (s *logStore) uncleanedRows(ctx context.Context, name string) ([]uncleanedRow, error) {
	var rows []flushLogRow
	if err := s.db.WithContext(ctx).Model(&flushLogRow{}).
		Where("name = ? AND cleaned_at IS NULL", name).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]uncleanedRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, uncleanedRow{
			BatchID: r.BatchID,
			ChunkNo: r.ChunkNo,
			Members: decodeMembers(r.Members),
		})
	}
	return out, nil
}

// cleanupOld deletes ledger rows that are already cleaned and older than
// retentionDays, bounded by batch size. It returns the count of uncleaned rows
// older than retentionDays (a stuck-signal for human investigation), never
// deleting them — deleting an uncleaned row would destroy the only clue that a
// name's Valkey cleanup never finished.
func (s *logStore) cleanupOld(ctx context.Context, retentionDays int, batch int, now time.Time) (stuck int64, err error) {
	cutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
	if err := s.db.WithContext(ctx).
		Where("cleaned_at IS NOT NULL AND cleaned_at < ?", cutoff).
		Limit(batch).
		Delete(&flushLogRow{}).Error; err != nil {
		return 0, err
	}
	if err := s.db.WithContext(ctx).Model(&flushLogRow{}).
		Where("cleaned_at IS NULL AND created_at < ?", cutoff).
		Count(&stuck).Error; err != nil {
		return 0, err
	}
	return stuck, nil
}

// uncleanedRow is one crash-recovery row.
type uncleanedRow struct {
	BatchID string
	ChunkNo int
	Members []string
}

// decodeMembers parses the JSON member list, tolerating null/empty (v11 maps
// non-array or absent members to an empty list).
func decodeMembers(raw string) []string {
	if raw == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	return list
}
