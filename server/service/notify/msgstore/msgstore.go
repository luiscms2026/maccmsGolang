// Package msgstore provides the production GORM adapters for the D12 notify
// mail and sms slices' persistence boundaries. It implements mail.Store and
// sms.Store against the v11 `msg` table (the verification-code / mail / sms
// ledger — migrations 20260910000010_create_notify_tables.php and
// 20260917000004_alter_msg_table_for_mail_codes.php) and the
// `user.mail_notify_pref` JSON column
// (20260917000005_add_mail_notify_pref_to_user.php).
//
// The adapters are deliberately self-contained: they depend only on *gorm.DB
// (already a server dependency) and the mail/sms interface types, so the
// integrator wires them without editing the mail or sms packages. Every
// one-time / attempt-cap transition is a single conditional UPDATE — the
// consumed_at IS NULL guard and the attempt cap live in SQL, never in a
// read-then-write round trip — so concurrent verifies cannot double-consume
// and a storage error is surfaced instead of being reported as a success.
//
// Datetime handling: columns are written as the v11 naive literal
// date('Y-m-d H:i:s') rendered in UTC (the canonical location for this
// ledger), and read back by accepting both that literal and the
// RFC3339/RFC3339Nano text database/sql produces when the production
// parseTime=true MySQL dialector scans a DATETIME into a string column (the
// wave-9 S41203 P1). A NULL/blank/unparseable value decodes to the Go zero
// time (or a nil pointer), so expiry and consume semantics never depend on the
// dialector's parseTime setting.
package msgstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"gorm.io/gorm"
)

// timeLayout is the msg.created_at / expires_at / consumed_at datetime format
// (PHP date('Y-m-d H:i:s'); identical to mail.TimeLayout).
const timeLayout = mail.TimeLayout

// msgRecord is the GORM record shape for the v11 `msg` table. The nullable
// datetime columns are *string so a nil value maps to SQL NULL; the field
// names are deliberately not CreatedAt/UpdatedAt/DeletedAt so GORM never
// auto-fills timestamps on Create.
type msgRecord struct {
	ID          int64   `gorm:"column:id;primaryKey;autoIncrement"`
	UserID      int64   `gorm:"column:user_id"`
	Type        int     `gorm:"column:type"`
	Scene       string  `gorm:"column:scene"`
	Status      int     `gorm:"column:status"`
	Target      string  `gorm:"column:target"`
	Code        string  `gorm:"column:code"`
	Content     string  `gorm:"column:content"`
	CreatedStr  *string `gorm:"column:created_at"`
	ExpiresStr  *string `gorm:"column:expires_at"`
	Attempts    int     `gorm:"column:attempts"`
	ConsumedStr *string `gorm:"column:consumed_at"`
}

// TableName implements gorm.Tabler.
func (msgRecord) TableName() string { return "msg" }

// formatTime renders a time as the v11 datetime literal in UTC, or nil (SQL
// NULL) for the zero time. Writing and reading both canonicalize to UTC so an
// expiry comparison (an absolute-instant comparison) is location-agnostic.
func formatTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(timeLayout)
	return &s
}

// formatTimePtr renders a nullable time as the v11 datetime literal in UTC, or
// nil (SQL NULL) for a nil pointer / zero time.
func formatTimePtr(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := t.UTC().Format(timeLayout)
	return &s
}

// parseTimeText parses one datetime value read from the store. It accepts the
// v11 'Y-m-d H:i:s' literal (the SQLite regression schema and parseTime=false
// MySQL read return that text) and the RFC3339/RFC3339Nano text database/sql
// produces when the production parseTime=true MySQL dialector scans a DATETIME
// into a string column, always normalized to UTC. A blank or unparseable value
// yields the zero time.
func parseTimeText(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{timeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// parseTime parses a nullable datetime value into time.Time (zero time when
// NULL/blank/unparseable).
func parseTime(s sql.NullString) time.Time {
	if !s.Valid {
		return time.Time{}
	}
	return parseTimeText(s.String)
}

// parseTimePtr parses a nullable datetime value into *time.Time (nil when
// NULL/blank/unparseable).
func parseTimePtr(s sql.NullString) *time.Time {
	if !s.Valid {
		return nil
	}
	t := parseTimeText(s.String)
	if t.IsZero() {
		return nil
	}
	return &t
}

// truncateRunes mirrors PHP mb_substr($s, 0, max): truncates to at most max
// characters (runes), not bytes.
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// insertMsg persists rec (a msgRecord) and returns its assigned id. GORM's
// Create omits the zero-valued autoIncrement id and reads the assigned id back
// (LastInsertId for sqlite/mysql).
func insertMsg(ctx context.Context, db *gorm.DB, rec *msgRecord) (int64, error) {
	if err := db.WithContext(ctx).Create(rec).Error; err != nil {
		return 0, err
	}
	return rec.ID, nil
}
