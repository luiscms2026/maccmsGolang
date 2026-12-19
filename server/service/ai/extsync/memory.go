package extsync

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryRegistry is an in-memory Registry for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data.
type MemoryRegistry struct {
	mu        sync.Mutex
	providers map[string]Provider
	confs     map[string]map[string]any
}

// NewMemoryRegistry returns an empty MemoryRegistry.
func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{
		providers: make(map[string]Provider),
		confs:     make(map[string]map[string]any),
	}
}

// Add registers an enabled provider under its (lower-cased) code, with the
// given non-sensitive snapshot config. Test/dev helper.
func (r *MemoryRegistry) Add(p Provider, conf map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	code := strings.ToLower(p.Code())
	r.providers[code] = p
	cp := make(map[string]any, len(conf))
	for k, v := range conf {
		cp[k] = v
	}
	r.confs[code] = cp
}

// Enabled implements Registry: it returns a defensive copy of the providers
// keyed by lower-case code.
func (r *MemoryRegistry) Enabled() map[string]Provider {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]Provider, len(r.providers))
	for k, v := range r.providers {
		out[k] = v
	}
	return out
}

// SnapshotConf implements Registry: it returns a defensive copy of the
// snapshot config for code.
func (r *MemoryRegistry) SnapshotConf(code string) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	conf := r.confs[strings.ToLower(code)]
	out := make(map[string]any, len(conf))
	for k, v := range conf {
		out[k] = v
	}
	return out
}

// providerRow is the in-memory ext_provider row shape.
type providerRow struct {
	Code    string
	Name    string
	Enabled bool
	Type    string
	Conf    map[string]any
}

// jobRow is the in-memory ext_sync_job row shape.
type jobRow struct {
	ID           int64
	ProviderCode string
	Type         string
	Status       int
	IntervalSec  int
	Retry        int
	LastRunAt    *time.Time
	NextRunAt    *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// itemRow is the in-memory ext_source_item row shape.
type itemRow struct {
	ProviderCode string
	ItemKey      string
	Item         Item
}

// LogRow is the observable ext_sync_log row written by AddSyncLog.
type LogRow struct {
	JobID        int64
	ProviderCode string
	OK           bool
	Msg          string
	Total        int
	Success      int
}

// MemoryRepository is an in-memory Repository for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the v11 persistence semantics the GORM adapter
// must provide: occupied-code snapshots return false without overwriting the
// 8E row, upsertSyncJob never resets next_run_at, due-job filtering matches
// type=federation_recent AND status=1 AND next_run_at<=now, and
// updateJobSchedule clamps retry/interval.
type MemoryRepository struct {
	mu        sync.Mutex
	nextID    int64
	providers map[string]*providerRow
	jobs      map[int64]*jobRow
	items     map[string]*itemRow // key: providerCode + "\x00" + itemKey
	logs      []LogRow

	// Now produces the timestamps used for due-job comparison and written
	// timestamps. Override in tests. Defaults to time.Now.
	Now func() time.Time
}

// NewMemoryRepository returns an empty MemoryRepository with Now = time.Now.
func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		providers: make(map[string]*providerRow),
		jobs:      make(map[int64]*jobRow),
		items:     make(map[string]*itemRow),
		Now:       time.Now,
	}
}

func (m *MemoryRepository) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// SeedProvider stages an ext_provider row directly (bypassing
// SaveProviderSnapshot), used to simulate an 8E-occupied code. Test helper.
func (m *MemoryRepository) SeedProvider(code, name, typ string, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	code = strings.ToLower(strings.TrimSpace(code))
	m.providers[code] = &providerRow{Code: code, Name: name, Enabled: enabled, Type: typ, Conf: map[string]any{}}
}

// SeedSyncJob stages a due federation_recent job for code (next_run_at = now),
// returning its id. Test helper.
func (m *MemoryRepository) SeedSyncJob(code string, intervalSec, retry int) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	code = strings.ToLower(strings.TrimSpace(code))
	now := m.now()
	id := m.nextID
	m.nextID++
	m.jobs[id] = &jobRow{
		ID:           id,
		ProviderCode: code,
		Type:         FederationJobType,
		Status:       1,
		IntervalSec:  maxInt(MinIntervalSec, intervalSec),
		Retry:        retry,
		NextRunAt:    &now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	return id
}

// JobByCode returns the federation job for code, or nil when absent. Test
// helper.
func (m *MemoryRepository) JobByCode(code string) *jobRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	code = strings.ToLower(strings.TrimSpace(code))
	for _, j := range m.jobs {
		if j.ProviderCode == code && j.Type == FederationJobType {
			cp := *j
			return &cp
		}
	}
	return nil
}

// Logs returns a copy of the written log rows, in insertion order. Test
// helper.
func (m *MemoryRepository) Logs() []LogRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]LogRow, len(m.logs))
	copy(out, m.logs)
	return out
}

// ItemCount returns the number of items stored under code. Test helper.
func (m *MemoryRepository) ItemCount(code string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, it := range m.items {
		if it.ProviderCode == code {
			n++
		}
	}
	return n
}

