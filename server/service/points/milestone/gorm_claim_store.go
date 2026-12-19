package milestone

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// claimLogRow is the GORM mapping of one sign_milestone_log row. The primary
// key (user_id, milestone_id) is the claim idempotency guard — a second insert
// collides and surfaces as ErrAlreadyClaimed.
type claimLogRow struct {
	UserID      int64  `gorm:"column:user_id;primaryKey"`
	MilestoneID int64  `gorm:"column:milestone_id;primaryKey"`
	Days        int    `gorm:"column:days"`
	Points      int64  `gorm:"column:points"`
	CreatedAt   string `gorm:"column:created_at"`
}

// TableName pins the v11 table name.
func (claimLogRow) TableName() string { return "sign_milestone_log" }

// GormClaimStore is the GORM-backed Store for the claim path. It owns the single
// transaction that atomically inserts the sign_milestone_log row and applies the
// points ledger grant, exactly as v11 SignInService::claimMilestone does in one
// unit of work.
type GormClaimStore struct {
	db     *gorm.DB
	ledger *ledger.GormStore
}

// NewGormClaimStore returns a GormClaimStore over db and the shared ledger
// GORM store. The sign_milestone / sign_milestone_log tables must exist (the
// D18 migration).
func NewGormClaimStore(db *gorm.DB, ls *ledger.GormStore) *GormClaimStore {
	return &GormClaimStore{db: db, ledger: ls}
}

var _ Store = (*GormClaimStore)(nil)

// Milestone implements Store: reads the enabled (status=1) milestone row.
func (s *GormClaimStore) Milestone(ctx context.Context, id int64) (*Milestone, bool, error) {
	var r milestoneRow
	err := s.db.WithContext(ctx).Where("id = ? AND status = ?", id, StatusEnabled).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &Milestone{ID: r.ID, Name: r.Name, Days: r.Days, Points: r.Points, Status: r.Status}, true, nil
}

// Claimed implements Store: reads the existing claim row for (user, milestone).
func (s *GormClaimStore) Claimed(ctx context.Context, userID, milestoneID int64) (*ClaimRecord, bool, error) {
	var r claimLogRow
	err := s.db.WithContext(ctx).Where("user_id = ? AND milestone_id = ?", userID, milestoneID).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &ClaimRecord{Days: r.Days, Points: r.Points}, true, nil
}

// RecordClaim implements Store: in one transaction, inserts the claim log row
// (primary-key conflict → ErrAlreadyClaimed) and applies the points ledger
// grant, returning the post-grant balance.
func (s *GormClaimStore) RecordClaim(ctx context.Context, userID int64, m *Milestone) (int64, error) {
	var balanceAfter int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := claimLogRow{UserID: userID, MilestoneID: m.ID, Days: m.Days, Points: m.Points, CreatedAt: time.Now().Format("2006-01-02 15:04:05")}
		if err := tx.Create(&row).Error; err != nil {
			if isDuplicateKey(err) {
				return ErrAlreadyClaimed
			}
			return err
		}
		res, err := s.ledger.ApplyDeltaInTx(ctx, tx, ledger.DeltaOp{
			UID:            userID,
			BizType:        BizTypeSignMilestone,
			IdempotencyKey: ledger.BuildIdempotencyKey(BizTypeSignMilestone, userID, IdempotencyKey(m.ID)),
			Delta:          m.Points,
			BizID:          strconv.FormatInt(m.ID, 10),
			Remark:         m.Name,
		})
		if err != nil {
			return err
		}
		balanceAfter = res.Entry.BalanceAfter
		return nil
	})
	return balanceAfter, err
}

// isDuplicateKey reports whether err is a duplicate/primary-key violation — the
// claim-log primary key (user_id, milestone_id) turns it into the idempotency
// sentinel ErrAlreadyClaimed. It recognises gorm's translated duplicate key,
// SQLite's UNIQUE/PRIMARY KEY violation strings (test double) and MySQL 1062.
func isDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) && me.Number == 1062 {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") ||
		strings.Contains(s, "PRIMARY KEY constraint failed") ||
		strings.Contains(s, "Duplicate entry")
}
