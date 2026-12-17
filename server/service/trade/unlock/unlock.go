// Package unlock implements the D09 trade content-unlock scope-rules slice:
// which (mid, dimension) targets are purchasable, how the whole-content vs
// per-episode pricing flag selects the price column, and how the
// episode/page/chapter coordinates are normalized and validated.
//
// It mirrors v11 ContentUnlockService
// (app/common/service/trade/ContentUnlockService.php) — its VALID_DIMENSIONS
// gate, resolvePrice, isPerEpisode, requiresCoordinates, coordinates and
// coordinatesExist. Those are the pure "scope" rules that decide what a member
// may unlock and at which granularity, before any point is deducted.
//
// The slice is side-effect free: the only storage access goes through the
// injected hooks (artRow / episodeExists) so a later GORM adapter can plug the
// `art` / `vod_play_url` / `vod_down_url` / `manga_chapter` tables without
// touching this package; a nil hook means the coordinate existence check cannot
// run yet. Tests use synthetic hooks and synthetic ids only; no database,
// network or real data is involved.
//
// The write half of the unlock flow — the `content_unlock` insert, the
// already-unlocked idempotent lookup and the points deduction through the
// 18-domain ledger — lives in write.go / store.go of this package (see
// UnlockService). Still the integrator's job: the down-quota exchange, the
// invite-commission hook and the `buy` access log. The v11 error mapping for
// those branches is:
//
//   - content row absent               -> not_found (404)
//   - price <= 0 (not chargeable)      -> validation_failed (422)
//   - coordinates do not exist          -> validation_failed (422)
//
// This package expresses the two "not chargeable" and "coordinates invalid"
// results as plain values (ResolvePrice returns 0, CoordinateExists returns
// false) so the HTTP adapter can map them 1:1 without this package owning the
// wire code.
package unlock

import (
	"context"
	"errors"
	"strings"
)

// Content models (the `mid` request key, matching the v11 content tables).
const (
	MidVod   = "vod"
	MidArt   = "art"
	MidManga = "manga"
)

// Unlock dimensions (the `dimension` request key).
const (
	DimensionView = "view"
	DimensionPlay = "play"
	DimensionDown = "down"
)

// validDimensions mirrors ContentUnlockService::VALID_DIMENSIONS: vod exposes
// three independently purchasable dimensions (view/play/down), while art and
// manga collapse their two price columns into a single merged `view` dimension.
var validDimensions = map[string][]string{
	MidVod:   {DimensionView, DimensionPlay, DimensionDown},
	MidArt:   {DimensionView},
	MidManga: {DimensionView},
}

// Dimensions returns the purchasable dimensions for mid and whether mid is a
// known content model. The returned slice is a defensive copy so callers cannot
// mutate the shared scope.
func Dimensions(mid string) ([]string, bool) {
	dims, ok := validDimensions[mid]
	if !ok {
		return nil, false
	}
	out := make([]string, len(dims))
	copy(out, dims)
	return out, true
}

// ValidDimension reports whether mid:dimension is a purchasable target. It is
// the Go form of the v11 VALID_DIMENSIONS gate in ContentUnlockService::unlock
// (the HTTP validate layer only checks mid/dimension membership, not their
// cross product, so e.g. art:play reaches this check).
func ValidDimension(mid, dimension string) bool {
	for _, d := range validDimensions[mid] {
		if d == dimension {
			return true
		}
	}
	return false
}

// DefaultPointsType returns the v11 user-scope default for `<mid>_points_type`
// (ConfigService.php:672-674): vod and art default to whole-content (true),
// manga defaults to per-episode (false, because v10 shipped no such key and its
// `=='1'` check therefore treats manga as per-episode).
func DefaultPointsType(mid string) bool {
	return mid == MidVod || mid == MidArt
}

// PriceRow is the set of price columns one content row must carry for pricing
// (ContentUnlockService::PRICE_ROW_COLUMNS). Vod needs points_play/points_down
// for its independent play/down dimensions; art/manga need points_detail for
// their merged view dimension. Every column is an integral point count.
type PriceRow struct {
	Points       int
	PointsPlay   int
	PointsDown   int
	PointsDetail int
}

// ArtContent is the page-bearing fields of an art row used to derive its page
// count (v11 coordinatesExist reads only title/note/content).
type ArtContent struct {
	Title   string
	Note    string
	Content string
}

// ArtPages returns the page count of an art row: the maximum, across
// title/note/content, of the number of `$$$`-separated segments, where an empty
// field counts as 0 (v11 ContentUnlockService::coordinatesExist's art branch).
func ArtPages(c ArtContent) int {
	return maxInt(maxInt(segments(c.Title), segments(c.Note)), segments(c.Content))
}

// segments returns the number of `$$$`-separated segments in s (0 for the empty
// string), mirroring v11's `count(explode('$$$', $value))` with the empty-string
// special case.
func segments(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "$$$") + 1
}

// PointsType resolves the `user.<mid>_points_type` config flag for a content
// model: true means whole-content ("整片/整篇/整部", price from the points
// column only), false means per-episode ("按集/页/话"). A nil hook falls back
// to DefaultPointsType so a zero-config Service still follows the v11 defaults.
type PointsType func(mid string) bool

// ArtRowLookup fetches the page-bearing fields of an art row by id. A nil
// result with a nil error means the art row does not exist.
type ArtRowLookup func(ctx context.Context, targetID uint32) (*ArtContent, error)

