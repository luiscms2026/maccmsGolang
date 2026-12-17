// Package notifystore adapts the notify persistence boundaries to a *gorm.DB
// over the v11 `notify` / `notify_read` / `push_queue` tables. A single
// GormStore implements message.Store, inbox.Store (which embeds
// readstate.Store) and admin.Store, so the integrator wires one *gorm.DB to
// every notify slice without the service packages depending on any ORM.
//
// The schema is owned by migrations
// (database/migrations/20260910000010_create_notify_tables.php), not here: the
// model structs below only map columns for reads/writes and this package never
// AutoMigrates. The regression tests exercise the adapter against an inline
// SQLite DDL that mirrors that migration's column shapes (bigint id identity,
// user_id unsigned default 0, is_read tinyint, notify_read composite primary
// key (user_id, notify_id), push_queue status/counter/cursor columns).
//
// The v11 SQL semantics are reproduced exactly:
//
//   - InsertNotify writes exactly one notify row; a broadcast is one user_id=0
//     row and is never fanned out into per-user copies.
//   - EnqueuePush writes one push_queue row with status=0 (pending), sent=0,
//     failed=0, last_id=0 and fresh timestamps. It only writes — no network.
//   - The inbox timeline pushes the ?unread=1 filter down to SQL: targeted
//     rows filter is_read=0, broadcasts filter is_read=0 AND NOT EXISTS
//     notify_read for the member (never a post-fetch skip over a created_at
//     window).
//   - MarkRead/MarkAllRead write notify_read rows idempotently under the
//     composite primary key (v11 duplicate(['read_at'])->insert()).
//   - AdminDelete physically deletes a broadcast and cascade-deletes every
//     notify_read row for that notify id; DeleteAllBroadcasts clears the read
//     marks as orphan cleanup so no notify_read row can corrupt the unread
//     count.
package notifystore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/inbox"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/message"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// allChunk mirrors v11 BatchDeleteTarget::ALL_CHUNK (5000): the delete-all
// operations delete in bounded batches so a single statement never locks the
// whole table.
const allChunk = 5000

// GormStore adapts the notify slices to a *gorm.DB. The clock (now) is
// injectable for tests and defaults to time.Now, matching v11's
// date('Y-m-d H:i:s') in the server's local time.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// Compile-time assertions that one GormStore satisfies every notify boundary.
var (
	_ message.Store   = (*GormStore)(nil)
	_ inbox.Store     = (*GormStore)(nil)
	_ readstate.Store = (*GormStore)(nil)
	_ admin.Store     = (*GormStore)(nil)
)

// ——— column maps (read/write only; the schema is owned by migrations) ———

// notifyRow maps the v11 notify table for Create (inserts with an
// auto-assigned id).
type notifyRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64  `gorm:"column:user_id"`
	Type      string `gorm:"column:type"`
	Title     string `gorm:"column:title"`
	Content   string `gorm:"column:content"`
	IsRead    int8   `gorm:"column:is_read"`
	Link      string `gorm:"column:link"`
	CreatedAt string `gorm:"column:created_at"`
}

// TableName returns the v11 notify table name.
func (notifyRow) TableName() string { return "notify" }

// notifyReadRow maps the v11 notify_read table (composite primary key
// (user_id, notify_id)).
type notifyReadRow struct {
	UserID   int64  `gorm:"column:user_id;primaryKey"`
	NotifyID int64  `gorm:"column:notify_id;primaryKey"`
	ReadAt   string `gorm:"column:read_at"`
}

// TableName returns the v11 notify_read table name.
func (notifyReadRow) TableName() string { return "notify_read" }

// pushQueueRow maps the v11 push_queue table for Create.
type pushQueueRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Title     string `gorm:"column:title"`
	Body      string `gorm:"column:body"`
	URL       string `gorm:"column:url"`
	Icon      string `gorm:"column:icon"`
	Sent      int64  `gorm:"column:sent"`
	Failed    int64  `gorm:"column:failed"`
	LastID    int64  `gorm:"column:last_id"`
	Status    int8   `gorm:"column:status"`
	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

// TableName returns the v11 push_queue table name.
func (pushQueueRow) TableName() string { return "push_queue" }

