package meilichecktasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// fakes

type fakeLister struct {
	tasks    []Task
	err      error
	gotUID   string
	gotLimit int
	calls    int
}

func (f *fakeLister) ListTasks(_ context.Context, uid string, limit int) ([]Task, error) {
	f.gotUID = uid
	f.gotLimit = limit
	f.calls++
	return f.tasks, f.err
}

type fakeStore struct {
	vals   map[string]int64
	getErr error
	setErr error
	getKey string
	setKey string
	setVal int64
}

func (f *fakeStore) Get(_ context.Context, key string) (int64, error) {
	f.getKey = key
	if f.getErr != nil {
		return 0, f.getErr
	}
	if f.vals == nil {
		return 0, nil
	}
	return f.vals[key], nil
}

func (f *fakeStore) Set(_ context.Context, key string, value int64) error {
	f.setKey = key
	f.setVal = value
	if f.setErr != nil {
		return f.setErr
	}
	if f.vals == nil {
		f.vals = map[string]int64{}
	}
	f.vals[key] = value
	return nil
}

type recordingLogger struct{ lines []string }

func (l *recordingLogger) Errorf(format string, args ...any) {
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

type fakeNamer struct{ uid string }

func (n *fakeNamer) ContentIndexUid() string { return n.uid }

func newMonitor(config ConfigProvider, naming IndexNamer, lister TaskLister, store CursorStore, logger Logger) *Monitor {
	return New(Deps{Config: config, Naming: naming, Lister: lister, Store: store, Logger: logger})
}

func enabled(c Config) ConfigProvider { return func() Config { return c } }

// TestCheckDisabledNoop: meili disabled → (0, nil) and no store/lister calls.
func TestCheckDisabledNoop(t *testing.T) {
	lister := &fakeLister{}
	store := &fakeStore{}
	m := newMonitor(enabled(Config{Enabled: false}), &fakeNamer{uid: "content_zh-hans"}, lister, store, nil)

	n, err := m.CheckFailedTasks(context.Background())
	if err != nil {
		t.Fatalf("CheckFailedTasks err = %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("failed count = %d, want 0", n)
	}
	if lister.calls != 0 {
		t.Fatalf("lister called %d times, want 0 (disabled)", lister.calls)
	}
	if store.getKey != "" {
		t.Fatalf("store.Get called with %q, want no call", store.getKey)
	}
}

// TestCheckNewFailedLoggedAndCounted: a new failed task is logged and counted,
// and the cursor advances to the max observed uid.
func TestCheckNewFailedLoggedAndCounted(t *testing.T) {
	lister := &fakeLister{tasks: []Task{
		{UID: 10, Status: "succeeded", Type: "documentAdditionOrUpdate"},
		{UID: 11, Status: "failed", Type: "documentAdditionOrUpdate", Error: json.RawMessage(`{"code":"index_primary_key_multiple_candidates_found"}`)},
		{UID: 12, Status: "failed", Type: "documentDeletion"},
	}}
	store := &fakeStore{vals: map[string]int64{LastSeenUIDKey: 5}}
	log := &recordingLogger{}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "content_zh-hans"}, lister, store, log)

	n, err := m.CheckFailedTasks(context.Background())
	if err != nil {
		t.Fatalf("CheckFailedTasks err = %v, want nil", err)
	}
	if n != 2 {
		t.Fatalf("failed count = %d, want 2", n)
	}
	if lister.gotUID != "content_zh-hans" {
		t.Fatalf("lister uid = %q, want content_zh-hans", lister.gotUID)
	}
	if lister.gotLimit != PollLimit {
		t.Fatalf("lister limit = %d, want %d", lister.gotLimit, PollLimit)
	}
	if store.setKey != LastSeenUIDKey || store.setVal != 12 {
		t.Fatalf("cursor set = (%q, %d), want (%q, 12)", store.setKey, store.setVal, LastSeenUIDKey)
	}
	if len(log.lines) != 2 {
		t.Fatalf("logged %d lines, want 2: %v", len(log.lines), log.lines)
	}
	if want := "meili 任务失败 taskUid=11 type=documentAdditionOrUpdate error={\"code\":\"index_primary_key_multiple_candidates_found\"}"; log.lines[0] != want {
		t.Fatalf("log[0] = %q, want %q", log.lines[0], want)
	}
	if want := "meili 任务失败 taskUid=12 type=documentDeletion error=null"; log.lines[1] != want {
		t.Fatalf("log[1] = %q, want %q", log.lines[1], want)
	}
}

