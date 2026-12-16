// Package pm — GORM persistence adapter for the D11 private-message slice.
//
// This file is the concrete wiring the pure Service / SendService slices
// deliberately left to the integrator (see the Repository / SendStore contracts
// in service.go / send.go). It binds the one-sided soft-delete and visibility
// rules to the real `user_pm` table and the send / block / settings gates to
// the `user`, `user_pm` and `user_block` tables, owning the persistence
// concerns the wave-9 R15 review listed as 待联调:
//
//  1. user_pm carries two independent soft-delete flags deleted_by_from /
//     deleted_by_to (one-sided conversation deletion, migration
//     20260917000003_add_stage9e_social_columns.php) plus the `status` column
//     (0=blocked hidden from both participants, 1=normal) — the adapter returns
//     raw rows and the service owns Message.VisibleTo;
//  2. user_block is keyed by the composite primary key (blocker_id, blocked_id)
//     with no surrogate key, so re-blocking is an idempotent duplicate insert
//     that refreshes created_at (v11 `duplicate(['created_at'])->insert`);
//  3. user.pm_allow_stranger is read/written by the send/settings slice.
//
// created_at is stored in the v11 `date('Y-m-d H:i:s')` text form — the same
// convention as service/social/follow and service/points/ledger — and the
// domain Message.CreatedAt time.Time is converted at the boundary. The read
// side accepts both that literal and the RFC3339/RFC3339Nano text database/sql
// produces when the production MySQL dialector (parseTime=true) scans a
// DATETIME into a string column (see parseCreatedAt).
package pm

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// createdAtLoc is the location used to interpret the offset-less v11
// `date('Y-m-d H:i:s')` wall-clock text stored in created_at. It defaults to
// time.Local to match the production MySQL dialector, which is opened with
// loc=Local (sys_init.go ToMysqlConfig) and therefore scans the same DATETIME
// back as a time.Time in the server's local location. Tests override it (the
// package tests run sequentially) to pin the non-UTC behavior deterministically.
var createdAtLoc = time.Local

// userPMRow is the GORM scan/write shape of the `user_pm` table, mirroring
// database/migrations/20260910000008_create_user_tables.php:152-166 plus the
// stage-9E soft-delete columns added by
// 20260917000003_add_stage9e_social_columns.php.
type userPMRow struct {
	ID            int64  `gorm:"column:id;primaryKey"`
	FromUID       int64  `gorm:"column:from_uid"`
	ToUID         int64  `gorm:"column:to_uid"`
	Content       string `gorm:"column:content"`
	IP            string `gorm:"column:ip"`
	IsRead        int8   `gorm:"column:is_read"`
	Status        int8   `gorm:"column:status"`
	DeletedByFrom int8   `gorm:"column:deleted_by_from"`
	DeletedByTo   int8   `gorm:"column:deleted_by_to"`
	CreatedAt     string `gorm:"column:created_at"`
}

// TableName pins the model to v11's user_pm table name.
func (userPMRow) TableName() string { return "user_pm" }

// userBlockRow is the GORM scan/write shape of the `user_block` table
// (20260917000003_add_stage9e_social_columns.php): composite primary key
// (blocker_id, blocked_id) with no surrogate key.
type userBlockRow struct {
	BlockerID int64  `gorm:"column:blocker_id;primaryKey"`
	BlockedID int64  `gorm:"column:blocked_id;primaryKey"`
	CreatedAt string `gorm:"column:created_at"`
}

// TableName pins the model to v11's user_block table name.
func (userBlockRow) TableName() string { return "user_block" }

// userSettingsRow is the minimal `user` projection for the send recipient
// lookup and the pm settings slice (id, pm_allow_stranger).
type userSettingsRow struct {
	ID              int64 `gorm:"column:id;primaryKey"`
	PMAllowStranger int8  `gorm:"column:pm_allow_stranger"`
}

// TableName pins the model to v11's user table name.
func (userSettingsRow) TableName() string { return "user" }

