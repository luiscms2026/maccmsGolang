// Package shortdrama implements the lulutheme 竖屏短剧 feed slice for D07:
// the two public JSON endpoints GET /api/plugins/lulutheme/short-drama/feed and
// GET /api/plugins/lulutheme/short-drama/like-counts, mirroring v11
// app/api/controller/PluginLulutheme.php:28/39 (shortDramaFeed /
// shortDramaLikeCounts) and the service it delegates to
// (app/common/service/plugin/lulutheme/LuluShortDramaFeedService.php).
//
// The endpoints are public and read-only: no UserAuth middleware, identity is
// resolved optionally (a guest has no member and an empty like state), nothing
// is written and no page cache is ever touched. The feed reads the
// plugin.lulutheme config whitelist key short_drama_type_id and returns only
// published (status=1, not recycled) vods of that type, ordered stably
// (hits DESC, id DESC) behind an opaque base64url cursor. The like-counts
// endpoint batches the v11 ContentVoteService::displayedDiggMany "up" counts
// for the requested ids (deduplicated, >0) and, best-effort, the current
// viewer's digg direction (viewerDiggDirections).
//
// Scope honesty (component != whole site): this package is a self-contained
// slice. The minimal Store interface below is the only persistence boundary,
// and its production GORM/ContentVote adapters are 待联调 — wired by the
// integrator, exactly like the other D07 plugin slices (see cmsplugin/mpt,
// cmsplugin/config). The kanjutheme feed's multi-pool fallback chain
// (configured type → name heuristic → keyword → site-wide recent) is NOT
// reproduced here: the lulutheme feed is the single whitelist pool the task
// names, and reproducing the heuristic would duplicate kanjutheme's domain
// (缺前置禁止强做). comment_count stays 0 until a comment-count store is wired.
//
// This package does not register routes into the global router: mounting the
// two GET endpoints under /api/plugins/lulutheme stays with the integrator
// (the HTTP adapter exposes InitPublicRouter for that).
package shortdrama

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"time"
)

// Feed bounds mirroring v11 ShortDramaFeedService::feed
// ($limit = max(1, min(50, $limit)), DEFAULT_LIMIT = 12).
const (
	DefaultLimit = 12
	MinLimit     = 1
	MaxLimit     = 50
)

// Vote directions the viewer can hold (v11 ContentVoteService points: 1=up,
// 0=down). A nil viewer vote means "never voted".
const (
	VoteUp   = "up"
	VoteDown = "down"
)

// Cursor is the feed position: the (hits, id) of the last returned item, so
// pagination is stable under ORDER BY hits DESC, id DESC (hits ties broken by
// id, descending). The zero Cursor means "from the beginning". It is opaque to
// clients — only the service encodes/decodes it.
type Cursor struct {
	Hits int64 `json:"hits"`
	ID   int64 `json:"id"`
}

// Vod is the subset of a published vod row the feed reads. The concrete Store
// adapter fills it from the vod main table (v11 VodPublicService::list rows).
type Vod struct {
	ID       int64
	Name     string
	Pic      string // poster; may be empty
	PicThumb string // poster fallback (v11 mapFeedItems pic_thumb)
	Remarks  string // episode label; empty means "正片"
	Hits     int64  // heat
}

// Store is the minimal persistence boundary for the lulutheme short-drama
// slice. A GORM adapter implements FeedVods (vod main table) and LikeCounts /
// ViewerVotes (ContentVoteService::displayedDiggMany / viewerDiggDirections)
// in production; MemoryStore backs tests. Production wiring is 待联调.
type Store interface {
	// FeedVods lists published vods of typeID positioned strictly after `after`
	// under the stable order (hits DESC, id DESC), returning at most `limit`
	// rows. The all-zero after means the first page. It MUST return only
	// published rows — status=1 and recycled_at IS NULL — so delisted / pending /
	// rejected / draft / scheduled rows are never surfaced (下架短剧不返回).
	FeedVods(ctx context.Context, typeID int64, after Cursor, limit int) ([]Vod, error)

	// LikeCounts returns the displayed "up" counts for the given vod ids
	// (v11 displayedDiggMany up). Missing ids are omitted; callers default them
	// to 0.
	LikeCounts(ctx context.Context, ids []int64) (map[int64]int64, error)

	// ViewerVotes returns the current viewer's digg direction ("up"/"down") for
	// each voted id (v11 viewerDiggDirections). Missing / never-voted ids are
	// omitted; callers default them to null. userID>0 is a member (user_record
	// path), identity is the v11 ClientIdentity string ("u:<id>" / "ip:<bucket>")
	// used for the guest path; a guest with no recorded vote yields nothing.
	ViewerVotes(ctx context.Context, ids []int64, userID int64, identity string) (map[int64]string, error)
}

