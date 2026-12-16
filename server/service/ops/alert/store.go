package alert

import (
	"context"
	"sort"
	"sync"
)

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 `alert_rule` / `alert_event` tables;
// MemoryStore backs tests and local development. The state-machine methods are
// expressed as coarse, semantically-named operations so the concurrency
// guarantees (FireEvent's lock-then-query/insert) stay owned by the store.
type Store interface {
	// Rules
	ListRules(ctx context.Context, page, perPage int) ([]AlertRule, int64, error)
	FindRule(ctx context.Context, id uint64) (*AlertRule, error)
	ListEnabledRules(ctx context.Context, source string) ([]AlertRule, error)
	CreateRule(ctx context.Context, r *AlertRule) (uint64, error)
	// UpdateRule writes only the config columns (never the runtime state).
	UpdateRule(ctx context.Context, r *AlertRule) error
	DeleteRule(ctx context.Context, id uint64) error
	UpdateRuleStatus(ctx context.Context, id uint64, enabled int) error
	EnableRecommended(ctx context.Context) (int64, error)

	// Rule runtime-state updates (evaluator-owned).
	UpdateRuleMetrics(ctx context.Context, id uint64, value float64, evaluatedAt string) error
	UpdateRulePending(ctx context.Context, id uint64, since, lastHit int64) error
	UpdateRuleRecoverSince(ctx context.Context, id uint64, since int64) error

	// Events
	FindActiveEvent(ctx context.Context, ruleID uint64) (*AlertEvent, error)
	// FireEvent atomically locks the rule row, then either refreshes its active
	// event (created=false) or inserts a new triggered event (created=true).
	FireEvent(ctx context.Context, rule AlertRule, since, now int64, value, baseline, threshold float64, summary string) (*AlertEvent, bool, error)
	UpdateEventStatus(ctx context.Context, id uint64, status string, endTs int64) error
	RecordDelivery(ctx context.Context, id uint64, now int64, notifyResult string, advanceNotifyTs bool) error
	FindEvent(ctx context.Context, id uint64) (*AlertEvent, error)
	AcknowledgeEvent(ctx context.Context, id uint64) error
	ListEvents(ctx context.Context, ruleID *uint64, status string, page, perPage int) ([]AlertEvent, int64, error)
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the ordering, dedup and conditional-update semantics the
// GORM adapter provides.
type MemoryStore struct {
	mu     sync.Mutex
	nextID uint64
	rules  map[uint64]*AlertRule
	events map[uint64]*AlertEvent
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		nextID: 1,
		rules:  make(map[uint64]*AlertRule),
		events: make(map[uint64]*AlertEvent),
	}
}

// --- rules ---

func (m *MemoryStore) ListRules(_ context.Context, page, perPage int) ([]AlertRule, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	all := m.ruleSlice()
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Enabled != all[j].Enabled {
			return all[i].Enabled > all[j].Enabled
		}
		return all[i].ID < all[j].ID
	})
	total := int64(len(all))
	start := (page - 1) * perPage
	if start < 0 {
		start = 0
	}
	if start > len(all) {
		start = len(all)
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	out := make([]AlertRule, 0, end-start)
	for _, r := range all[start:end] {
		out = append(out, *cloneRule(r))
	}
	return out, total, nil
}

func (m *MemoryStore) FindRule(_ context.Context, id uint64) (*AlertRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneRule(r), nil
}

func (m *MemoryStore) ListEnabledRules(_ context.Context, source string) ([]AlertRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []AlertRule{}
	for _, r := range m.ruleSlice() {
		if r.Enabled == 1 && r.Source == source {
			out = append(out, *cloneRule(r))
		}
	}
	return out, nil
}

func (m *MemoryStore) CreateRule(_ context.Context, r *AlertRule) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	cp := cloneRule(r)
	cp.ID = id
	m.rules[id] = cp
	return id, nil
}

func (m *MemoryStore) UpdateRule(_ context.Context, r *AlertRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rules[r.ID]
	if !ok {
		return ErrNotFound
	}
	cp := cloneRule(r)
	// Keep the runtime-state columns intact (CRUD never touches them).
	cp.PendingSince = cur.PendingSince
	cp.PendingLastHit = cur.PendingLastHit
	cp.RecoverSince = cur.RecoverSince
	cp.LastValue = cur.LastValue
	cp.LastEvaluatedAt = cur.LastEvaluatedAt
	m.rules[r.ID] = cp
	return nil
}

func (m *MemoryStore) DeleteRule(_ context.Context, id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rules[id]; !ok {
		return ErrNotFound
	}
	delete(m.rules, id)
	// Delete the active events too (v11 rule_del), keep ended history.
	for eid, e := range m.events {
		if e.AlertRuleID == id && e.EndTs == 0 {
			delete(m.events, eid)
		}
	}
	return nil
}

func (m *MemoryStore) UpdateRuleStatus(_ context.Context, id uint64, enabled int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return ErrNotFound
	}
	r.Enabled = enabled
	return nil
}

