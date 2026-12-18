// Package recommend: production GORM persistence adapter for the D04
// personalized-recommendation slice. GormRepository binds Repository to the
// real tables, mirroring v11 RecommendService (app/common/service/
// RecommendService.php):
//
//   - PreferTypeIDs reads user_profile.prefer_types (08) for one member and
//     parses the JSON array of {type_id, w} entries into the positive,
//     de-duplicated type ids — the same shape v11 preferTypeIds() produces;
//   - Candidates LEFT JOINs the vod/art/manga content table with
//     content_quality_score on q.mid = ? AND q.rid = v.id (v11
//     fetchByTypeIds/fetchPopular share one row shape), selecting the
//     per-module extras v11 formatItem emits: vod year/area/duration (+ the
//     shared remarks), art/manga author (+ remarks), manga serial.
//
// The adapter owns no schema: the tables are created by the migrations (owned
// elsewhere). It only expresses the read-only Repository contract over the
// column shape. Visibility (status=1 AND recycled_at IS NULL), ranking by
// total_score and the top-N limit stay in the pure Service/VisibleTopN, so the
// adapter returns raw joined rows — including invisible ones — exactly as the
// Repository contract documents.
package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GormRepository adapts recommend.Repository to a *gorm.DB over the real
// vod/art/manga content tables, content_quality_score and user_profile. It is
// strictly read-only.
type GormRepository struct {
	db *gorm.DB
}

// NewGormRepository returns a GormRepository backed by db.
func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

// Compile-time assertion that GormRepository satisfies Repository.
var _ Repository = (*GormRepository)(nil)

// PreferTypeIDs implements Repository: it reads user_profile.prefer_types for
// userID and returns the positive, de-duplicated type ids, preserving the JSON
// order (v11 preferTypeIds: json_decode + array_unique). A missing profile row,
// a NULL/non-array prefer_types, or no entry with a positive type_id yields an
// empty (nil) slice, which triggers the popular fallback.
func (r *GormRepository) PreferTypeIDs(ctx context.Context, userID int64) ([]int16, error) {
	var row struct {
		PreferTypes *string `gorm:"column:prefer_types"`
	}
	err := r.db.WithContext(ctx).
		Table("user_profile").
		Select("prefer_types").
		Where("user_id = ?", userID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.PreferTypes == nil {
		return nil, nil
	}
	return parsePreferTypeIDs(*row.PreferTypes), nil
}

// Candidates implements Repository: it returns the content rows of one mid LEFT
// JOINed with their content_quality_score total_score, optionally restricted to
// typeIDs (nil/empty = all types, the popular fallback). Rows may include
// invisible content; the service applies visibility, ranking and the top-N
// limit. total_score is NULL when no content_quality_score row exists and is
// surfaced as 0 (v11 LEFT JOIN on a missing score yields a zero-ranked tail).
func (r *GormRepository) Candidates(ctx context.Context, mid int, typeIDs []int16) ([]Candidate, error) {
	shape, ok := projectionFor(mid)
	if !ok {
		// Unknown mid: defensive no-op. ValidMid already guards the endpoint,
		// so this path only triggers on a programming error.
		return nil, nil
	}

	q := r.db.WithContext(ctx).
		Table(shape.table+" AS v").
		Select(shape.selectSQL).
		Joins("LEFT JOIN content_quality_score AS q ON q.mid = ? AND q.rid = v.id", mid)
	if len(typeIDs) > 0 {
		q = q.Where("v.type_id IN ?", typeIDs)
	}

	var rows []contentScan
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}

	out := make([]Candidate, 0, len(rows))
	for _, row := range rows {
		c := Candidate{
			ID:       int32(row.ID),
			TypeID:   int16(row.TypeID),
			Status:   row.Status,
			Name:     row.Name,
			Pic:      row.Pic,
			Score:    row.Score,
			Year:     int(row.Year),
			Area:     row.Area,
			Duration: row.Duration,
			Remarks:  row.Remarks,
			Author:   row.Author,
			Serial:   row.Serial,
		}
		if row.RecycledAt != nil {
			c.RecycledAt = row.RecycledAt
		}
		if row.TotalScore != nil {
			c.TotalScore = *row.TotalScore
		}
		out = append(out, c)
	}
	return out, nil
}

