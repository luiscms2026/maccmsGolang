package aivideo

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Repository is the persistence boundary for the aivideo task-console slice. A
// GORM adapter implements it in production over the `plugin`,
// `plugin_aivideo_task`, `vod` and `vod_play_url` tables; MemoryRepo backs
// tests and local development. The conditional operations (ClaimRunning,
// ResetReady, ClaimStaleReady, RemoveTask, RemoveMany) are the idempotency
// primitives: they mirror v11's `UPDATE ... WHERE status=...` optimistically
// keyed on (status, updated_at), so a concurrent claimant loses and no task is
// ever processed twice.
type Repository interface {
	// IsEnabled reports whether the aivideo plugin is enabled (plugin.status == 2).
	IsEnabled(ctx context.Context) (bool, error)

	// FindTask returns the task with the given id, or nil when it does not exist.
	FindTask(ctx context.Context, id int64) (*Task, error)

	// InsertTask inserts a new task and returns its assigned id.
	InsertTask(ctx context.Context, t *Task) (int64, error)

	// SaveTask persists the full row (an upsert keyed on id). It is the plain
	// update used for the non-conditional transitions (mark submitted/done/
	// failed, release lease, set error).
	SaveTask(ctx context.Context, t *Task) error

	// ClaimRunning atomically moves a task RUNNING→WORKING only when its status
	// is still RUNNING and its updated_at equals seen. It reports whether the
	// claim won. The new updated_at is strictly later than seen.
	ClaimRunning(ctx context.Context, id int64, seen time.Time) (bool, error)

	// ResetReady atomically resets a task to READY (clearing result_url,
	// remote_id, progress and error) only when its status is not RUNNING or
	// WORKING. It reports whether the reset won. The new updated_at is strictly
	// later than seen.
	ResetReady(ctx context.Context, id int64, seen time.Time) (bool, error)

	// ClaimStaleReady atomically bumps the updated_at of a READY task (the
	// resubmit claim) only when its status is still READY and updated_at equals
	// seen. It reports whether the claim won.
	ClaimStaleReady(ctx context.Context, id int64, seen time.Time) (bool, error)

	// ReclaimExpiredLeases moves WORKING tasks whose updated_at is before cutoff
	// back to RUNNING (an abandoned claim).
	ReclaimExpiredLeases(ctx context.Context, cutoff time.Time) error

	// ListRunning lists RUNNING tasks ordered updated_at asc, id asc, capped at
	// limit.
	ListRunning(ctx context.Context, limit int) ([]Task, error)

	// OldestStaleReady returns the oldest READY task whose updated_at is before
	// cutoff, or nil when none exists.
	OldestStaleReady(ctx context.Context, cutoff time.Time) (*Task, error)

	// RemoveTask deletes a task only when its status is not WORKING; it reports
	// whether a row was deleted.
	RemoveTask(ctx context.Context, id int64) (bool, error)

	// RemoveMany deletes tasks (status != WORKING) among ids and returns the
	// number of rows actually deleted.
	RemoveMany(ctx context.Context, ids []int64) (int, error)

	// ListTasks lists tasks for the console: page is clamped to the last page,
	// taskID (id filter) wins over vodID (mid+obj_id filter), ordered id desc.
	// It returns the items, the total count, the clamped page and the page count.
	ListTasks(ctx context.Context, page, pageSize, taskID, vodID int) (items []Task, total, pageOut, pageCount int, err error)

	// ListCleanupCandidates returns the ids of DONE/FAILED tasks whose updated_at
	// is before cutoff, ordered id asc, capped at limit.
	ListCleanupCandidates(ctx context.Context, cutoff time.Time, limit int) ([]int64, error)

	// SearchVods selects vods for the picker: a pure-numeric keyword matches by
	// id, otherwise a fuzzy name match (%, _ and \ escaped), capped at limit,
	// ordered id desc.
	SearchVods(ctx context.Context, keyword string, limit int) ([]VodHit, error)

	// LoadVod returns the vod fields the script preview reads, or found=false
	// when the id does not exist.
	LoadVod(ctx context.Context, id int64) (*Vod, bool, error)

	// Orphan-reclaim primitives (v11 deleteOrphans / purgeOrphanResults).

	// ListWithResult lists tasks with a non-empty result_url ordered id asc,
	// capped at limit.
	ListWithResult(ctx context.Context, limit int) ([]Task, error)

	// ClearResultURLs empties result_url for the given ids.
	ClearResultURLs(ctx context.Context, ids []int64) error

	// ResultURLInUse reports whether any task still references the result key.
	ResultURLInUse(ctx context.Context, key string) (bool, error)

	// VodPlayURLRefs reports whether any vod_play_url row for the given vods
	// references the result key (a substring match, like v11 whereLike url).
	VodPlayURLRefs(ctx context.Context, vodIDs []int32, key string) (bool, error)
}

