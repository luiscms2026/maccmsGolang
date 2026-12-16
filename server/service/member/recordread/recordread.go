// Package recordread implements the D08 「记录读/清/删路径」 slice: the read,
// clear and single-row delete half of the front-end member record service
// (v11 UserRecordService), complementing the write side owned by
// server/service/member/recordwrite (whose package doc states "this package
// owns only the write side"). It covers:
//
//   - List (GET /api/user/records): a paginated list filtered by an explicit
//     type (1–5) or, when no type is given, by the default aggregation of the
//     three writable types (collect 2 / want 3 / play 4) — v11
//     UserRecordService::list(). The four display types (collect/want/play/
//     download) are never confused: an explicit type filter returns exactly
//     that type, and the default aggregation excludes browse (1) and download
//     (5) so they cannot leak in.
//   - ListPlayMerged (GET /api/user/play-history-preview): the per-title merge
//     of type=4 rows by mid:rid preserving newest-first order, reusing the pure
//     server/service/member/history merge (PlayHistoryMerge) — v11
//     UserRecordService::listPlayMerged().
//   - ReadChapters (GET /api/user/read-chapters): the distinct chapters read
//     plus the most-recent reading position for one content object (art/manga)
//     — v11 UserRecordService::readChapters().
//   - Delete (DELETE /api/user/records/{id}): a single-row delete, idempotent —
//     deleting a row that does not exist or is not owned is a no-op, which the
//     HTTP adapter maps to 204.
//   - Clear (DELETE /api/user/records): a by-type (and optional mid) clear with
//     the type restricted to the 1–5 whitelist — v11 UserRecordService::clear().
//
// Type and mid whitelists are reused from the read-only
// server/service/member/records package (records.IsKnownType,
// records.WritableTypes, records.MIDArt / records.MIDManga) rather than
// re-declared. Object-key normalization (records.NormalizeKey) is the write
// side's concern and is deliberately not called here: list/clear filter by the
// stored mid/rid/type columns, and read-chapters only folds the art sid to 0
// (v11 readChapterStorageSid) without the art/manga existence checks that
// NormalizeKey performs.
//
// The three read methods (List / ListPlayMerged / ReadChapters) never write:
// they call only the Store's read methods. Delete and Clear are the only
// mutations and go through the Store's dedicated delete/clear methods. Tests
// run against an in-memory Store with synthetic values only; no database,
// network or real data is involved.
package recordread

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/history"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

// CodeValidationFailed is the 422 machine code for the read/clear/delete
// validation failures owned by this slice (an empty user id, an out-of-range
// type, an invalid read-chapters target). It matches v11
// ErrorCode::ValidationFailed.
const CodeValidationFailed = "validation_failed"

// Sentinel errors. Each distinct rule gets its own sentinel so tests can
// assert exactly which rule fired; Code maps them back to the v11 machine
// code. They are returned directly (unwrapped) so callers can use errors.Is.
var (
	// ErrEmptyUserID reports a zero user_id. Every member record endpoint is a
	// signed-in member (v11 Controller-layer UserAuth guarantees it); a zero
	// user_id would address no member and is rejected up front.
	ErrEmptyUserID = errors.New("recordread: user_id must be positive")
	// ErrInvalidType reports a type outside the known 1–5 range on list/clear.
	ErrInvalidType = errors.New("recordread: invalid type")
	// ErrInvalidReadTarget reports a read-chapters target outside the art/manga
	// whitelist, a non-positive rid, or a manga sid < 1.
	ErrInvalidReadTarget = errors.New("recordread: invalid read-chapters target")
)

