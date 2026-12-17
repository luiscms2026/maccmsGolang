package customschedule

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fixedNow is the deterministic clock injected into the service under test
// (2026-09-24 10:00:00 UTC, a Thursday).
func fixedNow() time.Time { return time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC) }

// newTestService builds a Service over an in-memory store with a recording
// enqueuer (records task ids) and a fixed clock.
func newTestService() (*Service, *MemoryStore, *[]int64) {
	store := NewMemoryStore()
	var enqueued []int64
	svc := NewService(DefaultActionRegistry(), store, func(_ context.Context, id int64) error {
		enqueued = append(enqueued, id)
		return nil
	})
	svc.now = fixedNow
	return svc, store, &enqueued
}

func validIntervalInput() CreateInput {
	return CreateInput{
		Name:         "collect daily",
		Description:  "daily collect",
		ActionType:   "collect_run",
		Param:        map[string]any{"collect_id": 1, "ac": "all"},
		ScheduleType: ScheduleTypeInterval,
		IntervalSec:  int64Ptr(3600),
	}
}

func validWeeklyInput() CreateInput {
	return CreateInput{
		Name:         "push weekly",
		Description:  "",
		ActionType:   "push_broadcast_dispatch",
		Param:        map[string]any{},
		ScheduleType: ScheduleTypeWeeklyHourly,
		Weeks:        strPtr("1,3"),
		Hours:        strPtr("09,18"),
	}
}

func int64Ptr(v int64) *int64 { return &v }
func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestCreateInterval(t *testing.T) {
	svc, store, _ := newTestService()
	task, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create(interval) error = %v", err)
	}
	if task.ID == 0 {
		t.Fatal("Create(interval) returned id 0")
	}
	if task.Name != "collect daily" || task.ActionType != "collect_run" {
		t.Fatalf("Create(interval) = %+v, want name/action_type", task)
	}
	if task.Status != StatusEnabled {
		t.Fatalf("default status = %d, want 1", task.Status)
	}
	if task.IntervalSec == nil || *task.IntervalSec != 3600 {
		t.Fatalf("interval_sec = %v, want 3600", task.IntervalSec)
	}
	if task.Hours != nil {
		t.Fatalf("interval task hours = %v, want nil", task.Hours)
	}
	if !task.NextRunAt.Equal(fixedNow()) {
		t.Fatalf("new task next_run_at = %v, want %v (immediately due)", task.NextRunAt, fixedNow())
	}
	if task.ClaimSeq != 0 || task.LastRunAt != nil || task.CreatedBy != 7 {
		t.Fatalf("new task lifecycle fields = claim_seq=%d last_run_at=%v created_by=%d", task.ClaimSeq, task.LastRunAt, task.CreatedBy)
	}
	if _, err := store.Get(context.Background(), task.ID); err != nil {
		t.Fatalf("persisted task not readable: %v", err)
	}
}

func TestCreateWeeklyHourly(t *testing.T) {
	svc, _, _ := newTestService()
	task, err := svc.Create(context.Background(), validWeeklyInput(), 7)
	if err != nil {
		t.Fatalf("Create(weekly_hourly) error = %v", err)
	}
	if task.IntervalSec != nil {
		t.Fatalf("weekly_hourly interval_sec = %v, want nil", task.IntervalSec)
	}
	if task.Weeks == nil || *task.Weeks != "1,3" {
		t.Fatalf("weeks = %v, want 1,3", task.Weeks)
	}
	if task.Hours == nil || *task.Hours != "09,18" {
		t.Fatalf("hours = %v, want 09,18", task.Hours)
	}
}

