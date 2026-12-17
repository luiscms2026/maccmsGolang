// GORM persistence adapter for the dynamic-feed slice: the concrete Repository
// the service leaves to the integrator (see service.go "Repository"). It binds
// the write and the two timeline reads to the real `dynamic` table and the five
// source-table visibility lookups to `user_record` / `comment` / `user_follow`
// / `danmaku` / `chat_message`, mirroring the v11 migrations. The `dynamic`
// table is append-only here by construction: the adapter exposes InsertDynamic
// and read paths only — no update or delete.
//
// The tables carry no GORM deleted_at soft-delete column (01-boundaries: the
// domain recycles via the real `status` column or keeps the row), so the row
// structs map the v11 migrations literally. `dynamic.extra` is a JSON column
// (nullable): a non-nil extra map is marshaled to a JSON string (valid JSON,
// matching v11 json_encode with JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES),
// and a nil map is written as NULL — the same *string-over-json-column
// convention the vod slice uses for pic_screenshot.
package feed

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"
)

// dynamicRow is the GORM scan/write shape of the `dynamic` table, mirroring
// database/migrations/20260910000011_create_social_tables.php (biginteger id,
// integer user_id, varchar type(20), tinyinteger mid, integer rid, biginteger
// pid, varchar text(500), json extra nullable, datetime created_at). mid/rid/
// pid are kept as int64 in the adapter — the DDL column widths (tinyint/int/
// bigint) are enforced by MySQL on write, matching v11's (int) casts; range
// validation belongs to the HTTP boundary.
type dynamicRow struct {
	ID        int64   `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64   `gorm:"column:user_id"`
	Type      string  `gorm:"column:type"`
	MID       int64   `gorm:"column:mid"`
	RID       int64   `gorm:"column:rid"`
	PID       int64   `gorm:"column:pid"`
	Text      string  `gorm:"column:text"`
	Extra     *string `gorm:"column:extra"`
	CreatedAt string  `gorm:"column:created_at"`
}

// TableName pins the model to v11's dynamic table name.
func (dynamicRow) TableName() string { return "dynamic" }

// userRecordRow is the minimal `user_record` projection for the fav visibility
// lookup (id + the (user_id, mid, rid, type) predicate columns).
type userRecordRow struct {
	ID     int64 `gorm:"column:id"`
	UserID int64 `gorm:"column:user_id"`
	MID    int64 `gorm:"column:mid"`
	RID    int64 `gorm:"column:rid"`
	Type   int8  `gorm:"column:type"`
}

// TableName pins the model to v11's user_record table name.
func (userRecordRow) TableName() string { return "user_record" }

// commentRow is the minimal `comment` projection (id + status) for the
// comment/reply visibility lookup.
type commentRow struct {
	ID     int64 `gorm:"column:id"`
	Status int8  `gorm:"column:status"`
}

// TableName pins the model to v11's comment table name.
func (commentRow) TableName() string { return "comment" }

// danmakuRow is the minimal `danmaku` projection (id + status).
type danmakuRow struct {
	ID     int64 `gorm:"column:id"`
	Status int8  `gorm:"column:status"`
}

// TableName pins the model to v11's danmaku table name.
func (danmakuRow) TableName() string { return "danmaku" }

// chatMessageRow is the minimal `chat_message` projection (id + status).
type chatMessageRow struct {
	ID     int64 `gorm:"column:id"`
	Status int8  `gorm:"column:status"`
}

// TableName pins the model to v11's chat_message table name.
func (chatMessageRow) TableName() string { return "chat_message" }

// userFollowRow is the minimal `user_follow` projection (the composite key +
// status) for the follow visibility lookup and the FollowingIDs projection.
type userFollowRow struct {
	UserID    int64 `gorm:"column:user_id"`
	FollowUID int64 `gorm:"column:follow_uid"`
	Status    int8  `gorm:"column:status"`
}

// TableName pins the model to v11's user_follow table name.
func (userFollowRow) TableName() string { return "user_follow" }

// Store is the GORM Repository adapter: it binds DynamicService/FeedService to
// the real dynamic + source tables.
type Store struct {
	db *gorm.DB
}

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Compile-time assertion that Store satisfies the persistence boundary.
var _ Repository = (*Store)(nil)

// InsertDynamic implements Repository: inserts one dynamic row (append-only)
// and returns its assigned auto-increment id. A nil Extra writes NULL; a
// non-nil map is JSON-encoded.
func (s *Store) InsertDynamic(ctx context.Context, r Row) (int64, error) {
	row := dynamicRow{
		UserID:    r.UserID,
		Type:      string(r.Type),
		MID:       r.MID,
		RID:       r.RID,
		PID:       r.PID,
		Text:      r.Text,
		CreatedAt: r.CreatedAt,
	}
	if r.Extra != nil {
		b, err := json.Marshal(r.Extra)
		if err != nil {
			return 0, err
		}
		extra := string(b)
		row.Extra = &extra
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// ListTimeline implements Repository: the newest rows authored by any id in
// userIDs (id < cursor when cursor set), ordered id desc, limited to limit.
// An empty userIDs returns an empty slice without querying.
func (s *Store) ListTimeline(ctx context.Context, userIDs []int64, cursor *int64, limit int) ([]Row, error) {
	if len(userIDs) == 0 {
		return []Row{}, nil
	}

	q := s.db.WithContext(ctx).Model(&dynamicRow{}).Where("user_id IN ?", userIDs)
	if cursor != nil {
		q = q.Where("id < ?", *cursor)
	}

	var rows []dynamicRow
	if err := q.Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}

	out := make([]Row, 0, len(rows))
	for i := range rows {
		r, err := toRow(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// FollowingIDs implements Repository: the follow_uid values of the status=1
// user_follow rows where user_id=userID (v11 FollowingTimeline's candidate set),
// in no particular order.
func (s *Store) FollowingIDs(ctx context.Context, userID int64) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Model(&userFollowRow{}).
		Where("user_id = ? AND status = ?", userID, int8(statusNormal)).
		Pluck("follow_uid", &ids).Error
	return ids, err
}

// FavActive implements Repository: a user_record row (user_id, mid, rid) with
// type=2 (收藏) exists.
func (s *Store) FavActive(ctx context.Context, userID, mid, rid int64) (bool, error) {
	return s.exists(ctx, &userRecordRow{},
		"user_id = ? AND mid = ? AND rid = ? AND type = ?", userID, mid, rid, int8(favRecordType))
}

// CommentVisible implements Repository: a comment row with status=1 exists.
func (s *Store) CommentVisible(ctx context.Context, id int64) (bool, error) {
	return s.exists(ctx, &commentRow{}, "id = ? AND status = ?", id, int8(statusNormal))
}

// FollowActive implements Repository: a user_follow row (user_id, follow_uid)
// with status=1 exists.
func (s *Store) FollowActive(ctx context.Context, userID, followUID int64) (bool, error) {
	return s.exists(ctx, &userFollowRow{},
		"user_id = ? AND follow_uid = ? AND status = ?", userID, followUID, int8(statusNormal))
}

// DanmakuVisible implements Repository: a danmaku row with status=1 exists.
func (s *Store) DanmakuVisible(ctx context.Context, id int64) (bool, error) {
	return s.exists(ctx, &danmakuRow{}, "id = ? AND status = ?", id, int8(statusNormal))
}

// ChatVisible implements Repository: a chat_message row with status=1 exists.
func (s *Store) ChatVisible(ctx context.Context, id int64) (bool, error) {
	return s.exists(ctx, &chatMessageRow{}, "id = ? AND status = ?", id, int8(statusNormal))
}

// exists runs a COUNT over the given model with a fixed predicate and reports
// whether any row matches. It never materializes the row (v11 isVisible only
// needs existence), so a non-nil error is a real persistence failure.
func (s *Store) exists(ctx context.Context, model any, query string, args ...any) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(model).Where(query, args...).Count(&n).Error
	return n > 0, err
}

// toRow projects a stored dynamic row into the domain Row, decoding the JSON
// `extra` column (NULL → nil map). A malformed extra fails the projection (v11
// isVisible's json_decode with JSON_THROW_ON_ERROR throws the same way).
func toRow(r *dynamicRow) (Row, error) {
	row := Row{
		ID:        r.ID,
		UserID:    r.UserID,
		Type:      Type(r.Type),
		MID:       r.MID,
		RID:       r.RID,
		PID:       r.PID,
		Text:      r.Text,
		CreatedAt: r.CreatedAt,
	}
	if r.Extra != nil {
		var m map[string]any
		if err := json.Unmarshal([]byte(*r.Extra), &m); err != nil {
			return Row{}, err
		}
		row.Extra = m
	}
	return row, nil
}
