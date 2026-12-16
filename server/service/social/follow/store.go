// Package follow — GORM persistence adapter for the D11 follow slice.
//
// This file is the concrete wiring the Service deliberately left to the
// integrator (see follow.go "Repository"): it binds the pure follow/unfollow
// state machine to the real `user_follow` and `user` tables and owns the three
// persistence concerns the wave-5 R16 review listed as 待联调:
//
//  1. the composite-primary-key (user_id, follow_uid) upsert of user_follow and
//     the user existence check (v11 FollowService::assertUserExists selects only
//     the target user id);
//  2. TransactPair as two separate SELECT ... FOR UPDATE point queries in
//     deterministic ascending (user_id, follow_uid) key order (v11
//     FollowService::lockPair), so two concurrent directions (A→B and B→A)
//     always contend for the same "smaller" key first and cannot deadlock on a
//     crossed pair;
//  3. the shared deadlock retry wrapper around the whole transaction (v11
//     app/common/util/DeadlockRetry::run, up to 3 attempts), because InnoDB can
//     still deadlock when two transactions FOR UPDATE a not-yet-existing row and
//     then INSERT different keys (gap lock + insert intention lock).
//
// FOR UPDATE is emitted on MySQL; the SQLite dialector strips it (SQLite has no
// row-level locking) while still serializing writers through its own write lock
// — the same convention as service/cmsadmin/superadmin. The async counter sink
// (v11 CounterBuffer) stays behind the Counters interface and is NOT part of
// this slice (it belongs to the 16-domain buffer).
package follow

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// userFollowRow is the GORM scan/write shape of the `user_follow` table:
// composite primary key (user_id, follow_uid) with no surrogate key, mirroring
// database/migrations/20260910000008_create_user_tables.php:142-150.
type userFollowRow struct {
	UserID    int64  `gorm:"column:user_id;primaryKey"`
	FollowUID int64  `gorm:"column:follow_uid;primaryKey"`
	Status    int8   `gorm:"column:status"`
	Mutual    int8   `gorm:"column:mutual"`
	CreatedAt string `gorm:"column:created_at"`
}

// TableName pins the model to v11's user_follow table name.
func (userFollowRow) TableName() string { return "user_follow" }

// userIDRow is the minimal `user` projection for the existence check (v11
// FollowService::assertUserExists selects only id).
type userIDRow struct {
	ID int64 `gorm:"column:id"`
}

// TableName pins the model to v11's user table name.
func (userIDRow) TableName() string { return "user" }

// Store is the GORM Repository adapter: it binds Service to the real
// user_follow and user tables.
type Store struct {
	db *gorm.DB
}

// NewStore returns a Repository backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Compile-time assertions that Store satisfies both the write Repository and
// the read Querier.
var _ Repository = (*Store)(nil)
var _ Querier = (*Store)(nil)

// UserExists implements Repository: it reports whether the target user id
// exists (v11 assertUserExists), folding gorm.ErrRecordNotFound into false.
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

