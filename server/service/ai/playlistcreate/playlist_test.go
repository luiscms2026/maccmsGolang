package playlistcreate

import (
	"context"
	"strings"
	"testing"
	"time"
)

// fixedNow is a deterministic clock for timestamp assertions.
var fixedNow = func() time.Time {
	return time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)
}

// newSvc builds a Service over a MemoryStore with the given config on a fixed
// clock (both the service's created_at clock and the store's stale-threshold
// clock).
func newSvc(store *MemoryStore, cfg Config) *Service {
	store.Now = fixedNow
	s := New(store, func() Config { return cfg })
	s.SetNow(fixedNow)
	return s
}

func enabledCfg() Config { return Config{Enabled: true, MaxItems: 20, Concurrency: 3} }

// seedQueued seeds a fresh queued row owned by userID (updated_at within the
// lease) so it counts toward the member's concurrency.
func seedQueued(store *MemoryStore, userID, taskID int64) {
	store.SeedPlaylist(Row{
		TaskID:        taskID,
		UserID:        userID,
		Mode:          ModeText,
		Theme:         "既有片单",
		TypeIDs:       `[]`,
		ItemCount:     12,
		TaskStatus:    rawTaskQueued,
		TaskUpdatedAt: fixedNow().In(siteLocation).Format(DateTimeLayout),
	})
}

func TestCreateDisabledZeroSideEffects(t *testing.T) {
	store := NewMemoryStore()
	store.SetQuotaEnabled(true)
	svc := newSvc(store, Config{Enabled: false, MaxItems: 20, Concurrency: 3})

	_, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻", TypeIDs: []int64{3}})
	if Code(err) != CodeDisabled {
		t.Fatalf("Create error = %v, want ai_playlist_disabled", err)
	}
	// Zero side effects: no row, no ledger, no enqueued ai_task, no quota used.
	if store.RowCount() != 0 || store.LedgerCount() != 0 || store.EnqueuedCount() != 0 || store.Used(7) != 0 {
		t.Fatalf("disabled create wrote side effects: rows=%d ledgers=%d enqueued=%d used=%d",
			store.RowCount(), store.LedgerCount(), store.EnqueuedCount(), store.Used(7))
	}
}

func TestCreateBusy(t *testing.T) {
	store := NewMemoryStore()
	seedQueued(store, 7, 1)
	seedQueued(store, 7, 2)

	// Concurrency = 2, member already holds 2 fresh queued tasks → busy.
	svc := newSvc(store, Config{Enabled: true, MaxItems: 20, Concurrency: 2})
	_, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻"})
	if Code(err) != CodeBusy {
		t.Fatalf("Create error = %v, want ai_playlist_busy", err)
	}
	if store.RowCount() != 2 || store.EnqueuedCount() != 0 || store.LedgerCount() != 0 {
		t.Fatalf("busy create wrote side effects: rows=%d enqueued=%d ledgers=%d",
			store.RowCount(), store.EnqueuedCount(), store.LedgerCount())
	}
}

func TestCreateQuotaExceededNoRowNoCharge(t *testing.T) {
	store := NewMemoryStore()
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(1)

	svc := newSvc(store, Config{Enabled: true, MaxItems: 20, Concurrency: 5})

	// First create succeeds and consumes the only quota unit.
	if _, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻", TypeIDs: []int64{3}}); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	if store.RowCount() != 1 || store.LedgerCount() != 1 || store.Used(7) != 1 || store.EnqueuedCount() != 1 {
		t.Fatalf("first create state wrong: rows=%d ledgers=%d used=%d enqueued=%d",
			store.RowCount(), store.LedgerCount(), store.Used(7), store.EnqueuedCount())
	}

	// Second create: quota exhausted → 429, and the whole transaction rolls back
	// (no new row, no new ledger, no orphan ai_task).
	_, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "喜剧"})
	if Code(err) != CodeQuotaExceeded {
		t.Fatalf("second Create error = %v, want ai_member_quota_exceeded", err)
	}
	if store.RowCount() != 1 || store.LedgerCount() != 1 || store.Used(7) != 1 || store.EnqueuedCount() != 1 {
		t.Fatalf("quota-exceeded create leaked side effects: rows=%d ledgers=%d used=%d enqueued=%d",
			store.RowCount(), store.LedgerCount(), store.Used(7), store.EnqueuedCount())
	}
}

