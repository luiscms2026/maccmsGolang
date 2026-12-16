package alert

import (
	"context"
)

// AlertEventService is the v11 AlertEventService: event list and acknowledge.
// Events are written by AlertEvaluateService (one row per event, updated in
// place from trigger to recovery); a deleted rule's history stays readable via
// its rule_name snapshot.
type AlertEventService struct {
	store Store
}

// NewEventService returns an AlertEventService backed by store.
func NewEventService(store Store) *AlertEventService {
	return &AlertEventService{store: store}
}

// Acknowledge marks a triggered event acknowledged (v11 event_ack): only
// "triggered" transitions; other statuses are returned unchanged. The event
// stays active (end_ts == 0) and can still recover.
func (s *AlertEventService) Acknowledge(ctx context.Context, id uint64) (*AlertEvent, error) {
	if _, err := s.store.FindEvent(ctx, id); err != nil {
		return nil, err
	}
	if err := s.store.AcknowledgeEvent(ctx, id); err != nil {
		return nil, err
	}
	return s.store.FindEvent(ctx, id)
}

// List returns a page of events ordered by start_ts desc, id desc, optionally
// filtered by alert_rule_id and/or status.
func (s *AlertEventService) List(ctx context.Context, ruleID *uint64, status string, page, perPage int) ([]AlertEvent, int64, error) {
	return s.store.ListEvents(ctx, ruleID, status, page, perPage)
}
