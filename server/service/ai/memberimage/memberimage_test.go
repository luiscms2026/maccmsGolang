package memberimage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fixedNow is a deterministic clock for created_at assertions.
var fixedNow = func() time.Time {
	return time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)
}

// newTestService builds a Service with a fresh MemoryStore and the given config.
func newTestService(cfg Config) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	s := New(store, func() Config { return cfg })
	s.SetNow(fixedNow)
	return s, store
}

func enabledConfig(promptMax, concurrency int) Config {
	return Config{Enabled: true, PromptMax: promptMax, Concurrency: concurrency}
}

func ptr(s string) *string { return &s }

func TestThreadIDPattern(t *testing.T) {
	valid := []string{"a", "A", "0", "_", "-", "abc-123_XYZ", strings.Repeat("x", 64)}
	for _, s := range valid {
		if !threadIDPattern.MatchString(s) {
			t.Fatalf("threadIDPattern must match %q", s)
		}
	}
	invalid := []string{"", strings.Repeat("x", 65), "a b", "a/b", "a.b", "中文", "a\nb", "a\tb"}
	for _, s := range invalid {
		if threadIDPattern.MatchString(s) {
			t.Fatalf("threadIDPattern must NOT match %q", s)
		}
	}
}

func TestValidPrompt(t *testing.T) {
	if validPrompt("", 10) {
		t.Fatal("empty prompt must be invalid")
	}
	if !validPrompt("hello", 10) {
		t.Fatal("short prompt must be valid")
	}
	if validPrompt("hello", 4) {
		t.Fatal("prompt over max runes must be invalid")
	}
	// 6 runes of CJK vs a 5-rune cap: rune count, not bytes.
	if validPrompt("中文中文中文", 5) {
		t.Fatal("multi-byte prompt over max runes must be invalid")
	}
	// LF is the one control char the multiline guard allows.
	if !validPrompt("line\nbreak", 100) {
		t.Fatal("single LF must be allowed by the multiline guard")
	}
	if validPrompt("tab\there", 100) {
		t.Fatal("tab (control char) must be rejected")
	}
}

func TestValidPromptMultibyte(t *testing.T) {
	// "中文" is 2 runes; cap 2 must pass, cap 1 must fail.
	if !validPrompt("中文", 2) {
		t.Fatal("2-rune prompt at cap 2 must be valid")
	}
	if validPrompt("中文", 1) {
		t.Fatal("2-rune prompt at cap 1 must be invalid")
	}
}

func TestCreateDisabled(t *testing.T) {
	s, store := newTestService(Config{Enabled: false, PromptMax: 1000, Concurrency: 2})
	_, err := s.Create(context.Background(), 1, "a cat", nil)
	if Code(err) != CodeDisabled {
		t.Fatalf("Create disabled: code = %q, want %q", Code(err), CodeDisabled)
	}
	if !errors.Is(err, ErrDisabled) {
		t.Fatal("Create disabled must return ErrDisabled sentinel")
	}
	if store.RowCount() != 0 || store.LedgerCount() != 0 {
		t.Fatal("disabled Create must not write any row or ledger")
	}
}

func TestCreatePromptValidation(t *testing.T) {
	cases := []struct {
		name   string
		prompt string
	}{
		{"empty", ""},
		{"whitespace only", "   "},
		{"over max", strings.Repeat("a", 1001)},
		{"tab control", "a\tb"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, store := newTestService(enabledConfig(1000, 2))
			_, err := s.Create(context.Background(), 1, c.prompt, nil)
			if Code(err) != CodeValidationFailed {
				t.Fatalf("Create(%q): code = %q, want %q", c.prompt, Code(err), CodeValidationFailed)
			}
			if store.RowCount() != 0 {
				t.Fatalf("Create(%q) must not write any row on validation failure", c.prompt)
			}
		})
	}
}

func TestCreateThreadIDValidation(t *testing.T) {
	bad := []string{"", strings.Repeat("x", 65), "has space", "中文", "a/b"}
	for _, tid := range bad {
		t.Run(tid, func(t *testing.T) {
			s, store := newTestService(enabledConfig(1000, 2))
			_, err := s.Create(context.Background(), 1, "a cat", &tid)
			if Code(err) != CodeValidationFailed {
				t.Fatalf("thread_id %q: code = %q, want %q", tid, Code(err), CodeValidationFailed)
			}
			if store.RowCount() != 0 {
				t.Fatalf("thread_id %q must not write any row", tid)
			}
		})
	}
}

