package task

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// aiTaskDDL is the minimal synthetic ai_task schema for the GormRepository
// regression tests, mirroring the v11 column shapes (migration
// 20260920000601_create_ai_task_table.php plus the scope / system_prompt /
// task_kind / params / result alters). All data is synthetic; the file lives in
// t.TempDir(). `_txlock=immediate` acquires the write lock at BEGIN and
// busy_timeout makes concurrent writers wait instead of failing — the closest
// SQLite analogue to MySQL row locking — so the conditional UPDATE genuinely
// serializes racing claims.
var aiTaskDDL = []string{
	`CREATE TABLE ai_task (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		status INTEGER NOT NULL DEFAULT 0,
		scope TEXT NOT NULL DEFAULT 'ai',
		driver TEXT NOT NULL,
		model TEXT NOT NULL,
		prompt TEXT NOT NULL,
		prompt_version TEXT NOT NULL,
		max_output_tokens INTEGER NOT NULL DEFAULT 0,
		context TEXT,
		system_prompt TEXT,
		task_kind TEXT NOT NULL DEFAULT '',
		params TEXT,
		attempts INTEGER NOT NULL DEFAULT 0,
		output TEXT,
		output_tokens INTEGER,
		cost_cents INTEGER,
		error TEXT,
		result TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
}

func newGormRepo(t *testing.T) *GormRepository {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ai_task.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, stmt := range aiTaskDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	r := NewGormRepository(db)
	r.SetNow(fixedClockNow(2026, 12, 15, 10, 0, 0))
	return r
}

func TestGormInsertFindRoundTrip(t *testing.T) {
	repo := newGormRepo(t)
	id, err := repo.Insert(context.Background(), EnqueueInput{
		Prompt: "hello", PromptVersion: "v1", Scope: "ai", Driver: "openai_compatible",
		Model: "m1", MaxOutputTokens: 100, Context: "c", SystemPrompt: "sys", TaskKind: "theme_a", Params: `{"a":1}`,
	})
	if err != nil {
		t.Fatalf("Insert() error = %v", err)
	}
	row, ok, err := repo.Find(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("Find() = (%v, %v, %v), want found", row, ok, err)
	}
	if row.Status != StatusQueued || row.Attempts != 0 {
		t.Fatalf("status=%d attempts=%d, want queued/0", row.Status, row.Attempts)
	}
	if row.Prompt != "hello" || row.Driver != "openai_compatible" || row.Model != "m1" {
		t.Fatalf("row = %+v", row)
	}
	if row.Context != "c" || row.SystemPrompt != "sys" || row.TaskKind != "theme_a" || row.Params != `{"a":1}` {
		t.Fatalf("nullable columns = %+v", row)
	}
	if row.Output != "" || row.Result != "" || row.Error != "" {
		t.Fatalf("unset columns must be empty: %+v", row)
	}
	if row.CreatedAt != "2026-12-15 10:00:00" {
		t.Fatalf("created_at=%q", row.CreatedAt)
	}

	// A missing id returns found=false.
	if _, ok, _ := repo.Find(context.Background(), id+999); ok {
		t.Fatal("Find(missing) must return found=false")
	}
}

func TestGormConditionalTransitions(t *testing.T) {
	repo := newGormRepo(t)
	id, _ := repo.Insert(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1", Driver: "d", Model: "m"})

	// MarkDone on a queued row must not match (guard status=1).
	ok, err := repo.MarkDone(context.Background(), id, DoneInput{Output: "x"})
	if err != nil || ok {
		t.Fatalf("MarkDone(queued) = (%v, %v), want (false, nil)", ok, err)
	}

	// Claim: queued→processing.
	ok, err = repo.MarkProcessing(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("MarkProcessing(queued) = (%v, %v), want (true, nil)", ok, err)
	}
	// A second claim must not match.
	ok, _ = repo.MarkProcessing(context.Background(), id)
	if ok {
		t.Fatal("second MarkProcessing must not match")
	}

	// Complete with a post-processing result in the same UPDATE.
	res := "applied"
	ok, err = repo.MarkDone(context.Background(), id, DoneInput{Output: "ok", OutputTokens: 7, CostCents: 14, Result: &res})
	if err != nil || !ok {
		t.Fatalf("MarkDone(processing) = (%v, %v), want (true, nil)", ok, err)
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != StatusDone || row.Output != "ok" || row.OutputTokens != 7 || row.CostCents != 14 || row.Result != "applied" {
		t.Fatalf("row after MarkDone = %+v", row)
	}

	// Terminal transitions are silent no-ops.
	ok, _ = repo.MarkDone(context.Background(), id, DoneInput{Output: "late"})
	if ok {
		t.Fatal("MarkDone(done) must not match")
	}
	ok, _ = repo.MarkFailed(context.Background(), id, "late")
	if ok {
		t.Fatal("MarkFailed(done) must not match")
	}
	row, _, _ = repo.Find(context.Background(), id)
	if row.Status != StatusDone || row.Output != "ok" || row.Error != "" {
		t.Fatalf("terminal row mutated: %+v", row)
	}
}

func TestGormMarkFailedAndTransientError(t *testing.T) {
	repo := newGormRepo(t)
	id, _ := repo.Insert(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1", Driver: "d", Model: "m"})

	// MarkFailed on a queued row must not match (guard status=1).
	if ok, _ := repo.MarkFailed(context.Background(), id, "early"); ok {
		t.Fatal("MarkFailed(queued) must not match")
	}

	_, _ = repo.MarkProcessing(context.Background(), id)

	// Transient error: stays processing, attempts increments.
	if err := repo.RecordTransientError(context.Background(), id, "timeout: slow"); err != nil {
		t.Fatalf("RecordTransientError() error = %v", err)
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != StatusProcessing || row.Attempts != 1 || row.Error != "timeout: slow" {
		t.Fatalf("row after transient error = %+v", row)
	}

	// Final failure.
	if ok, _ := repo.MarkFailed(context.Background(), id, "timeout: slow"); !ok {
		t.Fatal("MarkFailed(processing) must match")
	}
	row, _, _ = repo.Find(context.Background(), id)
	if row.Status != StatusFailed || row.Error != "timeout: slow" {
		t.Fatalf("row after MarkFailed = %+v", row)
	}
}

func TestGormConcurrentClaim(t *testing.T) {
	repo := newGormRepo(t)
	id, _ := repo.Insert(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1", Driver: "d", Model: "m"})

	const n = 2
	var wg sync.WaitGroup
	results := make(chan bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := repo.MarkProcessing(context.Background(), id)
			if err != nil {
				t.Errorf("MarkProcessing() error = %v", err)
				return
			}
			results <- ok
		}()
	}
	wg.Wait()
	close(results)

	winners := 0
	for ok := range results {
		if ok {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("winners = %d, want exactly 1 (conditional update mutex)", winners)
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != StatusProcessing {
		t.Fatalf("status=%d, want processing", row.Status)
	}
}

// TestGormConcurrentDeliver runs the full Deliver flow over two racing workers
// against real SQL: exactly one worker drives the executor to completion and
// the task ends done.
func TestGormConcurrentDeliver(t *testing.T) {
	repo := newGormRepo(t)
	exec := &fakeExec{result: Result{Text: "ok", OutputTokens: 3}}
	svc := New(repo, exec)
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1", Driver: "d", Model: "m"})

	const n = 2
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- svc.Deliver(context.Background(), id)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Deliver() error = %v", err)
		}
	}

	if exec.callCount() != 1 {
		t.Fatalf("executor calls = %d, want 1", exec.callCount())
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != StatusDone {
		t.Fatalf("status=%d, want done", row.Status)
	}
}

func TestGormConcurrentRetryClaim(t *testing.T) {
	repo := newGormRepo(t)
	exec := &fakeExec{result: Result{Text: "ok", OutputTokens: 3}}
	exec.errFn = func(call int) error {
		if call == 1 {
			return &NetworkError{Kind: KindTimeout, Err: errors.New("slow")}
		}
		return nil
	}
	svc := New(repo, exec)
	id, _ := svc.Enqueue(context.Background(), EnqueueInput{Prompt: "p", PromptVersion: "v1", Driver: "d", Model: "m"})

	var re *RetryableError
	if err := svc.Deliver(context.Background(), id); !errors.As(err, &re) {
		t.Fatalf("first Deliver err = %v, want *RetryableError", err)
	}

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- svc.Deliver(context.Background(), id)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("retry Deliver error = %v", err)
		}
	}
	if got := exec.callCount(); got != 2 {
		t.Fatalf("executor calls = %d, want exactly 2 (first + one retry winner)", got)
	}
	row, _, _ := repo.Find(context.Background(), id)
	if row.Status != StatusDone {
		t.Fatalf("status=%d, want done", row.Status)
	}
}
