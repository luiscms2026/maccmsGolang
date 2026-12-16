package seopush

import (
	"context"
	"sort"
	"sync"
	"time"
)

// NewTask is the single-register insert payload. Domain is the per-domain quota
// bucket (register derives it from parse_url(host) of URL).
type NewTask struct {
	Endpoint string
	URL      string
	Domain   string
	AdminID  *int64
}

// BatchTarget is one fan-out target's pre-built, pre-validated input for the
// batch path: the domain quota bucket and the URLs to insert (already validated
// by the service). URLs are inserted until the domain's quota is reached.
type BatchTarget struct {
	SiteID *int64
	Domain string
	URLs   []string
}

// BatchSite is the per-target batch outcome as reported by the store. Skipped
// counts only the over-quota rows (the service adds its own invalid-URL skip
// count before returning the public SiteResult).
type BatchSite struct {
	Accepted  int
	Skipped   int
	QuotaLeft int
}

// Store is the persistence boundary for this slice. It mirrors the v11
// SeoPushService write/read operations against `seo_push_task` and the
// `seo_push_quota_lock` carrier. The quota check + insert is one atomic
// operation per method so concurrent registers cannot over-commit the daily
// quota (v11: lock a certainly-existing quota_date row, then COUNT ... FOR
// UPDATE — a locked read — then insert). The GORM adapter implements the
// production semantics; MemoryStore backs tests and local dev.
type Store interface {
	// RegisterTask atomically inserts one queued row for NewTask.Domain after
	// checking the daily (per-domain) quota. It returns the inserted row. On
	// quota exhaustion it returns a *QuotaExhaustedError (no row written, no
	// side effect).
	RegisterTask(ctx context.Context, p NewTask, quota int, now time.Time) (Task, error)

	// RegisterBatch atomically inserts the accepted URLs of every target under
	// each target's own domain quota (one transaction in v11: per-domain
	// lock+count+insert, over-quota rows skipped). It returns the accepted
	// rows (for enqueueing), in insertion order, and the per-target outcome
	// (aligned with targets). It never errors on quota: over-quota rows are
	// simply skipped.
	RegisterBatch(ctx context.Context, targets []BatchTarget, endpoint string, adminID *int64, quota int, now time.Time) ([]Task, []BatchSite, error)

	// FindTask returns the task row, or (nil, nil) when the id does not exist.
	FindTask(ctx context.Context, id int64) (*Task, error)

	// ListTasks returns one page of rows ordered id desc, filtered by status
	// (nil = all) and endpoint ("" = all), plus the total count.
	ListTasks(ctx context.Context, page, perPage int, status *Status, endpoint string) ([]Task, int64, error)

	// CountToday counts today's rows for a domain (read-only quota display).
	CountToday(ctx context.Context, domain string, from, to time.Time) (int64, error)

	// CountTodayAll counts today's rows across all domains (global quota
	// display, which never participates in any admission decision).
	CountTodayAll(ctx context.Context, from, to time.Time) (int64, error)
}

// MemoryStore is an in-memory Store for tests and local development. A single
// mutex serializes RegisterTask/RegisterBatch exactly as the quota_date row
// lock serializes concurrent registers in production; it must not be used to
// persist real data.
type MemoryStore struct {
	mu    sync.Mutex
	tasks map[int64]Task
	next  int64
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{tasks: make(map[int64]Task), next: 1}
}

// SeedTask inserts (or overwrites) a task row with the given id. It is a
// test/dev helper mirroring rows already committed by earlier registers or by
// the D16 worker. id 0 assigns the next id and returns the seeded row.
func (m *MemoryStore) SeedTask(row Task) Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.next
		m.next++
	} else if row.ID >= m.next {
		m.next = row.ID + 1
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now()
	}
	if row.UpdatedAt.IsZero() {
		row.UpdatedAt = row.CreatedAt
	}
	m.tasks[row.ID] = row
	return row
}

