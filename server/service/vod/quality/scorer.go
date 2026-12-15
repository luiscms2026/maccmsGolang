package quality

import (
	"math"
	"strings"
)

// The v10 scorer (issue #738), mirroring v11 ContentQualityScorer
// (app/common/service/ContentQualityScorer.php). It is a pure function set: no
// DB, no config — the content fields, behavior aggregate, weights, halflife
// and now are all injected by the caller (v11 rebuildBatch → v10Scores →
// scoreRow).
//
// The total produced here (V10Score.ScoreTotal, two decimals) is the value
// v11 rebuildBatch stores in content_quality_score.total_score; the six
// Breakdown sub-scores remain separately stored diagnostic dims. The v10
// total and the Breakdown total are different numbers by design (issue #738):
// breakdown totals the six config-weighted diagnostic dims, v10 totals the
// four behavior/interact/complete/fresh dims.

// Scorer constants, mirroring v11 ContentQualityScorer class constants.
const (
	// StayMsCap is the avg_stay_ms (5 minutes) that yields a full behavior
	// stay sub-score.
	StayMsCap = 300000.0
	// ConvRateCap is the conversion rate (order_cnt/view_uv) for a full
	// behavior conversion sub-score.
	ConvRateCap = 0.05
	// VolumePVCap is the view_pv log-scale upper reference.
	VolumePVCap = 10000.0
	// SocialCap is the collect+want log-scale upper reference.
	SocialCap = 500.0
	// ReportPenaltyPer is the interact points deducted per comment report.
	ReportPenaltyPer = 2.0
	// ReportPenaltyMax caps the total report deduction.
	ReportPenaltyMax = 50.0
	// DefaultHalflifeDays is the freshness halflife used when the configured
	// one is <= 0.
	DefaultHalflifeDays = 30.0
)

// Content is the v10 content field set (v11 neutral keys). Blurb/Tag/Pic/
// Content/Actor are strings where a non-empty trimmed value counts as "filled"
// (v11 sets "1" for a present tag/actor); Score is 0-10; Up/Down are vote
// counts; TimeAdd is the UNIX-seconds creation time (0 when created_at null).
type Content struct {
	Blurb         string
	Tag           string // "1" when content_tag has a row, else ""
	Pic           string
	Content       string
	Actor         string // "1" when vod_person has a role=1 row (vod only), else ""
	Score         float64
	Up            float64
	Down          float64
	TimeAdd       float64
	CommentReport *float64 // nil = absent (v11 only deducts when the key exists)
}

// Agg is the per-content behavior aggregate (v11 stat_content_day rollup).
type Agg struct {
	ViewPV     float64
	ViewUV     float64
	AvgStayMs  float64
	BounceCnt  float64
	OrderCnt   float64
	CollectAdd float64
	WantAdd    float64
}

// Weights are the four v10 dim weights. They are normalized by ScoreRow (v11
// normalizeWeights): negatives fold to 0 and the set is rescaled to sum to 1;
// an all-zero/negative set falls back to DefaultWeights.
type Weights struct {
	Behavior float64
	Interact float64
	Complete float64
	Fresh    float64
}

// DefaultWeights mirrors v11 ContentQualityScorer::defaultWeights.
func DefaultWeights() Weights {
	return Weights{Behavior: 0.35, Interact: 0.30, Complete: 0.20, Fresh: 0.15}
}

// V10Score is the result of ScoreRow: the four sub-scores plus their weighted
// total, and the cold-start flag.
type V10Score struct {
	ScoreTotal    float64
	ScoreBehavior float64
	ScoreInteract float64
	ScoreComplete float64
	ScoreFresh    float64
	IsColdStart   int
}

