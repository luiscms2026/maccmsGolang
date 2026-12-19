package ledger

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GormStore adapts Store to a *gorm.DB over the v11 `user` and `points_log`
// tables. Each mutating method runs in one transaction (GORM nests inside a
// caller's outer transaction via SAVEPOINT, mirroring v11 Db::transaction),
// so the conditional points update and the points_log insert commit or roll
// back together. A duplicate idempotency key rolls back the tentative points
// change and re-reads the winner's committed row under FOR UPDATE (InnoDB)
// before returning it as a replay — v11 PointsLedgerService::record()'s
// DuplicateException branch. Deductions, freezes and settles always use a
// conditional `WHERE ... >= amount` update, never read-then-write, so a race
// cannot push points negative.
//
// The v11 `points_log` column `points` is the signed delta and `remarks` is
// the remark; this adapter maps the Go Entry.Delta / Entry.Remark fields to
// those columns. The schema itself is created by migrations, not here.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. The returned store runs each
// mutation in its own transaction; when db is already inside a caller's outer
// transaction, GORM emits a SAVEPOINT so the ledger write joins that same unit
// of work.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// GormStore also backs the read-only List path.
var _ LedgerLister = (*GormStore)(nil)

// ApplyDelta implements Store.
func (s *GormStore) ApplyDelta(ctx context.Context, op DeltaOp) (Result, error) {
	// Optimistic non-locking replay pre-check (v11 findByIdempotencyKey before
	// the transaction). The unique index below is the last line of defence.
	if e, err := s.findByKey(ctx, op.IdempotencyKey, false); err != nil {
		return Result{}, err
	} else if e != nil {
		return Result{Entry: *e, Replay: true}, nil
	}

	var out Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res, err := s.applyDeltaOn(ctx, tx, op)
		if err != nil {
			return err
		}
		out = res
		return nil
	})
	if isUniqueViolation(err) {
		return s.replayAfterConflict(ctx, op.IdempotencyKey)
	}
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

// ApplyDeltaInTx applies one signed delta on an existing transaction (the
// caller owns the transaction boundary and the conflict resolution). It is the
// public form of applyDeltaOn for callers that must atomically combine the
// ledger write with another write in one unit of work — for the sign-milestone
// claim, the claim-log insert primary key is the idempotency guard, so no
// replay pre-check is needed here.
func (s *GormStore) ApplyDeltaInTx(ctx context.Context, tx *gorm.DB, op DeltaOp) (Result, error) {
	return s.applyDeltaOn(ctx, tx, op)
}

// applyDeltaOn performs the conditional points update and the ledger insert on
// tx (which may be a top-level transaction or a caller's transaction). It does
// no replay pre-check; the caller owns that and the conflict resolution.
func (s *GormStore) applyDeltaOn(ctx context.Context, tx *gorm.DB, op DeltaOp) (Result, error) {
	if op.Delta < 0 {
		amount := -op.Delta
		res := tx.WithContext(ctx).Exec(
			"UPDATE user SET points = points - ? WHERE id = ? AND points >= ?", amount, op.UID, amount,
		)
		if res.Error != nil {
			return Result{}, res.Error
		}
		if res.RowsAffected == 0 {
			exists, err := accountExists(ctx, tx, op.UID)
			if err != nil {
				return Result{}, err
			}
			if exists {
				return Result{}, ErrInsufficientBalance
			}
			return Result{}, ErrNotFound
		}
	} else {
		res := tx.WithContext(ctx).Exec(
			"UPDATE user SET points = points + ? WHERE id = ?", op.Delta, op.UID,
		)
		if res.Error != nil {
			return Result{}, res.Error
		}
		if res.RowsAffected == 0 {
			return Result{}, ErrNotFound
		}
	}

	balanceAfter, err := readPoints(ctx, tx, op.UID)
	if err != nil {
		return Result{}, err
	}
	return insertRow(ctx, tx, op.UID, op.Delta, balanceAfter, op.BizType, op.BizID, op.Remark, op.IdempotencyKey, s.now())
}

// ApplyNote implements Store (zero-delta note row; user.points untouched).
func (s *GormStore) ApplyNote(ctx context.Context, op NoteOp) (Result, error) {
	if e, err := s.findByKey(ctx, op.IdempotencyKey, false); err != nil {
		return Result{}, err
	} else if e != nil {
		return Result{Entry: *e, Replay: true}, nil
	}

	var out Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		exists, err := accountExists(ctx, tx, op.UID)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		balanceAfter, err := readPoints(ctx, tx, op.UID)
		if err != nil {
			return err
		}
		res, err := insertRow(ctx, tx, op.UID, 0, balanceAfter, op.BizType, op.BizID, op.Remark, op.IdempotencyKey, s.now())
		if err != nil {
			return err
		}
		out = res
		return nil
	})
	if isUniqueViolation(err) {
		return s.replayAfterConflict(ctx, op.IdempotencyKey)
	}
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