// Store is the GORM adapter that implements both Repository (the read /
// one-sided-delete slice) and SendStore (the send / block / settings slice)
// against the real user_pm, user_block and user tables.
type Store struct {
	db *gorm.DB
}

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Compile-time assertions that Store satisfies both persistence contracts.
var (
	_ Repository = (*Store)(nil)
	_ SendStore  = (*Store)(nil)
)

// ---- Repository (read / one-sided delete) ----

// ListForUser implements Repository: every user_pm row the user participates in
// (from_uid=userID OR to_uid=userID), unfiltered by visibility. The service
// applies Message.VisibleTo in Go.
func (s *Store) ListForUser(ctx context.Context, userID int64) ([]Message, error) {
	var rows []userPMRow
	err := s.db.WithContext(ctx).
		Where("from_uid = ? OR to_uid = ?", userID, userID).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(rows))
	for i := range rows {
		out = append(out, toMessage(&rows[i]))
	}
	return out, nil
}

// DeleteForSender implements Repository: marks deleted_by_from=1 on rows where
// from_uid=fromUID and to_uid=toUID (the sender hides the messages they sent
// to toUID).
func (s *Store) DeleteForSender(ctx context.Context, fromUID, toUID int64) error {
	return s.db.WithContext(ctx).
		Model(&userPMRow{}).
		Where("from_uid = ? AND to_uid = ?", fromUID, toUID).
		Update("deleted_by_from", 1).Error
}

// DeleteForRecipient implements Repository: marks deleted_by_to=1 on rows where
// from_uid=fromUID and to_uid=toUID (the recipient hides the messages they
// received from fromUID).
func (s *Store) DeleteForRecipient(ctx context.Context, fromUID, toUID int64) error {
	return s.db.WithContext(ctx).
		Model(&userPMRow{}).
		Where("from_uid = ? AND to_uid = ?", fromUID, toUID).
		Update("deleted_by_to", 1).Error
}

// MarkRead implements Repository: sets is_read=1 on rows where to_uid=toUID and
// from_uid=fromUID that are still unread and not deleted by the recipient
// (is_read=0 AND deleted_by_to=0), mirroring PmService::markRead, and returns
// the number of rows changed.
func (s *Store) MarkRead(ctx context.Context, toUID, fromUID int64) (int, error) {
	res := s.db.WithContext(ctx).
		Model(&userPMRow{}).
		Where("to_uid = ? AND from_uid = ? AND is_read = 0 AND deleted_by_to = 0", toUID, fromUID).
		Update("is_read", 1)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// ---- SendStore (send / block / settings) ----

// LookupUser implements SendStore: SELECT id, pm_allow_stranger FROM user WHERE
// id=?. A missing row maps to exists=false with no error (the service maps
// exists=false to ErrNotFound).
func (s *Store) LookupUser(ctx context.Context, userID int64) (bool, bool, error) {
	var row userSettingsRow
	err := s.db.WithContext(ctx).
		Model(&userSettingsRow{}).
		Select("id", "pm_allow_stranger").
		Where("id = ?", userID).
		Take(&row).Error
	switch {
	case err == nil:
		return true, row.PMAllowStranger != 0, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return false, false, nil
	default:
		return false, false, err
	}
}

// IsBlocked implements SendStore: reports whether blockerID has blocked
// blockedID (user_block where blocker_id=blockerID AND blocked_id=blockedID).
func (s *Store) IsBlocked(ctx context.Context, blockerID, blockedID int64) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).
		Model(&userBlockRow{}).
		Where("blocker_id = ? AND blocked_id = ?", blockerID, blockedID).
		Count(&count).Error
	return count > 0, err
}

// InsertBlock implements SendStore: inserts a user_block row idempotently on
// the composite key (blocker_id, blocked_id), refreshing created_at on conflict
// (v11 `duplicate(['created_at'])->insert`).
func (s *Store) InsertBlock(ctx context.Context, blockerID, blockedID int64) error {
	row := userBlockRow{
		BlockerID: blockerID,
		BlockedID: blockedID,
		CreatedAt: time.Now().In(createdAtLoc).Format(createdAtFormat),
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "blocker_id"}, {Name: "blocked_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"created_at"}),
	}).Create(&row).Error
}