// TransactPair implements Repository: it runs mutate inside one transaction
// that locks both directions of the (a,b) pair in deterministic ascending
// (user_id, follow_uid) order (v11 lockPair), applies the returned Mutation
// atomically, and returns the State after commit. The whole transaction is
// wrapped in the shared deadlock retry (v11 DeadlockRetry, up to 3 attempts).
func (s *Store) TransactPair(ctx context.Context, a, b int64, mutate func(PairView) (Mutation, State)) (State, error) {
	var state State
	err := runWithDeadlockRetry(ctx, s.db, func(tx *gorm.DB) error {
		view, err := lockPair(tx, a, b)
		if err != nil {
			return err
		}
		mutation, st := mutate(view)
		state = st
		if mutation.Forward != nil {
			if err := upsertRow(tx, mutation.Forward); err != nil {
				return err
			}
		}
		if mutation.Reverse != nil {
			if err := upsertRow(tx, mutation.Reverse); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return State{}, err
	}
	return state, nil
}

// pairKey is the composite (user_id, follow_uid) key of a user_follow row.
type pairKey struct{ userID, followUID int64 }

// orderedPairKeys returns the two directions of the (a,b) pair in ascending
// (user_id, follow_uid) key order, matching v11 lockPair's deterministic order
// independent of which user is the caller. a==b (self) is rejected by Service
// before TransactPair, so the two keys are always distinct here.
func orderedPairKeys(a, b int64) [2]pairKey {
	if a < b {
		return [2]pairKey{{a, b}, {b, a}}
	}
	return [2]pairKey{{b, a}, {a, b}}
}

// lockPair locks each direction with a separate SELECT ... FOR UPDATE point
// query in ascending key order, then builds the PairView (Forward = (a,b),
// Reverse = (b,a)). A missing direction leaves its view field nil.
func lockPair(tx *gorm.DB, a, b int64) (PairView, error) {
	var view PairView
	for _, key := range orderedPairKeys(a, b) {
		var row userFollowRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND follow_uid = ?", key.userID, key.followUID).
			Take(&row).Error
		switch {
		case err == nil:
			r := toRow(&row)
			if key.userID == a && key.followUID == b {
				view.Forward = r
			} else {
				view.Reverse = r
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			// no row in this direction; leave the view field nil
		default:
			return PairView{}, err
		}
	}
	return view, nil
}

// upsertRow inserts or refreshes a user_follow row on the composite key,
// updating status/mutual/created_at on conflict. v11 re-follow updates the
// existing row in place (status=1, mutual recomputed, created_at refreshed) and
// follow inserts a new row; both are the same composite-key upsert.
func upsertRow(tx *gorm.DB, r *Row) error {
	row := fromRow(r)
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "follow_uid"}},
		DoUpdates: clause.AssignmentColumns([]string{"status", "mutual", "created_at"}),
	}).Create(&row).Error
}

// toRow projects a stored user_follow row into the domain Row (int8 mutual →
// bool).
func toRow(r *userFollowRow) *Row {
	if r == nil {
		return nil
	}
	return &Row{
		UserID:    r.UserID,
		FollowUID: r.FollowUID,
		Status:    Status(r.Status),
		Mutual:    r.Mutual != 0,
		CreatedAt: r.CreatedAt,
	}
}

// fromRow projects a domain Row into the stored user_follow shape (bool mutual
// → int8).
func fromRow(r *Row) userFollowRow {
	mutual := int8(0)
	if r.Mutual {
		mutual = 1
	}
	return userFollowRow{
		UserID:    r.UserID,
		FollowUID: r.FollowUID,
		Status:    int8(r.Status),
		Mutual:    mutual,
		CreatedAt: r.CreatedAt,
	}
}

// followListItemRow is the GORM scan shape of one following/followers list row:
// the joined user account columns (name/nick_name/portrait) plus the
// user_follow row's mutual flag and created_at, mirroring v11
// FollowService::list()'s field selection.
type followListItemRow struct {
	UserID    int64  `gorm:"column:user_id"`
	Name      string `gorm:"column:name"`
	NickName  string `gorm:"column:nick_name"`
	Portrait  string `gorm:"column:portrait"`
	Mutual    int8   `gorm:"column:mutual"`
	CreatedAt string `gorm:"column:created_at"`
}

// ListFollowing implements Querier: one page of the accounts targetID follows
// (user_follow.user_id=targetID, status=1), joined to `user` on
// u.id=f.follow_uid, ordered by f.created_at desc then peer id asc.
func (s *Store) ListFollowing(ctx context.Context, targetID int64, offset, limit int) ([]FollowListItem, int, error) {
	return s.listFollows(ctx, true, targetID, offset, limit)
}

// ListFollowers implements Querier: one page of targetID's followers
// (user_follow.follow_uid=targetID, status=1), joined to `user` on
// u.id=f.user_id, ordered by f.created_at desc then peer id asc.
func (s *Store) ListFollowers(ctx context.Context, targetID int64, offset, limit int) ([]FollowListItem, int, error) {
	return s.listFollows(ctx, false, targetID, offset, limit)
}