func TestCreateSuccess(t *testing.T) {
	store := NewMemoryStore()
	store.SetQuotaEnabled(true)
	store.SetQuotaLimit(5)

	svc := newSvc(store, enabledCfg())
	got, err := svc.Create(context.Background(), CreateInput{
		UserID:  7,
		Theme:   "  找部科幻片  ",
		Count:   intPtr(4),
		TypeIDs: []int64{3, 5},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Public view: queued, stage understand, trimmed theme, text mode, count 4.
	if got.Status != StatusQueued {
		t.Fatalf("status = %q, want queued", got.Status)
	}
	if got.Stage == nil || *got.Stage != StageUnderstand {
		t.Fatalf("stage = %v, want understand", got.Stage)
	}
	if got.Mode != ModeText || got.Theme != "找部科幻片" || got.Count != 4 {
		t.Fatalf("view = %+v, want text/找部科幻片/4", got)
	}
	if len(got.TypeIDs) != 2 || got.TypeIDs[0] != 3 || got.TypeIDs[1] != 5 {
		t.Fatalf("type_ids = %v, want [3 5]", got.TypeIDs)
	}

	// One ai_playlist row, one quota ledger, one enqueued ai_task, one unit used.
	if store.RowCount() != 1 || store.LedgerCount() != 1 || store.Used(7) != 1 || store.EnqueuedCount() != 1 {
		t.Fatalf("state: rows=%d ledgers=%d used=%d enqueued=%d",
			store.RowCount(), store.LedgerCount(), store.Used(7), store.EnqueuedCount())
	}

	// The stored row carries the exact insert columns.
	row := store.Snapshot(got.ID)
	if row == nil {
		t.Fatal("created row not found")
	}
	if row.Mode != ModeText || row.Theme != "找部科幻片" || row.ItemCount != 4 || row.TypeIDs != "[3,5]" {
		t.Fatalf("row = %+v, want text/找部科幻片/4/[3,5]", row)
	}
	if row.Stage == nil || *row.Stage != StageUnderstand {
		t.Fatalf("row stage = %v, want understand", row.Stage)
	}
	if row.LedgerID <= 0 {
		t.Fatalf("ledger_id = %d, want > 0", row.LedgerID)
	}

	// The enqueued ai_task input mirrors v11 enqueueWithoutTaskJob.
	in, ok := store.Enqueued(got.ID)
	if !ok {
		t.Fatal("enqueued ai_task not recorded")
	}
	if in.Prompt != "找部科幻片" || in.Scope != scopeAI || in.TaskKind != taskKindMemberPlaylist || in.PromptVersion != promptVersion {
		t.Fatalf("enqueue input = %+v, want prompt=找部科幻片 scope=ai kind=member_playlist version=v1", in)
	}
}

func TestCreateImageMode(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store, enabledCfg())

	got, err := svc.Create(context.Background(), CreateInput{UserID: 7, AnnexID: 9, TypeIDs: []int64{3}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Mode != ModeImage || got.Theme != "" {
		t.Fatalf("view = %+v, want image mode with empty theme", got)
	}

	row := store.Snapshot(got.ID)
	if row == nil || row.Mode != ModeImage || row.AnnexID != 9 {
		t.Fatalf("row = %+v, want image/annex 9", row)
	}
	// Empty theme in image mode → the ai_task prompt is the "[image]" sentinel.
	in, ok := store.Enqueued(got.ID)
	if !ok || in.Prompt != imagePrompt {
		t.Fatalf("enqueue prompt = %v, want %q", in, imagePrompt)
	}
}

func TestCreateValidation(t *testing.T) {
	cases := map[string]CreateInput{
		"empty theme text mode": {UserID: 7, Theme: "   "},
		"theme too long":        {UserID: 7, Theme: strings.Repeat("片", ThemeMax+1)},
		"theme disallowed char": {UserID: 7, Theme: "科幻\u2028片"},
		"count zero":            {UserID: 7, Theme: "科幻", Count: intPtr(0)},
		"count negative":        {UserID: 7, Theme: "科幻", Count: intPtr(-1)},
		"count over max":        {UserID: 7, Theme: "科幻", Count: intPtr(21)},
		"type_ids too many":     {UserID: 7, Theme: "科幻", TypeIDs: seq(TypeIDsMax + 1)},
		"type_ids non-positive": {UserID: 7, Theme: "科幻", TypeIDs: []int64{3, 0}},
		"type_ids negative":     {UserID: 7, Theme: "科幻", TypeIDs: []int64{-1}},
	}

	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			store := NewMemoryStore()
			svc := newSvc(store, enabledCfg())
			_, err := svc.Create(context.Background(), in)
			if Code(err) != CodeValidationFailed {
				t.Fatalf("Create error = %v, want validation_failed", err)
			}
			if store.RowCount() != 0 || store.EnqueuedCount() != 0 || store.LedgerCount() != 0 {
				t.Fatalf("validation failure leaked side effects: rows=%d enqueued=%d ledgers=%d",
					store.RowCount(), store.EnqueuedCount(), store.LedgerCount())
			}
		})
	}
}

