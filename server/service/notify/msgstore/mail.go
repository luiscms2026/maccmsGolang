package msgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"gorm.io/gorm"
)

// MailStore adapts mail.Store to a *gorm.DB over the v11 `msg` table and the
// `user.mail_notify_pref` JSON column. The one-time consume guard and the
// attempt cap are single conditional UPDATEs (consumed_at IS NULL), so
// concurrent verifies cannot double-consume and a storage error surfaces
// instead of being reported as a success.
type MailStore struct {
	db *gorm.DB
}

// NewMailStore returns a MailStore backed by db.
func NewMailStore(db *gorm.DB) *MailStore {
	return &MailStore{db: db}
}

var _ mail.Store = (*MailStore)(nil)

// FindLatestUnconsumed implements mail.Store: the newest (id DESC) still
// unconsumed row for (target, scene, type), or found=false.
func (s *MailStore) FindLatestUnconsumed(ctx context.Context, target, scene string, typ int) (*mail.Message, bool, error) {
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
		Where("target = ? AND scene = ? AND type = ? AND consumed_at IS NULL", target, scene, typ).
		Order("id DESC").
		Limit(1).
		Row().Scan(&id, &userID, &mtype, &mstatus, &mcode, &mcontent, &createdAt, &expiresAt, &attempts, &consumedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &mail.Message{
		ID:         id,
		UserID:     userID,
		Type:       mtype,
		Scene:      scene,
		Status:     mstatus,
		Target:     target,
		Code:       mcode,
		Content:    mcontent,
		CreatedAt:  parseTime(createdAt),
		ExpiresAt:  parseTimePtr(expiresAt),
		Attempts:   attempts,
		ConsumedAt: parseTimePtr(consumedAt),
	}, true, nil
}

// InsertMessage implements mail.Store: write one msg row and return its id.
func (s *MailStore) InsertMessage(ctx context.Context, m mail.Message) (int64, error) {
	return insertMsg(ctx, s.db, &msgRecord{
		UserID:      m.UserID,
		Type:        m.Type,
		Scene:       m.Scene,
		Status:      m.Status,
		Target:      m.Target,
		Code:        m.Code,
		Content:     m.Content,
		CreatedStr:  formatTime(m.CreatedAt),
		ExpiresStr:  formatTimePtr(m.ExpiresAt),
		Attempts:    m.Attempts,
		ConsumedStr: formatTimePtr(m.ConsumedAt),
	})
}

// TryConsume implements mail.Store with the consumed_at IS NULL guard: exactly
// one caller of the conditional update reports consumed=true.
func (s *MailStore) TryConsume(ctx context.Context, id int64, at time.Time) (bool, error) {
	res := s.db.WithContext(ctx).Exec(
		"UPDATE msg SET consumed_at = ? WHERE id = ? AND consumed_at IS NULL",
		at.UTC().Format(timeLayout), id,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// TryIncrementAttempts implements mail.Store: atomically increment attempts
// and, when the new count reaches max, set consumed_at in the same UPDATE
// (v11's single UPDATE on a failed verify). The consumed_at assignment is
// written BEFORE the attempts increment so that its `attempts + 1 >= ?`
// expression reads the pre-increment value on both MySQL (single-table UPDATE
// assignments evaluate left-to-right) and SQLite (all assignments read the old
// row): either way the condition is "old attempts + 1 reached max", never
// "old attempts + 2". The increment is computed from the stored value, so
// concurrent wrong attempts cannot lose counts.
func (s *MailStore) TryIncrementAttempts(ctx context.Context, id int64, max int, at time.Time) (bool, error) {
	res := s.db.WithContext(ctx).Exec(
		"UPDATE msg SET consumed_at = CASE WHEN attempts + 1 >= ? THEN ? ELSE consumed_at END, attempts = attempts + 1 WHERE id = ? AND consumed_at IS NULL",
		max, at.UTC().Format(timeLayout), id,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ConsumeUnconsumed implements mail.Store: mark every still-unconsumed row for
// (target, scene, type) as consumed (a new code invalidates the old ones).
func (s *MailStore) ConsumeUnconsumed(ctx context.Context, target, scene string, typ int, at time.Time) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE msg SET consumed_at = ? WHERE target = ? AND scene = ? AND type = ? AND consumed_at IS NULL",
		at.UTC().Format(timeLayout), target, scene, typ,
	).Error
}

// MarkSent implements mail.Store: set status=1 (deliver success).
func (s *MailStore) MarkSent(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Exec("UPDATE msg SET status = 1 WHERE id = ?", id).Error
}

// MarkFailed implements mail.Store: record a failure reason into content
// (v11 markFailed prefixes "[failed] " and truncates to 255 runes).
func (s *MailStore) MarkFailed(ctx context.Context, id int64, reason string) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE msg SET content = ? WHERE id = ?",
		truncateRunes("[failed] "+reason, 255), id,
	).Error
}

// logScanRow is the read shape for ListLogs; created_at is scanned as a string
// and normalized at the boundary (see parseTimePtr).
type logScanRow struct {
	ID        int64          `gorm:"column:id"`
	UserID    int64          `gorm:"column:user_id"`
	Type      int            `gorm:"column:type"`
	Scene     string         `gorm:"column:scene"`
	Status    int            `gorm:"column:status"`
	Target    string         `gorm:"column:target"`
	Content   string         `gorm:"column:content"`
	CreatedAt sql.NullString `gorm:"column:created_at"`
}

// ListLogs implements mail.Store: the email channel (type=0) ledger, filtered
// by the already-validated LogQuery, ordered id DESC, paginated, with the
// total count before pagination.
func (s *MailStore) ListLogs(ctx context.Context, q mail.LogQuery) ([]mail.LogRow, int64, error) {
	query := s.db.WithContext(ctx).Table("msg").Where("type = ?", mail.TypeEmail)
	if q.Target != "" {
		query = query.Where("target = ?", q.Target)
	}
	if q.Scene != "" {
		query = query.Where("scene = ?", q.Scene)
	}
	if q.Type != nil {
		query = query.Where("type = ?", *q.Type)
	}
	if q.Status != nil {
		query = query.Where("status = ?", *q.Status)
	}
	if q.From != nil {
		query = query.Where("created_at >= ?", q.From.UTC().Format(timeLayout))
	}
	if q.To != nil {
		query = query.Where("created_at <= ?", q.To.UTC().Format(timeLayout))
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []logScanRow
	err := query.Select("id", "user_id", "type", "scene", "status", "target", "content", "created_at").
		Order("id DESC").
		Offset(q.Offset).
		Limit(q.Limit).
		Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}

	out := make([]mail.LogRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, mail.LogRow{
			ID:        r.ID,
			UserID:    r.UserID,
			Type:      r.Type,
			Scene:     r.Scene,
			Status:    r.Status,
			Target:    r.Target,
			Content:   r.Content,
			CreatedAt: parseTimePtr(r.CreatedAt),
		})
	}
	return out, total, nil
}

