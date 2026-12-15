package quality

import (
	"strings"
	"unicode/utf8"
)

// Config carries the content_quality config-scope values consumed by the six
// sub-scores (v11 ConfigService::get('content_quality')). The caller resolves
// the config once and injects it; the breakdown itself is pure. All targets
// and weights are already int-cast here, matching the `(int)` casts in v11
// computeBreakdown.
type Config struct {
	BlurbTargetLength   int // blurb_target_length: rune target for a full score
	ResourceTargetCount int // resource_target_count: source/page/chapter target
	DuplicatePenalty    int // duplicate_penalty: points deducted per duplicate

	WeightCompleteness int // weight_completeness
	WeightBlurb        int // weight_blurb
	WeightCover        int // weight_cover
	WeightResource     int // weight_resource
	WeightDuplicate    int // weight_duplicate
	WeightAudit        int // weight_audit
}

// Row is the minimal content-row field set the six sub-scores read. The
// integrator maps the vod/art/manga columns into it; the breakdown never
// touches storage. Year > 0 counts as filled (v11: `(int) value > 0`).
type Row struct {
	Name       string // vod.name — duplicate check uses the raw (untrimmed) value
	En         string
	Sub        string
	Area       string // vod only
	Lang       string // vod only
	Year       int    // vod only; >0 counts as filled
	Author     string
	SourceName string // art/manga source_name
	Blurb      string
	Pic        string
	Status     int    // vod 0-4 five-state; art/manga 0-1
	Content    string // art content (page delimiter $$$)
}

// Counts are the two DB-dependent aggregates pre-computed by the integrator,
// so the breakdown stays pure and reproducible:
//
//   - Resource is the resource count for the module (vod=vod_play_source rows,
//     manga=manga_chapter rows; ignored for art, whose count derives from
//     Row.Content).
//   - Duplicate is the number of other non-recycled rows in the same module
//     with the same name (v11 scoreDuplicate count).
type Counts struct {
	Resource  int
	Duplicate int
}

// Breakdown is the six explanatory sub-scores (each 0-100) plus their
// weighted-average total. It mirrors the shape returned by v11
// computeBreakdown, without the v10 total that rebuildBatch stores separately
// (see ScoreRow).
type Breakdown struct {
	Mid int
	RID int
	// TotalScore is round(Σ score×weight / Σ weight) as an int, or 0 when the
	// weight sum is 0 (v11 avoids division by zero; sub-scores still return).
	TotalScore        int
	ScoreCompleteness int
	ScoreBlurb        int
	ScoreCover        int
	ScoreResource     int
	ScoreDuplicate    int
	ScoreAudit        int
}

// ComputeBreakdown mirrors v11 ContentQualityService::computeBreakdown's pure
// half: it computes the six sub-scores and their weighted total from the
// injected row, config and counts. It does not check row existence or recycle
// state — the caller resolves the row first and skips recycled content (v11
// returns null for a missing/recycled row before this computation).
func ComputeBreakdown(mid, rid int, row Row, cfg Config, counts Counts) Breakdown {
	b := Breakdown{
		Mid:               mid,
		RID:               rid,
		ScoreCompleteness: ScoreCompleteness(mid, row),
		ScoreBlurb:        ScoreBlurb(row.Blurb, cfg.BlurbTargetLength),
		ScoreCover:        ScoreCover(row.Pic),
		ScoreResource:     ScoreResource(mid, row.Content, counts.Resource, cfg.ResourceTargetCount),
		ScoreDuplicate:    ScoreDuplicate(row.Name, counts.Duplicate, cfg.DuplicatePenalty),
		ScoreAudit:        ScoreAudit(mid, row.Status),
	}

	weights := [6]int{
		cfg.WeightCompleteness, cfg.WeightBlurb, cfg.WeightCover,
		cfg.WeightResource, cfg.WeightDuplicate, cfg.WeightAudit,
	}
	dims := [6]int{
		b.ScoreCompleteness, b.ScoreBlurb, b.ScoreCover,
		b.ScoreResource, b.ScoreDuplicate, b.ScoreAudit,
	}

	weightSum, weighted := 0, 0
	for i := range weights {
		weightSum += weights[i]
		weighted += dims[i] * weights[i]
	}
	if weightSum > 0 {
		b.TotalScore = roundInt(float64(weighted) / float64(weightSum))
	}
	return b
}