// DeleteBlock implements SendStore: removes the user_block row (blocker_id,
// blocked_id); idempotent when the row is absent.
func (s *Store) DeleteBlock(ctx context.Context, blockerID, blockedID int64) error {
	return s.db.WithContext(ctx).
		Delete(&userBlockRow{}, "blocker_id = ? AND blocked_id = ?", blockerID, blockedID).Error
}

// InsertMessage implements SendStore: persists a new user_pm row and returns it
// with its assigned id. The input carries from_uid/to_uid/content/ip/status/
// created_at with ID zero; the store fills ID. The returned CreatedAt is
// re-read from the stored text so it is truncated to the second precision the
// column actually holds (SendResult.CreatedAt then matches a subsequent read).
func (s *Store) InsertMessage(ctx context.Context, m *Message) (*Message, error) {
	row := fromMessage(m)
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := toMessage(&row)
	return &out, nil
}

// SetAllowStranger implements SendStore: flips user.pm_allow_stranger to 1/0.
func (s *Store) SetAllowStranger(ctx context.Context, userID int64, allow bool) error {
	val := int8(0)
	if allow {
		val = 1
	}
	return s.db.WithContext(ctx).
		Model(&userSettingsRow{}).
		Where("id = ?", userID).
		Update("pm_allow_stranger", val).Error
}

// ---- conversions ----

// toMessage projects a stored user_pm row into the domain Message.
func toMessage(r *userPMRow) Message {
	return Message{
		ID:            r.ID,
		FromUID:       r.FromUID,
		ToUID:         r.ToUID,
		Content:       r.Content,
		IP:            r.IP,
		IsRead:        r.IsRead != 0,
		Status:        Status(r.Status),
		DeletedByFrom: r.DeletedByFrom != 0,
		DeletedByTo:   r.DeletedByTo != 0,
		CreatedAt:     parseCreatedAt(r.CreatedAt),
	}
}

// fromMessage projects a domain Message into the stored user_pm shape. ID is
// left zero so the surrogate key is assigned by the database. created_at is
// written as the v11 `date('Y-m-d H:i:s')` wall-clock text in createdAtLoc
// (time.Local by default): the production MySQL dialector is opened with
// loc=Local (sys_init.go ToMysqlConfig), so DATETIME round-trips the same
// instant when written and read back in the server's local location — matching
// v11's own date() literal and parseCreatedAt's interpretation of the bare
// string.
func fromMessage(m *Message) userPMRow {
	return userPMRow{
		FromUID:       m.FromUID,
		ToUID:         m.ToUID,
		Content:       m.Content,
		IP:            m.IP,
		IsRead:        boolToInt8(m.IsRead),
		Status:        int8(m.Status),
		DeletedByFrom: boolToInt8(m.DeletedByFrom),
		DeletedByTo:   boolToInt8(m.DeletedByTo),
		CreatedAt:     m.CreatedAt.In(createdAtLoc).Format(createdAtFormat),
	}
}

// boolToInt8 maps a bool to the 0/1 tinyint the migrations store.
func boolToInt8(b bool) int8 {
	if b {
		return 1
	}
	return 0
}

// parseCreatedAt parses one user_pm/user_block created_at value read from the
// store. It accepts the v11 `date('Y-m-d H:i:s')` literal (the SQLite
// regression schema stores the bare string) and the RFC3339/RFC3339Nano text
// database/sql produces when the production parseTime=true MySQL dialector
// scans a DATETIME column into a string field. The offset-less literal is
// interpreted in createdAtLoc (time.Local by default) so that an
// InsertMessage return value and a subsequent parseTime=true read resolve to
// the same instant — the wave-10 S1103 P1. A blank or unparseable value yields
// the zero time (the column is nullable in the migration).
func parseCreatedAt(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.ParseInLocation(createdAtFormat, s, createdAtLoc); err == nil {
		return t
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
