// Package contentquality implements the D02 「内容质量分」 read-only backend
// slice for the vod domain: the `content_quality_score` GORM model plus the
// four admin read operations — ListRanking (排行), Distribution (分布),
// Detail (单条明细) and MarkRecommend (标为推荐) — mirroring v11
// ContentQualityService (app/common/service/ContentQualityService.php) and the
// admin controller (app/admin/controller/ContentQuality.php).
//
// The slice is strictly read-only, matching v11/issue #738: scores are
// precomputed by `php think quality:rebuild` and stored in
// content_quality_score; these endpoints only read that table and never do
// on-demand recomputation or write a recommend flag. The pure scoring half —
// the six diagnostic sub-scores (ComputeBreakdown), the v10 four-dim total
// (ScoreRow) and the "mark recommend" confirmation (MarkRecommend) — already
// lives in the sibling quality package and is reused here; this package only
// adds the missing persistence shape (the model) and the
// ranking/distribution/detail read paths.
//
// Persistence is expressed through the Repository interface (see service.go);
// tests run against an in-memory implementation. The GORM adapter that binds
// Repository to the real content_quality_score table — and the name lookup
// against the vod/art/manga tables — is the integrator's job and out of scope
// here (待联调).
package contentquality

import "time"

// Score is the `content_quality_score` GORM model. PK is (mid, rid), matching
// v11 database/migrations/20260920000401_create_content_quality_score_table.php.
// total_score is the v10 total (two decimals, issue #738); the six score_*
// columns are the v11 diagnostic sub-scores and do not participate in
// total_score.
type Score struct {
	Mid uint8  `gorm:"column:mid;primaryKey" json:"mid"`
	Rid uint32 `gorm:"column:rid;primaryKey" json:"rid"`

	ScoreCompleteness uint8 `gorm:"column:score_completeness;not null;default:0" json:"score_completeness"`
	ScoreBlurb        uint8 `gorm:"column:score_blurb;not null;default:0" json:"score_blurb"`
	ScoreCover        uint8 `gorm:"column:score_cover;not null;default:0" json:"score_cover"`
	ScoreResource     uint8 `gorm:"column:score_resource;not null;default:0" json:"score_resource"`
	ScoreDuplicate    uint8 `gorm:"column:score_duplicate;not null;default:0" json:"score_duplicate"`
	ScoreAudit        uint8 `gorm:"column:score_audit;not null;default:0" json:"score_audit"`

	TotalScore float64 `gorm:"column:total_score;not null;default:0" json:"total_score"`

	ScoreBehavior float64 `gorm:"column:score_behavior;not null;default:0" json:"score_behavior"`
	ScoreInteract float64 `gorm:"column:score_interact;not null;default:0" json:"score_interact"`
	ScoreComplete float64 `gorm:"column:score_complete;not null;default:0" json:"score_complete"`
	ScoreFresh    float64 `gorm:"column:score_fresh;not null;default:0" json:"score_fresh"`

	IsColdStart uint8 `gorm:"column:is_cold_start;not null;default:0" json:"is_cold_start"`

	AiScore          *uint8     `gorm:"column:ai_score" json:"ai_score"`
	AiScoreUpdatedAt *time.Time `gorm:"column:ai_score_updated_at" json:"ai_score_updated_at"`
	ComputedAt       *time.Time `gorm:"column:computed_at" json:"computed_at"`
	CreatedAt        *time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt        *time.Time `gorm:"column:updated_at" json:"updated_at"`
}

// TableName pins the table name.
func (Score) TableName() string { return "content_quality_score" }

// Item is one read row as returned to the admin caller (v11 attachNames output
// plus the openapi ContentQualityScore schema): the score columns plus the
// content name resolved from the vod/art/manga table. created_at/updated_at are
// intentionally not exposed.
type Item struct {
	Mid  uint8  `json:"mid"`
	Rid  uint32 `json:"rid"`
	Name string `json:"name"`

	TotalScore float64 `json:"total_score"`

	ScoreBehavior float64 `json:"score_behavior"`
	ScoreInteract float64 `json:"score_interact"`
	ScoreComplete float64 `json:"score_complete"`
	ScoreFresh    float64 `json:"score_fresh"`

	IsColdStart uint8 `json:"is_cold_start"`

	ScoreCompleteness uint8 `json:"score_completeness"`
	ScoreBlurb        uint8 `json:"score_blurb"`
	ScoreCover        uint8 `json:"score_cover"`
	ScoreResource     uint8 `json:"score_resource"`
	ScoreDuplicate    uint8 `json:"score_duplicate"`
	ScoreAudit        uint8 `json:"score_audit"`

	AiScore          *uint8     `json:"ai_score"`
	AiScoreUpdatedAt *time.Time `json:"ai_score_updated_at"`
	ComputedAt       *time.Time `json:"computed_at"`
}

// Distribution is the total_score histogram over the mid-filtered scope, five
// fixed 20-point buckets (v11 ContentQualityService::distribution, issue #738
// two-decimal total). All five keys are always present.
type Distribution struct {
	B0019  int `json:"0-19"`
	B2039  int `json:"20-39"`
	B4059  int `json:"40-59"`
	B6079  int `json:"60-79"`
	B80100 int `json:"80-100"`
}
