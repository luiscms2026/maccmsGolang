package cachewarm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ConfigProvider reads the current static.enabled flag (v11 reads it fresh on
// every registerTask call: config.static.enabled).
type ConfigProvider interface {
	StaticEnabled(ctx context.Context) (bool, error)
}

// StaticEnabledProvider returns a fixed enabled value (test/dev convenience).
func StaticEnabledProvider(enabled bool) ConfigProvider { return staticEnabled(enabled) }

type staticEnabled bool

func (s staticEnabled) StaticEnabled(context.Context) (bool, error) { return bool(s), nil }

// Service implements the D05 page-cache warm slice: Register, Detail and List.
// It owns no rendering and no cache I/O — every warm job leaves through the
// injected Queue boundary.
type Service struct {
	store  Store
	queue  Queue
	static ConfigProvider
	now    func() time.Time
}

// New returns a Service backed by the given dependencies.
func New(store Store, queue Queue, static ConfigProvider) *Service {
	return &Service{
		store:  store,
		queue:  queue,
		static: static,
		now:    time.Now,
	}
}

// RegisterInput is the POST /admin/page-cache/warm body. The card specifies a
// simplified explicit-URL contract register(urls, force_refresh): URLs are the
// page URLs to warm, ForceRefresh is the task-source-only flag.
type RegisterInput struct {
	// URLs is the non-empty, deduplicated list of page URLs to warm.
	URLs []string
	// ForceRefresh is accepted and stored for the D16 worker (bypass an
	// existing cache entry and re-render). It is a task-source-only input:
	// a real visitor's read path (service/ssr/cachegate) has no such flag and
	// always behaves as force_refresh=false (cache.md §6).
	ForceRefresh bool
	// AdminID is the auditing "who requested this" (requested_by), nil for a
	// scheduler-triggered register.
	AdminID *int64
}

// ListInput is the GET /admin/page-cache/warms query (v11 Pagination).
type ListInput struct {
	Page    int
	PerPage int
}

// TaskView is the public task shape returned by Register/Detail/List. Status is
// the label string (queued/running/done/failed), timestamps are
// "2006-01-02 15:04:05", and nullable columns are pointers.
type TaskView struct {
	ID           int64    `json:"id"`
	Status       string   `json:"status"`
	RequestedBy  *int64   `json:"requested_by"`
	URLs         []string `json:"urls"`
	ForceRefresh bool     `json:"force_refresh"`
	TotalPlanned *int     `json:"total_planned"`
	SuccessCount int      `json:"success_count"`
	FailedCount  int      `json:"failed_count"`
	ErrorMessage *string  `json:"error_message"`
	CreatedAt    string   `json:"created_at"`
	StartedAt    *string  `json:"started_at"`
	FinishedAt   *string  `json:"finished_at"`
}

// ListResult is the GET /admin/page-cache/warms response body.
type ListResult struct {
	Items []TaskView `json:"items"`
	Total int64      `json:"total"`
}

// Register registers one warm task (v11 StaticWarmTaskService::registerTask):
// validate + deduplicate URLs, check static.enabled (403 static_disabled when
// off), atomically insert one queued row + take the single-run lock (422
// static_warm_already_running when already running), then enqueue a static.warm
// job through the Queue boundary. A missing/failed queue boundary is
// fail-closed: the task is marked failed, the lock released and an error
// returned.
func (s *Service) Register(ctx context.Context, in RegisterInput) (TaskView, error) {
	urls, err := normalizeURLs(in.URLs)
	if err != nil {
		return TaskView{}, ErrValidationFailed
	}

	enabled, err := s.static.StaticEnabled(ctx)
	if err != nil {
		return TaskView{}, err
	}
	if !enabled {
		return TaskView{}, ErrStaticDisabled
	}

	row, err := s.store.RegisterTask(ctx, NewTask{
		URLs:         urls,
		ForceRefresh: in.ForceRefresh,
		AdminID:      in.AdminID,
		TotalPlanned: len(urls),
	}, s.now())
	if err != nil {
		return TaskView{}, err
	}

	if err := s.enqueue(ctx, row.ID); err != nil {
		// Fail-closed: never return a success with a stuck running lock. Mark
		// the task failed and release the lock, then surface the error.
		_ = s.store.MarkRegisterFailed(ctx, row.ID, fmt.Sprintf("static.warm 队列投递失败：%v", err), s.now())
		return TaskView{}, err
	}
	return format(row), nil
}

// Detail returns one task by id (progress + full shape), or ErrNotFound (404)
// when it does not exist.
func (s *Service) Detail(ctx context.Context, id int64) (TaskView, error) {
	row, err := s.store.FindTask(ctx, id)
	if err != nil {
		return TaskView{}, err
	}
	if row == nil {
		return TaskView{}, ErrNotFound
	}
	return format(*row), nil
}

// List returns one page of tasks ordered id desc plus the total (v11
// StaticWarmTaskService::list).
func (s *Service) List(ctx context.Context, in ListInput) (ListResult, error) {
	page := in.Page
	if page == 0 {
		page = 1
	}
	perPage := in.PerPage
	if perPage == 0 {
		perPage = 20
	}
	if page < 1 || page > pageMax {
		return ListResult{}, ErrValidationFailed
	}
	if perPage < 1 || perPage > perPageMax {
		return ListResult{}, ErrValidationFailed
	}

	rows, total, err := s.store.ListTasks(ctx, page, perPage)
	if err != nil {
		return ListResult{}, err
	}

	items := make([]TaskView, len(rows))
	for i, r := range rows {
		items[i] = format(r)
	}
	return ListResult{Items: items, Total: total}, nil
}

// enqueue marshals and enqueues one {task_id} static.warm job. A nil queue is
// a missing boundary (fail-closed); a Push error is wrapped in ErrEnqueueFailed
// so errors.Is/Code report the fail-closed code.
func (s *Service) enqueue(ctx context.Context, taskID int64) error {
	if s.queue == nil {
		return fmt.Errorf("%w: static.warm queue boundary not wired", ErrEnqueueFailed)
	}
	payload, err := json.Marshal(WarmPayload{TaskID: taskID})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrEnqueueFailed, err)
	}
	if err := s.queue.Push(ctx, QueueName, payload); err != nil {
		return fmt.Errorf("%w: %v", ErrEnqueueFailed, err)
	}
	return nil
}