func TestCreateBusy(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	// Seed two queued tasks for user 1 → already at the concurrency cap of 2.
	store.SeedImage(Row{TaskID: 101, UserID: 1, TaskStatus: rawTaskQueued})
	store.SeedImage(Row{TaskID: 102, UserID: 1, TaskStatus: rawTaskProcessing})

	_, err := s.Create(context.Background(), 1, "a cat", nil)
	if Code(err) != CodeBusy {
		t.Fatalf("code = %q, want %q", Code(err), CodeBusy)
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatal("must return ErrBusy sentinel")
	}
	if store.RowCount() != 2 {
		t.Fatalf("busy Create must not insert a row: got %d rows", store.RowCount())
	}
}

func TestCreateNotBusyWhenUnderCap(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SeedImage(Row{TaskID: 101, UserID: 1, TaskStatus: rawTaskQueued}) // 1 active, cap 2

	if _, err := s.Create(context.Background(), 1, "a cat", nil); err != nil {
		t.Fatalf("one active under cap 2 must succeed, got %v", err)
	}
}

func TestCreateQuotaExceeded(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(0) // no remaining quota

	_, err := s.Create(context.Background(), 1, "a cat", nil)
	if Code(err) != CodeQuotaExceeded {
		t.Fatalf("code = %q, want %q", Code(err), CodeQuotaExceeded)
	}
	if store.RowCount() != 0 {
		t.Fatalf("quota-exceeded Create must not write a member image row: got %d", store.RowCount())
	}
}

func TestCreateQuotaExceededRollsBackEnqueue(t *testing.T) {
	// P1 regression: a quota rejection must leave no orphan ai_task row and no
	// charge, even though the enqueue ran before the charge inside the
	// transaction.
	s, store := newTestService(enabledConfig(1000, 2))
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(0)

	if _, err := s.Create(context.Background(), 7, "a cat", nil); Code(err) != CodeQuotaExceeded {
		t.Fatalf("code = %q, want %q", Code(err), CodeQuotaExceeded)
	}
	if _, ok := store.Enqueued(1); ok {
		t.Fatal("quota rejection must roll back the enqueued ai_task row")
	}
	if store.Used(7) != 0 {
		t.Fatalf("quota rejection must not leave a charge: used = %d", store.Used(7))
	}
	if store.LedgerCount() != 0 {
		t.Fatalf("quota rejection must not leave a ledger row: %d", store.LedgerCount())
	}
	if store.RowCount() != 0 {
		t.Fatalf("quota rejection must not leave a member image row: %d", store.RowCount())
	}
}

func TestCreateInsertFailureRollsBackAll(t *testing.T) {
	// P1 regression: an ai_member_image insert failure must roll back the
	// enqueue and the quota charge together, leaving no orphan task and no
	// charged-but-unrecorded quota.
	s, store := newTestService(enabledConfig(1000, 2))
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(10)
	store.InsertErr = errors.New("insert boom")

	if _, err := s.Create(context.Background(), 7, "a cat", nil); err == nil {
		t.Fatal("Create with insert failure must return an error")
	}
	if _, ok := store.Enqueued(1); ok {
		t.Fatal("insert failure must roll back the enqueued ai_task row")
	}
	if store.Used(7) != 0 {
		t.Fatalf("insert failure must roll back the quota charge: used = %d", store.Used(7))
	}
	if store.LedgerCount() != 0 {
		t.Fatalf("insert failure must roll back the ledger row: %d", store.LedgerCount())
	}
	if store.RowCount() != 0 {
		t.Fatalf("insert failure must not leave a member image row: %d", store.RowCount())
	}
}

func TestCreateChargeErrorRollsBackAll(t *testing.T) {
	// A non-business charge failure (repository error) must also roll back the
	// enqueue — the whole Create unit is atomic.
	s, store := newTestService(enabledConfig(1000, 2))
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(10)
	store.ChargeErr = errors.New("charge boom")

	if _, err := s.Create(context.Background(), 7, "a cat", nil); err == nil {
		t.Fatal("Create with charge failure must return an error")
	}
	if _, ok := store.Enqueued(1); ok {
		t.Fatal("charge failure must roll back the enqueued ai_task row")
	}
	if store.RowCount() != 0 {
		t.Fatalf("charge failure must not leave a member image row: %d", store.RowCount())
	}
}