// TestCheckCursorSkipsSeen: tasks with uid <= lastSeen are skipped (not
// re-logged), and the cursor does not advance backwards.
func TestCheckCursorSkipsSeen(t *testing.T) {
	lister := &fakeLister{tasks: []Task{
		{UID: 3, Status: "failed", Type: "t"},
		{UID: 5, Status: "failed", Type: "t"},
		{UID: 7, Status: "failed", Type: "t"},
	}}
	store := &fakeStore{vals: map[string]int64{LastSeenUIDKey: 5}}
	log := &recordingLogger{}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, store, log)

	n, err := m.CheckFailedTasks(context.Background())
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if n != 1 {
		t.Fatalf("failed count = %d, want 1 (uid 3 and 5 already seen)", n)
	}
	if len(log.lines) != 1 {
		t.Fatalf("logged %d lines, want 1: %v", len(log.lines), log.lines)
	}
	if store.setVal != 7 {
		t.Fatalf("cursor set = %d, want 7", store.setVal)
	}
}

// TestCheckSucceededAdvancesCursor: succeeded tasks still advance the cursor so
// the batch is not re-scanned next run, and no failure is logged.
func TestCheckSucceededAdvancesCursor(t *testing.T) {
	lister := &fakeLister{tasks: []Task{{UID: 20, Status: "succeeded", Type: "t"}}}
	store := &fakeStore{vals: map[string]int64{LastSeenUIDKey: 0}}
	log := &recordingLogger{}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, store, log)

	n, err := m.CheckFailedTasks(context.Background())
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if n != 0 {
		t.Fatalf("failed count = %d, want 0", n)
	}
	if store.setVal != 20 {
		t.Fatalf("cursor set = %d, want 20", store.setVal)
	}
	if len(log.lines) != 0 {
		t.Fatalf("logged %d lines, want 0", len(log.lines))
	}
}

// TestCheckNoTasksNoAdvance: empty task list leaves the cursor untouched.
func TestCheckNoTasksNoAdvance(t *testing.T) {
	lister := &fakeLister{tasks: []Task{}}
	store := &fakeStore{vals: map[string]int64{LastSeenUIDKey: 9}}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, store, nil)

	n, err := m.CheckFailedTasks(context.Background())
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if n != 0 {
		t.Fatalf("failed count = %d, want 0", n)
	}
	if store.setKey != "" {
		t.Fatalf("store.Set called with %q, want no call", store.setKey)
	}
}

// fail-closed: Meili list failure is an error, never a fake "0 failed".
func TestCheckListFailureFailClosed(t *testing.T) {
	lister := &fakeLister{err: errors.New("dial tcp: connection refused")}
	store := &fakeStore{vals: map[string]int64{}}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, store, nil)

	n, err := m.CheckFailedTasks(context.Background())
	if err == nil {
		t.Fatalf("err = nil, want fail-closed error (n=%d)", n)
	}
	if n != 0 {
		t.Fatalf("failed count = %d, want 0 on error", n)
	}
}

// fail-closed: cursor read failure is an error.
func TestCheckCursorReadFailureFailClosed(t *testing.T) {
	lister := &fakeLister{}
	store := &fakeStore{getErr: errors.New("redis down")}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, store, nil)

	_, err := m.CheckFailedTasks(context.Background())
	if err == nil {
		t.Fatalf("err = nil, want fail-closed error")
	}
	if lister.calls != 0 {
		t.Fatalf("lister called %d times, want 0 (cursor read failed first)", lister.calls)
	}
}

// fail-closed: cursor write failure (after advancing) is an error.
func TestCheckCursorWriteFailureFailClosed(t *testing.T) {
	lister := &fakeLister{tasks: []Task{{UID: 30, Status: "failed", Type: "t"}}}
	store := &fakeStore{vals: map[string]int64{LastSeenUIDKey: 1}, setErr: errors.New("redis down")}
	log := &recordingLogger{}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, store, log)

	_, err := m.CheckFailedTasks(context.Background())
	if err == nil {
		t.Fatalf("err = nil, want fail-closed error")
	}
	// The failure was still observed and logged; only the cursor advance failed.
	if len(log.lines) != 1 {
		t.Fatalf("logged %d lines, want 1 (failure observed before cursor write failed)", len(log.lines))
	}
}

// fail-closed: each missing dependency is an error, not a false "0 failed".
func TestCheckMissingWiringFailClosed(t *testing.T) {
	cases := []struct {
		name string
		d    Deps
	}{
		{"nil config", Deps{Naming: &fakeNamer{}, Lister: &fakeLister{}, Store: &fakeStore{}}},
		{"nil naming", Deps{Config: enabled(Config{Enabled: true}), Lister: &fakeLister{}, Store: &fakeStore{}}},
		{"nil lister", Deps{Config: enabled(Config{Enabled: true}), Naming: &fakeNamer{}, Store: &fakeStore{}}},
		{"nil store", Deps{Config: enabled(Config{Enabled: true}), Naming: &fakeNamer{}, Lister: &fakeLister{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.d)
			n, err := m.CheckFailedTasks(context.Background())
			if err == nil {
				t.Fatalf("err = nil, want fail-closed error (n=%d)", n)
			}
		})
	}
}
