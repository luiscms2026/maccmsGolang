package alert

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GormStore adapts Store to a *gorm.DB over the v11 `alert_rule` /
// `alert_event` tables. FireEvent locks the rule row (SELECT ... FOR UPDATE on
// InnoDB; the SQLite dialector strips the FOR clause and serializes through
// its own write lock) before querying/inserting the active event, mirroring
// v11 AlertEvaluateService::fire's Db::transaction + lock(true) — there is no
// unique key on (alert_rule_id, end_ts), so the lock is what guarantees at most
// one active event per rule. The schema itself is created by migrations, not
// here.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// --- rules ---

func (s *GormStore) ListRules(ctx context.Context, page, perPage int) ([]AlertRule, int64, error) {
	var total int64
	if err := s.db.WithContext(ctx).Table("alert_rule").Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rules []AlertRule
	err := s.db.WithContext(ctx).Table("alert_rule").
		Order("enabled DESC").Order("id ASC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rules).Error
	if err != nil {
		return nil, 0, err
	}
	return rules, total, nil
}

func (s *GormStore) FindRule(ctx context.Context, id uint64) (*AlertRule, error) {
	var r AlertRule
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *GormStore) ListEnabledRules(ctx context.Context, source string) ([]AlertRule, error) {
	var rules []AlertRule
	err := s.db.WithContext(ctx).
		Where("enabled = 1 AND source = ?", source).
		Order("id ASC").
		Find(&rules).Error
	if err != nil {
		return nil, err
	}
	return rules, nil
}

func (s *GormStore) CreateRule(ctx context.Context, r *AlertRule) (uint64, error) {
	now := s.now().Format(DateTimeLayout)
	r.CreatedAt = now
	r.UpdatedAt = now
	if err := s.db.WithContext(ctx).Create(r).Error; err != nil {
		return 0, err
	}
	return r.ID, nil
}

func (s *GormStore) UpdateRule(ctx context.Context, r *AlertRule) error {
	now := s.now().Format(DateTimeLayout)
	return s.db.WithContext(ctx).Exec(
		`UPDATE alert_rule SET
		 name = ?, enabled = ?, source = ?, metric = ?, tag = ?, aggregate = ?, window_minutes = ?,
		 comparator = ?, threshold = ?, for_minutes = ?, severity = ?, silence_minutes = ?,
		 recover_minutes = ?, channels = ?, channel_target = ?, detect_mode = ?, detect_param = ?,
		 updated_at = ?
		 WHERE id = ?`,
		r.Name, r.Enabled, r.Source, r.Metric, r.Tag, r.Aggregate, r.WindowMinutes,
		r.Comparator, r.Threshold, r.ForMinutes, r.Severity, r.SilenceMinutes,
		r.RecoverMinutes, r.Channels, r.ChannelTarget, r.DetectMode, r.DetectParam,
		now, r.ID,
	).Error
}

func (s *GormStore) DeleteRule(ctx context.Context, id uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM alert_event WHERE alert_rule_id = ? AND end_ts = 0", id).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM alert_rule WHERE id = ?", id).Error
	})
}

func (s *GormStore) UpdateRuleStatus(ctx context.Context, id uint64, enabled int) error {
	now := s.now().Format(DateTimeLayout)
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_rule SET enabled = ?, updated_at = ? WHERE id = ?", enabled, now, id,
	).Error
}

func (s *GormStore) EnableRecommended(ctx context.Context) (int64, error) {
	now := s.now().Format(DateTimeLayout)
	res := s.db.WithContext(ctx).Exec(
		"UPDATE alert_rule SET enabled = 1, updated_at = ? WHERE enabled = 0 AND source = 'metric'", now,
	)
	return res.RowsAffected, res.Error
}

func (s *GormStore) UpdateRuleMetrics(ctx context.Context, id uint64, value float64, evaluatedAt string) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_rule SET last_value = ?, last_evaluated_at = ? WHERE id = ?", value, evaluatedAt, id,
	).Error
}