// normalizeURLs validates and deduplicates the register URL list, preserving
// first-occurrence order (v11 array_unique semantics). It rejects an empty
// list, an over-long list/item, an empty item after trimming, and any control
// or whitespace rune (which can never appear in a page URL and is the cheap
// anti-garbage guard). Duplicate entries are dropped so the worker never warms
// the same URL twice (去重不双跑).
func normalizeURLs(in []string) ([]string, error) {
	if len(in) == 0 || len(in) > MaxURLs {
		return nil, ErrValidationFailed
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		u := strings.TrimSpace(raw)
		if u == "" || utf8.RuneCountInString(u) > MaxURLLength {
			return nil, ErrValidationFailed
		}
		if hasDisallowedRune(u) {
			return nil, ErrValidationFailed
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out, nil
}

// hasDisallowedRune reports whether s contains any control character or
// whitespace (Unicode categories Cc/Cf-adjacent controls and Z* spaces). A
// page URL/path cannot contain these; the check keeps garbage out of the
// stored task and the worker's target list.
func hasDisallowedRune(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// format converts a stored row to the public TaskView. Started/Finished are
// emitted only when non-nil; error_message is returned verbatim.
func format(row Task) TaskView {
	v := TaskView{
		ID:           row.ID,
		Status:       row.Status.Label(),
		RequestedBy:  row.RequestedBy,
		URLs:         append([]string(nil), row.URLs...),
		ForceRefresh: row.ForceRefresh,
		TotalPlanned: row.TotalPlanned,
		SuccessCount: row.SuccessCount,
		FailedCount:  row.FailedCount,
		ErrorMessage: row.ErrorMessage,
		CreatedAt:    row.CreatedAt.Format(TimeLayout),
	}
	if row.StartedAt != nil {
		s := row.StartedAt.Format(TimeLayout)
		v.StartedAt = &s
	}
	if row.FinishedAt != nil {
		s := row.FinishedAt.Format(TimeLayout)
		v.FinishedAt = &s
	}
	return v
}