// MemoryRepo is an in-memory Repository for tests and local development. It
// simulates the plugin status, plugin_aivideo_task, vod and vod_play_url
// tables, and records every object-store interaction through the injected
// store double. It is not shared across processes and must not be used to
// persist real data.
type MemoryRepo struct {
	mu      sync.Mutex
	now     func() time.Time
	enabled bool
	tasks   map[int64]*Task
	next    int64
	vods    map[int64]*Vod
	// playRefs maps vod_id -> list of url strings (vod_play_url.url).
	playRefs map[int32][]string
}

// NewMemoryRepo returns an empty MemoryRepo with the aivideo plugin disabled.
func NewMemoryRepo(now func() time.Time) *MemoryRepo {
	if now == nil {
		now = time.Now
	}
	return &MemoryRepo{
		now:      now,
		tasks:    make(map[int64]*Task),
		vods:     make(map[int64]*Vod),
		playRefs: make(map[int32][]string),
		next:     1,
	}
}

// SetEnabled sets the aivideo plugin enabled state (plugin.status == 2).
func (m *MemoryRepo) SetEnabled(enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled = enabled
}

// SeedTask inserts a task with an explicit id (for tests that need stable ids).
func (m *MemoryRepo) SeedTask(t Task) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := t
	if cp.ID <= 0 {
		cp.ID = m.next
		m.next++
	}
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.tasks[cp.ID] = &cp
}

// SeedVod seeds a vod row.
func (m *MemoryRepo) SeedVod(v Vod) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := v
	m.vods[v.ID] = &cp
}

// SeedPlayURL seeds a vod_play_url.url for a vod.
func (m *MemoryRepo) SeedPlayURL(vodID int32, url string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.playRefs[vodID] = append(m.playRefs[vodID], url)
}

// IsEnabled implements Repository.
func (m *MemoryRepo) IsEnabled(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled, nil
}

// FindTask implements Repository.
func (m *MemoryRepo) FindTask(_ context.Context, id int64) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tasks[id]; ok {
		return cloneTask(t), nil
	}
	return nil, nil
}

// InsertTask implements Repository.
func (m *MemoryRepo) InsertTask(_ context.Context, t *Task) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneTask(t)
	cp.ID = m.next
	m.next++
	m.tasks[cp.ID] = cp
	return cp.ID, nil
}

// SaveTask implements Repository (upsert keyed on id).
func (m *MemoryRepo) SaveTask(_ context.Context, t *Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneTask(t)
	m.tasks[cp.ID] = cp
	return nil
}

// ClaimRunning implements Repository.
func (m *MemoryRepo) ClaimRunning(_ context.Context, id int64, seen time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok || t.Status != StatusRunning || !t.UpdatedAt.Equal(seen) {
		return false, nil
	}
	t.Status = StatusWorking
	t.UpdatedAt = m.bumped(seen)
	return true, nil
}

// ResetReady implements Repository.
func (m *MemoryRepo) ResetReady(_ context.Context, id int64, seen time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok || t.Status == StatusRunning || t.Status == StatusWorking {
		return false, nil
	}
	t.Status = StatusReady
	t.ResultURL = ""
	t.RemoteID = ""
	t.Progress = 0
	t.Error = ""
	t.UpdatedAt = m.bumped(seen)
	return true, nil
}

// ClaimStaleReady implements Repository.
func (m *MemoryRepo) ClaimStaleReady(_ context.Context, id int64, seen time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok || t.Status != StatusReady || !t.UpdatedAt.Equal(seen) {
		return false, nil
	}
	t.UpdatedAt = m.bumped(seen)
	return true, nil
}

// ReclaimExpiredLeases implements Repository.
func (m *MemoryRepo) ReclaimExpiredLeases(_ context.Context, cutoff time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.Status == StatusWorking && t.UpdatedAt.Before(cutoff) {
			t.Status = StatusRunning
			t.UpdatedAt = m.now()
		}
	}
	return nil
}

// ListRunning implements Repository.
func (m *MemoryRepo) ListRunning(_ context.Context, limit int) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Task
	for _, t := range m.tasks {
		if t.Status == StatusRunning {
			out = append(out, *cloneTask(t))
		}
	}
	sortTasks(out, func(a, b Task) bool {
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.Before(b.UpdatedAt)
		}
		return a.ID < b.ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// OldestStaleReady implements Repository.
func (m *MemoryRepo) OldestStaleReady(_ context.Context, cutoff time.Time) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *Task
	for _, t := range m.tasks {
		if t.Status != StatusReady || !t.UpdatedAt.Before(cutoff) {
			continue
		}
		if best == nil || t.UpdatedAt.Before(best.UpdatedAt) || (t.UpdatedAt.Equal(best.UpdatedAt) && t.ID < best.ID) {
			best = t
		}
	}
	if best == nil {
		return nil, nil
	}
	return cloneTask(best), nil
}

// RemoveTask implements Repository.
func (m *MemoryRepo) RemoveTask(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok || t.Status == StatusWorking {
		return false, nil
	}
	delete(m.tasks, id)
	return true, nil
}

