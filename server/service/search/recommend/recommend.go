// Package recommend implements the D04 personalized-recommendation slice for
// `GET /api/recommend` (v11 RecommendService::list(),
// app/common/service/RecommendService.php). It owns exactly the rules named in
// the task — candidate visibility (status=1 AND recycled_at IS NULL), the
// limit boundary (`< 1` falls back to the default 12, `> 30` clamps to 30), the
// module (mid) validation, and the personalized-vs-popular fallback — and
// nothing else.
//
// The pure rules in this file are self-contained and side-effect free.
// Persistence is expressed through the Repository interface (see service.go);
// the production GORM adapter (gorm_repository.go) binds it to the vod/art/
// manga content tables LEFT JOINed with content_quality_score and the
// user_profile preferences, while tests run against a synthetic in-memory
// repository. This file touches no database, cache or network.
//
// Out of scope here and handled by the sibling recommendflow package: the
// per-IP rate limiter (v11 SocialRateLimiter, 60s / 30, the `mid` value is not
// part of the key) and the 300s cache (vod/art/manga content domains). Invalid
// `mid` must be rejected before rate-limit accounting (v11 checks it first, so
// a 422 does not consume the rate window).
package recommend

import (
	"sort"
	"time"
)

// Module ids supported by the recommend endpoint, mirroring v11 MeiliMid.
const (
	MIDVod   = 1
	MIDArt   = 2
	MIDManga = 12
)

// Limit constants, mirroring v11 RecommendService.
const (
	// DefaultLimit is the fallback when limit < 1 (v11 DEFAULT_LIMIT).
	DefaultLimit = 12
	// LimitMin is the lowest in-range limit (v11 LIMIT_MIN).
	LimitMin = 1
	// LimitMax is the upper clamp for limit (v11 LIMIT_MAX).
	LimitMax = 30
)

// ResolveLimit normalizes the limit parameter exactly as v11
// RecommendService::resolveLimit(): limit < 1 falls back to DefaultLimit (12),
// limit > LimitMax clamps to LimitMax (30). The two branches are independent —
// not a symmetric max(min()) clamp — so limit=0 yields 12, not 1.
func ResolveLimit(limit int) int {
	if limit < LimitMin {
		return DefaultLimit
	}
	if limit > LimitMax {
		return LimitMax
	}
	return limit
}

// ValidMid reports whether mid is one of the three supported modules
// (1 vod / 2 art / 12 manga), mirroring v11 RecommendListValidate's
// `in:1,2,12` rule.
func ValidMid(mid int) bool {
	return mid == MIDVod || mid == MIDArt || mid == MIDManga
}

// IsVisible reports whether a candidate is publicly visible: status=1 and not
// recycled (recycled_at IS NULL). This is the shared 02/03 visibility口径 the
// recommend path reuses (v11 fetchByTypeIds/fetchPopular
// `where status=1 and whereNull recycled_at`).
func IsVisible(status int8, recycledAt *time.Time) bool {
	return status == 1 && recycledAt == nil
}

// Candidate is one content row joined with its content_quality_score row,
// before visibility filtering and ranking (`content v LEFT JOIN
// content_quality_score q ON q.mid=? AND q.rid=v.id`; a content without a
// score row keeps total_score 0 — the task-mandated LEFT JOIN, rather than
// v11's inner join which would drop it). It carries the decision
// inputs (Status, RecycledAt, TotalScore, TypeID) plus the display fields
// shared by all three modules and the per-module extras v11 formatItem emits:
// vod year/area/duration (+ the shared remarks), art/manga author (+ remarks),
// manga serial. A module that does not expose a field leaves it zero-valued.
type Candidate struct {
	ID         int32
	TypeID     int16
	Status     int8
	RecycledAt *time.Time
	TotalScore float64
	Name       string
	Pic        string
	Score      float64

	// Per-module extras (v11 formatItem). Year/Area/Duration are vod-only;
	// Author is art/manga; Serial is manga-only; Remarks is shared by all three.
	Year     int
	Area     string
	Duration string
	Remarks  string
	Author   string
	Serial   string
}

// Item is one recommended content reference after visibility filtering,
// ranking and top-N. It exposes the fields shared by vod/art/manga plus the
// per-module extras (vod year/area/duration, art/manga author/remarks, manga
// serial) so the HTTP adapter's formatItem has every column it needs without a
// second row shape. A module that does not expose a field leaves it
// zero-valued.
type Item struct {
	ID     int32
	TypeID int16
	Name   string
	Pic    string
	Score  float64

	Year     int
	Area     string
	Duration string
	Remarks  string
	Author   string
	Serial   string
}

// RankByQuality sorts candidates by content_quality_score.total_score
// descending with content id descending as the tiebreak, mirroring v11
// `ORDER BY q.total_score DESC, v.id DESC`. It mutates cands in place and is
// stable for equal (score, id) pairs.
func RankByQuality(cands []Candidate) {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].TotalScore != cands[j].TotalScore {
			return cands[i].TotalScore > cands[j].TotalScore
		}
		return cands[i].ID > cands[j].ID
	})
}

// VisibleTopN filters cands to visible content, ranks by quality, and returns
// at most limit items. limit must already be normalized by ResolveLimit
// (1..30); values <= 0 yield an empty result. It is pure: the repository is
// expected to return raw rows and visibility/ranking/limit stay service-side so
// the slice is testable without storage.
func VisibleTopN(cands []Candidate, limit int) []Item {
	if limit <= 0 {
		return []Item{}
	}
	visible := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if IsVisible(c.Status, c.RecycledAt) {
			visible = append(visible, c)
		}
	}
	RankByQuality(visible)
	if len(visible) > limit {
		visible = visible[:limit]
	}
	items := make([]Item, len(visible))
	for i, c := range visible {
		items[i] = Item{
			ID:       c.ID,
			TypeID:   c.TypeID,
			Name:     c.Name,
			Pic:      c.Pic,
			Score:    c.Score,
			Year:     c.Year,
			Area:     c.Area,
			Duration: c.Duration,
			Remarks:  c.Remarks,
			Author:   c.Author,
			Serial:   c.Serial,
		}
	}
	return items
}