func (s *GormStore) UpdateRulePending(ctx context.Context, id uint64, since, lastHit int64) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_rule SET pending_since = ?, pending_last_hit = ? WHERE id = ?", since, lastHit, id,
	).Error
}

func (s *GormStore) UpdateRuleRecoverSince(ctx context.Context, id uint64, since int64) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_rule SET recover_since = ? WHERE id = ?", since, id,
	).Error
}

// --- events ---

func (s *GormStore) FindActiveEvent(ctx context.Context, ruleID uint64) (*AlertEvent, error) {
	var e AlertEvent
	err := s.db.WithContext(ctx).
		Where("alert_rule_id = ? AND end_ts = 0", ruleID).
		Order("id DESC").
		First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *GormStore) FireEvent(ctx context.Context, rule AlertRule, since, now int64, value, baseline, threshold float64, summary string) (*AlertEvent, bool, error) {
	var ev AlertEvent
	created := false

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the rule row so concurrent evaluations of the same rule cannot
		// insert two active events (v11 lock(true)->value('id')).
		var locked uint64
		if err := tx.Table("alert_rule").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").Where("id = ?", rule.ID).Scan(&locked).Error; err != nil {
			return err
		}

		var active AlertEvent
		err := tx.Where("alert_rule_id = ? AND end_ts = 0", rule.ID).Order("id DESC").First(&active).Error
		if err == nil {
			if uerr := tx.Exec(
				"UPDATE alert_event SET last_ts = ?, value = ?, summary = ? WHERE id = ?",
				now, value, summary, active.ID,
			).Error; uerr != nil {
				return uerr
			}
			active.LastTs = now
			active.Value = value
			active.Summary = summary
			ev = active
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		ev = AlertEvent{
			AlertRuleID: rule.ID,
			RuleName:    rule.Name,
			Metric:      metricKey(rule.Metric, rule.Tag),
			Severity:    rule.Severity,
			Status:      StatusTriggered,
			Value:       value,
			Baseline:    baseline,
			Threshold:   threshold,
			Summary:     summary,
			StartTs:     since,
			LastTs:      now,
			EndTs:       0,
			CreatedAt:   formatDateTime(now),
		}
		if err := tx.Create(&ev).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return &ev, created, nil
}

func (s *GormStore) UpdateEventStatus(ctx context.Context, id uint64, status string, endTs int64) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_event SET status = ?, end_ts = ? WHERE id = ?", status, endTs, id,
	).Error
}

func (s *GormStore) RecordDelivery(ctx context.Context, id uint64, now int64, notifyResult string, advanceNotifyTs bool) error {
	if advanceNotifyTs {
		return s.db.WithContext(ctx).Exec(
			"UPDATE alert_event SET notify_result = ?, notify_ts = ?, notify_cnt = notify_cnt + 1 WHERE id = ?",
			notifyResult, now, id,
		).Error
	}
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_event SET notify_result = ? WHERE id = ?", notifyResult, id,
	).Error
}

func (s *GormStore) FindEvent(ctx context.Context, id uint64) (*AlertEvent, error) {
	var e AlertEvent
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *GormStore) AcknowledgeEvent(ctx context.Context, id uint64) error {
	return s.db.WithContext(ctx).Exec(
		"UPDATE alert_event SET status = ? WHERE id = ? AND status = ?",
		StatusAcknowledged, id, StatusTriggered,
	).Error
}

func (s *GormStore) ListEvents(ctx context.Context, ruleID *uint64, status string, page, perPage int) ([]AlertEvent, int64, error) {
	q := s.db.WithContext(ctx).Table("alert_event")
	if ruleID != nil {
		q = q.Where("alert_rule_id = ?", *ruleID)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var events []AlertEvent
	err := q.Order("start_ts DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&events).Error
	if err != nil {
		return nil, 0, err
	}
	return events, total, nil
}