// listFollows is the shared GORM query behind ListFollowing/ListFollowers. The
// two directions differ only in which user_follow column carries the target id
// (user_id for following, follow_uid for followers) and therefore which column
// joins to `user`; both are expressed with fixed literals, never caller input.
func (s *Store) listFollows(ctx context.Context, following bool, targetID int64, offset, limit int) ([]FollowListItem, int, error) {
	filterCol, peerCol := "follow_uid", "user_id" // followers: who follows target
	if following {
		filterCol, peerCol = "user_id", "follow_uid" // following: who target follows
	}

	var total int64
	if err := s.db.WithContext(ctx).Model(&userFollowRow{}).
		Where(filterCol+" = ? AND status = ?", targetID, int8(StatusActive)).
		Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []followListItemRow
	err := s.db.WithContext(ctx).
		Table("user_follow AS f").
		Select("u.id AS user_id, u.name AS name, u.nick_name AS nick_name, u.portrait AS portrait, f.mutual AS mutual, f.created_at AS created_at").
		Joins("JOIN user AS u ON u.id = f."+peerCol).
		Where("f."+filterCol+" = ? AND f.status = ?", targetID, int8(StatusActive)).
		Order("f.created_at DESC, u.id ASC").
		Offset(offset).Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}

	items := make([]FollowListItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, FollowListItem{
			UserID:    r.UserID,
			Name:      r.Name,
			NickName:  r.NickName,
			Portrait:  r.Portrait,
			Mutual:    r.Mutual != 0,
			CreatedAt: r.CreatedAt,
		})
	}
	return items, int(total), nil
}

// IsFollowing implements Querier: whether userID currently follows targetID
// (a status=1 row exists), mirroring FollowService::isFollowing.
func (s *Store) IsFollowing(ctx context.Context, userID, targetID int64) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&userFollowRow{}).
		Where("user_id = ? AND follow_uid = ? AND status = ?", userID, targetID, int8(StatusActive)).
		Count(&count).Error
	return count > 0, err
}

// IsMutual implements Querier: whether userID's active row toward targetID has
// mutual=1, mirroring FollowService::isMutual.
func (s *Store) IsMutual(ctx context.Context, userID, targetID int64) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&userFollowRow{}).
		Where("user_id = ? AND follow_uid = ? AND status = ? AND mutual = ?", userID, targetID, int8(StatusActive), 1).
		Count(&count).Error
	return count > 0, err
}

// FollowingCount implements Querier: the real-time COUNT of status=1 rows where
// user_id=userID (FollowService::followingCount).
func (s *Store) FollowingCount(ctx context.Context, userID int64) (int, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&userFollowRow{}).
		Where("user_id = ? AND status = ?", userID, int8(StatusActive)).
		Count(&count).Error
	return int(count), err
}

// FansCount implements Querier: the real-time COUNT of status=1 rows where
// follow_uid=userID (FollowService::fansCount).
func (s *Store) FansCount(ctx context.Context, userID int64) (int, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&userFollowRow{}).
		Where("follow_uid = ? AND status = ?", userID, int8(StatusActive)).
		Count(&count).Error
	return int(count), err
}

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// runWithDeadlockRetry runs work inside a single transaction and retries the
// whole transaction up to deadlockRetryLimit times when it fails with a
// retryable deadlock / serialization failure (MySQL 1213 / SQLSTATE 40001),
// mirroring v11 app/common/util/DeadlockRetry::run. This adapter always owns
// the outermost transaction (Store is constructed from a plain *gorm.DB, never
// from an in-flight tx), so — unlike v11's PDO inTransaction guard — there is
// no outer rollback to silently mask and the retry is always safe.
func runWithDeadlockRetry(ctx context.Context, db *gorm.DB, work func(tx *gorm.DB) error) error {
	for attempt := 1; ; attempt++ {
		err := db.WithContext(ctx).Transaction(work)
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		time.Sleep(deadlockBackoff(attempt))
	}
}

// isDeadlock reports whether err is a retryable InnoDB deadlock (MySQL error
// 1213) or serialization failure (SQLSTATE 40001). It reads the structured
// MySQL error info rather than matching the message string, mirroring v11
// DeadlockRetry::isDeadlock.
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213 || string(me.SQLState[:]) == "40001"
	}
	return false
}

// deadlockBackoff returns the v11 retry backoff: a random 5-20ms sleep scaled
// by the attempt number (v11 usleep(random_int(5000, 20000) * attempt)).
func deadlockBackoff(attempt int) time.Duration {
	us := (5000 + rand.IntN(15001)) * attempt
	return time.Duration(us) * time.Microsecond
}