// Freeze implements Store: points -> points_froze with a points >= amount
// guard and no ledger row.
func (s *GormStore) Freeze(ctx context.Context, uid, amount int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.WithContext(ctx).Exec(
			"UPDATE user SET points = points - ?, points_froze = points_froze + ? WHERE id = ? AND points >= ?",
			amount, amount, uid, amount,
		)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			exists, err := accountExists(ctx, tx, uid)
			if err != nil {
				return err
			}
			if exists {
				return ErrInsufficientBalance
			}
			return ErrNotFound
		}
		return nil
	})
}

// Unfreeze implements Store: points_froze -> points with a points_froze >=
// amount guard and no ledger row. A 0-row match is ErrInternal.
func (s *GormStore) Unfreeze(ctx context.Context, uid, amount int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.WithContext(ctx).Exec(
			"UPDATE user SET points_froze = points_froze - ?, points = points + ? WHERE id = ? AND points_froze >= ?",
			amount, amount, uid, amount,
		)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrInternal
		}
		return nil
	})
}

// SettleFrozen implements Store: points_froze -= amount and one negative ledger
// row, atomically. A 0-row match is ErrInternal.
func (s *GormStore) SettleFrozen(ctx context.Context, op SettleOp) (Result, error) {
	if e, err := s.findByKey(ctx, op.IdempotencyKey, false); err != nil {
		return Result{}, err
	} else if e != nil {
		return Result{Entry: *e, Replay: true}, nil
	}

	var out Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.WithContext(ctx).Exec(
			"UPDATE user SET points_froze = points_froze - ? WHERE id = ? AND points_froze >= ?",
			op.Amount, op.UID, op.Amount,
		)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrInternal
		}
		balanceAfter, err := readPoints(ctx, tx, op.UID)
		if err != nil {
			return err
		}
		r, err := insertRow(ctx, tx, op.UID, -op.Amount, balanceAfter, op.BizType, op.BizID, op.Remark, op.IdempotencyKey, s.now())
		if err != nil {
			return err
		}
		out = r
		return nil
	})
	if isUniqueViolation(err) {
		return s.replayAfterConflict(ctx, op.IdempotencyKey)
	}
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

// Balance implements Store.
func (s *GormStore) Balance(ctx context.Context, uid int64) (int64, error) {
	var pts int64
	err := s.db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", uid).Row().Scan(&pts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return pts, nil
}

// FindByIdempotencyKey implements Store. It is a read-only, non-locking lookup.
func (s *GormStore) FindByIdempotencyKey(ctx context.Context, fullKey string) (*Entry, error) {
	return s.findByKey(ctx, fullKey, false)
}

// pointsLogRow is the read-only scan shape for ListEntries. CreatedAt is
// scanned into a string and normalized at the boundary (see normalizeCreatedAt)
// because the production parseTime=true MySQL dialector returns a DATETIME
// column as RFC3339/RFC3339Nano text when database/sql converts the driver's
// time.Time into a string column.
type pointsLogRow struct {
	ID           int64  `gorm:"column:id"`
	UserID       int64  `gorm:"column:user_id"`
	Delta        int64  `gorm:"column:points"`
	BalanceAfter int64  `gorm:"column:balance_after"`
	BizType      string `gorm:"column:biz_type"`
	BizID        string `gorm:"column:biz_id"`
	Remark       string `gorm:"column:remarks"`
	CreatedAt    string `gorm:"column:created_at"`
}

// ListEntries implements LedgerLister: every points_log row for uid, with
// CreatedAt normalized to the v11 'Y-m-d H:i:s' literal. The user_id predicate
// is the SQL-level scoping that keeps other users' rows out (the service
// narrows further by biz_type / date and the API layer owns authorization).
func (s *GormStore) ListEntries(ctx context.Context, uid int64) ([]Entry, error) {
	var rows []pointsLogRow
	err := s.db.WithContext(ctx).
		Table("points_log").
		Select("id", "user_id", "points", "balance_after", "biz_type", "biz_id", "remarks", "created_at").
		Where("user_id = ?", uid).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for i := range rows {
		out = append(out, Entry{
			ID:           rows[i].ID,
			UserID:       rows[i].UserID,
			Delta:        rows[i].Delta,
			BalanceAfter: rows[i].BalanceAfter,
			BizType:      rows[i].BizType,
			BizID:        rows[i].BizID,
			Remark:       rows[i].Remark,
			CreatedAt:    normalizeCreatedAt(rows[i].CreatedAt),
		})
	}
	return out, nil
}

