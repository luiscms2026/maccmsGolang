// Package quality implements the D02 「内容质量分」 slice: the pure score
// determination (six explanatory sub-scores + weighted total, plus the v10
// four-sub-score total stored as total_score) and the "mark recommend"
// confirmation that does not write to the database. Semantics mirror v11
// ContentQualityService (app/common/service/ContentQualityService.php) and
// ContentQualityScorer (app/common/service/ContentQualityScorer.php,
// issue #738).
//
// The package has two halves. The scoring half is pure: given a content row,
// the content_quality config weights and the pre-computed resource/duplicate
// counts, it returns the same scores every call and never touches storage.
// The recommend half is a Service over a Repository interface that only checks
// for the existence of a content_quality_score row and confirms (mid, rid) —
// mirroring v11 markRecommend, which per issue #738 deliberately writes
// nothing (the recommend flag is only ever set by a human on the content edit
// page, not by this endpoint).
//
// Persistence — reading the vod/art/manga row, counting play sources/chapters/
// duplicates, and reading the content_quality config scope — is the
// integrator's job and is out of scope here (待联调). This package expresses
// that boundary through injected values and an interface, and stops at it.
package quality

import (
	"errors"
	"math"
)

// Mid ids covered by content quality, mirroring v11 MeiliMid
// (app/common/service/search/MeiliMid.php): 1=vod 2=art 12=manga. Only the
// three content modules are scored — topic/actor/role/website are not.
const (
	MIDVod   = 1
	MIDArt   = 2
	MIDManga = 12
)

// IsKnownMid reports whether mid is one of the three scored content modules
// (v11 ContentQualityService::isKnownMid).
func IsKnownMid(mid int) bool {
	return mid == MIDVod || mid == MIDArt || mid == MIDManga
}

// Machine codes carried by Error. They match v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed is the 422 for an unknown mid.
	CodeValidationFailed = "validation_failed"
	// CodeNotFound is the 404 for a (mid, rid) without a content_quality_score
	// row.
	CodeNotFound = "not_found"
)

// Error is a structured quality-slice failure. Code is one of the Code*
// constants.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// ErrorCode returns the machine code of an Error, or "" if err is not one. It
// is the cheap assertion hook for tests and HTTP adapters.
func ErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// roundInt rounds half away from zero and truncates toward zero — the exact
// PHP `(int) round(...)` used by every sub-score (PHP_ROUND_HALF_UP plus a
// float-to-int cast). All inputs here are non-negative, so Go math.Round (half
// away from zero) plus the int conversion match it 1:1.
func roundInt(f float64) int {
	return int(math.Round(f))
}

// clamp mirrors v11 ContentQualityScorer::clamp: NaN or negative folds to 0,
// anything above 100 folds to 100.
func clamp(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	return math.Min(100, v)
}
