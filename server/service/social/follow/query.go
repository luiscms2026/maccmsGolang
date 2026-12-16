// Package follow — read/query slice (D11 关注/粉丝查询).
//
// This file is the read-only half of the follow package: the v11 list and
// relation endpoints GET /api/follow/following, /api/follow/followers,
// GET /api/follow/{id}/mutual, GET /api/follow/{id}/status, and the per-user
// real-time aggregates they report (following_count / fans_count). It mirrors
// FollowService::following()/followers()/isFollowing()/isMutual()/
// followingCount()/fansCount() (app/common/service/social/FollowService.php)
// and UserPublicService::mutual()/status()
// (app/common/service/social/UserPublicService.php).
//
// The slice is deliberately read-only: it never writes user_follow rows, never
// mutates the `mutual` denormalized flag, and never touches the injected
// Counters sink (v11 CounterBuffer). The list endpoints are status-gated —
// only status=1 rows are returned, so a cancelled (status=0) relationship is
// invisible in every list and reports following=false / mutual=false.
package follow

import (
	"context"
	"errors"
)

// List pagination bounds mirroring v11 Pagination
// (app/common/validate/Pagination.php) and FollowListValidate: page 1..PageMax,
// per_page 1..100, default per_page 20. They are the service-side guards; the
// HTTP adapter validates the raw query values with the same bounds first.
const (
	// PageMax is the `page` upper bound (v11 Pagination::PAGE_MAX).
	PageMax = 1000000000

	// PerPageMax is the `per_page` upper bound (v11 `between:1,100`).
	PerPageMax = 100

	// DefaultPageSize is the fallback per_page when the caller passes a
	// non-positive value (v11 defaults per_page=20).
	DefaultPageSize = 20
)

// FollowListItem is one row of a following/followers list, mirroring v11
// FollowService::list()'s item shape: the peer account's id/name/nick_name/
// portrait plus the requesting-side `mutual` flag and the row's created_at.
type FollowListItem struct {
	// UserID is the peer account id (the followed account for `following`, the
	// follower for `followers`).
	UserID int64
	Name   string
	// NickName is empty when the user has none; v11 uses it as-is (display
	// name resolution is the caller's concern).
	NickName string
	Portrait string
	// Mutual is the denormalized mutual flag of the listed user_follow row
	// (status=1 row, as persisted).
	Mutual    bool
	CreatedAt string
}

// FollowPage is one page of a following/followers list.
type FollowPage struct {
	Items   []FollowListItem
	Total   int
	Page    int
	PerPage int
}

// Relation is the viewer↔target relationship snapshot returned by Status,
// mirroring v11 UserPublicService::status(): the two booleans plus the
// viewer's own real-time counts.
type Relation struct {
	// Following is whether viewer currently follows target (status=1 row).
	Following bool
	// Mutual is whether viewer's active row toward target has mutual=1.
	Mutual bool
	// FollowingCount is viewer's real-time follow count (status=1 rows where
	// user_id=viewer), NOT the async CounterBuffer value — v11 uses a live
	// COUNT here for strong consistency.
	FollowingCount int
	// FansCount is viewer's real-time fan count (status=1 rows where
	// follow_uid=viewer).
	FansCount int
}

// Querier is the read-only persistence boundary for the follow query slice.
// It is separate from Repository so the write slice's existing fixtures (and
// the wave-6 cross-package integration test, which supplies only
// UserExists/TransactPair) continue to satisfy Repository unchanged. The GORM
// Store implements both Repository and Querier; Service picks up Querier via a
// type assertion on the Repository it is constructed with.
type Querier interface {
	// ListFollowing returns one page of the accounts targetID follows:
	// user_follow rows where user_id=targetID AND status=1, joined to `user`
	// for name/nick_name/portrait, ordered by created_at desc then peer id asc.
	// offset/limit are already normalized by the caller.
	ListFollowing(ctx context.Context, targetID int64, offset, limit int) (items []FollowListItem, total int, err error)

	// ListFollowers returns one page of targetID's followers:
	// user_follow rows where follow_uid=targetID AND status=1, joined to `user`.
	ListFollowers(ctx context.Context, targetID int64, offset, limit int) (items []FollowListItem, total int, err error)

	// IsFollowing reports whether userID currently follows targetID
	// (status=1 row exists), mirroring FollowService::isFollowing.
	IsFollowing(ctx context.Context, userID, targetID int64) (bool, error)

	// IsMutual reports whether userID's active row toward targetID has
	// mutual=1, mirroring FollowService::isMutual.
	IsMutual(ctx context.Context, userID, targetID int64) (bool, error)

	// FollowingCount is the real-time COUNT of status=1 rows where
	// user_id=userID (FollowService::followingCount).
	FollowingCount(ctx context.Context, userID int64) (int, error)

	// FansCount is the real-time COUNT of status=1 rows where
	// follow_uid=userID (FollowService::fansCount).
	FansCount(ctx context.Context, userID int64) (int, error)
}

// errNoQuerier is returned by the read-slice methods when the Service was
// constructed over a Repository that does not also implement Querier. The GORM
// Store always implements Querier; this is a defensive guard for bare
// Repository fixtures that only exercise the write slice.
var errNoQuerier = errors.New("follow: read slice requires a Repository that also implements Querier")