// RegisterTask implements Store.
func (m *MemoryStore) RegisterTask(_ context.Context, p NewTask, quota int, now time.Time) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	from, to := todayRange(now)
	used := m.countDomain(p.Domain, from, to)
	if used >= int64(quota) {
		return Task{}, &QuotaExhaustedError{RetryAfter: to.Sub(now)}
	}

	row := Task{
		ID:        m.next,
		Endpoint:  p.Endpoint,
		URL:       p.URL,
		Domain:    p.Domain,
		Status:    StatusQueued,
		AdminID:   p.AdminID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.next++
	m.tasks[row.ID] = row
	return row, nil
}

// RegisterBatch implements Store.
func (m *MemoryStore) RegisterBatch(_ context.Context, targets []BatchTarget, endpoint string, adminID *int64, quota int, now time.Time) ([]Task, []BatchSite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	from, to := todayRange(now)
	var accepted []Task
	sites := make([]BatchSite, len(targets))
	for i, t := range targets {
		used := m.countDomain(t.Domain, from, to)
		site := BatchSite{QuotaLeft: maxInt(0, quota-int(used))}
		for _, url := range t.URLs {
			if used+int64(site.Accepted) >= int64(quota) {
				site.Skipped++
				continue
			}
			row := Task{
				ID:        m.next,
				Endpoint:  endpoint,
				URL:       url,
				Domain:    t.Domain,
				Status:    StatusQueued,
				AdminID:   adminID,
				CreatedAt: now,
				UpdatedAt: now,
			}
			m.next++
			m.tasks[row.ID] = row
			accepted = append(accepted, row)
			site.Accepted++
			site.QuotaLeft = maxInt(0, quota-int(used)-site.Accepted)
		}
		sites[i] = site
	}
	return accepted, sites, nil
}

// FindTask implements Store.
func (m *MemoryStore) FindTask(_ context.Context, id int64) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.tasks[id]
	if !ok {
		return nil, nil
	}
	cp := row
	return &cp, nil
}

// ListTasks implements Store.
func (m *MemoryStore) ListTasks(_ context.Context, page, perPage int, status *Status, endpoint string) ([]Task, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var all []Task
	for _, row := range m.tasks {
		if status != nil && row.Status != *status {
			continue
		}
		if endpoint != "" && row.Endpoint != endpoint {
			continue
		}
		all = append(all, row)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID > all[j].ID })

	total := int64(len(all))
	page, perPage = normalizePage(page, perPage)
	start := (page - 1) * perPage
	if start >= len(all) {
		return []Task{}, total, nil
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	items := make([]Task, end-start)
	copy(items, all[start:end])
	return items, total, nil
}

// CountToday implements Store.
func (m *MemoryStore) CountToday(_ context.Context, domain string, from, to time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.countDomain(domain, from, to), nil
}

// CountTodayAll implements Store.
func (m *MemoryStore) CountTodayAll(_ context.Context, from, to time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.countDomain("", from, to), nil
}

// countDomain counts rows whose CreatedAt falls in [from, to); an empty domain
// means "all domains". Callers must hold m.mu.
func (m *MemoryStore) countDomain(domain string, from, to time.Time) int64 {
	var n int64
	for _, row := range m.tasks {
		if !row.CreatedAt.Before(from) && row.CreatedAt.Before(to) {
			if domain == "" || row.Domain == domain {
				n++
			}
		}
	}
	return n
}

// TaskCount returns the number of persisted rows (test helper).
func (m *MemoryStore) TaskCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tasks)
}

// Tasks returns a defensive copy of every persisted row in ascending id order
// (test helper).
func (m *MemoryStore) Tasks() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0, len(m.tasks))
	for _, row := range m.tasks {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// todayRange returns the server-local calendar-day window [today 00:00:00,
// tomorrow 00:00:00) in now's location (v11 SeoPushService::todayRange).
func todayRange(now time.Time) (from, to time.Time) {
	y, m, d := now.Date()
	from = time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	return from, from.AddDate(0, 0, 1)
}

// quotaDate returns the "2006-01-02" calendar-day string for the quota lock row.
func quotaDate(now time.Time) string {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
}

func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
