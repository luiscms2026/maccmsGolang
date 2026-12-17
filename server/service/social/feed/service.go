package feed

import (
	"context"
	"time"
)

// Repository is the persistence boundary for the dynamic-feed slice. The
// integrator implements it against the `dynamic` table and the five source
// tables (user_record, comment, user_follow, danmaku, chat_message); tests use
// the in-memory implementation in feed_test.go and the GORM adapter in
// store.go. The `dynamic` table is write-only: the interface exposes no update
// or delete method.
type Repository interface {
	// InsertDynamic inserts one dynamic row and returns its assigned id. The
	// service has already set CreatedAt and rejected unregistered types.
	InsertDynamic(ctx context.Context, r Row) (int64, error)

	// ListTimeline returns the newest dynamic rows authored by any id in
	// userIDs, ordered id descending. When cursor is non-nil only rows with
	// id < *cursor are returned. It returns at most limit rows. An empty
	// userIDs is a no-op returning an empty slice.
	ListTimeline(ctx context.Context, userIDs []int64, cursor *int64, limit int) ([]Row, error)

	// FollowingIDs returns the ids currently followed by userID — the
	// user_follow rows with user_id=userID and status=1, projected to their
	// follow_uid column — in no particular order. It is the candidate set of
	// FollowingTimeline.
	FollowingIDs(ctx context.Context, userID int64) ([]int64, error)

	// The five source-table visibility lookups behind IsVisible. Each reports
	// "still exists and is currently visible" without materializing the row:
	//
	//   FavActive:      a user_record row (user_id, mid, rid) with type=2.
	//   CommentVisible: a comment row with status=1.
	//   FollowActive:   a user_follow row (user_id, follow_uid) with status=1.
	//   DanmakuVisible: a danmaku row with status=1.
	//   ChatVisible:    a chat_message row with status=1.
	FavActive(ctx context.Context, userID, mid, rid int64) (bool, error)
	CommentVisible(ctx context.Context, id int64) (bool, error)
	FollowActive(ctx context.Context, userID, followUID int64) (bool, error)
	DanmakuVisible(ctx context.Context, id int64) (bool, error)
	ChatVisible(ctx context.Context, id int64) (bool, error)
}

// DynamicService is the single write entry of the `dynamic` table plus the
// read-time visibility decision, mirroring v11 DynamicService. It never updates
// or deletes a row: Record only inserts, and IsVisible only reads source tables.
type DynamicService struct {
	repo Repository
	now  func() time.Time
}

// NewDynamic returns a DynamicService backed by repo. now defaults to time.Now
// and is overridable for tests; it carries the server timezone for the
// created_at value (v11 date('Y-m-d H:i:s')).
func NewDynamic(repo Repository) *DynamicService {
	return &DynamicService{repo: repo, now: time.Now}
}

// Record writes one dynamic row and returns its assigned auto-increment id. It
// mirrors v11 DynamicService::record: an unregistered type is rejected without
// writing (ErrInvalidType); the row is otherwise inserted with created_at =
// now() and `extra` JSON-encoded by the store (nil → NULL). The seven types are
// the only accepted values, and the table is append-only.
func (d *DynamicService) Record(ctx context.Context, userID int64, typ Type, mid, rid, pid int64, text string, extra map[string]any) (int64, error) {
	if !typ.Valid() {
		return 0, ErrInvalidType
	}
	return d.repo.InsertDynamic(ctx, Row{
		UserID:    userID,
		Type:      typ,
		MID:       mid,
		RID:       rid,
		PID:       pid,
		Text:      text,
		Extra:     extra,
		CreatedAt: d.now().Format(CreatedAtFormat),
	})
}

