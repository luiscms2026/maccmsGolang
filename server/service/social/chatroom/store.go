// GORM persistence adapter for the chatroom slice: the concrete Repository the
// Service deliberately left to the integrator (see service.go "Repository" and
// chatroom.go "later GORM/Valkey/SSE adapter" wiring note). It binds the send /
// pull / mute / unmute paths to the real `chat_message`, `chat_mute` and `user`
// tables and owns exactly the persistence concerns this slice needs:
//
//  1. chat_message insert on send (always status=1, no pre-submit review) and
//     the two read shapes ListAfter / ListLatest (status=1 only, the adapter's
//     responsibility — the service trusts it never returns blocked rows);
//  2. the member existence check behind mute/unmute (v11
//     ChatroomService::assertUserExists selects only the target user id);
//  3. the append-only chat_mute audit ledger: AppendMute only ever inserts an
//     action='mute'|'unmute' row and has no update/delete method, so the
//     stage-17 "审计只追加" contract is enforced by construction. The Valkey
//     TTL key remains the runtime mute authority (see valkey.go); this table is
//     only the queryable ledger and is never consulted at runtime.
//
// The tables carry no GORM deleted_at soft-delete column (01-boundaries: the
// domain recycles via the real `status` column, not a synthetic tombstone), so
// the row structs map the v11 migrations literally.
package chatroom

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// chatMessageRow is the GORM scan/write shape of the `chat_message` table,
// mirroring database/migrations/20260910000011_create_social_tables.php
// (biginteger id, integer vod_id/user_id, varchar user_name(30)/content(500)/
// ip(45), tinyinteger status, mediuminteger report, datetime created_at).
type chatMessageRow struct {
	ID        int64     `gorm:"column:id;primaryKey"`
	VodID     int64     `gorm:"column:vod_id"`
	UserID    int64     `gorm:"column:user_id"`
	UserName  string    `gorm:"column:user_name"`
	Content   string    `gorm:"column:content"`
	IP        string    `gorm:"column:ip"`
	Status    int8      `gorm:"column:status"`
	Report    int32     `gorm:"column:report"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName pins the model to v11's chat_message table name.
func (chatMessageRow) TableName() string { return "chat_message" }

// chatMuteRow is the GORM scan/write shape of the `chat_mute` audit-ledger
// table, mirroring 20260917000001_create_chat_mute_table.php plus the `action`
// column added by 20260917000002_add_action_to_chat_mute_table.php.
type chatMuteRow struct {
	ID        int64     `gorm:"column:id;primaryKey"`
	UserID    int64     `gorm:"column:user_id"`
	Action    string    `gorm:"column:action"`
	AdminID   int64     `gorm:"column:admin_id"`
	Minutes   int       `gorm:"column:minutes"`
	ExpiresAt time.Time `gorm:"column:expires_at"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName pins the model to v11's chat_mute table name.
func (chatMuteRow) TableName() string { return "chat_mute" }

// userIDRow is the minimal `user` projection for the existence check (v11
// assertUserExists selects only id).
type userIDRow struct {
	ID int64 `gorm:"column:id"`
}

// TableName pins the model to v11's user table name.
func (userIDRow) TableName() string { return "user" }

// Store is the GORM Repository adapter: it binds Service to the real
// chat_message, chat_mute and user tables.
type Store struct {
	db *gorm.DB
}

// NewStore returns a Repository backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Compile-time assertion that Store satisfies Repository.
var _ Repository = (*Store)(nil)

// InsertMessage implements Repository: inserts a chat_message row (the service
// always passes Status=StatusNormal — no pre-submit review) and returns it with
// its assigned id filled in.
func (s *Store) InsertMessage(ctx context.Context, m Message) (*Message, error) {
	row := fromMessage(m)
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := toMessage(&row)
	return &out, nil
}

// ListAfter implements Repository: the status=1 rows for vodID with id>afterID,
// ordered id ascending, limited to limit.
func (s *Store) ListAfter(ctx context.Context, vodID, afterID int64, limit int) ([]Message, error) {
	var rows []chatMessageRow
	err := s.db.WithContext(ctx).
		Where("vod_id = ? AND status = ? AND id > ?", vodID, StatusNormal, afterID).
		Order("id ASC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return toMessages(rows), nil
}

// ListLatest implements Repository: the newest limit status=1 rows for vodID,
// ordered id descending (highest first); the service flips the result back to
// ascending for the first-load branch.
func (s *Store) ListLatest(ctx context.Context, vodID int64, limit int) ([]Message, error) {
	var rows []chatMessageRow
	err := s.db.WithContext(ctx).
		Where("vod_id = ? AND status = ?", vodID, StatusNormal).
		Order("id DESC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return toMessages(rows), nil
}

// UserExists implements Repository: reports whether the member id exists (v11
// assertUserExists), folding gorm.ErrRecordNotFound into false.
func (s *Store) UserExists(ctx context.Context, userID int64) (bool, error) {
	var row userIDRow
	err := s.db.WithContext(ctx).
		Model(&userIDRow{}).
		Select("id").
		Where("id = ?", userID).
		Take(&row).Error
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return false, nil
	default:
		return false, err
	}
}

// AppendMute implements Repository: appends one chat_mute ledger row
// (action=mute|unmute) and returns it with its assigned id. The adapter only
// ever inserts — it has no update or delete method — so the append-only
// contract is enforced by construction.
func (s *Store) AppendMute(ctx context.Context, m MuteRow) (*MuteRow, error) {
	row := fromMuteRow(m)
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := toMuteRow(&row)
	return &out, nil
}

// fromMessage projects a domain Message into the stored chat_message shape.
func fromMessage(m Message) chatMessageRow {
	return chatMessageRow{
		ID:        m.ID,
		VodID:     m.VodID,
		UserID:    m.UserID,
		UserName:  m.UserName,
		Content:   m.Content,
		IP:        m.IP,
		Status:    int8(m.Status),
		Report:    m.Report,
		CreatedAt: parseCreatedAt(m.CreatedAt),
	}
}

// toMessage projects a stored chat_message row into the domain Message shape.
func toMessage(r *chatMessageRow) Message {
	return Message{
		ID:        r.ID,
		VodID:     r.VodID,
		UserID:    r.UserID,
		UserName:  r.UserName,
		Content:   r.Content,
		IP:        r.IP,
		Status:    Status(r.Status),
		Report:    r.Report,
		CreatedAt: formatCreatedAt(r.CreatedAt),
	}
}

// toMessages projects a slice of stored chat_message rows.
func toMessages(rows []chatMessageRow) []Message {
	out := make([]Message, len(rows))
	for i := range rows {
		out[i] = toMessage(&rows[i])
	}
	return out
}

// fromMuteRow projects a domain MuteRow into the stored chat_mute shape.
func fromMuteRow(m MuteRow) chatMuteRow {
	return chatMuteRow{
		ID:        m.ID,
		UserID:    m.UserID,
		Action:    string(m.Action),
		AdminID:   m.AdminID,
		Minutes:   m.Minutes,
		ExpiresAt: parseCreatedAt(m.ExpiresAt),
		CreatedAt: parseCreatedAt(m.CreatedAt),
	}
}

// toMuteRow projects a stored chat_mute row into the domain MuteRow shape.
func toMuteRow(r *chatMuteRow) MuteRow {
	return MuteRow{
		ID:        r.ID,
		UserID:    r.UserID,
		Action:    Action(r.Action),
		AdminID:   r.AdminID,
		Minutes:   r.Minutes,
		ExpiresAt: formatCreatedAt(r.ExpiresAt),
		CreatedAt: formatCreatedAt(r.CreatedAt),
	}
}

// parseCreatedAt parses the domain's "2006-01-02 15:04:05" string into a
// time.Time in UTC. The domain value carries no zone (v11 date('Y-m-d H:i:s')),
// so UTC keeps the round-trip exact and avoids a scan-time format drift. An
// empty or unparseable value yields the zero time.
func parseCreatedAt(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation(CreatedAtFormat, s, time.UTC)
	if err != nil {
		return time.Time{}
	}
	return t
}

// formatCreatedAt formats a stored time.Time back to the v11 "2006-01-02
// 15:04:05" string (UTC, no zone), so Pull/Mute return the same shape v11
// formatPublic/mute() expose. The zero time formats back to "".
func formatCreatedAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(CreatedAtFormat)
}
