package meilichecktasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// LastSeenUIDKey is the fixed runtime-signal key for the last-seen task uid
// cursor (v11 MeiliTaskMonitor::LAST_SEEN_UID_KEY). It is a runtime signal,
// deliberately not routed through the domain CacheKey invalidation scheme: its
// life is "the newest task we have already seen", so it must never be dropped
// by a content-domain invalidation. The project/environment/site prefix is
// applied by the Store adapter (see redis.go).
const LastSeenUIDKey = "meili:tasks:last_seen_uid"

// PollLimit is the maximum number of recent tasks polled per check (v11
// MeiliTaskMonitor::POLL_LIMIT). Meili returns the latest tasks first, so the
// most recent batch fits comfortably within this bound.
const PollLimit = 100

// Config is the meili scope snapshot the check needs (v11 ConfigService::
// get('meili')['enabled']): whether Meili task monitoring is on.
type Config struct {
	// Enabled mirrors meili.enabled. false → the check is a no-op success (0).
	Enabled bool
}

// ConfigProvider returns the meili config snapshot. It must be cheap and must
// not panic.
type ConfigProvider func() Config

// Task is one Meili task entry from GET /tasks (v11 MeiliClient::listTasks
// projection). Error is the raw Meili error object verbatim (nil when absent),
// matching v11 `$task['error'] ?? null`.
type Task struct {
	UID    int64
	Status string
	Type   string
	Error  json.RawMessage
}

// TaskLister lists recent tasks for the given index uid (v11
// MeiliClient::listTasks). The production adapter performs
// GET /tasks?indexUids={uid}&limit={limit}; any transport/protocol failure
// returns a non-nil error (the monitor treats it fail-closed, never as
// "0 failed tasks").
type TaskLister interface {
	ListTasks(ctx context.Context, uid string, limit int) ([]Task, error)
}

// CursorStore persists the last-seen task uid (v11 MeiliTaskMonitor::store()).
// Get returns 0 when the key is absent (v11 `?? 0`). The production adapter
// wraps the shared Valkey client with the project/environment/site key prefix.
type CursorStore interface {
	Get(ctx context.Context, key string) (int64, error)
	Set(ctx context.Context, key string, value int64) error
}

// IndexNamer returns the content index uid (v11 MeiliIndexNaming::
// contentIndexUid). *meilisync.MeiliIndexNaming satisfies it.
type IndexNamer interface {
	ContentIndexUid() string
}

// Logger is the minimal logging boundary (v11 Log::record(..., 'error')).
type Logger interface {
	Errorf(format string, args ...any)
}

// nopLogger is the nil-logger fallback: logging is best-effort, so a missing
// logger must not fail the check (the failed-task count is still returned and
// rendered in the command output).
type nopLogger struct{}

func (nopLogger) Errorf(string, ...any) {}

// Monitor scans Meili's recent tasks for the content index and logs newly
// failed ones, mirroring v11 MeiliTaskMonitor::checkFailedTasks. It owns no
// state that must outlive a check beyond the injected dependencies.
type Monitor struct {
	config ConfigProvider
	naming IndexNamer
	lister TaskLister
	store  CursorStore
	logger Logger
}

// Deps holds the Monitor dependencies.
type Deps struct {
	Config ConfigProvider
	Naming IndexNamer
	Lister TaskLister
	Store  CursorStore
	Logger Logger
}

// New returns a Monitor. A nil logger falls back to a no-op logger; every other
// dependency is required and a nil one makes CheckFailedTasks fail closed
// (never a false "0 failed tasks").
func New(d Deps) *Monitor {
	m := &Monitor{
		config: d.Config,
		naming: d.Naming,
		lister: d.Lister,
		store:  d.Store,
		logger: d.Logger,
	}
	if m.logger == nil {
		m.logger = nopLogger{}
	}
	return m
}

// CheckFailedTasks polls the recent tasks and logs newly failed ones, returning
// the count of newly found+logged failures. It advances the last-seen cursor to
// the max uid it observed regardless of status (so the same batch is never
// re-scanned; a succeeded task still moves the cursor past itself).
//
// It is fail-closed: any failure to perform the check itself — a missing
// dependency, a cursor read/write failure, or a Meili list failure — returns a
// non-nil error, never a false "0 failed".
func (m *Monitor) CheckFailedTasks(ctx context.Context) (int, error) {
	if m.config == nil {
		return 0, errors.New("meili:check-tasks: config not wired")
	}
	if !m.config().Enabled {
		return 0, nil
	}
	if m.naming == nil {
		return 0, errors.New("meili:check-tasks: index naming not wired")
	}
	if m.lister == nil {
		return 0, errors.New("meili:check-tasks: task lister not wired")
	}
	if m.store == nil {
		return 0, errors.New("meili:check-tasks: cursor store not wired")
	}

	uid := m.naming.ContentIndexUid()

	lastSeen, err := m.store.Get(ctx, LastSeenUIDKey)
	if err != nil {
		return 0, fmt.Errorf("meili:check-tasks: read last-seen cursor: %w", err)
	}

	tasks, err := m.lister.ListTasks(ctx, uid, PollLimit)
	if err != nil {
		return 0, fmt.Errorf("meili:check-tasks: list tasks: %w", err)
	}

	maxUID := lastSeen
	failed := 0
	for _, t := range tasks {
		if t.UID <= lastSeen {
			continue
		}
		if t.UID > maxUID {
			maxUID = t.UID
		}
		if t.Status == "failed" {
			m.logger.Errorf("meili 任务失败 taskUid=%d type=%s error=%s", t.UID, t.Type, errorJSON(t.Error))
			failed++
		}
	}

	if maxUID > lastSeen {
		if err := m.store.Set(ctx, LastSeenUIDKey, maxUID); err != nil {
			return 0, fmt.Errorf("meili:check-tasks: persist last-seen cursor: %w", err)
		}
	}

	return failed, nil
}

// errorJSON renders a task's error object for the log line (v11 json_encode(
// $task['error'] ?? null, JSON_UNESCAPED_UNICODE)): the raw JSON verbatim, or
// "null" when absent.
func errorJSON(e json.RawMessage) string {
	if len(e) == 0 {
		return "null"
	}
	return string(e)
}