func TestCreateDedupesTypeIDs(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store, enabledCfg())

	got, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻", TypeIDs: []int64{3, 5, 3, 5}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(got.TypeIDs) != 2 || got.TypeIDs[0] != 3 || got.TypeIDs[1] != 5 {
		t.Fatalf("type_ids = %v, want [3 5]", got.TypeIDs)
	}
	row := store.Snapshot(got.ID)
	if row == nil || row.TypeIDs != "[3,5]" {
		t.Fatalf("stored type_ids = %v, want [3,5]", row)
	}
}

func TestCreateDefaultCount(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store, enabledCfg())

	got, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Count != DefaultCount {
		t.Fatalf("default count = %d, want %d", got.Count, DefaultCount)
	}

	// A lower max_items clamps the default count to min(12, max).
	store2 := NewMemoryStore()
	svc2 := newSvc(store2, Config{Enabled: true, MaxItems: 8, Concurrency: 3})
	got2, err := svc2.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got2.Count != 8 {
		t.Fatalf("clamped default count = %d, want 8", got2.Count)
	}
}

func TestCreateStaleQueuedNotCounted(t *testing.T) {
	store := NewMemoryStore()
	// A stale queued task (updated_at well past the lease) must not pin the
	// member's concurrency.
	store.SeedPlaylist(Row{
		TaskID:        1,
		UserID:        7,
		Mode:          ModeText,
		Theme:         "旧片单",
		TypeIDs:       `[]`,
		ItemCount:     12,
		TaskStatus:    rawTaskQueued,
		TaskUpdatedAt: "2026-12-16 17:00:00", // > 600s before fixedNow in site tz
	})

	svc := newSvc(store, Config{Enabled: true, MaxItems: 20, Concurrency: 1})
	if _, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "新片单"}); err != nil {
		t.Fatalf("Create with only stale queued active: %v", err)
	}
	if store.RowCount() != 2 {
		t.Fatalf("rows = %d, want 2 (stale kept + new created)", store.RowCount())
	}
}

func TestCreateRollbackOnInsertFailure(t *testing.T) {
	store := NewMemoryStore()
	store.SetQuotaEnabled(true)
	store.InsertErr = &Error{Code: "insert_failed"}

	svc := newSvc(store, enabledCfg())
	_, err := svc.Create(context.Background(), CreateInput{UserID: 7, Theme: "科幻"})
	if err == nil {
		t.Fatal("Create with insert failure must return an error")
	}
	// The enqueue and charge rolled back with the insert.
	if store.RowCount() != 0 || store.EnqueuedCount() != 0 || store.LedgerCount() != 0 || store.Used(7) != 0 {
		t.Fatalf("insert failure leaked side effects: rows=%d enqueued=%d ledgers=%d used=%d",
			store.RowCount(), store.EnqueuedCount(), store.LedgerCount(), store.Used(7))
	}
}

func intPtr(n int) *int { return &n }

func seq(n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = int64(i + 1)
	}
	return out
}
