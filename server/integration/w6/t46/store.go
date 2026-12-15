// Package t46 is the wave-6 integration slice for the points milestone claim
// feature (D18 连签里程碑领取资格与重复请求). It wires the read-only
// milestone.Service (server/service/points/milestone) to its two real
// collaborators — sign.CurrentSerialDays (the streak arithmetic) and the points
// ledger (ledger.Service) — over a real SQLite database, and validates the
// eligibility decisions and duplicate-request idempotency across package
// boundaries.
//
// The milestone slice itself is untouched: this package supplies the two
// persistence adapters the slice's Store boundary requires (a GORM-backed
// milestone store and a GORM-backed ledger store sharing one transaction) plus
// the synthetic schema those adapters read and write. Everything here is a
// test fixture; no production wiring, registries, HTTP routes or external
// services are involved.
package t46

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	"gorm.io/gorm"
)

// createdAtLayout is the PHP date('Y-m-d H:i:s') layout shared by
// sign_milestone_log.created_at and points_log.created_at.
const createdAtLayout = "2006-01-02 15:04:05"

// schemaDDL is the minimal synthetic schema this slice touches, mirroring the
// v11 migration shapes:
//
//	sign_milestone (id, name, days, points, status=1 enabled)
//	sign_milestone_log PK (user_id, milestone_id)
//	sign_log PK (user_id, sign_date)
//	user (id, points, points_froze)
//	points_log + uk_idempotency_key
var schemaDDL = []string{
	`CREATE TABLE sign_milestone (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE TABLE sign_milestone_log (
		user_id INTEGER NOT NULL,
		milestone_id INTEGER NOT NULL,
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (user_id, milestone_id)
	)`,
	`CREATE TABLE sign_log (
		user_id INTEGER NOT NULL,
		sign_date TEXT NOT NULL,
		serial_days INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (user_id, sign_date)
	)`,
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		points INTEGER NOT NULL DEFAULT 0,
		points_froze INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE points_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		delta INTEGER NOT NULL,
		balance_after INTEGER NOT NULL,
		biz_type TEXT NOT NULL DEFAULT '',
		biz_id TEXT NOT NULL DEFAULT '',
		remark TEXT NOT NULL DEFAULT '',
		idempotency_key TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE UNIQUE INDEX uk_idempotency_key ON points_log (idempotency_key)`,
}

// isUniqueViolation reports whether err is a primary-key / unique-index
// conflict. glebarez/sqlite translates SQLITE_CONSTRAINT_* to
// gorm.ErrDuplicatedKey; the string check is a defensive fallback.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") || strings.Contains(s, "PRIMARY KEY constraint failed")
}

// gormLedgerStore is the GORM-backed ledger.Store adapter this fixture needs.
// It deliberately opens no transaction of its own: every method runs on the
// *gorm.DB it was handed, so when the milestone store binds it to a live
// transaction (tx) the points update and points_log insert join that same unit
// of work — the v11 requirement that the claim log and the ledger grant commit
// or roll back together.
type gormLedgerStore struct {
	db *gorm.DB
}

func (s *gormLedgerStore) accountExists(ctx context.Context, uid int64) (bool, error) {
	var n int64
	if err := s.db.WithContext(ctx).Raw("SELECT COUNT(*) FROM user WHERE id = ?", uid).Row().Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// FindByIdempotencyKey implements ledger.Store.
func (s *gormLedgerStore) FindByIdempotencyKey(ctx context.Context, fullKey string) (*ledger.Entry, error) {
	var e ledger.Entry
	err := s.db.WithContext(ctx).Raw(
		"SELECT id, user_id, delta, balance_after, biz_type, biz_id, remark, created_at FROM points_log WHERE idempotency_key = ?",
		fullKey,
	).Row().Scan(&e.ID, &e.UserID, &e.Delta, &e.BalanceAfter, &e.BizType, &e.BizID, &e.Remark, &e.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// insertRow writes one points_log row and returns its committed entry. A
// concurrent duplicate idempotency key resolves to the already-committed row.
func (s *gormLedgerStore) insertRow(ctx context.Context, uid, delta, balanceAfter int64, bizType, bizID, remark, fullKey string) (ledger.Result, error) {
	entry := ledger.Entry{
		UserID:       uid,
		Delta:        delta,
		BalanceAfter: balanceAfter,
		BizType:      bizType,
		BizID:        bizID,
		Remark:       remark,
		CreatedAt:    time.Now().Format(createdAtLayout),
	}
	res := s.db.WithContext(ctx).Exec(
		"INSERT INTO points_log (user_id, delta, balance_after, biz_type, biz_id, remark, idempotency_key, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		entry.UserID, entry.Delta, entry.BalanceAfter, entry.BizType, entry.BizID, entry.Remark, fullKey, entry.CreatedAt,
	)
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			if e, rerr := s.FindByIdempotencyKey(ctx, fullKey); rerr != nil {
				return ledger.Result{}, rerr
			} else if e != nil {
				return ledger.Result{Entry: *e, Replay: true}, nil
			}
		}
		return ledger.Result{}, res.Error
	}
	var id int64
	if err := s.db.WithContext(ctx).Raw("SELECT id FROM points_log WHERE idempotency_key = ?", fullKey).Row().Scan(&id); err != nil {
		return ledger.Result{}, err
	}
	entry.ID = id
	return ledger.Result{Entry: entry}, nil
}

// ApplyDelta implements ledger.Store: a deduction uses the conditional
// `points >= amount` update (never read-then-write); a credit requires the
// account to exist. Both then write one points_log row atomically with the
// update, on the caller's transaction.
func (s *gormLedgerStore) ApplyDelta(ctx context.Context, op ledger.DeltaOp) (ledger.Result, error) {
	if e, err := s.FindByIdempotencyKey(ctx, op.IdempotencyKey); err != nil {
		return ledger.Result{}, err
	} else if e != nil {
		return ledger.Result{Entry: *e, Replay: true}, nil
	}

	exists, err := s.accountExists(ctx, op.UID)
	if err != nil {
		return ledger.Result{}, err
	}
	if !exists {
		return ledger.Result{}, ledger.ErrNotFound
	}

	if op.Delta < 0 {
		amount := -op.Delta
		res := s.db.WithContext(ctx).Exec("UPDATE user SET points = points - ? WHERE id = ? AND points >= ?", amount, op.UID, amount)
		if res.Error != nil {
			return ledger.Result{}, res.Error
		}
		if res.RowsAffected == 0 {
			return ledger.Result{}, ledger.ErrInsufficientBalance
		}
	} else if err := s.db.WithContext(ctx).Exec("UPDATE user SET points = points + ? WHERE id = ?", op.Delta, op.UID).Error; err != nil {
		return ledger.Result{}, err
	}

	var balanceAfter int64
	if err := s.db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", op.UID).Row().Scan(&balanceAfter); err != nil {
		return ledger.Result{}, err
	}
	return s.insertRow(ctx, op.UID, op.Delta, balanceAfter, op.BizType, op.BizID, op.Remark, op.IdempotencyKey)
}

// ApplyNote implements ledger.Store (zero-delta note row).
func (s *gormLedgerStore) ApplyNote(ctx context.Context, op ledger.NoteOp) (ledger.Result, error) {
	if e, err := s.FindByIdempotencyKey(ctx, op.IdempotencyKey); err != nil {
		return ledger.Result{}, err
	} else if e != nil {
		return ledger.Result{Entry: *e, Replay: true}, nil
	}
	exists, err := s.accountExists(ctx, op.UID)
	if err != nil {
		return ledger.Result{}, err
	}
	if !exists {
		return ledger.Result{}, ledger.ErrNotFound
	}
	var balanceAfter int64
	if err := s.db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", op.UID).Row().Scan(&balanceAfter); err != nil {
		return ledger.Result{}, err
	}
	return s.insertRow(ctx, op.UID, 0, balanceAfter, op.BizType, op.BizID, op.Remark, op.IdempotencyKey)
}

// Freeze implements ledger.Store.
func (s *gormLedgerStore) Freeze(ctx context.Context, uid, amount int64) error {
	exists, err := s.accountExists(ctx, uid)
	if err != nil {
		return err
	}
	if !exists {
		return ledger.ErrNotFound
	}
	res := s.db.WithContext(ctx).Exec("UPDATE user SET points = points - ?, points_froze = points_froze + ? WHERE id = ? AND points >= ?", amount, amount, uid, amount)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ledger.ErrInsufficientBalance
	}
	return nil
}

// Unfreeze implements ledger.Store.
func (s *gormLedgerStore) Unfreeze(ctx context.Context, uid, amount int64) error {
	res := s.db.WithContext(ctx).Exec("UPDATE user SET points_froze = points_froze - ?, points = points + ? WHERE id = ? AND points_froze >= ?", amount, amount, uid, amount)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ledger.ErrInternal
	}
	return nil
}

// SettleFrozen implements ledger.Store.
func (s *gormLedgerStore) SettleFrozen(ctx context.Context, op ledger.SettleOp) (ledger.Result, error) {
	if e, err := s.FindByIdempotencyKey(ctx, op.IdempotencyKey); err != nil {
		return ledger.Result{}, err
	} else if e != nil {
		return ledger.Result{Entry: *e, Replay: true}, nil
	}
	res := s.db.WithContext(ctx).Exec("UPDATE user SET points_froze = points_froze - ? WHERE id = ? AND points_froze >= ?", op.Amount, op.UID, op.Amount)
	if res.Error != nil {
		return ledger.Result{}, res.Error
	}
	if res.RowsAffected == 0 {
		return ledger.Result{}, ledger.ErrInternal
	}
	var balanceAfter int64
	if err := s.db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", op.UID).Row().Scan(&balanceAfter); err != nil {
		return ledger.Result{}, err
	}
	return s.insertRow(ctx, op.UID, -op.Amount, balanceAfter, op.BizType, op.BizID, op.Remark, op.IdempotencyKey)
}

// Balance implements ledger.Store.
func (s *gormLedgerStore) Balance(ctx context.Context, uid int64) (int64, error) {
	var pts int64
	err := s.db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", uid).Row().Scan(&pts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ledger.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return pts, nil
}

// newLedgerService returns a ledger.Service whose store is bound to db (which
// may be a live transaction). Passing nil config/limiter is the same fail-closed
// / no-op fallback the production wiring uses before the real config is
// resolved; milestone grants never touch admin adjust, so neither is needed.
func newLedgerService(db *gorm.DB) *ledger.Service {
	return ledger.New(&gormLedgerStore{db: db}, nil, nil)
}

// gormMilestoneStore is the GORM-backed milestone.Store adapter. It reads the
// milestone and claim-log rows directly, and owns the single write transaction
// that inserts the claim log and calls the points ledger in one unit of work —
// exactly the RecordClaim contract the milestone slice documents.
type gormMilestoneStore struct {
	db        *gorm.DB
	newLedger func(tx *gorm.DB) *ledger.Service
}

// Milestone implements milestone.Store.
func (s *gormMilestoneStore) Milestone(ctx context.Context, id int64) (*milestone.Milestone, bool, error) {
	var m milestone.Milestone
	err := s.db.WithContext(ctx).Raw(
		"SELECT id, name, days, points, status FROM sign_milestone WHERE id = ?", id,
	).Row().Scan(&m.ID, &m.Name, &m.Days, &m.Points, &m.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &m, true, nil
}

// Claimed implements milestone.Store.
func (s *gormMilestoneStore) Claimed(ctx context.Context, userID, milestoneID int64) (*milestone.ClaimRecord, bool, error) {
	var r milestone.ClaimRecord
	err := s.db.WithContext(ctx).Raw(
		"SELECT days, points FROM sign_milestone_log WHERE user_id = ? AND milestone_id = ?", userID, milestoneID,
	).Row().Scan(&r.Days, &r.Points)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &r, true, nil
}

// RecordClaim implements milestone.Store: one transaction inserts the
// sign_milestone_log row then records the ledger grant (sign_milestone,
// key milestone:{id}, biz_id=milestoneId, remark=name). A primary-key conflict
// surfaces as milestone.ErrAlreadyClaimed and the whole transaction rolls back,
// so the loser's ledger call never runs — the milestone slice then re-reads the
// winner's row and returns already_claimed.
func (s *gormMilestoneStore) RecordClaim(ctx context.Context, userID int64, m *milestone.Milestone) (int64, error) {
	var balanceAfter int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec(
			"INSERT INTO sign_milestone_log (user_id, milestone_id, days, points, created_at) VALUES (?, ?, ?, ?, ?)",
			userID, m.ID, m.Days, m.Points, time.Now().Format(createdAtLayout),
		)
		if res.Error != nil {
			if isUniqueViolation(res.Error) {
				return milestone.ErrAlreadyClaimed
			}
			return res.Error
		}

		entry, err := s.newLedger(tx).Record(
			ctx,
			userID,
			ledger.BizSignMilestone,
			milestone.IdempotencyKey(m.ID),
			m.Points,
			strconv.FormatInt(m.ID, 10),
			m.Name,
		)
		if err != nil {
			return err
		}
		balanceAfter = entry.BalanceAfter
		return nil
	})
	if err != nil {
		return 0, err
	}
	return balanceAfter, nil
}

// newGormMilestoneStore returns a milestone store wired to db with the real
// ledger factory.
func newGormMilestoneStore(db *gorm.DB) *gormMilestoneStore {
	return &gormMilestoneStore{db: db, newLedger: newLedgerService}
}

// newMilestoneService builds the milestone claim service over the GORM store.
func newMilestoneService(db *gorm.DB) *milestone.Service {
	return milestone.NewService(newGormMilestoneStore(db))
}