// RemoveMany implements Repository.
func (m *MemoryRepo) RemoveMany(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := 0
	for _, id := range ids {
		if t, ok := m.tasks[id]; ok && t.Status != StatusWorking {
			delete(m.tasks, id)
			deleted++
		}
	}
	return deleted, nil
}

// ListTasks implements Repository.
func (m *MemoryRepo) ListTasks(_ context.Context, page, pageSize, taskID, vodID int) ([]Task, int, int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var filtered []Task
	for _, t := range m.tasks {
		if taskID > 0 {
			if t.ID != int64(taskID) {
				continue
			}
		} else if vodID > 0 {
			if t.Mid != 1 || t.ObjID != int32(vodID) {
				continue
			}
		}
		filtered = append(filtered, *cloneTask(t))
	}
	sortTasks(filtered, func(a, b Task) bool { return a.ID > b.ID })

	total := len(filtered)
	pageCount := total / pageSize
	if total%pageSize != 0 {
		pageCount++
	}
	if pageCount < 1 {
		pageCount = 1
	}
	if page < 1 {
		page = 1
	}
	if page > pageCount {
		page = pageCount
	}
	start := (page - 1) * pageSize
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + pageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	return filtered[start:end], total, page, pageCount, nil
}

// ListCleanupCandidates implements Repository.
func (m *MemoryRepo) ListCleanupCandidates(_ context.Context, cutoff time.Time, limit int) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int64, 0, len(m.tasks))
	for id := range m.tasks {
		ids = append(ids, id)
	}
	sortIDsAsc(ids)
	out := make([]int64, 0, limit)
	for _, id := range ids {
		t := m.tasks[id]
		if (t.Status == StatusDone || t.Status == StatusFailed) && t.UpdatedAt.Before(cutoff) {
			out = append(out, id)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// SearchVods implements Repository.
func (m *MemoryRepo) SearchVods(_ context.Context, keyword string, limit int) ([]VodHit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kw := strings.TrimSpace(keyword)
	var out []VodHit
	ids := make([]int64, 0, len(m.vods))
	for id := range m.vods {
		ids = append(ids, id)
	}
	sortIDsDesc(ids)
	for _, id := range ids {
		v := m.vods[id]
		if kw == "" {
			continue
		}
		if isDigits(kw) {
			if id != parseInt(kw) {
				continue
			}
		} else {
			if !strings.Contains(v.Name, kw) {
				continue
			}
		}
		out = append(out, VodHit{ID: v.ID, Name: v.Name, Year: yearOf(v.Year), Class: v.Class})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// LoadVod implements Repository.
func (m *MemoryRepo) LoadVod(_ context.Context, id int64) (*Vod, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vods[id]
	if !ok {
		return nil, false, nil
	}
	cp := *v
	return &cp, true, nil
}

// ListWithResult implements Repository.
func (m *MemoryRepo) ListWithResult(_ context.Context, limit int) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Task
	ids := make([]int64, 0, len(m.tasks))
	for id := range m.tasks {
		ids = append(ids, id)
	}
	sortIDsAsc(ids)
	for _, id := range ids {
		t := m.tasks[id]
		if t.ResultURL != "" {
			out = append(out, *cloneTask(t))
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// ClearResultURLs implements Repository.
func (m *MemoryRepo) ClearResultURLs(_ context.Context, ids []int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if t, ok := m.tasks[id]; ok {
			t.ResultURL = ""
			t.UpdatedAt = m.now()
		}
	}
	return nil
}

// ResultURLInUse implements Repository.
func (m *MemoryRepo) ResultURLInUse(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.ResultURL == key {
			return true, nil
		}
	}
	return false, nil
}

// VodPlayURLRefs implements Repository.
func (m *MemoryRepo) VodPlayURLRefs(_ context.Context, vodIDs []int32, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range vodIDs {
		for _, u := range m.playRefs[id] {
			if strings.Contains(u, key) {
				return true, nil
			}
		}
	}
	return false, nil
}

// bumped returns a timestamp strictly later than seen (v11 bumped(): when the
// clock is still in the same second, step forward by one second).
func (m *MemoryRepo) bumped(seen time.Time) time.Time {
	now := m.now()
	if !now.After(seen) {
		return seen.Add(time.Second)
	}
	return now
}

func cloneTask(t *Task) *Task {
	cp := *t
	if t.SubmittedAt != nil {
		v := *t.SubmittedAt
		cp.SubmittedAt = &v
	}
	return &cp
}

func sortTasks(ts []Task, less func(a, b Task) bool) {
	for i := 1; i < len(ts); i++ {
		for j := i; j > 0 && less(ts[j], ts[j-1]); j-- {
			ts[j], ts[j-1] = ts[j-1], ts[j]
		}
	}
}

func sortIDsDesc(ids []int64) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] > ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}

func sortIDsAsc(ids []int64) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func parseInt(s string) int64 {
	var n int64
	for _, r := range s {
		n = n*10 + int64(r-'0')
	}
	return n
}

func yearOf(y string) int32 {
	var n int32
	for _, r := range y {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int32(r-'0')
	}
	return n
}