// ScoreRow mirrors v11 ContentQualityScorer::scoreRow. agg == nil or
// agg.ViewPV <= 0 means cold start: behavior and interact are forced to 0 and
// the total renormalizes over complete+fresh alone. withActor adds the actor
// field to completeness (vod only).
func ScoreRow(c Content, agg *Agg, withActor bool, w Weights, halflifeDays, now float64) V10Score {
	complete := Completeness(c, withActor)
	fresh := Freshness(c.TimeAdd, halflifeDays, now)
	nw := NormalizeWeights(w)

	viewPV := 0.0
	if agg != nil {
		viewPV = agg.ViewPV
	}
	if agg == nil || viewPV <= 0 {
		wSum := nw.Complete + nw.Fresh
		wComplete, wFresh := 0.5, 0.5
		if wSum > 0 {
			wComplete = nw.Complete / wSum
			wFresh = nw.Fresh / wSum
		}
		return V10Score{
			ScoreTotal:    clamp(wComplete*complete + wFresh*fresh),
			ScoreBehavior: 0,
			ScoreInteract: 0,
			ScoreComplete: complete,
			ScoreFresh:    fresh,
			IsColdStart:   1,
		}
	}

	behavior := BehaviorSubScore(*agg)
	interact := InteractSubScore(c, *agg)
	return V10Score{
		ScoreTotal:    clamp(nw.Behavior*behavior + nw.Interact*interact + nw.Complete*complete + nw.Fresh*fresh),
		ScoreBehavior: behavior,
		ScoreInteract: interact,
		ScoreComplete: complete,
		ScoreFresh:    fresh,
		IsColdStart:   0,
	}
}

// Completeness mirrors v11 ContentQualityScorer::completeness: the fraction of
// blurb/tag/pic/content (+actor when withActor) that are non-empty, scaled to
// 0-100.
func Completeness(c Content, withActor bool) float64 {
	fields := []string{c.Blurb, c.Tag, c.Pic, c.Content}
	if withActor {
		fields = append(fields, c.Actor)
	}
	has := 0
	for _, f := range fields {
		if strings.TrimSpace(f) != "" {
			has++
		}
	}
	return clamp(float64(has) / float64(len(fields)) * 100)
}

// Freshness mirrors v11 ContentQualityScorer::freshness: exp(-Δdays/halflife)
// × 100, with Δdays floored at 0 and a halflife <= 0 defaulting to
// DefaultHalflifeDays.
func Freshness(timeAdd, halflifeDays, now float64) float64 {
	halflife := halflifeDays
	if halflife <= 0 {
		halflife = DefaultHalflifeDays
	}
	deltaDays := math.Max(0, (now-timeAdd)/86400)
	return clamp(math.Exp(-deltaDays/halflife) * 100)
}

// NormalizeWeights mirrors v11 ContentQualityScorer::normalizeWeights:
// negatives fold to 0, the four values are rescaled to sum to 1, and a total
// <= 0 falls back to DefaultWeights.
func NormalizeWeights(w Weights) Weights {
	b := math.Max(0, w.Behavior)
	i := math.Max(0, w.Interact)
	c := math.Max(0, w.Complete)
	f := math.Max(0, w.Fresh)
	sum := b + i + c + f
	if sum <= 0 {
		return DefaultWeights()
	}
	return Weights{Behavior: b / sum, Interact: i / sum, Complete: c / sum, Fresh: f / sum}
}

// BehaviorSubScore mirrors v11 ContentQualityScorer::behaviorSubScore: stay
// 0.35 + bounce-reversal 0.25 + conversion 0.20 + view-volume log 0.20.
func BehaviorSubScore(a Agg) float64 {
	viewUV := a.ViewUV
	viewPV := a.ViewPV

	stay := clamp(a.AvgStayMs / StayMsCap * 100)
	bounce := clamp((1 - a.BounceCnt/math.Max(1, viewUV)) * 100)
	conv := clamp(a.OrderCnt / math.Max(1, viewUV) / ConvRateCap * 100)
	volume := clamp(math.Log10(viewPV+1) / math.Log10(VolumePVCap+1) * 100)

	return clamp(0.35*stay + 0.25*bounce + 0.20*conv + 0.20*volume)
}

// InteractSubScore mirrors v11 ContentQualityScorer::interactSubScore: rating
// 0.40 + up/down ratio 0.25 + collect+want log 0.35, minus the (optional)
// report penalty, clamped to 0-100.
func InteractSubScore(c Content, a Agg) float64 {
	scoreComponent := clamp(c.Score * 10)

	up, down := c.Up, c.Down
	ratioComponent := clamp(up / math.Max(1, up+down) * 100)

	social := a.CollectAdd + a.WantAdd
	socialComponent := clamp(math.Log10(social+1) / math.Log10(SocialCap+1) * 100)

	score := 0.40*scoreComponent + 0.25*ratioComponent + 0.35*socialComponent
	if c.CommentReport != nil {
		score -= math.Min(ReportPenaltyMax, *c.CommentReport*ReportPenaltyPer)
	}
	return clamp(score)
}
