package kanjutheme

import (
	"context"
	"time"
)

// SkipSettingsService is the D07 kanjutheme playback skip slice (v11
// KanjuSkipSettingsService): per-member intro/outro skip seconds, keyed by
// (user_id, vod_id), upserted. Membership isolation is structural — every read
// and write is scoped to the user id.
type SkipSettingsService struct {
	store Store
	now   func() time.Time
}

// NewSkipSettings builds a SkipSettingsService on store.
func NewSkipSettings(store Store) *SkipSettingsService {
	return &SkipSettingsService{store: store, now: time.Now}
}

// SkipView is the wire shape of a skip setting (v11 report/get return).
type SkipView struct {
	VodID         int64  `json:"vod_id"`
	SeriesID      int64  `json:"series_id"`
	IntroEndSec   int    `json:"intro_end_sec"`
	OutroStartSec int    `json:"outro_start_sec"`
	Source        string `json:"source"`
}

// Report upserts the user's skip setting for a vod and returns the stored view.
// userId/vodId must be positive and the seconds within [0, 86400]; the vod must
// exist, be status=1 and not recycled (no arbitrary vod_id rows). Violations
// are 422 (validation_failed / kanjutheme_vod_not_found).
func (s *SkipSettingsService) Report(ctx context.Context, userID, vodID int64, introEnd, outroStart int) (*SkipView, error) {
	if userID <= 0 || vodID <= 0 || introEnd < 0 || introEnd > SkipSecMax || outroStart < 0 || outroStart > SkipSecMax {
		return nil, ErrValidationFailed
	}
	visible, err := s.store.VodVisible(ctx, vodID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, ErrVodNotFound
	}
	now := s.now().UTC()
	setting := &SkipSetting{
		UserID:        userID,
		VodID:         vodID,
		IntroEndSec:   introEnd,
		OutroStartSec: outroStart,
		UpdatedAt:     now,
	}
	if err := s.store.UpsertSkipSetting(ctx, setting); err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, vodID)
}

// Get returns the user's skip setting for a vod, or the zeroed default
// (source="none") when none was ever saved. userId/vodId must be positive (422).
func (s *SkipSettingsService) Get(ctx context.Context, userID, vodID int64) (*SkipView, error) {
	if userID <= 0 || vodID <= 0 {
		return nil, ErrValidationFailed
	}
	row, err := s.store.SkipSetting(ctx, userID, vodID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return &SkipView{VodID: vodID, SeriesID: 0, IntroEndSec: 0, OutroStartSec: 0, Source: SkipSourceNone}, nil
	}
	return &SkipView{
		VodID:         row.VodID,
		SeriesID:      0,
		IntroEndSec:   row.IntroEndSec,
		OutroStartSec: row.OutroStartSec,
		Source:        SkipSourceUser,
	}, nil
}