// ConfigProvider reads the lulutheme plugin's short_drama_type_id whitelist
// (plugin.lulutheme scope, config field short_drama_type_id). The concrete
// adapter reads from the existing cmsplugin/config Service/Store; tests use a
// fixed in-memory value.
type ConfigProvider interface {
	ShortDramaTypeID(ctx context.Context) (int64, error)
}

// Card is the wire shape of one feed item, mirroring v11
// ShortDramaFeedService::mapFeedItems enriched with like_count/viewer_vote by
// LuluShortDramaFeedService::enrichLikeCounts.
type Card struct {
	ID           string  `json:"id"`
	VodID        int64   `json:"vod_id"`
	Title        string  `json:"title"`
	Name         string  `json:"name"`
	PosterURL    string  `json:"poster_url"`
	Pic          string  `json:"pic"`
	Ep           string  `json:"ep"`
	Heat         int64   `json:"heat"`
	CommentCount int64   `json:"comment_count"`
	Href         string  `json:"href"`
	PlayHref     string  `json:"play_href"`
	LikeCount    int64   `json:"like_count"`
	ViewerVote   *string `json:"viewer_vote"`
}

// Feed is the wire shape of the feed endpoint's data payload, mirroring v11
// ShortDramaFeedService::feed's return shape
// {items, next_cursor, pool_refreshed_at, source}.
type Feed struct {
	Items           []Card  `json:"items"`
	NextCursor      *string `json:"next_cursor"`
	PoolRefreshedAt string  `json:"pool_refreshed_at"`
	Source          string  `json:"source"`
}

// LikeStates is the wire shape of the like-counts endpoint's data payload,
// mirroring v11 LuluShortDramaFeedService::likeStates
// {counts: map<vod_id, up>, viewer_votes: map<vod_id, up|down|null>}.
type LikeStates struct {
	Counts      map[int64]int64   `json:"counts"`
	ViewerVotes map[int64]*string `json:"viewer_votes"`
}

// Service is the lulutheme short-drama slice. It is stateless apart from the
// clock used for pool_refreshed_at.
type Service struct {
	store  Store
	config ConfigProvider
	now    func() time.Time
}

// New returns a Service backed by store and config. config and store must not
// be nil; the production adapters are wired by the integrator (待联调).
func New(store Store, config ConfigProvider) *Service {
	if store == nil {
		panic("shortdrama: nil store")
	}
	if config == nil {
		panic("shortdrama: nil config provider")
	}
	return &Service{store: store, config: config, now: time.Now}
}

// Feed returns one page of the lulutheme short-drama feed. limit is clamped to
// [1, 50] (v11 max(1, min(50, limit))). cursor is the opaque cursor from a
// previous page ("" for the first page); an undecodable cursor is treated as
// the first page (v11 decodeCursor returns null on garbage). userID>0 is the
// optional member (0 = guest), identity is the optional ClientIdentity string.
//
// When short_drama_type_id is not configured (<=0) the feed is empty: the
// whitelist has no type to list (空库空列表). Items carry like_count and
// viewer_vote via LikeStates; a like/vote store failure degrades those fields
// to their defaults instead of failing the feed (v11 catch(Throwable)), while a
// FeedVods failure is returned to the caller (a real internal error).
func (s *Service) Feed(ctx context.Context, limit int, cursor string, userID int64, identity string) (Feed, error) {
	limit = clampLimit(limit)

	typeID, err := s.config.ShortDramaTypeID(ctx)
	if err != nil {
		return Feed{}, err
	}

	feed := Feed{
		Items:           []Card{},
		PoolRefreshedAt: s.now().UTC().Format(time.RFC3339),
		Source:          "type_id:" + strconv.FormatInt(typeID, 10),
	}
	if typeID <= 0 {
		return feed, nil
	}

	after, ok := decodeCursor(cursor)
	if !ok {
		after = Cursor{}
	}

	vods, err := s.store.FeedVods(ctx, typeID, after, limit+1)
	if err != nil {
		return Feed{}, err
	}
	hasMore := len(vods) > limit
	if hasMore {
		vods = vods[:limit]
	}
	if hasMore && len(vods) > 0 {
		last := vods[len(vods)-1]
		c := encodeCursor(Cursor{Hits: last.Hits, ID: last.ID})
		feed.NextCursor = &c
	}

	ids := make([]int64, 0, len(vods))
	for _, v := range vods {
		if v.ID > 0 {
			ids = append(ids, v.ID)
		}
	}
	states := s.LikeStates(ctx, ids, userID, identity)

	feed.Items = mapCards(vods, states)
	return feed, nil
}

