package msgstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
	"gorm.io/gorm"
)

// SMSStore adapts sms.Store to a *gorm.DB over the v11 `msg` table (type=1 for
// SMS). code always holds hash('sha256', plaintext), never the plaintext.
type SMSStore struct {
	db *gorm.DB
}

// NewSMSStore returns an SMSStore backed by db.
func NewSMSStore(db *gorm.DB) *SMSStore {
	return &SMSStore{db: db}
}

var _ sms.Store = (*SMSStore)(nil)

// InvalidateOldCodes implements sms.Store: set consumed_at on every unconsumed
// (target, scene, type=1) row — v11's UPDATE ... WHERE consumed_at IS NULL,
// which makes any prior code for the same target+scene unusable the moment a
// new one is issued.
func (s *SMSStore) InvalidateOldCodes(ctx context.Context, target, scene string, at time.Time) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE msg SET consumed_at = ? WHERE target = ? AND scene = ? AND type = ? AND consumed_at IS NULL",
		at.UTC().Format(timeLayout), target, scene, sms.TypeSMS,
	).Error
}

// Insert implements sms.Store: write one msg row and return its id.
func (s *SMSStore) Insert(ctx context.Context, row sms.MsgRow) (int64, error) {
	return insertMsg(ctx, s.db, &msgRecord{
		UserID:      row.UserID,
		Type:        int(row.Type),
		Scene:       row.Scene,
		Status:      int(row.Status),
		Target:      row.Target,
		Code:        row.Code,
		Content:     row.Content,
		CreatedStr:  formatTime(row.CreatedAt),
		ExpiresStr:  formatTime(row.ExpiresAt),
		Attempts:    row.Attempts,
		ConsumedStr: formatTimePtr(row.ConsumedAt),
	})
}

// FindLatestUnconsumed implements sms.Store: the newest (highest id) unconsumed
// (target, scene, type=1) row, or found=false.
func (s *SMSStore) FindLatestUnconsumed(ctx context.Context, target, scene string) (*sms.MsgRow, bool, error) {
	var (
		id         int64
		userID     int64
		mtype      int
		mstatus    int
		mcode      string
		mcontent   string
		createdAt  sql.NullString
		expiresAt  sql.NullString
		attempts   int
		consumedAt sql.NullString
	)
	err := s.db.WithContext(ctx).
		Table("msg").
		Select("id", "user_id", "type", "status", "code", "content", "created_at", "expires_at", "attempts", "consumed_at").
		Where("target = ? AND scene = ? AND type = ? AND consumed_at IS NULL", target, scene, sms.TypeSMS).
		Order("id DESC").
		Limit(1).
		Row().Scan(&id, &userID, &mtype, &mstatus, &mcode, &mcontent, &createdAt, &expiresAt, &attempts, &consumedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &sms.MsgRow{
		ID:         id,
		UserID:     userID,
		Type:       int8(mtype),
		Scene:      scene,
		Status:     int8(mstatus),
		Target:     target,
		Code:       mcode,
		Content:    mcontent,
		CreatedAt:  parseTime(createdAt),
		ExpiresAt:  parseTime(expiresAt),
		Attempts:   attempts,
		ConsumedAt: parseTimePtr(consumedAt),
	}, true, nil
}

// MarkConsumed implements sms.Store: set consumed_at on the row (success,
// expiry and the attempt cap).
func (s *SMSStore) MarkConsumed(ctx context.Context, id int64, at time.Time) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE msg SET consumed_at = ? WHERE id = ?", at.UTC().Format(timeLayout), id,
	).Error
}

// SetAttempts implements sms.Store: overwrite the row's attempts counter and,
// when consume is true, also set consumed_at in the same UPDATE (v11's single
// UPDATE on a failed verify). The attempts value is caller-supplied (the sms
// service reads the row and computes attempts+1, exactly like v11's read-then-
// write); there is no column self-reference, so the single UPDATE behaves
// identically on MySQL and SQLite.
func (s *SMSStore) SetAttempts(ctx context.Context, id int64, attempts int, consume bool, at time.Time) error {
	query := "UPDATE msg SET attempts = ?"
	args := []interface{}{attempts}
	if consume {
		query += ", consumed_at = ?"
		args = append(args, at.UTC().Format(timeLayout))
	}
	query += " WHERE id = ?"
	args = append(args, id)
	return s.db.WithContext(ctx).Exec(query, args...).Error
}

// MarkSent implements sms.Store: set status=1 after a successful Deliver.
func (s *SMSStore) MarkSent(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Exec("UPDATE msg SET status = 1 WHERE id = ?", id).Error
}

// MarkFailed implements sms.Store: overwrite content with the already-prefixed,
// truncated failure text (the sms service does the prefix/truncate).
func (s *SMSStore) MarkFailed(ctx context.Context, id int64, content string) error {
	return s.db.WithContext(ctx).Exec("UPDATE msg SET content = ? WHERE id = ?", content, id).Error
}