// notifyScanRow is the read-only scan shape for the notify timeline columns.
type notifyScanRow struct {
	ID        int64  `gorm:"column:id"`
	UserID    int64  `gorm:"column:user_id"`
	Type      string `gorm:"column:type"`
	Title     string `gorm:"column:title"`
	Content   string `gorm:"column:content"`
	IsRead    int8   `gorm:"column:is_read"`
	Link      string `gorm:"column:link"`
	CreatedAt string `gorm:"column:created_at"`
}

// broadcastScanRow is the notify timeline scan shape plus the member-relative
// has_read_row flag (EXISTS notify_read). The fields are flattened (not
// embedded) so GORM maps each result column to a scalar field.
type broadcastScanRow struct {
	ID         int64  `gorm:"column:id"`
	UserID     int64  `gorm:"column:user_id"`
	Type       string `gorm:"column:type"`
	Title      string `gorm:"column:title"`
	Content    string `gorm:"column:content"`
	IsRead     int8   `gorm:"column:is_read"`
	Link       string `gorm:"column:link"`
	CreatedAt  string `gorm:"column:created_at"`
	HasReadRow int8   `gorm:"column:has_read_row"`
}

// ——— message.Store ———

// InsertNotify implements message.Store: one notify row, auto-assigned id.
func (s *GormStore) InsertNotify(ctx context.Context, n message.Notify) (int64, error) {
	row := notifyRow{
		UserID:    n.UserID,
		Type:      n.Type,
		Title:     n.Title,
		Content:   n.Content,
		IsRead:    boolToInt8(n.IsRead),
		Link:      n.Link,
		CreatedAt: n.CreatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// EnqueuePush implements message.Store: one push_queue row in the pending
// state (status=0, sent=0, failed=0, last_id=0) with fresh timestamps. It only
// writes and never performs network I/O.
func (s *GormStore) EnqueuePush(ctx context.Context, q message.PushQueueRow) error {
	now := s.now().Format(message.TimeLayout)
	row := pushQueueRow{
		Title:     q.Title,
		Body:      q.Body,
		URL:       q.URL,
		Icon:      q.Icon,
		Sent:      0,
		Failed:    0,
		LastID:    0,
		Status:    0,
		CreatedAt: now,
		UpdatedAt: now,
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

// ——— readstate.Store ———

// FindAccessible implements readstate.Store (the single-query v11 ownership
// gate `WHERE id = ? AND user_id IN (uid, 0)`).
func (s *GormStore) FindAccessible(ctx context.Context, userID, id int64) (*readstate.Notify, bool, error) {
	var row notifyScanRow
	err := s.db.WithContext(ctx).
		Table("notify").
		Select("id", "user_id", "is_read").
		Where("id = ? AND user_id IN ?", id, []int64{userID, 0}).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &readstate.Notify{ID: row.ID, UserID: row.UserID, IsRead: int8ToBool(row.IsRead)}, true, nil
}

// MarkTargetedRead implements readstate.Store (scoped UPDATE id=id AND
// user_id=userID; a no-op when the row is not the member's own targeted row).
func (s *GormStore) MarkTargetedRead(ctx context.Context, userID, id int64) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE notify SET is_read = 1 WHERE id = ? AND user_id = ?", id, userID,
	).Error
}

// MarkAllTargetedRead implements readstate.Store (user_id=userID AND is_read=0
// -> is_read=1).
func (s *GormStore) MarkAllTargetedRead(ctx context.Context, userID int64) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE notify SET is_read = 1 WHERE user_id = ? AND is_read = 0", userID,
	).Error
}

// UpsertRead implements readstate.Store: an idempotent notify_read upsert under
// the composite primary key, refreshing read_at on conflict (v11
// duplicate(['read_at'])->insert()).
func (s *GormStore) UpsertRead(ctx context.Context, userID, id int64, readAt string) error {
	row := notifyReadRow{UserID: userID, NotifyID: id, ReadAt: readAt}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "notify_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"read_at"}),
	}).Create(&row).Error
}

// InsertReads implements readstate.Store: an idempotent batch upsert of
// notify_read rows for the given broadcast ids (v11
// duplicate(['read_at'])->insertAll()).
func (s *GormStore) InsertReads(ctx context.Context, userID int64, ids []int64, readAt string) error {
	if len(ids) == 0 {
		return nil
	}
	rows := make([]notifyReadRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, notifyReadRow{UserID: userID, NotifyID: id, ReadAt: readAt})
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "notify_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"read_at"}),
	}).Create(&rows).Error
}