// IsVisible reports whether a dynamic row should still appear in a timeline:
// it re-queries the source table's current state, so a taken-down/blocked
// source (or a cancelled follow / un-faved record) is invisible everywhere,
// including a cursor page already fetched, and reappears automatically when
// the source becomes visible again. It mirrors v11 DynamicService::isVisible:
//
//	fav      → user_record (user_id, mid, rid) type=2 exists
//	comment  → extra.source_id present AND comment.status=1
//	reply    → same as comment
//	follow   → user_follow (user_id, pid) status=1 exists
//	share    → always true
//	danmaku  → extra.source_id present AND danmaku.status=1
//	chat     → extra.source_id present AND chat_message.status=1
//	unknown  → ErrInvalidType (v11 throws; never a silent "visible")
func (d *DynamicService) IsVisible(ctx context.Context, r Row) (bool, error) {
	switch r.Type {
	case TypeFav:
		return d.repo.FavActive(ctx, r.UserID, r.MID, r.RID)
	case TypeComment, TypeReply:
		id, ok := sourceID(r.Extra)
		if !ok {
			return false, nil
		}
		return d.repo.CommentVisible(ctx, id)
	case TypeFollow:
		return d.repo.FollowActive(ctx, r.UserID, r.PID)
	case TypeShare:
		return true, nil
	case TypeDanmaku:
		id, ok := sourceID(r.Extra)
		if !ok {
			return false, nil
		}
		return d.repo.DanmakuVisible(ctx, id)
	case TypeChat:
		id, ok := sourceID(r.Extra)
		if !ok {
			return false, nil
		}
		return d.repo.ChatVisible(ctx, id)
	default:
		return false, ErrInvalidType
	}
}

// FeedService reads the two timelines, mirroring v11 FeedService. It depends on
// a DynamicService for the per-row visibility re-check.
type FeedService struct {
	repo     Repository
	dynamics *DynamicService
}

// NewFeed returns a FeedService backed by repo and dynamics. dynamics is the
// DynamicService whose IsVisible performs the read-time source re-check.
func NewFeed(repo Repository, dynamics *DynamicService) *FeedService {
	return &FeedService{repo: repo, dynamics: dynamics}
}

// MyTimeline returns the current user's own dynamics, mirroring v11
// myTimeline → timelineFor([userId]). cursor is the previous page's last id
// (nil for the first page); limit nil → DefaultLimit, outside [1, MaxLimit] →
// ErrValidationFailed.
func (f *FeedService) MyTimeline(ctx context.Context, userID int64, cursor *int64, limit *int) (*Page, error) {
	n, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	return f.timelineFor(ctx, []int64{userID}, cursor, n)
}

// FollowingTimeline returns the dynamics of the accounts the current user
// currently follows, mirroring v11 followingTimeline. The candidate set is the
// real-time user_follow.status=1 rows; unfollowing someone removes their
// historical dynamics from this timeline immediately, with no cleanup write.
// An empty follow set returns an empty page with NextCursor nil.
func (f *FeedService) FollowingTimeline(ctx context.Context, userID int64, cursor *int64, limit *int) (*Page, error) {
	n, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	ids, err := f.repo.FollowingIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return &Page{Items: []Item{}, NextCursor: nil}, nil
	}
	return f.timelineFor(ctx, ids, cursor, n)
}

// timelineFor is the shared cursor-pagination + visibility-filter path. It
// mirrors v11 FeedService::timelineFor exactly:
//
//  1. fetch id<cursor (when cursor set) ordered id desc with limit+1 rows;
//  2. hasMore = len(rows) > limit, then keep the first limit rows;
//  3. next_cursor = the kept raw rows' last id when hasMore — computed BEFORE
//     the visibility filter, so an all-invisible page cannot skip the rows
//     beneath it;
//  4. filter each kept row through IsVisible and format the survivors.
func (f *FeedService) timelineFor(ctx context.Context, userIDs []int64, cursor *int64, limit int) (*Page, error) {
	rows, err := f.repo.ListTimeline(ctx, userIDs, cursor, limit+1)
	if err != nil {
		return nil, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	items := make([]Item, 0, len(rows))
	for i := range rows {
		visible, err := f.dynamics.IsVisible(ctx, rows[i])
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		items = append(items, toItem(rows[i]))
	}

	page := &Page{Items: items, NextCursor: nil}
	if hasMore {
		last := rows[len(rows)-1].ID
		page.NextCursor = &last
	}
	return page, nil
}

// normalizeLimit resolves a timeline limit: nil → DefaultLimit, below 1 or
// above MaxLimit → ErrValidationFailed (v11 normalizeLimit's ApiException).
func normalizeLimit(limit *int) (int, error) {
	if limit == nil {
		return DefaultLimit, nil
	}
	if *limit < 1 || *limit > MaxLimit {
		return 0, ErrValidationFailed
	}
	return *limit, nil
}

// toItem projects a stored row into its public shape (v11 format): extra is
// dropped.
func toItem(r Row) Item {
	return Item{
		ID:        r.ID,
		UserID:    r.UserID,
		Type:      r.Type,
		MID:       r.MID,
		RID:       r.RID,
		PID:       r.PID,
		Text:      r.Text,
		CreatedAt: r.CreatedAt,
	}
}