func TestCreateSuccess(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(10)

	task, err := s.Create(context.Background(), 7, "  a cat in space  ", ptr("thread-1"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Enqueue payload: scope/task_kind/prompt_version and thread_id params.
	in, ok := store.Enqueued(task.ID)
	if !ok {
		t.Fatalf("task %d must have an enqueued ai_task row", task.ID)
	}
	if in.Scope != "ai" || in.TaskKind != "member_image" || in.PromptVersion != "v1" {
		t.Fatalf("enqueue meta = %q/%q/%q", in.Scope, in.TaskKind, in.PromptVersion)
	}
	if in.Prompt != "a cat in space" {
		t.Fatalf("enqueue prompt = %q, want trimmed %q", in.Prompt, "a cat in space")
	}
	if in.Params != `{"thread_id":"thread-1"}` {
		t.Fatalf("enqueue params = %q", in.Params)
	}

	// Quota charge: one unit used, one ledger row with the task ref.
	if store.Used(7) != 1 {
		t.Fatalf("used after charge = %d, want 1", store.Used(7))
	}
	if store.LedgerCount() != 1 {
		t.Fatalf("ledger count = %d, want 1", store.LedgerCount())
	}

	// Public view: queued, thread id echoed, no url/error.
	if task.ID != 1 {
		t.Fatalf("task.ID = %d, want 1", task.ID)
	}
	if task.Status != StatusQueued {
		t.Fatalf("task.Status = %q, want %q", task.Status, StatusQueued)
	}
	if task.URL != nil || task.Error != nil {
		t.Fatalf("queued task must have nil url/error, got %v / %v", task.URL, task.Error)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-1" {
		t.Fatalf("task.ThreadID = %v, want thread-1", task.ThreadID)
	}
	if task.CreatedAt == "" {
		t.Fatal("task.CreatedAt must be non-empty")
	}

	// Row persisted with queued status and the returned ledger id.
	row := store.Snapshot(task.ID)
	if row == nil {
		t.Fatal("row must be persisted")
	}
	if row.UserID != 7 || row.LedgerID == 0 || row.TaskStatus != rawTaskQueued {
		t.Fatalf("row = %+v", row)
	}
	if row.ThreadID == nil || *row.ThreadID != "thread-1" {
		t.Fatalf("row.ThreadID = %v", row.ThreadID)
	}
}

func TestCreateNoThreadID(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	task, err := s.Create(context.Background(), 1, "a cat", nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if task.ThreadID != nil {
		t.Fatalf("no thread_id given → ThreadID must be nil, got %v", *task.ThreadID)
	}
	if in, _ := store.Enqueued(task.ID); in.Params != "" {
		t.Fatalf("no thread_id given → empty params, got %q", in.Params)
	}
}

func TestShowNotFoundAndForeign(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SeedImage(Row{TaskID: 1, UserID: 1, TaskStatus: rawTaskQueued})

	if _, err := s.Show(context.Background(), 1, 999); Code(err) != CodeNotFound {
		t.Fatalf("missing id: code = %q, want %q", Code(err), CodeNotFound)
	}
	// Another member's id must also be not_found (no existence leak).
	if _, err := s.Show(context.Background(), 2, 1); Code(err) != CodeNotFound {
		t.Fatalf("foreign id: code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestShowSucceededWithURL(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SeedImage(Row{
		TaskID:     1,
		UserID:     1,
		ThreadID:   ptr("t"),
		TaskStatus: rawTaskDone,
		Result:     `{"annex_id":9,"url":"https://cdn.example/x.png"}`,
	})

	task, err := s.Show(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if task.Status != StatusSucceeded {
		t.Fatalf("Status = %q, want %q", task.Status, StatusSucceeded)
	}
	if task.URL == nil || *task.URL != "https://cdn.example/x.png" {
		t.Fatalf("URL = %v, want the stored url", task.URL)
	}
	if task.Error != nil {
		t.Fatalf("succeeded task must have nil error, got %v", *task.Error)
	}
}

func TestShowSucceededWithoutURL(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SeedImage(Row{TaskID: 1, UserID: 1, TaskStatus: rawTaskDone, Result: ``})

	task, err := s.Show(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if task.URL != nil {
		t.Fatalf("done with no stored result → nil url, got %v", *task.URL)
	}
}

func TestShowFailed(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SeedImage(Row{TaskID: 1, UserID: 1, TaskStatus: rawTaskFailed})

	task, err := s.Show(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if task.Status != StatusFailed {
		t.Fatalf("Status = %q, want %q", task.Status, StatusFailed)
	}
	if task.Error == nil || *task.Error != "generation_failed" {
		t.Fatalf("Error = %v, want generation_failed", task.Error)
	}
	if task.URL != nil {
		t.Fatalf("failed task must have nil url, got %v", *task.URL)
	}
}

func TestStatusesValidation(t *testing.T) {
	s, _ := newTestService(enabledConfig(1000, 2))
	if _, err := s.Statuses(context.Background(), 1, nil); Code(err) != CodeValidationFailed {
		t.Fatalf("empty ids: code = %q, want %q", Code(err), CodeValidationFailed)
	}
	ids := make([]int64, StatusesMax+1)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	if _, err := s.Statuses(context.Background(), 1, ids); Code(err) != CodeValidationFailed {
		t.Fatalf("over-max ids: code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

func TestStatusesOrderDedupAndFilter(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SeedImage(Row{TaskID: 3, UserID: 1, TaskStatus: rawTaskQueued})
	store.SeedImage(Row{TaskID: 1, UserID: 1, TaskStatus: rawTaskDone, Result: `{"annex_id":1,"url":"u1"}`})
	store.SeedImage(Row{TaskID: 2, UserID: 2, TaskStatus: rawTaskDone, Result: `{"annex_id":1,"url":"u2"}`}) // foreign

	// Request [2, 1, 2, 3, 999]: dedup → [2,1,3,999]; foreign 2 and missing 999 omitted.
	tasks, err := s.Statuses(context.Background(), 1, []int64{2, 1, 2, 3, 999})
	if err != nil {
		t.Fatalf("Statuses: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("got %d tasks, want 2 (foreign and missing omitted)", len(tasks))
	}
	if tasks[0].ID != 1 || tasks[1].ID != 3 {
		t.Fatalf("order = [%d %d], want [1 3] (request order after dedup)", tasks[0].ID, tasks[1].ID)
	}
}

func TestRefundOnce(t *testing.T) {
	s, store := newTestService(enabledConfig(1000, 2))
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(10)

	task, err := s.Create(context.Background(), 7, "a cat", nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	ledgerID := store.Snapshot(task.ID).LedgerID
	if ledgerID == 0 {
		t.Fatal("enabled quota must yield a non-zero ledger id")
	}
	if store.Used(7) != 1 {
		t.Fatalf("used after charge = %d, want 1", store.Used(7))
	}

	first, err := s.Refund(context.Background(), task.ID)
	if err != nil || !first {
		t.Fatalf("first refund = %v/%v, want true/nil", first, err)
	}
	if store.Used(7) != 0 {
		t.Fatalf("used after refund = %d, want 0", store.Used(7))
	}
	if !store.LedgerRefunded(ledgerID) {
		t.Fatal("ledger must be marked refunded")
	}

	second, err := s.Refund(context.Background(), task.ID)
	if err != nil || second {
		t.Fatalf("second refund = %v/%v, want false/nil (refund at most once)", second, err)
	}
	if store.Used(7) != 0 {
		t.Fatalf("used after double refund = %d, want 0 (no double add-back)", store.Used(7))
	}
}

func TestRefundMissingOrDisabled(t *testing.T) {
	s, _ := newTestService(enabledConfig(1000, 2))
	// Missing task → ledger 0 → false.
	if got, err := s.Refund(context.Background(), 999); err != nil || got {
		t.Fatalf("missing task refund = %v/%v, want false/nil", got, err)
	}

	// Disabled quota → ledger 0 for a created task.
	s2, _ := newTestService(enabledConfig(1000, 2)) // quota disabled by default
	task, err := s2.Create(context.Background(), 1, "a cat", nil)
	if err != nil {
		t.Fatalf("Create (quota disabled): %v", err)
	}
	if got, err := s2.Refund(context.Background(), task.ID); err != nil || got {
		t.Fatalf("disabled-quota refund = %v/%v, want false/nil", got, err)
	}
}

func TestCreatedAtRFC3339(t *testing.T) {
	s, _ := newTestService(enabledConfig(1000, 2))
	// fixedNow = 2026-12-16T10:30:00Z → site (UTC+8) 18:30.
	task, err := s.Create(context.Background(), 1, "a cat", nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := "2026-12-16T18:30:00+08:00"
	if task.CreatedAt != want {
		t.Fatalf("CreatedAt = %q, want %q", task.CreatedAt, want)
	}
}

func TestMapStatus(t *testing.T) {
	cases := map[int8]Status{
		rawTaskQueued:     StatusQueued,
		rawTaskProcessing: StatusRunning,
		rawTaskDone:       StatusSucceeded,
		rawTaskFailed:     StatusFailed,
		9:                 StatusFailed, // unknown → failed (v11 default)
	}
	for raw, want := range cases {
		if got := mapStatus(raw); got != want {
			t.Fatalf("mapStatus(%d) = %q, want %q", raw, got, want)
		}
	}
}

func TestStoredResult(t *testing.T) {
	if _, ok := storedResult(""); ok {
		t.Fatal("empty result must not be ok")
	}
	if _, ok := storedResult("not json"); ok {
		t.Fatal("non-JSON result must not be ok")
	}
	if _, ok := storedResult(`{"annex_id":1}`); ok {
		t.Fatal("missing url must not be ok")
	}
	if _, ok := storedResult(`{"url":"u"}`); ok {
		t.Fatal("missing annex_id must not be ok")
	}
	u, ok := storedResult(`{"annex_id":1,"url":"https://x/y.png"}`)
	if !ok || u != "https://x/y.png" {
		t.Fatalf("storedResult = %q/%v", u, ok)
	}
}