// UnreadBroadcastIDs implements readstate.Store: broadcasts the member has not
// read (user_id=0 AND is_read=0 AND NOT EXISTS notify_read), ascending by id.
func (s *GormStore) UnreadBroadcastIDs(ctx context.Context, userID int64) ([]int64, error) {
	var rows []notifyScanRow
	err := s.db.WithContext(ctx).
		Table("notify n").
		Select("n.id").
		Where("n.user_id = 0 AND n.is_read = 0 AND NOT EXISTS (SELECT 1 FROM notify_read r WHERE r.notify_id = n.id AND r.user_id = ?)", userID).
		Order("n.id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids, nil
}

// CountTargetedUnread implements readstate.Store (user_id=userID AND is_read=0).
func (s *GormStore) CountTargetedUnread(ctx context.Context, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Table("notify").
		Where("user_id = ? AND is_read = 0", userID).
		Count(&n).Error
	return int(n), err
}

// CountBroadcastUnread implements readstate.Store (user_id=0 AND is_read=0 AND
// NOT EXISTS notify_read for the member).
func (s *GormStore) CountBroadcastUnread(ctx context.Context, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Table("notify n").
		Where("n.user_id = 0 AND n.is_read = 0 AND NOT EXISTS (SELECT 1 FROM notify_read r WHERE r.notify_id = n.id AND r.user_id = ?)", userID).
		Count(&n).Error
	return int(n), err
}

// ——— inbox.Store timeline ———

// TargetedItems implements inbox.Store: the member's own targeted rows ordered
// created_at DESC, id DESC, limited. unreadOnly pushes is_read=0 down to SQL.
func (s *GormStore) TargetedItems(ctx context.Context, userID int64, limit int, unreadOnly bool, types []string) ([]inbox.Row, error) {
	if limit <= 0 {
		return []inbox.Row{}, nil
	}
	q := s.db.WithContext(ctx).
		Table("notify n").
		Select("n.id", "n.user_id", "n.type", "n.title", "n.content", "n.is_read", "n.link", "n.created_at").
		Where("n.user_id = ?", userID)
	if unreadOnly {
		q = q.Where("n.is_read = 0")
	}
	q = applyTypes(q, "n", types)
	var rows []notifyScanRow
	if err := q.Order("n.created_at DESC, n.id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]inbox.Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, notifyScanToInbox(r, false))
	}
	return out, nil
}

// TargetedCount implements inbox.Store (same filters as TargetedItems).
func (s *GormStore) TargetedCount(ctx context.Context, userID int64, unreadOnly bool, types []string) (int, error) {
	q := s.db.WithContext(ctx).
		Table("notify n").
		Where("n.user_id = ?", userID)
	if unreadOnly {
		q = q.Where("n.is_read = 0")
	}
	q = applyTypes(q, "n", types)
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// BroadcastItems implements inbox.Store: broadcast rows ordered created_at
// DESC, id DESC, limited. unreadOnly applies the NOT EXISTS unread predicate;
// every row's HasReadRow is populated so the service can merge the
// member-relative read state. Raw SQL is used so the member id binds as a real
// parameter in the correlated EXISTS/NOT EXISTS subqueries.
func (s *GormStore) BroadcastItems(ctx context.Context, userID int64, limit int, unreadOnly bool, types []string) ([]inbox.Row, error) {
	if limit <= 0 {
		return []inbox.Row{}, nil
	}
	sql := "SELECT n.id, n.user_id, n.type, n.title, n.content, n.is_read, n.link, n.created_at, " +
		"EXISTS (SELECT 1 FROM notify_read r WHERE r.notify_id = n.id AND r.user_id = ?) AS has_read_row " +
		"FROM notify n WHERE n.user_id = 0"
	args := []interface{}{userID}
	if unreadOnly {
		sql += " AND n.is_read = 0 AND NOT EXISTS (SELECT 1 FROM notify_read r2 WHERE r2.notify_id = n.id AND r2.user_id = ?)"
		args = append(args, userID)
	}
	sql += typeInClause("n", types)
	args = append(args, typeInArgs(types)...)
	sql += " ORDER BY n.created_at DESC, n.id DESC LIMIT ?"
	args = append(args, limit)

	var rows []broadcastScanRow
	if err := s.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]inbox.Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, inbox.Row{
			ID:         r.ID,
			UserID:     r.UserID,
			Type:       r.Type,
			Title:      r.Title,
			Content:    r.Content,
			Link:       r.Link,
			IsRead:     int8ToBool(r.IsRead),
			HasReadRow: int8ToBool(r.HasReadRow),
			CreatedAt:  normalizeDatetime(r.CreatedAt),
		})
	}
	return out, nil
}