// normalizeCreatedAt converts one scanned points_log.created_at value to the
// v11 `date('Y-m-d H:i:s')` literal the Entry.CreatedAt field documents. The
// SQLite / parseTime=false read returns that literal already; the production
// parseTime=true MySQL dialector scans a DATETIME column into a string as
// RFC3339/RFC3339Nano text (carrying the DSN loc), which is rendered back in
// its own location so the original wall-clock round-trips losslessly — fixing
// the wave-10 T55 P1 where a RFC3339 value broke the service's lexicographic
// date-range comparison. A blank or otherwise unparseable value is returned
// unchanged.
func normalizeCreatedAt(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(createdLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(createdLayout)
		}
	}
	return s
}

// findByKey reads the committed row for fullKey. When forUpdate is true it
// locks the row with SELECT ... FOR UPDATE (InnoDB reads the latest committed
// version rather than this transaction's REPEATABLE READ snapshot); the SQLite
// dialector strips the FOR clause (no row-level locking) while still
// serializing via its own write lock.
func (s *GormStore) findByKey(ctx context.Context, fullKey string, forUpdate bool) (*Entry, error) {
	q := s.db.WithContext(ctx).
		Table("points_log").
		Select("id", "user_id", "points", "balance_after", "biz_type", "biz_id", "remarks", "created_at").
		Where("idempotency_key = ?", fullKey).
		Limit(1)
	if forUpdate {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var e Entry
	err := q.Row().Scan(&e.ID, &e.UserID, &e.Delta, &e.BalanceAfter, &e.BizType, &e.BizID, &e.Remark, &e.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// replayAfterConflict is the v11 DuplicateException branch: the tentative
// points change was rolled back with the transaction, so the already-committed
// winner row is re-read (under FOR UPDATE) and returned as a replay. A nil row
// here is a data inconsistency (the row existed to cause the conflict).
func (s *GormStore) replayAfterConflict(ctx context.Context, fullKey string) (Result, error) {
	e, err := s.findByKey(ctx, fullKey, true)
	if err != nil {
		return Result{}, err
	}
	if e != nil {
		return Result{Entry: *e, Replay: true}, nil
	}
	return Result{}, ErrInternal
}

// accountExists reports whether the user row exists on db (which may be a
// transaction), mirroring v11's count() fallback after a 0-row conditional
// update: it distinguishes "insufficient balance" from "no such account".
func accountExists(ctx context.Context, db *gorm.DB, uid int64) (bool, error) {
	var n int64
	if err := db.WithContext(ctx).Raw("SELECT COUNT(*) FROM user WHERE id = ?", uid).Row().Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// readPoints returns the user's available points after the update, the
// balance_after snapshot.
func readPoints(ctx context.Context, db *gorm.DB, uid int64) (int64, error) {
	var pts int64
	err := db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", uid).Row().Scan(&pts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return pts, nil
}

// insertRow writes one points_log row on db (a transaction) and returns the
// committed entry with its assigned id. The `peer_uid` and `type` columns are
// the v11 defaults (0 and 1); `points` is the signed delta, `remarks` the
// remark.
func insertRow(ctx context.Context, db *gorm.DB, uid, delta, balanceAfter int64, bizType, bizID, remark, fullKey string, now time.Time) (Result, error) {
	entry := Entry{
		UserID:       uid,
		Delta:        delta,
		BalanceAfter: balanceAfter,
		BizType:      bizType,
		BizID:        bizID,
		Remark:       remark,
		CreatedAt:    now.Format(createdLayout),
	}
	res := db.WithContext(ctx).Exec(
		"INSERT INTO points_log (user_id, peer_uid, points, biz_type, biz_id, idempotency_key, remarks, balance_after, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		entry.UserID, 0, entry.Delta, entry.BizType, entry.BizID, fullKey, entry.Remark, entry.BalanceAfter, entry.CreatedAt,
	)
	if res.Error != nil {
		return Result{}, res.Error
	}
	var id int64
	if err := db.WithContext(ctx).Raw("SELECT id FROM points_log WHERE idempotency_key = ?", fullKey).Row().Scan(&id); err != nil {
		return Result{}, err
	}
	entry.ID = id
	return Result{Entry: entry}, nil
}

// isUniqueViolation reports whether err is a primary-key / unique-index
// conflict. glebarez/sqlite translates SQLITE_CONSTRAINT_* to
// gorm.ErrDuplicatedKey when TranslateError is on; the string check covers the
// raw driver error and the MySQL 1062 "Duplicate entry" text.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") ||
		strings.Contains(s, "PRIMARY KEY constraint failed") ||
		strings.Contains(s, "Duplicate entry")
}