// FindUserMailPref implements mail.Store. found=false means the member row is
// missing (sql.ErrNoRows). A present row whose JSON column is NULL/empty returns
// found=true with an empty map, so Unsubscribe can write {type:false} instead of
// silently no-op — v11 keys the decision off the user row's existence.
func (s *MailStore) FindUserMailPref(ctx context.Context, userID int64) (map[string]bool, bool, error) {
	var raw sql.NullString
	err := s.db.WithContext(ctx).
		Table("user").
		Select("mail_notify_pref").
		Where("id = ?", userID).
		Limit(1).
		Row().Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !raw.Valid || raw.String == "" || raw.String == "null" {
		// Member row exists but the JSON column is NULL/empty: found=true with an
		// empty map, so Unsubscribe writes {type:false} rather than silently
		// no-op (v11 keys off the user row's existence).
		return map[string]bool{}, true, nil
	}
	var pref map[string]bool
	if err := json.Unmarshal([]byte(raw.String), &pref); err != nil {
		return nil, false, err
	}
	return pref, true, nil
}

// UpdateUserMailPref implements mail.Store: write user.mail_notify_pref as a
// JSON object. A missing member row is a no-op (v11 unsubscribe silently
// ignores a missing member).
func (s *MailStore) UpdateUserMailPref(ctx context.Context, userID int64, pref map[string]bool) error {
	data, err := json.Marshal(pref)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Exec(
		"UPDATE user SET mail_notify_pref = ? WHERE id = ?", string(data), userID,
	).Error
}