// BroadcastCount implements inbox.Store (same filters as BroadcastItems).
func (s *GormStore) BroadcastCount(ctx context.Context, userID int64, unreadOnly bool, types []string) (int, error) {
	q := s.db.WithContext(ctx).
		Table("notify n").
		Where("n.user_id = 0")
	if unreadOnly {
		q = q.Where("n.is_read = 0 AND NOT EXISTS (SELECT 1 FROM notify_read r WHERE r.notify_id = n.id AND r.user_id = ?)", userID)
	}
	q = applyTypes(q, "n", types)
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// ——— admin.Store ———

// ListCount implements admin.Store.
func (s *GormStore) ListCount(ctx context.Context, f admin.Filter) (int, error) {
	var n int64
	if err := applyAdminFilter(s.db.WithContext(ctx).Table("notify"), f).Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// ListItems implements admin.Store (created_at DESC, id DESC, offset/limit).
func (s *GormStore) ListItems(ctx context.Context, f admin.Filter, offset, limit int) ([]admin.Notify, error) {
	q := s.db.WithContext(ctx).
		Table("notify").
		Select("id", "user_id", "type", "title", "content", "is_read", "link", "created_at")
	q = applyAdminFilter(q, f)
	var rows []notifyScanRow
	if err := q.Order("created_at DESC, id DESC").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]admin.Notify, 0, len(rows))
	for _, r := range rows {
		out = append(out, notifyScanToAdmin(r))
	}
	return out, nil
}

// Find implements admin.Store.
func (s *GormStore) Find(ctx context.Context, id int64) (admin.Notify, bool, error) {
	var row notifyScanRow
	err := s.db.WithContext(ctx).
		Table("notify").
		Select("id", "user_id", "type", "title", "content", "is_read", "link", "created_at").
		Where("id = ?", id).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return admin.Notify{}, false, nil
	}
	if err != nil {
		return admin.Notify{}, false, err
	}
	return notifyScanToAdmin(row), true, nil
}

// FindByIDs implements admin.Store (returns only the rows that exist).
func (s *GormStore) FindByIDs(ctx context.Context, ids []int64) ([]admin.Notify, error) {
	if len(ids) == 0 {
		return []admin.Notify{}, nil
	}
	var rows []notifyScanRow
	err := s.db.WithContext(ctx).
		Table("notify").
		Select("id", "user_id", "type", "title", "content", "is_read", "link", "created_at").
		Where("id IN ?", ids).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]admin.Notify, 0, len(rows))
	for _, r := range rows {
		out = append(out, notifyScanToAdmin(r))
	}
	return out, nil
}

// Delete implements admin.Store (physical delete, returns rows affected).
func (s *GormStore) Delete(ctx context.Context, id int64) (int64, error) {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&notifyRow{})
	return res.RowsAffected, res.Error
}

// DeleteByIDs implements admin.Store (physical delete, returns rows affected).
func (s *GormStore) DeleteByIDs(ctx context.Context, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&notifyRow{})
	return res.RowsAffected, res.Error
}

// DeleteAllBroadcasts implements admin.Store: physically removes every
// broadcast row (user_id=0) in bounded batches (v11 ALL_CHUNK=5000) and
// returns the rows affected.
func (s *GormStore) DeleteAllBroadcasts(ctx context.Context) (int64, error) {
	var total int64
	for {
		var ids []int64
		if err := s.db.WithContext(ctx).
			Table("notify").
			Select("id").
			Where("user_id = ?", 0).
			Order("id ASC").
			Limit(allChunk).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			break
		}
		res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&notifyRow{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if len(ids) < allChunk {
			break
		}
	}
	return total, nil
}

// DeleteReadsByNotify implements admin.Store (single-broadcast cascade).
func (s *GormStore) DeleteReadsByNotify(ctx context.Context, notifyID int64) error {
	return s.db.WithContext(ctx).Where("notify_id = ?", notifyID).Delete(&notifyReadRow{}).Error
}

// DeleteReadsByNotifies implements admin.Store (batch broadcast cascade).
func (s *GormStore) DeleteReadsByNotifies(ctx context.Context, notifyIDs []int64) error {
	if len(notifyIDs) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Where("notify_id IN ?", notifyIDs).Delete(&notifyReadRow{}).Error
}