// Following returns one page of the accounts targetID follows (status=1 only).
// A missing target is ErrNotFound, matching v11 list()'s assertUserExists.
func (s *Service) Following(ctx context.Context, targetID int64, page, perPage int) (*FollowPage, error) {
	return s.listFollows(ctx, targetID, true, page, perPage)
}

// Followers returns one page of targetID's followers (status=1 only). A missing
// target is ErrNotFound, matching v11 list()'s assertUserExists.
func (s *Service) Followers(ctx context.Context, targetID int64, page, perPage int) (*FollowPage, error) {
	return s.listFollows(ctx, targetID, false, page, perPage)
}

// listFollows is the shared implementation of Following/Followers. following
// selects "who targetID follows" (filter user_id=targetID, peer follow_uid);
// otherwise it selects "targetID's followers" (filter follow_uid=targetID,
// peer user_id). The two public methods keep the directions from ever being
// confused, which the acceptance explicitly requires.
func (s *Service) listFollows(ctx context.Context, targetID int64, following bool, page, perPage int) (*FollowPage, error) {
	page, perPage, err := normalizeFollowPage(page, perPage)
	if err != nil {
		return nil, err
	}
	if s.queries == nil {
		return nil, errNoQuerier
	}

	exists, err := s.repo.UserExists(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	offset := (page - 1) * perPage
	var items []FollowListItem
	var total int
	if following {
		items, total, err = s.queries.ListFollowing(ctx, targetID, offset, perPage)
	} else {
		items, total, err = s.queries.ListFollowers(ctx, targetID, offset, perPage)
	}
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []FollowListItem{}
	}
	return &FollowPage{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// Mutual reports whether viewer and target mutually follow each other, mirroring
// v11 UserPublicService::mutual(): false (not an error) for self-relation,
// non-positive ids, or a missing target — canCheckRelation short-circuits to
// false. Only a live status=1+mutil=1 row yields true.
func (s *Service) Mutual(ctx context.Context, viewerID, targetID int64) (bool, error) {
	if s.queries == nil {
		return false, errNoQuerier
	}
	ok, err := s.canCheckRelation(ctx, viewerID, targetID)
	if err != nil || !ok {
		return false, err
	}
	return s.queries.IsMutual(ctx, viewerID, targetID)
}

// Status returns viewer's relationship with target plus viewer's own real-time
// counts, mirroring v11 UserPublicService::status(): following/mutual are false
// when the relation cannot be checked (self, non-positive, or missing target),
// while following_count/fans_count are always computed for the viewer.
func (s *Service) Status(ctx context.Context, viewerID, targetID int64) (*Relation, error) {
	if s.queries == nil {
		return nil, errNoQuerier
	}

	ok, err := s.canCheckRelation(ctx, viewerID, targetID)
	if err != nil {
		return nil, err
	}

	var following, mutual bool
	if ok {
		following, err = s.queries.IsFollowing(ctx, viewerID, targetID)
		if err != nil {
			return nil, err
		}
		mutual, err = s.queries.IsMutual(ctx, viewerID, targetID)
		if err != nil {
			return nil, err
		}
	}

	fc, err := s.queries.FollowingCount(ctx, viewerID)
	if err != nil {
		return nil, err
	}
	fans, err := s.queries.FansCount(ctx, viewerID)
	if err != nil {
		return nil, err
	}
	return &Relation{Following: following, Mutual: mutual, FollowingCount: fc, FansCount: fans}, nil
}

// FollowingCount is the viewer's real-time follow count (status=1 rows where
// user_id=viewer), the per-user aggregate behind Status. It is read-only and
// never touches the CounterBuffer.
func (s *Service) FollowingCount(ctx context.Context, userID int64) (int, error) {
	if s.queries == nil {
		return 0, errNoQuerier
	}
	return s.queries.FollowingCount(ctx, userID)
}

// FansCount is the viewer's real-time fan count (status=1 rows where
// follow_uid=viewer), the per-user aggregate behind Status. It is read-only and
// never touches the CounterBuffer.
func (s *Service) FansCount(ctx context.Context, userID int64) (int, error) {
	if s.queries == nil {
		return 0, errNoQuerier
	}
	return s.queries.FansCount(ctx, userID)
}

// canCheckRelation mirrors v11 UserPublicService::canCheckRelation: the relation
// can only be checked for two distinct positive ids where the target exists. A
// non-positive id, a self-relation, or a missing target yields ok=false (and
// therefore following/mutual=false) rather than an error; only a genuine store
// failure propagates as err.
func (s *Service) canCheckRelation(ctx context.Context, viewerID, targetID int64) (bool, error) {
	if viewerID <= 0 || targetID <= 0 || viewerID == targetID {
		return false, nil
	}
	exists, err := s.repo.UserExists(ctx, targetID)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// normalizeFollowPage clamps a 1-based page/perPage pair to the v11 bounds:
// page<=0 falls back to 1, perPage<=0 falls back to DefaultPageSize, and
// page>PageMax or perPage>PerPageMax is validation_failed (mirroring
// FollowListValidate + Pagination).
func normalizeFollowPage(page, perPage int) (int, int, error) {
	if page <= 0 {
		page = 1
	}
	if page > PageMax {
		return 0, 0, ErrValidationFailed
	}
	if perPage <= 0 {
		perPage = DefaultPageSize
	}
	if perPage > PerPageMax {
		return 0, 0, ErrValidationFailed
	}
	return page, perPage, nil
}