func TestCreateUnknownActionType(t *testing.T) {
	svc, _, _ := newTestService()
	in := validIntervalInput()
	in.ActionType = "not_a_real_action"
	_, err := svc.Create(context.Background(), in, 7)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Create(unknown action) code = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestCreateDuplicateName(t *testing.T) {
	svc, _, _ := newTestService()
	if _, err := svc.Create(context.Background(), validIntervalInput(), 7); err != nil {
		t.Fatalf("first Create error = %v", err)
	}
	_, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if Code(err) != CodeNameDuplicate {
		t.Fatalf("Create(duplicate name) code = %q, want %q (err=%v)", Code(err), CodeNameDuplicate, err)
	}
}

func TestCreateValidationFailures(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*CreateInput)
	}{
		{"empty name", func(in *CreateInput) { in.Name = "  " }},
		{"name too long", func(in *CreateInput) { in.Name = strings.Repeat("x", 65) }},
		{"description too long", func(in *CreateInput) { in.Description = strings.Repeat("x", 256) }},
		{"interval missing interval_sec", func(in *CreateInput) { in.IntervalSec = nil }},
		{"interval hours present", func(in *CreateInput) { in.Hours = strPtr("09") }},
		{"interval weeks invalid", func(in *CreateInput) { in.Weeks = strPtr("7") }},
		{"weekly missing weeks", func(in *CreateInput) {
			in.ScheduleType = ScheduleTypeWeeklyHourly
			in.Weeks = nil
			in.Hours = strPtr("09")
			in.IntervalSec = nil
		}},
		{"weekly missing hours", func(in *CreateInput) {
			in.ScheduleType = ScheduleTypeWeeklyHourly
			in.Weeks = strPtr("1")
			in.Hours = nil
			in.IntervalSec = nil
		}},
		{"weekly hours invalid", func(in *CreateInput) {
			in.ScheduleType = ScheduleTypeWeeklyHourly
			in.Weeks = strPtr("1")
			in.Hours = strPtr("24")
			in.IntervalSec = nil
		}},
		{"weekly interval present", func(in *CreateInput) {
			in.ScheduleType = ScheduleTypeWeeklyHourly
			in.Weeks = strPtr("1")
			in.Hours = strPtr("09")
		}},
		{"unknown schedule type", func(in *CreateInput) { in.ScheduleType = "cron" }},
		{"status out of range", func(in *CreateInput) { v := 2; in.Status = &v }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, _, _ := newTestService()
			in := validIntervalInput()
			c.mutate(&in)
			if _, err := svc.Create(context.Background(), in, 7); Code(err) != CodeValidationFailed {
				t.Fatalf("Create(%s) code = %q, want %q (err=%v)", c.name, Code(err), CodeValidationFailed, err)
			}
		})
	}
}

