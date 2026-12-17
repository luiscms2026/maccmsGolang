package customschedule

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Validation bounds (v11 CustomScheduleTaskService constants).
const (
	MinIntervalSec = 1
	MaxIntervalSec = 2592000 // 30 days
	NameMaxLen     = 64
	DescMaxLen     = 255
)

// Enqueuer pushes one custom_schedule.run job after a successful claim. The
// run never executes the action synchronously: the queue consumer reads the
// already-claimed task row. The production adapter is ValkeyEnqueuer (a real
// RPUSH onto the `custom_schedule.run` list, see enqueue.go); a nil enqueuer
// makes Run fail closed (ErrEnqueueUnavailable) instead of silently succeeding.
type Enqueuer func(ctx context.Context, taskID int64) error

// Service implements the D16 custom-schedule-task slice. It validates inputs
// against the explicit action registry, normalizes the schedule fields, and
// delegates persistence to the Store; Run additionally performs the
// optimistic-concurrency claim and enqueues the job.
type Service struct {
	registry *ActionRegistry
	store    Store
	enqueue  Enqueuer
	now      func() time.Time
}

// NewService returns a Service backed by the given registry, store and
// enqueuer. enqueue is a required dependency: a nil enqueuer makes every
// successful claim fail closed (ErrEnqueueUnavailable), so a run can never
// report success while no worker will ever execute the queued job
// (缺依赖绝不返回假成功). The clock canonicalizes to UTC so the wall-clock
// arithmetic in the NextRunAt calculator and the stored datetime strings agree.
func NewService(registry *ActionRegistry, store Store, enqueue Enqueuer) *Service {
	return &Service{
		registry: registry,
		store:    store,
		enqueue:  enqueue,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// List implements GET /admin/custom-schedule-tasks. It delegates directly to
// the store; query-key validation (status ∈ {0,1}, action_type known) belongs
// to the HTTP adapter, matching v11's controller/service split.
func (s *Service) List(ctx context.Context, page, perPage int, status *int, actionType *string) (TaskPage, error) {
	return s.store.List(ctx, page, perPage, status, actionType)
}

// Get implements GET /admin/custom-schedule-tasks/{id}.
func (s *Service) Get(ctx context.Context, id int64) (Task, error) {
	return s.store.Get(ctx, id)
}

// CreateInput is the full set of user-editable fields for creating a task. Nil
// pointers mean "absent/null": Param nil → {}; Status nil → 1; IntervalSec /
// Weeks / Hours nil → null.
type CreateInput struct {
	Name         string
	Description  string
	ActionType   string
	Param        map[string]any
	ScheduleType string
	IntervalSec  *int64
	Weeks        *string
	Hours        *string
	Status       *int
}

// Create implements POST /admin/custom-schedule-tasks. It validates the full
// input, normalizes the schedule fields, and inserts a task whose initial
// next_run_at is "immediately due" (now) — v11 对齐新建任务首轮立即到期（
// last_run_at=null，不论 schedule_type，第一次分发即执行一次）。
func (s *Service) Create(ctx context.Context, in CreateInput, adminID int64) (Task, error) {
	now := s.now()

	attrs, err := s.validateCreate(in)
	if err != nil {
		return Task{}, err
	}

	task := Task{
		Name:         attrs.Name,
		Description:  attrs.Description,
		ActionType:   attrs.ActionType,
		Param:        attrs.Param,
		ScheduleType: attrs.ScheduleType,
		IntervalSec:  attrs.IntervalSec,
		Weeks:        attrs.Weeks,
		Hours:        attrs.Hours,
		Status:       attrs.Status,
		NextRunAt:    now, // 新建立即到期
		ClaimSeq:     0,
		CreatedBy:    adminID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	return s.store.Create(ctx, task)
}

// Field is an optionally-present value in an UpdateInput. Null is meaningful
// only for the nullable schedule columns (interval_sec / weeks / hours).
type Field[T any] struct {
	Set  bool
	Null bool
	Val  T
}

// Value marks a field as present with the given value.
func Value[T any](v T) Field[T] { return Field[T]{Set: true, Val: v} }

// Null marks a nullable field as explicitly set to null.
func Null[T any]() Field[T] { return Field[T]{Set: true, Null: true} }

// UpdateInput is the partial-update payload. Zero-value Field (Set=false) means
// "not provided"; the service merges it with the stored row to form the
// effective state and validates the merged result (v11 合成有效状态校验).
type UpdateInput struct {
	Name         Field[string]
	Description  Field[string]
	ActionType   Field[string]
	Param        Field[map[string]any]
	ScheduleType Field[string]
	IntervalSec  Field[int64]
	Weeks        Field[string]
	Hours        Field[string]
	Status       Field[int]
}

// Update implements PUT /admin/custom-schedule-tasks/{id}. It reads the stored
// row, merges the partial input into the effective state, validates the merged
// state with the same rules as Create, then persists the full normalized state.
// next_run_at is recomputed only when one of schedule_type/interval_sec/weeks/
// hours is present in the input (v11 scheduleTouched).
func (s *Service) Update(ctx context.Context, id int64, in UpdateInput) (Task, error) {
	now := s.now()
	existing, err := s.store.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}

	attrs, scheduleTouched, err := s.mergeAndValidate(existing, in)
	if err != nil {
		return Task{}, err
	}

	// next_run_at: recompute only when a schedule field was touched; otherwise
	// preserve the stored value unchanged (v11 「否则保留原值不动」).
	attrs.NextRunAt = existing.NextRunAt
	if scheduleTouched {
		attrs.NextRunAt, err = s.recomputeNextRunAt(attrs.ScheduleType, attrs.IntervalSec, attrs.Weeks, attrs.Hours, now)
		if err != nil {
			return Task{}, err
		}
	}

	return s.store.Update(ctx, id, attrs, now)
}

// Delete implements DELETE /admin/custom-schedule-tasks/{id}.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// BatchStatus implements PUT /admin/custom-schedule-tasks/batch-status. Only
// the selected ids' status changes; ids that do not exist are ignored; the
// returned count is the number of ids that actually exist (v11 返回实际存在的
// 条数，非受影响行数). next_run_at is untouched.
func (s *Service) BatchStatus(ctx context.Context, ids []int64, status int) (int, error) {
	if status != StatusDisabled && status != StatusEnabled {
		return 0, ErrValidationFailed
	}
	unique := dedupIDs(ids)
	if len(unique) == 0 {
		return 0, nil
	}
	return s.store.BatchStatus(ctx, unique, status)
}

// RunResult is the response of a successful Run.
type RunResult struct {
	Queued    bool
	TaskID    int64
	NextRunAt time.Time
}

// Run implements POST /admin/custom-schedule-tasks/{id}/run (v11 runNow). A
// disabled task is rejected (validation_failed, before any claim); the claim is
// the same condition update the dispatcher uses (WHERE next_run_at = read value
// AND claim_seq = read value), so a concurrent claim surfaces
// custom_schedule_task_busy; on success the next custom_schedule.run job is
// enqueued (payload {task_id}) and the fresh next_run_at is returned — never a
// synchronous execution.
func (s *Service) Run(ctx context.Context, id int64) (RunResult, error) {
	now := s.now()
	task, err := s.store.Get(ctx, id)
	if err != nil {
		return RunResult{}, err
	}
	if task.Status != StatusEnabled {
		return RunResult{}, ErrValidationFailed
	}

	nextRunAt, err := NextRunAt(task.ScheduleType, derefInt64(task.IntervalSec), derefString(task.Weeks), derefString(task.Hours), now)
	if err != nil {
		return RunResult{}, err
	}

	claimed, err := s.store.ClaimRun(ctx, id, task.NextRunAt, task.ClaimSeq, now, nextRunAt)
	if err != nil {
		return RunResult{}, err
	}

	// Queue delivery is the second half of the contract and must never be
	// silently skipped: a missing enqueuer or a failed push returns an error
	// (500) rather than a false 201 success. Unlike the schedule trigger there
	// is no running row to compensate — the claim has already advanced
	// next_run_at/claim_seq, so a failed delivery simply means the dispatcher
	// will pick the task up again at the (already advanced) next due time; this
	// mirrors v11 where Queue::push runs after the auto-committed update.
	if s.enqueue == nil {
		return RunResult{}, ErrEnqueueUnavailable
	}
	if err := s.enqueue(ctx, claimed.ID); err != nil {
		return RunResult{}, fmt.Errorf("customschedule: enqueue run for task %d: %w", claimed.ID, err)
	}

	return RunResult{Queued: true, TaskID: claimed.ID, NextRunAt: claimed.NextRunAt}, nil
}

// ActionTypes implements GET /admin/custom-schedule-action-types: the read-only
// whitelist directory (action_type + description).
func (s *Service) ActionTypes() []ActionEntry {
	return s.registry.All()
}

// --- validation helpers ---

func (s *Service) validateCreate(in CreateInput) (TaskAttrs, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > NameMaxLen {
		return TaskAttrs{}, ErrValidationFailed
	}
	if utf8.RuneCountInString(in.Description) > DescMaxLen {
		return TaskAttrs{}, ErrValidationFailed
	}
	if !s.registry.IsKnown(in.ActionType) {
		return TaskAttrs{}, ErrValidationFailed
	}

	param := in.Param
	if param == nil {
		param = map[string]any{}
	}

	intervalSec, weeks, hours, err := normalizeScheduleFields(in.ScheduleType, in.IntervalSec, in.Weeks, in.Hours)
	if err != nil {
		return TaskAttrs{}, err
	}

	status := StatusEnabled
	if in.Status != nil {
		if *in.Status != StatusDisabled && *in.Status != StatusEnabled {
			return TaskAttrs{}, ErrValidationFailed
		}
		status = *in.Status
	}

	return TaskAttrs{
		Name:         name,
		Description:  in.Description,
		ActionType:   in.ActionType,
		Param:        param,
		ScheduleType: in.ScheduleType,
		IntervalSec:  intervalSec,
		Weeks:        weeks,
		Hours:        hours,
		Status:       status,
	}, nil
}

// mergeAndValidate merges a partial UpdateInput onto the stored row and
// validates the resulting effective state. It returns the full normalized
// TaskAttrs plus whether a schedule field was touched.
func (s *Service) mergeAndValidate(existing Task, in UpdateInput) (TaskAttrs, bool, error) {
	attrs := TaskAttrs{
		Name:         existing.Name,
		Description:  existing.Description,
		ActionType:   existing.ActionType,
		Param:        existing.Param,
		ScheduleType: existing.ScheduleType,
		IntervalSec:  existing.IntervalSec,
		Weeks:        existing.Weeks,
		Hours:        existing.Hours,
		Status:       existing.Status,
	}

	if in.Name.Set {
		name := strings.TrimSpace(in.Name.Val)
		if name == "" || utf8.RuneCountInString(name) > NameMaxLen {
			return TaskAttrs{}, false, ErrValidationFailed
		}
		attrs.Name = name
	}
	if in.Description.Set {
		if utf8.RuneCountInString(in.Description.Val) > DescMaxLen {
			return TaskAttrs{}, false, ErrValidationFailed
		}
		attrs.Description = in.Description.Val
	}
	if in.ActionType.Set {
		if !s.registry.IsKnown(in.ActionType.Val) {
			return TaskAttrs{}, false, ErrValidationFailed
		}
		attrs.ActionType = in.ActionType.Val
	}
	if in.Param.Set {
		if in.Param.Val == nil {
			// explicit JSON null is not an object → validation_failed
			return TaskAttrs{}, false, ErrValidationFailed
		}
		attrs.Param = in.Param.Val
	}
	if in.ScheduleType.Set {
		attrs.ScheduleType = in.ScheduleType.Val
	}
	if in.IntervalSec.Set {
		if in.IntervalSec.Null {
			attrs.IntervalSec = nil
		} else {
			v := in.IntervalSec.Val
			attrs.IntervalSec = &v
		}
	}
	if in.Weeks.Set {
		if in.Weeks.Null {
			attrs.Weeks = nil
		} else {
			v := in.Weeks.Val
			attrs.Weeks = &v
		}
	}
	if in.Hours.Set {
		if in.Hours.Null {
			attrs.Hours = nil
		} else {
			v := in.Hours.Val
			attrs.Hours = &v
		}
	}
	if in.Status.Set {
		if in.Status.Val != StatusDisabled && in.Status.Val != StatusEnabled {
			return TaskAttrs{}, false, ErrValidationFailed
		}
		attrs.Status = in.Status.Val
	}

	intervalSec, weeks, hours, err := normalizeScheduleFields(attrs.ScheduleType, attrs.IntervalSec, attrs.Weeks, attrs.Hours)
	if err != nil {
		return TaskAttrs{}, false, err
	}
	attrs.IntervalSec = intervalSec
	attrs.Weeks = weeks
	attrs.Hours = hours

	scheduleTouched := in.ScheduleType.Set || in.IntervalSec.Set || in.Weeks.Set || in.Hours.Set
	return attrs, scheduleTouched, nil
}

// recomputeNextRunAt mirrors v11 persist()'s scheduleTouched branch: interval
// tasks use firstDueFrom(weeks, now) (today if matched, else next matching
// weekday midnight); weekly_hourly tasks use the full next() scan.
func (s *Service) recomputeNextRunAt(scheduleType string, intervalSec *int64, weeks, hours *string, now time.Time) (time.Time, error) {
	switch scheduleType {
	case ScheduleTypeInterval:
		return FirstDueFrom(derefString(weeks), now), nil
	case ScheduleTypeWeeklyHourly:
		return nextWeeklyHourly(derefString(weeks), derefString(hours), now)
	default:
		return time.Time{}, fmt.Errorf("customschedule: unknown schedule_type %q", scheduleType)
	}
}

// normalizeScheduleFields validates and normalizes the schedule_type + its
// dedicated fields (v11 assertScheduleFields):
//
//   - interval: hours must be null, interval_sec must be a positive int in
//     [1, 2592000], weeks optional (null = every day).
//   - weekly_hourly: interval_sec must be null, weeks and hours required.
func normalizeScheduleFields(scheduleType string, intervalSec *int64, weeks, hours *string) (*int64, *string, *string, error) {
	switch scheduleType {
	case ScheduleTypeInterval:
		if hours != nil {
			return nil, nil, nil, ErrValidationFailed
		}
		if intervalSec == nil || *intervalSec < MinIntervalSec || *intervalSec > MaxIntervalSec {
			return nil, nil, nil, ErrValidationFailed
		}
		var w *string
		if weeks != nil {
			v, err := assertWeeksCsv(*weeks)
			if err != nil {
				return nil, nil, nil, err
			}
			w = &v
		}
		return intervalSec, w, nil, nil

	case ScheduleTypeWeeklyHourly:
		if intervalSec != nil {
			return nil, nil, nil, ErrValidationFailed
		}
		if weeks == nil || hours == nil {
			return nil, nil, nil, ErrValidationFailed
		}
		w, err := assertWeeksCsv(*weeks)
		if err != nil {
			return nil, nil, nil, err
		}
		h, err := assertHoursCsv(*hours)
		if err != nil {
			return nil, nil, nil, err
		}
		return nil, &w, &h, nil

	default:
		return nil, nil, nil, ErrValidationFailed
	}
}

// assertWeeksCsv validates and normalizes a weekday CSV (each part must be a
// single digit 0-6), deduping and sorting ascending (v11 assertWeeksCsv).
func assertWeeksCsv(weeks string) (string, error) {
	parts := strings.Split(weeks, ",")
	set := map[int]bool{}
	for _, p := range parts {
		if len(p) != 1 || p[0] < '0' || p[0] > '6' {
			return "", ErrValidationFailed
		}
		set[int(p[0]-'0')] = true
	}
	if len(set) == 0 {
		return "", ErrValidationFailed
	}
	keys := make([]int, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, strconv.Itoa(k))
	}
	return strings.Join(out, ","), nil
}

// assertHoursCsv validates and normalizes an hour CSV (each part must be a two
// digit 00-23), deduping and sorting ascending, re-formatting to %02d.
func assertHoursCsv(hours string) (string, error) {
	parts := strings.Split(hours, ",")
	set := map[int]bool{}
	for _, p := range parts {
		if len(p) != 2 || p[0] < '0' || p[0] > '2' || p[1] < '0' || p[1] > '9' {
			return "", ErrValidationFailed
		}
		n := int(p[0]-'0')*10 + int(p[1]-'0')
		if n > 23 {
			return "", ErrValidationFailed
		}
		set[n] = true
	}
	if len(set) == 0 {
		return "", ErrValidationFailed
	}
	keys := make([]int, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%02d", k))
	}
	return strings.Join(out, ","), nil
}

// derefInt64 returns 0 for a nil pointer.
func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// derefString returns "" for a nil pointer.
func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// dedupIDs removes duplicates preserving first-seen order.
func dedupIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
