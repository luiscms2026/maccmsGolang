package resourcehub

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// timingHours mirrors v11 ResourceHubActionService::TIMING_HOURS (the v10
// resourcehub.js schedule choices; 0 = all).
var timingHours = []int{2, 12, 24, 48, 168, 0}

// timingWeeks is the weekly schedule day list (v11 TIMING_WEEKS).
const timingWeeks = "0,1,2,3,4,5,6"

// TimingTask is the custom-schedule-task creation payload (v11
// CustomScheduleTaskService::create with action_type=collect_run).
type TimingTask struct {
	Name         string
	Description  string
	ActionType   string         // "collect_run"
	Param        map[string]any // {collect_id, ac, [h]}
	ScheduleType string         // "weekly_hourly"
	Weeks        string         // "0,1,2,3,4,5,6"
	Hours        string         // "00,01,...,23"
}

// TaskCreator creates the custom schedule task (v11 CustomScheduleTaskService).
// A duplicate task name must surface as ErrTaskNameDuplicate (the
// custom_schedule_task.uk_name unique key → 422 custom_schedule_task_name_duplicate).
type TaskCreator interface {
	Create(ctx context.Context, task TimingTask) (map[string]any, error)
}

// SyncTypes mirrors v11 ResourceHubActionService::syncTypes: ensure a collect
// row, then build the remote categories into the local type tree via the reused
// synctypes service.
func (s *Service) SyncTypes(ctx context.Context, rawURL string) (*SyncTypesResult, error) {
	if err := validateURL(rawURL); err != nil {
		return nil, err
	}
	ensure, err := s.ensureCollect(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	sync, err := s.types.SyncTypes(ctx, ensure.CollectID, nil, 0)
	if err != nil {
		return nil, err
	}
	return &SyncTypesResult{
		CollectID:      ensure.CollectID,
		CollectCreated: ensure.CollectCreated,
		Added:          sync.Added,
		Skipped:        sync.Skipped,
		Message:        sync.Message,
	}, nil
}

// AutoConfig mirrors v11 ResourceHubActionService::autoConfig: ensure a collect
// row, auto-bind (loud), then auto-add players (loud) — a no-player outcome is
// not a failure (players_added=0).
func (s *Service) AutoConfig(ctx context.Context, rawURL string, requestedType int) (*AutoConfigResult, error) {
	if err := validateURL(rawURL); err != nil {
		return nil, err
	}
	if err := validateType(requestedType); err != nil {
		return nil, err
	}
	ensure, err := s.ensureCollect(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	bind, err := s.types.AutoBind(ctx, ensure.CollectID)
	if err != nil {
		return nil, err
	}

	players := []string(nil)
	added := 0
	if pr, err := s.autoAdd(ctx, rawURL, requestedType); err != nil {
		if !errors.Is(err, ErrNoPlayerFound) {
			return nil, err
		}
	} else {
		players = pr.Players
		added = pr.Added
	}

	return &AutoConfigResult{
		CollectID:      ensure.CollectID,
		CollectCreated: ensure.CollectCreated,
		Bound:          bind.Bound,
		Total:          bind.Total,
		Players:        players,
		PlayersAdded:   added,
	}, nil
}

// QuickCollect mirrors v11 ResourceHubActionService::quickCollect: ensure a
// collect row, then silently auto-bind and silently auto-add players (any
// failure is non-blocking). Returns the collect id.
func (s *Service) QuickCollect(ctx context.Context, rawURL string, requestedType int) (*EnsureResult, error) {
	if err := validateURL(rawURL); err != nil {
		return nil, err
	}
	if err := validateType(requestedType); err != nil {
		return nil, err
	}
	ensure, err := s.ensureCollect(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	s.autoBindSilently(ctx, ensure.CollectID)
	s.autoAddSilently(ctx, rawURL, requestedType)
	return ensure, nil
}

// AddTiming mirrors v11 ResourceHubActionService::addTiming: validate the hour
// choice, ensure a collect row, then create the weekly hourly collect_run
// schedule task via the injected TaskCreator.
func (s *Service) AddTiming(ctx context.Context, rawURL string, hours int, adminID int64) (*TimingResult, error) {
	if err := validateURL(rawURL); err != nil {
		return nil, err
	}
	if !isTimingHour(hours) {
		return nil, ErrValidation
	}
	ensure, err := s.ensureCollect(ctx, rawURL)
	if err != nil {
		return nil, err
	}

	name := ""
	if row, err := s.store.FindCollect(ctx, ensure.CollectID); err != nil {
		return nil, err
	} else if row != nil {
		name = row.Name
	}

	param := map[string]any{"collect_id": ensure.CollectID, "ac": "all"}
	if hours != 0 {
		param = map[string]any{"collect_id": ensure.CollectID, "ac": "hours", "h": hours}
	}

	task, err := s.tasks.Create(ctx, TimingTask{
		Name:         timingTaskName(rawURL, hours),
		Description:  timingDescription(name),
		ActionType:   "collect_run",
		Param:        param,
		ScheduleType: "weekly_hourly",
		Weeks:        timingWeeks,
		Hours:        allHoursString(),
	})
	if err != nil {
		return nil, err
	}
	return &TimingResult{CollectID: ensure.CollectID, CollectCreated: ensure.CollectCreated, Task: task}, nil
}

func isTimingHour(hours int) bool {
	for _, h := range timingHours {
		if h == hours {
			return true
		}
	}
	return false
}

// timingTaskName mirrors v11 ResourceHubActionService::timingTaskName:
// resourcehub_<md5(url)>_<all|h<hours>>.
func timingTaskName(rawURL string, hours int) string {
	sum := md5.Sum([]byte(rawURL))
	suffix := "all"
	if hours != 0 {
		suffix = "h" + strconv.Itoa(hours)
	}
	return fmt.Sprintf("resourcehub_%x_%s", sum, suffix)
}

// timingDescription is the deterministic description written to the schedule
// task (v11 lang('resource_hub.timing_description', {name}); i18n localization
// is the integrator's concern).
func timingDescription(name string) string {
	return "定时采集：" + name
}

// allHoursString renders the 24 hourly positions as "00,01,...,23" (v11
// implode(',', padded range(0,23))).
func allHoursString() string {
	parts := make([]string, 24)
	for i := 0; i < 24; i++ {
		parts[i] = fmt.Sprintf("%02d", i)
	}
	return strings.Join(parts, ",")
}