// EpisodeExists reports whether the coordinate (sid, nid) names a real episode
// or chapter for a vod/manga target. The table behind it is selected exactly
// like v11 coordinatesExist: manga -> manga_chapter (owner manga_id), down ->
// vod_down_url, play -> vod_play_url (owner vod_id). The adapter owns that
// selection; this hook is the (targetID, sid, nid) existence predicate.
type EpisodeExists func(ctx context.Context, targetID uint32, sid, nid int) (bool, error)

// ErrHookNotWired is returned by CoordinateExists when it needs an art/episode
// existence hook that has not been injected yet. It is a wiring error, not a
// business rejection: the integration layer must supply the storage hooks.
var ErrHookNotWired = errors.New("unlock: coordinate existence hook not wired")

// Service implements the D09 content-unlock scope rules.
type Service struct {
	pointsType    PointsType
	artRow        ArtRowLookup
	episodeExists EpisodeExists
}

// New returns a Service backed by the given hooks. Any of them may be nil:
// a nil pointsType uses DefaultPointsType, and nil artRow/episodeExists only
// affect CoordinateExists (which then reports ErrHookNotWired) — the pure scope
// rules (ResolvePrice/Coordinates/…) do not need them.
func New(pointsType PointsType, artRow ArtRowLookup, episodeExists EpisodeExists) *Service {
	return &Service{pointsType: pointsType, artRow: artRow, episodeExists: episodeExists}
}

// IsPerEpisode mirrors ContentUnlockService::isPerEpisode: whether mid is
// currently priced per episode/page/chapter (`user.<mid>_points_type` is
// false).
func (s *Service) IsPerEpisode(mid string) bool {
	if s.pointsType == nil {
		return !DefaultPointsType(mid)
	}
	return !s.pointsType(mid)
}

// RequiresCoordinates mirrors ContentUnlockService::requiresCoordinates: the
// dimension needs episode/page/chapter coordinates iff it is priced per
// episode, except vod's `view` dimension which is always whole-content (v10 had
// no such dimension, so it is never per-episode).
func (s *Service) RequiresCoordinates(mid, dimension string) bool {
	if mid == MidVod && dimension == DimensionView {
		return false
	}
	return s.IsPerEpisode(mid)
}

// Coordinates mirrors ContentUnlockService::coordinates, the single
// normalization shared by the unlock write and the already-unlocked read.
// Whole-content targets (and vod view) normalize to (0,0); art keeps only the
// page number (sid) and drops nid; vod/manga keep (sid, nid). Negative inputs
// clamp to 0.
func (s *Service) Coordinates(mid, dimension string, sid, nid int) (int, int) {
	if !s.RequiresCoordinates(mid, dimension) {
		return 0, 0
	}
	if mid == MidArt {
		return clampNonNegative(sid), 0
	}
	return clampNonNegative(sid), clampNonNegative(nid)
}

// ResolvePrice mirrors ContentUnlockService::resolvePrice, the single pricing
// source shared by the unlock write and the detail-page lock decision:
//
//   - vod: view always uses points; play/down use points_play/points_down when
//     per-episode and points when whole-content (the independent columns are
//     then ignored even if non-zero). Any other dimension is 0.
//   - art/manga (single view dimension): whole-content uses points only;
//     per-episode prefers points_detail when > 0 and falls back to points.
//
// A 0 result means "not chargeable" (the v11 unlock maps it to
// validation_failed).
func (s *Service) ResolvePrice(mid, dimension string, row PriceRow) int {
	whole := !s.IsPerEpisode(mid)

	if mid == MidVod {
		switch dimension {
		case DimensionView:
			return row.Points
		case DimensionPlay:
			if whole {
				return row.Points
			}
			return row.PointsPlay
		case DimensionDown:
			if whole {
				return row.Points
			}
			return row.PointsDown
		default:
			return 0
		}
	}

	// art / manga: the single merged view dimension.
	if whole {
		return row.Points
	}
	if row.PointsDetail > 0 {
		return row.PointsDetail
	}
	return row.Points
}

// CoordinateExists mirrors ContentUnlockService::coordinatesExist: when the
// target is per-episode, it reports whether (sid, nid) points at a real
// episode/page/chapter. Dimensions that do not require coordinates always
// return true (the coordinates are ignored), and a non-positive sid is always
// false — matching v11's short-circuits before any table is consulted.
func (s *Service) CoordinateExists(ctx context.Context, mid, dimension string, targetID uint32, sid, nid int) (bool, error) {
	if !s.RequiresCoordinates(mid, dimension) {
		return true, nil
	}
	if sid < 1 {
		return false, nil
	}

	if mid == MidArt {
		if s.artRow == nil {
			return false, ErrHookNotWired
		}
		row, err := s.artRow(ctx, targetID)
		if err != nil {
			return false, err
		}
		if row == nil {
			return false, nil
		}
		return sid <= ArtPages(*row), nil
	}

	if nid < 1 {
		return false, nil
	}
	if s.episodeExists == nil {
		return false, ErrHookNotWired
	}
	return s.episodeExists(ctx, targetID, sid, nid)
}

// clampNonNegative mirrors PHP max(0, $v): negative inputs become 0.
func clampNonNegative(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// maxInt returns the larger of a and b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
