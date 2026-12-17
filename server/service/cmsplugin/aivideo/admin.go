package aivideo

import (
	"context"
	"crypto/subtle"
	"strconv"
)

// AdminService is the task-console entry (v11 AivideoAdminService): every
// admin action is quota-checked through the RateLimiter first, then delegated
// to the TaskService. The actions that advance or submit tasks additionally
// require the plugin to be enabled (422 plugin_not_enabled). The cron entry
// requires the plugin to be enabled (404 not_found, the v11 AivideoAdminService
// cron path — distinct from the admin actions' 422) and a valid cron token
// (403 forbidden).
type AdminService struct {
	tasks   *TaskService
	limiter RateLimiter
}

// NewAdminService returns an AdminService over the given TaskService and
// RateLimiter. A nil limiter is permissive (no quota).
func NewAdminService(tasks *TaskService, limiter RateLimiter) *AdminService {
	if tasks == nil {
		tasks = New(nil, nil, nil, nil)
	}
	if limiter == nil {
		limiter = NewMemoryLimiter()
	}
	return &AdminService{tasks: tasks, limiter: limiter}
}

// Vods selects vods for the picker (rate-limited, action search).
func (a *AdminService) Vods(ctx context.Context, adminID int64, keyword string) ([]VodHit, error) {
	if err := a.limiter.Consume(ctx, "search", subjectFor(adminID)); err != nil {
		return nil, err
	}
	return a.tasks.SearchVods(ctx, keyword)
}

// Preview builds a script preview (rate-limited, action preview).
func (a *AdminService) Preview(ctx context.Context, adminID, vodID int64) (PreviewResult, error) {
	if err := a.limiter.Consume(ctx, "preview", subjectFor(adminID)); err != nil {
		return PreviewResult{}, err
	}
	return a.tasks.Preview(ctx, vodID)
}

// Submit creates and submits a task (rate-limited, requires enabled).
func (a *AdminService) Submit(ctx context.Context, adminID, vodID int64, subject, script string, terms []string) (int64, error) {
	if err := a.limiter.Consume(ctx, "submit", subjectFor(adminID)); err != nil {
		return 0, err
	}
	if err := a.assertEnabled(ctx); err != nil {
		return 0, err
	}
	return a.tasks.Create(ctx, vodID, adminID, subject, script, terms)
}

// Retry resets and re-submits a task (rate-limited, shares the submit bucket,
// requires enabled).
func (a *AdminService) Retry(ctx context.Context, adminID, taskID int64) (int64, error) {
	if err := a.limiter.Consume(ctx, "submit", subjectFor(adminID)); err != nil {
		return 0, err
	}
	if err := a.assertEnabled(ctx); err != nil {
		return 0, err
	}
	return a.tasks.Retry(ctx, taskID)
}

// Remove deletes a task (rate-limited, action remove).
func (a *AdminService) Remove(ctx context.Context, adminID, taskID int64) error {
	if err := a.limiter.Consume(ctx, "remove", subjectFor(adminID)); err != nil {
		return err
	}
	return a.tasks.Remove(ctx, taskID)
}

// Cleanup removes old DONE/FAILED tasks (rate-limited, action cleanup).
func (a *AdminService) Cleanup(ctx context.Context, adminID int64, days int) (int, error) {
	if err := a.limiter.Consume(ctx, "cleanup", subjectFor(adminID)); err != nil {
		return 0, err
	}
	return a.tasks.Cleanup(ctx, days)
}

// List returns the task list (rate-limited, action status).
func (a *AdminService) List(ctx context.Context, adminID int64, page, taskID, vodID int) (TaskList, error) {
	if err := a.limiter.Consume(ctx, "status", subjectFor(adminID)); err != nil {
		return TaskList{}, err
	}
	return a.tasks.List(ctx, page, taskID, vodID)
}

// Advance advances tasks once (rate-limited, requires enabled).
func (a *AdminService) Advance(ctx context.Context, adminID int64) (AdvanceCounts, error) {
	if err := a.limiter.Consume(ctx, "poll", subjectFor(adminID)); err != nil {
		return AdvanceCounts{}, err
	}
	if err := a.assertEnabled(ctx); err != nil {
		return AdvanceCounts{}, err
	}
	return a.tasks.Advance(ctx, 0)
}

// Ping probes the MoneyPrinterTurbo service (rate-limited, action ping).
func (a *AdminService) Ping(ctx context.Context, adminID int64) error {
	if err := a.limiter.Consume(ctx, "ping", subjectFor(adminID)); err != nil {
		return err
	}
	return a.tasks.Ping(ctx)
}

// Status returns the edit-page entry status (no quota, no enabled requirement).
func (a *AdminService) Status(ctx context.Context) (StatusResult, error) {
	return a.tasks.Status(ctx)
}

// CronURL returns the cron address (no quota; same power as advance, which is
// already behind aivideo.create).
func (a *AdminService) CronURL(ctx context.Context) (CronURLResult, error) {
	return a.tasks.CronURL(ctx)
}

// Cron is the external cron entry: plugin disabled → 404, quota exceeded → 429,
// token empty/short/mismatch → 403, otherwise advance once → success (200).
func (a *AdminService) Cron(ctx context.Context, ip, token string, limit int) (AdvanceCounts, error) {
	enabled, err := a.tasks.IsEnabled(ctx)
	if err != nil {
		return AdvanceCounts{}, err
	}
	if !enabled {
		return AdvanceCounts{}, ErrNotFound
	}

	if err := a.limiter.Consume(ctx, "cron", "ip:"+ip); err != nil {
		return AdvanceCounts{}, err
	}

	cfg, err := a.tasks.Config(ctx)
	if err != nil {
		return AdvanceCounts{}, err
	}
	if !validCronToken(cfg.CronToken, token) {
		return AdvanceCounts{}, ErrForbidden
	}

	if limit < 0 {
		limit = 0
	}
	if limit > 20 {
		limit = 20
	}
	return a.tasks.Advance(ctx, limit)
}

// assertEnabled rejects with plugin_not_enabled (422) when the plugin is not
// enabled — the admin-action path (v11 AivideoAdminService::assertEnabled),
// distinct from the cron path's 404.
func (a *AdminService) assertEnabled(ctx context.Context) error {
	enabled, err := a.tasks.IsEnabled(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrNotEnabled
	}
	return nil
}

// validCronToken mirrors v11 cron(): the configured token must be non-empty and
// at least 16 bytes, and the provided token must match it with a fixed-length
// constant-time comparison (crypto/subtle.ConstantTimeCompare, the Go
// equivalent of PHP hash_equals). ConstantTimeCompare returns 0 for different
// lengths, so a shorter provided token never leaks length and is always
// rejected.
func validCronToken(expected, provided string) bool {
	if expected == "" || len(expected) < 16 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

func subjectFor(adminID int64) string {
	return "a:" + strconv.FormatInt(adminID, 10)
}