// LikeStates returns the batch like counts and the current viewer's vote
// direction for the given vod ids. ids are normalized (filter >0, deduplicate,
// preserve order) exactly like v11 LuluShortDramaFeedService::normalizeIds.
// Every returned id has a count (default 0) and a viewer vote (default null);
// like-count and viewer-vote store failures degrade to those defaults rather
// than erroring (v11 回显失败时仍返回计数).
func (s *Service) LikeStates(ctx context.Context, ids []int64, userID int64, identity string) LikeStates {
	ids = normalizeIDs(ids)
	states := LikeStates{
		Counts:      make(map[int64]int64, len(ids)),
		ViewerVotes: make(map[int64]*string, len(ids)),
	}
	for _, id := range ids {
		states.Counts[id] = 0
		states.ViewerVotes[id] = nil
	}
	if len(ids) == 0 {
		return states
	}

	ups, err := s.store.LikeCounts(ctx, ids)
	if err != nil {
		ups = map[int64]int64{}
	}
	for _, id := range ids {
		states.Counts[id] = ups[id] // missing -> 0
	}

	votes, err := s.store.ViewerVotes(ctx, ids, userID, identity)
	if err != nil {
		votes = map[int64]string{}
	}
	for id, dir := range votes {
		if dir != VoteUp && dir != VoteDown {
			continue
		}
		v := dir
		states.ViewerVotes[id] = &v
	}
	return states
}

// clampLimit mirrors v11 max(1, min(50, limit)).
func clampLimit(limit int) int {
	if limit < MinLimit {
		return MinLimit
	}
	if limit > MaxLimit {
		return MaxLimit
	}
	return limit
}

// normalizeIDs filters ids to strictly-positive values and deduplicates them,
// preserving first-seen order (v11 normalizeIds).
func normalizeIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// mapCards maps vods to feed cards, merging the per-id like states produced by
// LikeStates (v11 mapFeedItems + enrichLikeCounts).
func mapCards(vods []Vod, states LikeStates) []Card {
	cards := make([]Card, 0, len(vods))
	for _, v := range vods {
		pic := v.Pic
		if pic == "" {
			pic = v.PicThumb
		}
		ep := v.Remarks
		if ep == "" {
			ep = "正片"
		}
		href := "#"
		playHref := "#"
		if v.ID > 0 {
			href = "/short-drama/" + strconv.FormatInt(v.ID, 10)
			playHref = "/play/" + strconv.FormatInt(v.ID, 10) + "/1/1.html"
		}
		cards = append(cards, Card{
			ID:           strconv.FormatInt(v.ID, 10),
			VodID:        v.ID,
			Title:        v.Name,
			Name:         v.Name,
			PosterURL:    pic,
			Pic:          pic,
			Ep:           ep,
			Heat:         v.Hits,
			CommentCount: 0, // placeholder until a comment-count store is wired (待联调)
			Href:         href,
			PlayHref:     playHref,
			LikeCount:    states.Counts[v.ID],
			ViewerVote:   states.ViewerVotes[v.ID],
		})
	}
	return cards
}

// encodeCursor encodes a Cursor as a base64url (no padding) JSON string,
// mirroring v11 encodeCursor (base64_encode then +/→-_ and trim '=').
func encodeCursor(c Cursor) string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor decodes an encodeCursor string. ok=false means the cursor is
// empty or malformed (v11 decodeCursor returns null in both cases).
func decodeCursor(s string) (Cursor, bool) {
	if s == "" {
		return Cursor{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Cursor{}, false
	}
	var c Cursor
	if err := json.Unmarshal(b, &c); err != nil {
		return Cursor{}, false
	}
	return c, true
}