// Code returns the v11 machine code for err. It first defers to records.Code
// so any records sentinel this slice might surface keeps its mapping, then maps
// this package's own sentinels; an unknown error yields "".
func Code(err error) string {
	if c := records.Code(err); c != "" {
		return c
	}
	switch {
	case errors.Is(err, ErrEmptyUserID), errors.Is(err, ErrInvalidType),
		errors.Is(err, ErrInvalidReadTarget):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Row is one stored user_record row as loaded from storage. It is the raw
// persistence shape; the Service formats it into an Item for output.
type Row struct {
	ID        int64
	UserID    uint32
	Mid       uint8
	Type      uint8
	Rid       uint32
	Sid       uint8
	Nid       uint16
	Position  uint32
	Duration  uint32
	Touch     uint64
	CreatedAt time.Time
}

// Item is one formatted record (v11 UserRecordService::format): the public
// fields, without the internal user_id/points/touch columns. Percent and
// Finished are derived with the same integer arithmetic as v11 (no float
// division).
type Item struct {
	ID        int64
	Mid       uint8
	Type      uint8
	Rid       uint32
	Sid       uint8
	Nid       uint16
	Position  uint32
	Duration  uint32
	Percent   uint8
	Finished  bool
	CreatedAt time.Time
}

// ListQuery is the filter + pagination for List (GET /api/user/records).
type ListQuery struct {
	UserID uint32
	// Mid filters by content module (optional).
	Mid *uint8
	// Rid filters by content id (optional).
	Rid *uint32
	// Type filters by record type 1–5 (optional). nil means the default
	// aggregation of the three writable types (2/3/4).
	Type *uint8
	// HideFinished drops finished vod play rows (mid=1, type=4, percent>=95).
	HideFinished bool
	// Page and PerPage are clamped to >= 1 (defaults page=1, per_page=20).
	Page    int
	PerPage int
}

// Page is a paginated list result (v11 list() envelope without the HTTP
// envelope fields).
type Page struct {
	Items   []Item
	Total   int64
	Page    int
	PerPage int
}

// ClearQuery is the by-type (and optional mid) clear (DELETE /api/user/records).
type ClearQuery struct {
	UserID uint32
	// Type is the record type to clear; it must be 1–5.
	Type uint8
	// Mid optionally narrows the clear to one content module.
	Mid *uint8
}

// ReadChaptersQuery is the read-chapters target (GET /api/user/read-chapters).
type ReadChaptersQuery struct {
	UserID uint32
	Mid    uint8
	Rid    uint32
	Sid    uint8
}

// ReadChaptersResult is the read-chapters answer (v11 readChapters()).
type ReadChaptersResult struct {
	Mid          uint8
	Rid          uint32
	Sid          uint8
	ReadChapters []uint16
	ReadCount    int
	LastChapter  uint16
	LastReadAt   *time.Time
}

// PlayMergedPage is the per-title merged play-history page (v11
// listPlayMerged()). Total is the group (title) count, not the row count.
type PlayMergedPage struct {
	Items   []PlayMergedItem
	Total   int
	Page    int
	PerPage int
}

// PlayMergedItem is one title group: the newest episode as the display Item,
// plus the group's full id list (for a one-shot whole-title delete) and the
// distinct-episode count.
type PlayMergedItem struct {
	Item           Item
	GroupIDs       []int64
	EpisodeWatched int
}

// Service implements the D08 record read/clear/delete slice. It is constructed
// with a Store (the persistence boundary).
type Service struct {
	store Store
}

// New returns a Service backed by the given store. A nil store fails every
// operation (a misconfigured Service never silently succeeds — reads must not
// fabricate empty results, deletes/clears must not silently no-op).
func New(store Store) *Service {
	if store == nil {
		store = nilStore{}
	}
	return &Service{store: store}
}

// List returns a paginated page of the member's records. When q.Type is set it
// must be one of the five known types (1–5) and filters to exactly that type
// (so the four display types collect/want/play/download are never confused);
// when nil it falls back to the default aggregation of the three writable types
// (collect/want/play), mirroring v11 list() so browse/download rows do not leak
// into the default list. HideFinished drops finished vod play rows only.
func (s *Service) List(ctx context.Context, q ListQuery) (Page, error) {
	if q.UserID == 0 {
		return Page{}, ErrEmptyUserID
	}

	var types []uint8
	if q.Type != nil {
		if !records.IsKnownType(*q.Type) {
			return Page{}, ErrInvalidType
		}
		types = []uint8{*q.Type}
	} else {
		types = records.WritableTypes()
	}

	page := q.Page
	if page < 1 {
		page = 1
	}
	perPage := q.PerPage
	if perPage < 1 {
		perPage = 20
	}

	res, err := s.store.List(ctx, ListFilter{
		UserID:       q.UserID,
		Mid:          q.Mid,
		Rid:          q.Rid,
		Types:        types,
		HideFinished: q.HideFinished,
		Page:         page,
		PerPage:      perPage,
	})
	if err != nil {
		return Page{}, err
	}

	items := make([]Item, 0, len(res.Rows))
	for _, r := range res.Rows {
		items = append(items, formatRow(r))
	}
	return Page{Items: items, Total: res.Total, Page: page, PerPage: perPage}, nil
}

// ListPlayMerged returns the per-title merged play-history page (v11
// listPlayMerged, backing GET /api/user/play-history-preview). It fetches the
// newest type=4 rows (optionally filtered by mid>0), merges them by mid:rid
// preserving newest-first order via the pure history package, then paginates on
// groups (not rows). The fetch is capped at history.MaxRows; a truncated fetch
// only covers the most recent batch (older titles are omitted and a warning is
// logged), mirroring v11 PlayHistoryMerge::MAX_ROWS.
func (s *Service) ListPlayMerged(ctx context.Context, userID uint32, mid *uint8, page, perPage int) (PlayMergedPage, error) {
	if userID == 0 {
		return PlayMergedPage{}, ErrEmptyUserID
	}

	// v11 listPlayMerged applies the mid filter only when mid is non-null and > 0.
	var midFilter *uint8
	if mid != nil && *mid > 0 {
		midFilter = mid
	}

	rows, err := s.store.PlayRows(ctx, userID, midFilter, history.MaxRows+1)
	if err != nil {
		return PlayMergedPage{}, err
	}

	history.WarnIfTruncated(userID, len(rows))
	if len(rows) > history.MaxRows {
		rows = rows[:history.MaxRows]
	}

	// Keep the original stored rows by id so the display row keeps its full
	// time.Time CreatedAt; the history merge only needs the string form for
	// pass-through and never compares it.
	byID := make(map[int64]Row, len(rows))
	hrows := make([]history.Row, 0, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
		hrows = append(hrows, toHistoryRow(r))
	}

	hp := history.Paginate(history.Merge(hrows), page, perPage)

	items := make([]PlayMergedItem, 0, len(hp.Items))
	for _, it := range hp.Items {
		items = append(items, PlayMergedItem{
			Item:           formatRow(byID[it.Latest.ID]),
			GroupIDs:       it.GroupIDs,
			EpisodeWatched: it.EpisodeWatched,
		})
	}
	return PlayMergedPage{Items: items, Total: hp.Total, Page: hp.Page, PerPage: hp.PerPage}, nil
}

// ReadChapters returns the distinct chapters the member has read plus the
// most-recent reading position for one content object (v11 readChapters,
// backing GET /api/user/read-chapters). Only art (2) and manga (12) are
// accepted; art sid folds to 0 (v11 readChapterStorageSid), manga requires
// sid >= 1. It is a pure read: only the Store's ReadChapters method is called.
func (s *Service) ReadChapters(ctx context.Context, q ReadChaptersQuery) (ReadChaptersResult, error) {
	if q.UserID == 0 {
		return ReadChaptersResult{}, ErrEmptyUserID
	}
	if !isReadChapterMid(q.Mid) || q.Rid < 1 {
		return ReadChaptersResult{}, ErrInvalidReadTarget
	}
	if q.Mid == records.MIDManga && q.Sid < 1 {
		return ReadChaptersResult{}, ErrInvalidReadTarget
	}

	// v11 readChapterStorageSid: art records always store sid=0 (a client-sent
	// 1 folds back to 0); manga keeps its source-line sid.
	sid := q.Sid
	if q.Mid == records.MIDArt {
		sid = 0
	}

	res, err := s.store.ReadChapters(ctx, ReadChaptersQuery{
		UserID: q.UserID, Mid: q.Mid, Rid: q.Rid, Sid: sid,
	})
	if err != nil {
		return ReadChaptersResult{}, err
	}

	return ReadChaptersResult{
		Mid:          q.Mid,
		Rid:          q.Rid,
		Sid:          sid,
		ReadChapters: res.Nids,
		ReadCount:    len(res.Nids),
		LastChapter:  res.LastNid,
		LastReadAt:   res.LastReadAt,
	}, nil
}

// Delete removes the single record id owned by userID. It is idempotent: a
// missing row or a row owned by another user is a no-op (the HTTP adapter maps
// both to 204), so retrying a delete never errors and never touches another
// member's row.
func (s *Service) Delete(ctx context.Context, userID uint32, id int64) error {
	if userID == 0 {
		return ErrEmptyUserID
	}
	_, err := s.store.Delete(ctx, userID, id)
	return err
}

// Clear removes every record of the given type for userID, optionally narrowed
// to one mid. Type must be one of the five known types (1–5) — the same
// whitelist v11 clear() accepts (writable + readable-only + clear-only). A
// clear of one type never touches rows of another type.
func (s *Service) Clear(ctx context.Context, q ClearQuery) error {
	if q.UserID == 0 {
		return ErrEmptyUserID
	}
	if !records.IsKnownType(q.Type) {
		return ErrInvalidType
	}
	_, err := s.store.Clear(ctx, q)
	return err
}

// isReadChapterMid is the read-chapters mid whitelist (v11 READ_CHAPTER_MIDS:
// art and manga — the two module types that carry chapter/page reading
// progress).
func isReadChapterMid(mid uint8) bool {
	return mid == records.MIDArt || mid == records.MIDManga
}

// formatRow is the v11 format() equivalent: drop the internal user_id/points/
// touch columns and derive percent/finished with integer arithmetic
// (position*100/duration, no float division — avoiding the 94.9%/95.0%
// boundary misjudgement v11 documents).
func formatRow(r Row) Item {
	return Item{
		ID:        r.ID,
		Mid:       r.Mid,
		Type:      r.Type,
		Rid:       r.Rid,
		Sid:       r.Sid,
		Nid:       r.Nid,
		Position:  r.Position,
		Duration:  r.Duration,
		Percent:   percentOf(r),
		Finished:  finished(r),
		CreatedAt: r.CreatedAt,
	}
}

// percentOf is v11 format()'s percent: duration>0 ? min(100, position*100/
// duration) : 0.
func percentOf(r Row) uint8 {
	if r.Duration == 0 {
		return 0
	}
	p := int64(r.Position) * 100 / int64(r.Duration)
	if p > 100 {
		return 100
	}
	return uint8(p)
}

// finished is the v11 "已看完" rule: only a vod play row with duration>0 and
// position*100 >= duration*95 (>= 95%).
func finished(r Row) bool {
	return r.Mid == records.MIDVod && r.Type == records.TypePlay &&
		r.Duration > 0 && int64(r.Position)*100 >= int64(r.Duration)*95
}

// toHistoryRow adapts a stored Row to the pure history merge's row shape. The
// CreatedAt string is only carried through (the merge does not sort or compare
// it); it is formatted in the v11 'Y-m-d H:i:s' layout for reference.
func toHistoryRow(r Row) history.Row {
	return history.Row{
		ID:        r.ID,
		Mid:       int(r.Mid),
		Type:      int(r.Type),
		Rid:       int(r.Rid),
		Sid:       int(r.Sid),
		Nid:       int(r.Nid),
		Position:  int(r.Position),
		Duration:  int(r.Duration),
		CreatedAt: r.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}