// DeleteAllReads implements admin.Store: removes every notify_read row (the
// orphan cleanup after DeleteAllBroadcasts) in bounded batches by distinct
// notify_id (v11 ALL_CHUNK=5000).
func (s *GormStore) DeleteAllReads(ctx context.Context) error {
	for {
		var ids []int64
		if err := s.db.WithContext(ctx).
			Table("notify_read").
			Distinct("notify_id").
			Order("notify_id ASC").
			Limit(allChunk).
			Pluck("notify_id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		if err := s.db.WithContext(ctx).Where("notify_id IN ?", ids).Delete(&notifyReadRow{}).Error; err != nil {
			return err
		}
		if len(ids) < allChunk {
			break
		}
	}
	return nil
}

// SetRead implements admin.Store (scoped UPDATE id=id; a no-op when absent).
func (s *GormStore) SetRead(ctx context.Context, id int64, read bool) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE notify SET is_read = ? WHERE id = ?", boolToInt8(read), id,
	).Error
}

// ——— helpers ———

// applyTypes appends the optional `alias.type IN (...)` filter. An empty types
// slice means no filter.
func applyTypes(q *gorm.DB, alias string, types []string) *gorm.DB {
	if len(types) == 0 {
		return q
	}
	return q.Where(alias+".type IN ?", types)
}

// typeInClause renders the optional `alias.type IN (?,...)` SQL fragment for a
// raw-SQL query. An empty types slice returns "".
func typeInClause(alias string, types []string) string {
	if len(types) == 0 {
		return ""
	}
	return " AND " + alias + ".type IN (" + strings.TrimSuffix(strings.Repeat("?,", len(types)), ",") + ")"
}

// typeInArgs returns the bound arguments for typeInClause.
func typeInArgs(types []string) []interface{} {
	args := make([]interface{}, len(types))
	for i, t := range types {
		args[i] = t
	}
	return args
}

// applyAdminFilter appends the admin list filters. Nil UserID/IsRead and empty
// Type/Keyword mean "no filter"; Keyword is a title LIKE substring match.
func applyAdminFilter(q *gorm.DB, f admin.Filter) *gorm.DB {
	if f.UserID != nil {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if f.Type != "" {
		q = q.Where("type = ?", f.Type)
	}
	if f.IsRead != nil {
		q = q.Where("is_read = ?", boolToInt8(*f.IsRead))
	}
	if f.Keyword != "" {
		q = q.Where("title LIKE ?", "%"+f.Keyword+"%")
	}
	return q
}

// notifyScanToInbox renders one notify scan row into an inbox.Row (targeted:
// HasReadRow is always false).
func notifyScanToInbox(r notifyScanRow, hasReadRow bool) inbox.Row {
	return inbox.Row{
		ID:         r.ID,
		UserID:     r.UserID,
		Type:       r.Type,
		Title:      r.Title,
		Content:    r.Content,
		Link:       r.Link,
		IsRead:     int8ToBool(r.IsRead),
		HasReadRow: hasReadRow,
		CreatedAt:  normalizeDatetime(r.CreatedAt),
	}
}

// notifyScanToAdmin renders one notify scan row into an admin.Notify.
func notifyScanToAdmin(r notifyScanRow) admin.Notify {
	return admin.Notify{
		ID:        r.ID,
		UserID:    r.UserID,
		Type:      r.Type,
		Title:     r.Title,
		Content:   r.Content,
		Link:      r.Link,
		IsRead:    int8ToBool(r.IsRead),
		CreatedAt: normalizeDatetime(r.CreatedAt),
	}
}

// boolToInt8 maps a bool to the v11 tinyint 0/1.
func boolToInt8(b bool) int8 {
	if b {
		return 1
	}
	return 0
}

// int8ToBool maps a v11 tinyint 0/1 to a bool.
func int8ToBool(v int8) bool {
	return v != 0
}

// normalizeDatetime converts one scanned created_at value to the v11
// `date('Y-m-d H:i:s')` literal. The SQLite / parseTime=false read returns that
// literal already; the production parseTime=true MySQL dialector scans a
// DATETIME column into a string as RFC3339/RFC3339Nano text. The inbox service
// re-sorts the merged timeline in Go by the fixed-width layout, so the value
// must be normalized to keep lexicographic == chronological. A blank or
// otherwise unparseable value is returned unchanged.
func normalizeDatetime(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(message.TimeLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(message.TimeLayout)
		}
	}
	return s
}