// contentScan is the self-built GORM scan shape for one joined content row.
// Column names match the AS aliases in moduleProjection.selectSQL. RecycledAt
// and TotalScore are pointers so a NULL from the LEFT JOIN (missing
// quality-score row) and a NULL recycled_at (not recycled) both scan cleanly.
type contentScan struct {
	ID         uint32     `gorm:"column:id"`
	TypeID     uint16     `gorm:"column:type_id"`
	Status     int8       `gorm:"column:status"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
	TotalScore *float64   `gorm:"column:total_score"`
	Name       string     `gorm:"column:name"`
	Pic        string     `gorm:"column:pic"`
	Score      float64    `gorm:"column:score"`
	Year       uint16     `gorm:"column:year"`
	Area       string     `gorm:"column:area"`
	Duration   string     `gorm:"column:duration"`
	Remarks    string     `gorm:"column:remarks"`
	Author     string     `gorm:"column:author"`
	Serial     string     `gorm:"column:serial"`
}

// moduleProjection pins the content table and the per-module SELECT projection
// for one mid (v11 RecommendService::MODULES). The column aliases are the scan
// struct's column names; a module that does not expose a column simply leaves
// the corresponding Candidate field zero-valued.
type moduleProjection struct {
	table     string
	selectSQL string
}

// projectionFor returns the projection for mid, or ok=false for an unknown mid.
func projectionFor(mid int) (moduleProjection, bool) {
	switch mid {
	case MIDVod:
		return moduleProjection{
			table: "vod",
			selectSQL: "v.id AS id, v.type_id AS type_id, v.status AS status, " +
				"v.recycled_at AS recycled_at, q.total_score AS total_score, " +
				"v.name AS name, v.pic AS pic, v.score AS score, v.year AS year, " +
				"v.area AS area, v.duration AS duration, v.remarks AS remarks",
		}, true
	case MIDArt:
		return moduleProjection{
			table: "art",
			selectSQL: "v.id AS id, v.type_id AS type_id, v.status AS status, " +
				"v.recycled_at AS recycled_at, q.total_score AS total_score, " +
				"v.name AS name, v.pic AS pic, v.score AS score, " +
				"v.remarks AS remarks, v.author AS author",
		}, true
	case MIDManga:
		return moduleProjection{
			table: "manga",
			selectSQL: "v.id AS id, v.type_id AS type_id, v.status AS status, " +
				"v.recycled_at AS recycled_at, q.total_score AS total_score, " +
				"v.name AS name, v.pic AS pic, v.score AS score, " +
				"v.remarks AS remarks, v.author AS author, v.serial AS serial",
		}, true
	default:
		return moduleProjection{}, false
	}
}

// parsePreferTypeIDs parses the user_profile.prefer_types JSON string (an array
// of {type_id, w} objects) into the positive, de-duplicated type ids, mirroring
// v11 preferTypeIds. A non-array top level or a non-object entry is skipped
// (v11 is_array checks); an empty result is returned as nil (popular fallback).
func parsePreferTypeIDs(raw string) []int16 {
	if raw == "" {
		return nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil
	}
	if len(entries) == 0 {
		return nil
	}

	seen := make(map[int16]struct{}, len(entries))
	ids := make([]int16, 0, len(entries))
	for _, e := range entries {
		var entry struct {
			TypeID int `json:"type_id"`
		}
		if err := json.Unmarshal(e, &entry); err != nil {
			continue // non-object entry, mirroring v11 is_array($entry) skip
		}
		if entry.TypeID <= 0 {
			continue
		}
		id := int16(entry.TypeID)
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	return ids
}