// ScoreCompleteness mirrors v11 scoreCompleteness: the fraction of the
// module's completeness fields that are filled, scaled to 0-100. vod checks
// en/sub/area/lang/year/author; art and manga check en/sub/author/source_name.
// An unknown mid scores 0.
func ScoreCompleteness(mid int, row Row) int {
	var fields []string
	switch mid {
	case MIDVod:
		fields = []string{"en", "sub", "area", "lang", "year", "author"}
	case MIDArt, MIDManga:
		fields = []string{"en", "sub", "author", "source_name"}
	default:
		return 0
	}

	filled := 0
	for _, f := range fields {
		if f == "year" {
			if row.Year > 0 {
				filled++
			}
			continue
		}
		if strings.TrimSpace(row.fieldValue(f)) != "" {
			filled++
		}
	}
	return roundInt(float64(filled) / float64(len(fields)) * 100)
}

func (r Row) fieldValue(name string) string {
	switch name {
	case "en":
		return r.En
	case "sub":
		return r.Sub
	case "area":
		return r.Area
	case "lang":
		return r.Lang
	case "author":
		return r.Author
	case "source_name":
		return r.SourceName
	default:
		return ""
	}
}

// ScoreBlurb mirrors v11 scoreBlurb: the trimmed blurb's rune length as a
// fraction of target. Empty blurb scores 0; a target <= 0 is treated as 1
// (avoiding division by zero).
func ScoreBlurb(blurb string, target int) int {
	length := utf8.RuneCountInString(strings.TrimSpace(blurb))
	if length <= 0 {
		return 0
	}
	if target <= 0 {
		target = 1
	}
	return min(100, roundInt(float64(length)/float64(target)*100))
}

// ScoreCover mirrors v11 scoreCover: a non-empty (trimmed) pic scores 100,
// otherwise 0.
func ScoreCover(pic string) int {
	if strings.TrimSpace(pic) != "" {
		return 100
	}
	return 0
}

// ScoreResource mirrors v11 scoreResource: the resource count as a fraction of
// target. For art the count derives from content ($$$ page delimiter); for vod
// and manga it is the injected count (play sources / chapters). A target <= 0
// is treated as 1.
func ScoreResource(mid int, content string, resourceCount, target int) int {
	count := resourceCount
	if mid == MIDArt {
		count = artPageCount(content)
	}
	if target <= 0 {
		target = 1
	}
	return min(100, roundInt(float64(count)/float64(target)*100))
}

// artPageCount mirrors v11 artPageCount: pages = occurrences of $$$ + 1, or 0
// for an empty content (v11 ArtService::list page_count expression).
func artPageCount(content string) int {
	if content == "" {
		return 0
	}
	return strings.Count(content, "$$$") + 1
}

// ScoreDuplicate mirrors v11 scoreDuplicate: an empty (exact "") name scores
// 100; otherwise 100 minus duplicates×penalty, floored at 0. It has no upper
// clamp (a negative penalty can push the score above 100), matching v11's
// max(SCORE_MIN, …) which only floors.
func ScoreDuplicate(name string, duplicates, penalty int) int {
	if name == "" {
		return 100
	}
	s := 100 - duplicates*penalty
	if s < 0 {
		s = 0
	}
	return s
}

// ScoreAudit mirrors v11 scoreAudit, the proxy signal for "audit history"
// (there is no audit log table — only the content row's own status is
// available, see the v11 class doc "已知限制"). vod uses the five-state map;
// art/manga use the two-state map.
func ScoreAudit(mid, status int) int {
	if mid == MIDVod {
		switch status {
		case 1:
			return 100 // 已审
		case 4:
			return 90 // 定时
		case 0:
			return 50 // 待审
		case 3:
			return 40 // 草稿
		case 2:
			return 0 // 驳回
		default:
			return 50
		}
	}
	switch status {
	case 1:
		return 100
	case 0:
		return 50
	default:
		return 50
	}
}