func (m *MemoryStore) EnableRecommended(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, r := range m.rules {
		if r.Enabled == 0 && r.Source == SourceMetric {
			r.Enabled = 1
			n++
		}
	}
	return n, nil
}

func (m *MemoryStore) UpdateRuleMetrics(_ context.Context, id uint64, value float64, evaluatedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return ErrNotFound
	}
	r.LastValue = &value
	r.LastEvaluatedAt = &evaluatedAt
	return nil
}

func (m *MemoryStore) UpdateRulePending(_ context.Context, id uint64, since, lastHit int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return ErrNotFound
	}
	r.PendingSince = since
	r.PendingLastHit = lastHit
	return nil
}

func (m *MemoryStore) UpdateRuleRecoverSince(_ context.Context, id uint64, since int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return ErrNotFound
	}
	r.RecoverSince = since
	return nil
}

// --- events ---

func (m *MemoryStore) FindActiveEvent(_ context.Context, ruleID uint64) (*AlertEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.eventSlice() { // slice is id-asc
		if e.AlertRuleID == ruleID && e.EndTs == 0 {
			return cloneEvent(e), nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) FireEvent(_ context.Context, rule AlertRule, since, now int64, value, baseline, threshold float64, summary string) (*AlertEvent, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Find the active event (highest id with end_ts == 0).
	var active *AlertEvent
	for _, e := range m.eventSlice() {
		if e.AlertRuleID == rule.ID && e.EndTs == 0 {
			active = e
		}
	}
	if active != nil {
		active.LastTs = now
		active.Value = value
		active.Summary = summary
		return cloneEvent(active), false, nil
	}

	id := m.nextID
	m.nextID++
	ev := &AlertEvent{
		ID:          id,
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
	m.events[id] = ev
	return cloneEvent(ev), true, nil
}

func (m *MemoryStore) UpdateEventStatus(_ context.Context, id uint64, status string, endTs int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.events[id]
	if !ok {
		return ErrNotFound
	}
	e.Status = status
	e.EndTs = endTs
	return nil
}

func (m *MemoryStore) RecordDelivery(_ context.Context, id uint64, now int64, notifyResult string, advanceNotifyTs bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.events[id]
	if !ok {
		return ErrNotFound
	}
	e.NotifyResult = notifyResult
	if advanceNotifyTs {
		e.NotifyTs = now
		e.NotifyCnt++
	}
	return nil
}

func (m *MemoryStore) FindEvent(_ context.Context, id uint64) (*AlertEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.events[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneEvent(e), nil
}

func (m *MemoryStore) AcknowledgeEvent(_ context.Context, id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.events[id]
	if !ok {
		return ErrNotFound
	}
	// v10 event_ack: only a triggered event becomes acknowledged; others stay.
	if e.Status == StatusTriggered {
		e.Status = StatusAcknowledged
	}
	return nil
}

func (m *MemoryStore) ListEvents(_ context.Context, ruleID *uint64, status string, page, perPage int) ([]AlertEvent, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	all := []AlertEvent{}
	for _, e := range m.eventSlice() {
		if ruleID != nil && e.AlertRuleID != *ruleID {
			continue
		}
		if status != "" && e.Status != status {
			continue
		}
		all = append(all, *cloneEvent(e))
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].StartTs != all[j].StartTs {
			return all[i].StartTs > all[j].StartTs
		}
		return all[i].ID > all[j].ID
	})
	total := int64(len(all))
	start := (page - 1) * perPage
	if start < 0 {
		start = 0
	}
	if start > len(all) {
		start = len(all)
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	return cloneEvents(all[start:end]), total, nil
}

// --- helpers ---

func (m *MemoryStore) ruleSlice() []*AlertRule {
	out := make([]*AlertRule, 0, len(m.rules))
	for _, r := range m.rules {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *MemoryStore) eventSlice() []*AlertEvent {
	out := make([]*AlertEvent, 0, len(m.events))
	for _, e := range m.events {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Rules returns a defensive copy of every rule ordered by id (test helper).
func (m *MemoryStore) Rules() []AlertRule {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AlertRule, 0, len(m.rules))
	for _, r := range m.ruleSlice() {
		out = append(out, *cloneRule(r))
	}
	return out
}

// Events returns a defensive copy of every event ordered by id (test helper).
func (m *MemoryStore) Events() []AlertEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AlertEvent, 0, len(m.events))
	for _, e := range m.eventSlice() {
		out = append(out, *cloneEvent(e))
	}
	return out
}

func cloneRule(r *AlertRule) *AlertRule {
	if r == nil {
		return nil
	}
	cp := *r
	if r.LastValue != nil {
		v := *r.LastValue
		cp.LastValue = &v
	}
	if r.LastEvaluatedAt != nil {
		s := *r.LastEvaluatedAt
		cp.LastEvaluatedAt = &s
	}
	return &cp
}

func cloneEvent(e *AlertEvent) *AlertEvent {
	if e == nil {
		return nil
	}
	cp := *e
	return &cp
}

func cloneEvents(es []AlertEvent) []AlertEvent {
	out := make([]AlertEvent, len(es))
	for i := range es {
		out[i] = *cloneEvent(&es[i])
	}
	return out
}