func TestGetNotFound(t *testing.T) {
	svc, _, _ := newTestService()
	if _, err := svc.Get(context.Background(), 999); Code(err) != CodeNotFound {
		t.Fatalf("Get(999) code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestUpdatePreservesNextRunAtWhenScheduleUntouched(t *testing.T) {
	svc, _, _ := newTestService()
	created, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	// Change only description: next_run_at must stay put.
	updated, err := svc.Update(context.Background(), created.ID, UpdateInput{Description: Value("new desc")})
	if err != nil {
		t.Fatalf("Update(description) error = %v", err)
	}
	if updated.Description != "new desc" {
		t.Fatalf("description = %q, want %q", updated.Description, "new desc")
	}
	if !updated.NextRunAt.Equal(created.NextRunAt) {
		t.Fatalf("next_run_at moved from %v to %v, want preserved", created.NextRunAt, updated.NextRunAt)
	}
}

func TestUpdateScheduleTouchedRecomputesNextRunAt(t *testing.T) {
	svc, _, _ := newTestService()
	created, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	// Change interval_sec (a schedule field): interval recompute = firstDueFrom(weeks=nil, now) = now.
	updated, err := svc.Update(context.Background(), created.ID, UpdateInput{IntervalSec: Value[int64](7200)})
	if err != nil {
		t.Fatalf("Update(interval_sec) error = %v", err)
	}
	if updated.IntervalSec == nil || *updated.IntervalSec != 7200 {
		t.Fatalf("interval_sec = %v, want 7200", updated.IntervalSec)
	}
	if !updated.NextRunAt.Equal(fixedNow()) {
		t.Fatalf("next_run_at = %v, want %v (firstDueFrom now)", updated.NextRunAt, fixedNow())
	}
}

func TestUpdateNameDuplicate(t *testing.T) {
	svc, _, _ := newTestService()
	a, _ := svc.Create(context.Background(), validIntervalInput(), 7)
	other := validIntervalInput()
	other.Name = "second"
	b, _ := svc.Create(context.Background(), other, 7)

	_, err := svc.Update(context.Background(), b.ID, UpdateInput{Name: Value(a.Name)})
	if Code(err) != CodeNameDuplicate {
		t.Fatalf("Update(duplicate name) code = %q, want %q (err=%v)", Code(err), CodeNameDuplicate, err)
	}
}

func TestUpdateEffectiveStateConflict(t *testing.T) {
	// weekly_hourly stored; submitting interval_sec alone creates a
	// schedule_type/interval_sec conflict that must be caught on the merged
	// effective state (not silently accepted).
	svc, _, _ := newTestService()
	created, err := svc.Create(context.Background(), validWeeklyInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	_, err = svc.Update(context.Background(), created.ID, UpdateInput{IntervalSec: Value[int64](3600)})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Update(conflict) code = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestDelete(t *testing.T) {
	svc, _, _ := newTestService()
	created, _ := svc.Create(context.Background(), validIntervalInput(), 7)
	if err := svc.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	if _, err := svc.Get(context.Background(), created.ID); Code(err) != CodeNotFound {
		t.Fatalf("Get after delete code = %q, want not_found", Code(err))
	}
	if err := svc.Delete(context.Background(), created.ID); Code(err) != CodeNotFound {
		t.Fatalf("Delete(again) code = %q, want not_found", Code(err))
	}
}

func TestBatchStatus(t *testing.T) {
	svc, store, _ := newTestService()
	var ids []int64
	for i := 0; i < 3; i++ {
		in := validIntervalInput()
		in.Name = "task-" + string(rune('a'+i))
		task, err := svc.Create(context.Background(), in, 7)
		if err != nil {
			t.Fatalf("Create %d error = %v", i, err)
		}
		ids = append(ids, task.ID)
	}

	// Disable [id0, id1, 9999(unknown)]: count = 2 existing.
	n, err := svc.BatchStatus(context.Background(), []int64{ids[0], ids[1], 9999}, StatusDisabled)
	if err != nil {
		t.Fatalf("BatchStatus error = %v", err)
	}
	if n != 2 {
		t.Fatalf("BatchStatus count = %d, want 2", n)
	}
	for _, id := range []int64{ids[0], ids[1]} {
		task, _ := store.Get(context.Background(), id)
		if task.Status != StatusDisabled {
			t.Fatalf("task %d status = %d, want disabled", id, task.Status)
		}
	}
	task2, _ := store.Get(context.Background(), ids[2])
	if task2.Status != StatusEnabled {
		t.Fatalf("task %d status = %d, want enabled (untouched)", ids[2], task2.Status)
	}

	// Duplicate ids in the request must not double count.
	n, _ = svc.BatchStatus(context.Background(), []int64{ids[0], ids[0], ids[1]}, StatusEnabled)
	if n != 2 {
		t.Fatalf("BatchStatus(dedup) count = %d, want 2", n)
	}

	// Invalid status.
	if _, err := svc.BatchStatus(context.Background(), ids, 2); Code(err) != CodeValidationFailed {
		t.Fatalf("BatchStatus(invalid status) code = %q, want validation_failed", Code(err))
	}
}

func TestRunEnqueuesOnceAndAdvances(t *testing.T) {
	svc, store, enqueued := newTestService()
	created, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}

	res, err := svc.Run(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if !res.Queued || res.TaskID != created.ID {
		t.Fatalf("Run result = %+v, want queued with task id %d", res, created.ID)
	}
	if len(*enqueued) != 1 || (*enqueued)[0] != created.ID {
		t.Fatalf("enqueued = %v, want exactly [%d]", *enqueued, created.ID)
	}
	// interval + no weeks: next = now + 3600.
	wantNext := fixedNow().Add(3600 * time.Second)
	if !res.NextRunAt.Equal(wantNext) {
		t.Fatalf("Run next_run_at = %v, want %v", res.NextRunAt, wantNext)
	}

	after, _ := store.Get(context.Background(), created.ID)
	if after.ClaimSeq != 1 {
		t.Fatalf("claim_seq after run = %d, want 1", after.ClaimSeq)
	}
	if after.LastRunAt == nil || !after.LastRunAt.Equal(fixedNow()) {
		t.Fatalf("last_run_at after run = %v, want %v", after.LastRunAt, fixedNow())
	}
	if !after.NextRunAt.Equal(wantNext) {
		t.Fatalf("stored next_run_at = %v, want %v", after.NextRunAt, wantNext)
	}
}

func TestRunDisabledReturnsValidationFailed(t *testing.T) {
	svc, _, enqueued := newTestService()
	in := validIntervalInput()
	in.Status = intPtr(StatusDisabled)
	created, err := svc.Create(context.Background(), in, 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if _, err := svc.Run(context.Background(), created.ID); Code(err) != CodeValidationFailed {
		t.Fatalf("Run(disabled) code = %q, want %q", Code(err), CodeValidationFailed)
	}
	if len(*enqueued) != 0 {
		t.Fatalf("Run(disabled) enqueued %v, want none", *enqueued)
	}
}

func TestRunBusyPropagates(t *testing.T) {
	// A store whose ClaimRun always loses (dispatcher already claimed) must
	// surface custom_schedule_task_busy with no enqueue.
	store := NewMemoryStore()
	svc := NewService(DefaultActionRegistry(), store, func(_ context.Context, id int64) error {
		t.Fatal("enqueuer must not be called on a busy claim")
		return nil
	})
	svc.now = fixedNow
	created, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}

	svc.store = busyClaimStore{Store: store}
	_, err = svc.Run(context.Background(), created.ID)
	if Code(err) != CodeBusy {
		t.Fatalf("Run(busy) code = %q, want %q (err=%v)", Code(err), CodeBusy, err)
	}
}

func TestRunNilEnqueuerFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(DefaultActionRegistry(), store, nil) // no enqueuer
	svc.now = fixedNow
	created, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if _, err := svc.Run(context.Background(), created.ID); !errors.Is(err, ErrEnqueueUnavailable) {
		t.Fatalf("Run(nil enqueuer) err = %v, want ErrEnqueueUnavailable", err)
	}
}

func TestRunNotFound(t *testing.T) {
	svc, _, _ := newTestService()
	if _, err := svc.Run(context.Background(), 999); Code(err) != CodeNotFound {
		t.Fatalf("Run(999) code = %q, want not_found", Code(err))
	}
}

func TestActionTypesDirectory(t *testing.T) {
	svc, _, _ := newTestService()
	got := svc.ActionTypes()
	if len(got) != 15 {
		t.Fatalf("ActionTypes() len = %d, want 15", len(got))
	}
	for _, e := range got {
		if e.ActionType == "" || e.Description == "" {
			t.Fatalf("ActionTypes entry missing fields: %+v", e)
		}
	}
}

func TestListFilterAndPagination(t *testing.T) {
	svc, _, _ := newTestService()
	for i := 0; i < 3; i++ {
		in := validIntervalInput()
		in.Name = "task-" + string(rune('a'+i))
		if _, err := svc.Create(context.Background(), in, 7); err != nil {
			t.Fatalf("Create %d error = %v", i, err)
		}
	}
	page, err := svc.List(context.Background(), 1, 2, nil, nil)
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("List page = total %d items %d, want total 3 items 2", page.Total, len(page.Items))
	}
	// filter by action_type
	filtered, err := svc.List(context.Background(), 1, 20, nil, strPtr("collect_run"))
	if err != nil {
		t.Fatalf("List(filter) error = %v", err)
	}
	if filtered.Total != 3 {
		t.Fatalf("List(filter collect_run) total = %d, want 3", filtered.Total)
	}
}

// busyClaimStore is a Store decorator whose ClaimRun always returns ErrBusy.
type busyClaimStore struct {
	Store
}

func (busyClaimStore) ClaimRun(context.Context, int64, time.Time, int64, time.Time, time.Time) (Task, error) {
	return Task{}, ErrBusy
}