// ProviderType returns the ext_provider.type for code, or "" when absent.
// Test helper.
func (m *MemoryRepository) ProviderType(code string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.providers[strings.ToLower(strings.TrimSpace(code))]
	if !ok {
		return ""
	}
	return row.Type
}

// SaveProviderSnapshot implements Repository.
func (m *MemoryRepository) SaveProviderSnapshot(_ context.Context, code, name string, enabled bool, conf map[string]any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return false, nil
	}
	if existing, ok := m.providers[code]; ok && existing.Type != FederationType {
		// An 8E resource station occupies the code: leave its row untouched.
		return false, nil
	}
	m.providers[code] = &providerRow{
		Code:    code,
		Name:    truncateRunes(name, 80),
		Enabled: enabled,
		Type:    FederationType,
		Conf:    cloneAnyMap(conf),
	}
	return true, nil
}

// UpsertSyncJob implements Repository.
func (m *MemoryRepository) UpsertSyncJob(_ context.Context, code string, interval int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return nil
	}
	interval = maxInt(MinIntervalSec, interval)
	for _, j := range m.jobs {
		if j.ProviderCode == code && j.Type == FederationJobType {
			// Never touch next_run_at on an existing job (v11).
			j.Status = 1
			j.IntervalSec = interval
			j.UpdatedAt = m.now()
			return nil
		}
	}
	now := m.now()
	id := m.nextID
	m.nextID++
	m.jobs[id] = &jobRow{
		ID:           id,
		ProviderCode: code,
		Type:         FederationJobType,
		Status:       1,
		IntervalSec:  interval,
		Retry:        0,
		NextRunAt:    &now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	return nil
}

// GetDueSyncJobs implements Repository.
func (m *MemoryRepository) GetDueSyncJobs(_ context.Context, providerCode string) ([]Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	filter := strings.ToLower(strings.TrimSpace(providerCode))
	var rows []*jobRow
	for _, j := range m.jobs {
		if j.Type != FederationJobType || j.Status != 1 {
			continue
		}
		if j.NextRunAt == nil || j.NextRunAt.After(now) {
			continue
		}
		if filter != "" && j.ProviderCode != filter {
			continue
		}
		rows = append(rows, j)
	}
	sort.Slice(rows, func(i, k int) bool {
		if !rows[i].NextRunAt.Equal(*rows[k].NextRunAt) {
			return rows[i].NextRunAt.Before(*rows[k].NextRunAt)
		}
		return rows[i].ID < rows[k].ID
	})
	out := make([]Job, 0, len(rows))
	for _, j := range rows {
		out = append(out, Job{ID: j.ID, ProviderCode: j.ProviderCode, IntervalSec: j.IntervalSec, Retry: j.Retry})
	}
	return out, nil
}

// SaveItems implements Repository.
func (m *MemoryRepository) SaveItems(_ context.Context, code string, items []Item) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	saved := 0
	for _, item := range items {
		key := strings.TrimSpace(item.Key)
		urlStr := strings.TrimSpace(item.URL)
		if key == "" || !isHTTPURL(urlStr) {
			continue
		}
		cover := strings.TrimSpace(item.Cover)
		if !isHTTPURL(cover) {
			cover = ""
		}
		c := item
		c.Key = truncateRunes(key, 128)
		c.URL = truncateRunes(urlStr, 500)
		c.Title = truncateRunes(item.Title, 255)
		c.Subtitle = truncateRunes(item.Subtitle, 255)
		c.Snippet = truncateRunes(item.Snippet, 500)
		c.Cover = truncateRunes(cover, 500)
		c.Score = clampScore(item.Score)
		c.ReleaseDate = truncateRunes(item.ReleaseDate, 20)
		m.items[code+"\x00"+c.Key] = &itemRow{ProviderCode: code, ItemKey: c.Key, Item: c}
		saved++
	}
	return saved, nil
}

// AddSyncLog implements Repository.
func (m *MemoryRepository) AddSyncLog(_ context.Context, jobID int64, code string, ok bool, msg string, total, success int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs = append(m.logs, LogRow{
		JobID:        jobID,
		ProviderCode: code,
		OK:           ok,
		Msg:          truncateRunes(msg, 1000),
		Total:        maxInt(0, total),
		Success:      maxInt(0, success),
	})
	return nil
}

// UpdateJobSchedule implements Repository.
func (m *MemoryRepository) UpdateJobSchedule(_ context.Context, jobID int64, interval, retry int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[jobID]
	if j == nil {
		return nil
	}
	now := m.now()
	next := now.Add(time.Duration(maxInt(MinIntervalSec, interval)) * time.Second)
	j.LastRunAt = &now
	j.NextRunAt = &next
	j.Retry = clampRetry(retry)
	j.UpdatedAt = now
	return nil
}

func clampRetry(retry int) int {
	if retry < 0 {
		return 0
	}
	if retry > MaxRetry {
		return MaxRetry
	}
	return retry
}

func clampScore(score float64) float64 {
	if score < 0 {
		return 0
	}
	if score > 9999 {
		return 9999
	}
	return score
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func cloneAnyMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// isHTTPURL mirrors v11 ExternalSourceHttp::isHttpUrl: only http/https scheme
// is allowed (javascript:, data:, and scheme-less strings are dropped).
func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return true
	default:
		return false
	}
}
