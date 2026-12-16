package contentgen

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
)

// failingBudgetStore emulates a Valkey outage for the budget counter (fail
// closed): every read/write returns an error.
type failingBudgetStore struct{}

func (failingBudgetStore) IncrBy(context.Context, string, int64, time.Duration) (int64, error) {
	return 0, errors.New("valkey down")
}
func (failingBudgetStore) Get(context.Context, string) (int64, bool, error) {
	return 0, false, errors.New("valkey down")
}

// ───────────────────── test wiring ─────────────────────

// contentConfig returns a resolved ai_content channel with synthetic credentials
// (never a real endpoint/secret).
func contentConfig() ConfigProvider {
	return func() Config {
		return Config{
			Driver:          driver.DriverOpenAICompatible,
			Endpoint:        "https://example.invalid/v1/chat/completions",
			Secret:          "sk-test-synthetic-secret",
			Model:           "gpt-4o-mini",
			TimeoutSeconds:  30,
			MaxOutputTokens: 800,
			BatchSize:       20,
		}
	}
}

// budgetConfig returns an ai_content budget with the given daily call limit and
// generous spend/output ceilings so only the call count matters in most tests.
func budgetConfig(dailyCallLimit int) budget.ConfigProvider {
	return func(scope string) budget.Config {
		return budget.Config{
			MaxOutputTokens:            256,
			MaxTokens:                  800,
			DailyCallLimit:             dailyCallLimit,
			DailySpendLimitCents:       100000,
			CostPer1kOutputTokensCents: 10,
		}
	}
}

// wired is the fully wired test fixture: the service plus the ai_task
// repository, the budget guard and the fake driver for assertions.
type wired struct {
	svc    *Service
	repo   *task.MemoryRepository
	budget *budget.Service
	driver *driver.FakeDriver
	store  *MemoryStore
}

func newWired(t *testing.T, dailyCallLimit int, fake driver.Driver) *wired {
	t.Helper()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil) // Enqueue only; the Executor is unused
	bdg := budget.New(budget.NewMemoryStore(), budgetConfig(dailyCallLimit), nil)
	store := NewMemoryStore()
	if fake == nil {
		fake = &driver.FakeDriver{}
	}
	svc := New(nil, contentConfig(), jobs, repo, bdg, fake, store)
	return &wired{svc: svc, repo: repo, budget: bdg, driver: fake.(*driver.FakeDriver), store: store}
}

func jsonModelText() string {
	return `{"description":"A lone astronaut drifts through a wormhole.","tags":["sci-fi","space"],"seo_title":"Interstellar (2014)"}`
}

// ───────────────────── TestD14 / G06 acceptance ─────────────────────

// TestD14 is the domain acceptance entry for the D14 AI content synchronous
// generation slice (docs/AGENTS.md TestDxx). G06 covers the two required
// behaviours: (1) at/over the daily call ceiling generate returns 429
// ai_daily_quota_exceeded without calling the model, and (2) when enabled a
// generate returns the three suggestions (description/tags/seo_title) while the
// content table is never written.
func TestD14(t *testing.T) {
	ctx := context.Background()

	t.Run("G06/generate_over_daily_call_budget_returns_429_without_model_call", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText(), OutputTokens: 42}}
		w := newWired(t, 1, fake)

		// First call (content_id=0, no task row) succeeds: budget count 1.
		first, err := w.svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
		if err != nil {
			t.Fatalf("first Generate() error = %v, want nil", err)
		}
		if first.Description == "" || len(first.Tags) == 0 || first.SeoTitle == "" {
			t.Fatalf("first Generate() = %+v, want three suggestions", first)
		}
		if len(fake.Calls) != 1 {
			t.Fatalf("model calls after first = %d, want 1", len(fake.Calls))
		}

		// Second call is over the ceiling: 429 and the model is NOT called.
		_, err = w.svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
		if err == nil {
			t.Fatalf("second Generate() error = nil, want ai_daily_quota_exceeded")
		}
		if Code(err) != CodeDailyQuotaExceeded {
			t.Fatalf("second Generate() code = %q, want %q", Code(err), CodeDailyQuotaExceeded)
		}
		if len(fake.Calls) != 1 {
			t.Fatalf("model calls after over-budget = %d, want still 1 (model not called)", len(fake.Calls))
		}
	})

	t.Run("G06/enabled_generate_returns_three_suggestions_with_zero_content_writes", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText(), OutputTokens: 42}}
		w := newWired(t, 1000, fake)

		// Seed a video row; the service must read (batch) but never write it.
		w.store.SeedRow(ContentTypeVideo, 123, RowData{
			"title": "Interstellar", "type": "Sci-Fi", "year": "2014",
			"area": "USA", "actor": "McConaughey", "director": "Nolan",
		})
		before := w.store.Snapshot()

		res, err := w.svc.Generate(ctx, 7, ContentTypeVideo, 123, "", map[string]string{"title": "Interstellar"})
		if err != nil {
			t.Fatalf("Generate() error = %v, want nil (200)", err)
		}
		if res.Description != "A lone astronaut drifts through a wormhole." {
			t.Fatalf("description = %q", res.Description)
		}
		if len(res.Tags) != 2 || res.Tags[0] != "sci-fi" || res.Tags[1] != "space" {
			t.Fatalf("tags = %v, want [sci-fi space]", res.Tags)
		}
		if res.SeoTitle != "Interstellar (2014)" {
			t.Fatalf("seo_title = %q", res.SeoTitle)
		}
		if res.TaskID == nil || *res.TaskID == 0 {
			t.Fatalf("task_id = %v, want a recorded task id", res.TaskID)
		}

		// The content table is untouched.
		after := w.store.Snapshot()
		if len(after) != len(before) {
			t.Fatalf("content rows changed: before=%d after=%d", len(before), len(after))
		}
		for k, v := range before {
			if got, ok := after[k]; !ok || !rowDataEqual(got, v) {
				t.Fatalf("content row %+v changed: %v → %v", k, v, got)
			}
		}

		// The ai_task row exists and reached done, scope=ai_content.
		row, found, err := w.repo.Find(ctx, *res.TaskID)
		if err != nil || !found {
			t.Fatalf("task row %d not found (found=%v err=%v)", *res.TaskID, found, err)
		}
		if row.Status != task.StatusDone {
			t.Fatalf("task status = %s, want done", row.Status.String())
		}
		if row.Scope != ScopeAIContent {
			t.Fatalf("task scope = %q, want %q", row.Scope, ScopeAIContent)
		}
		if strings.TrimSpace(row.Output) == "" {
			t.Fatalf("task output empty, want the parsed JSON result")
		}
	})
}

func rowDataEqual(a, b RowData) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// ───────────────────── error branches ─────────────────────

func TestGenerateNoKeyReturns422(t *testing.T) {
	ctx := context.Background()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(budget.NewMemoryStore(), budgetConfig(1000), nil)
	svc := New(nil, func() Config { return Config{} }, jobs, repo, bdg, &driver.FakeDriver{}, NewMemoryStore())

	_, err := svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
	if Code(err) != CodeAssistantNoKey {
		t.Fatalf("code = %q, want %q (err=%v)", Code(err), CodeAssistantNoKey, err)
	}
}

func TestGenerateUpstreamFailureReturns502(t *testing.T) {
	ctx := context.Background()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(budget.NewMemoryStore(), budgetConfig(1000), nil)
	fake := &driver.FakeDriver{Err: &driver.NetworkError{Kind: driver.KindServerError, StatusCode: 500}}
	svc := New(nil, contentConfig(), jobs, repo, bdg, fake, NewMemoryStore())

	_, err := svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
	if Code(err) != CodeAssistantUpstreamFailed {
		t.Fatalf("code = %q, want %q (err=%v)", Code(err), CodeAssistantUpstreamFailed, err)
	}
}

func TestGenerateRateLimitReturns429(t *testing.T) {
	ctx := context.Background()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(budget.NewMemoryStore(), budgetConfig(1000), nil)
	svc := New(fakeRateLimiter{err: ErrTooManyRequests}, contentConfig(), jobs, repo, bdg, &driver.FakeDriver{}, NewMemoryStore())

	_, err := svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want %q (err=%v)", Code(err), CodeTooManyRequests, err)
	}
}

// TestGenerateTestEnvironmentBlockedIsRethrown proves the production driver's
// test-environment guard is surfaced unchanged (not flattened into
// assistant_upstream_failed): a real outbound call can never be made from a
// test that forgot to replace the driver binding.
func TestGenerateTestEnvironmentBlockedIsRethrown(t *testing.T) {
	ctx := context.Background()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(budget.NewMemoryStore(), budgetConfig(1000), nil)
	fake := &driver.FakeDriver{Err: driver.ErrTestEnvironmentBlocked}
	svc := New(nil, contentConfig(), jobs, repo, bdg, fake, NewMemoryStore())

	_, err := svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
	if !errors.Is(err, driver.ErrTestEnvironmentBlocked) {
		t.Fatalf("err = %v, want driver.ErrTestEnvironmentBlocked rethrown", err)
	}
	if Code(err) == CodeAssistantUpstreamFailed {
		t.Fatalf("code = %q, must NOT be assistant_upstream_failed", Code(err))
	}
}

// TestGenerateBudgetValkeyDownFailsClosed503 proves the budget counter failing
// (Valkey unavailable) fails closed to dependency_unavailable rather than
// proceeding to the model.
func TestGenerateBudgetValkeyDownFailsClosed503(t *testing.T) {
	ctx := context.Background()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(failingBudgetStore{}, budgetConfig(1000), nil)
	fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText()}}
	svc := New(nil, contentConfig(), jobs, repo, bdg, fake, NewMemoryStore())

	_, err := svc.Generate(ctx, 7, ContentTypeVideo, 0, "Interstellar", map[string]string{"title": "Interstellar"})
	if Code(err) != CodeDependencyUnavailable {
		t.Fatalf("code = %q, want %q (err=%v)", Code(err), CodeDependencyUnavailable, err)
	}
	if len(fake.Calls) != 0 {
		t.Fatalf("model calls = %d, want 0 (fail closed before the call)", len(fake.Calls))
	}
}

func TestGenerateInvalidContentTypeReturns422(t *testing.T) {
	ctx := context.Background()
	w := newWired(t, 1000, nil)
	_, err := w.svc.Generate(ctx, 7, "actor", 0, "X", map[string]string{"title": "X"})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

// ───────────────────── batch ─────────────────────

func TestBatchGeneratesEachItemAndNeverWritesContent(t *testing.T) {
	ctx := context.Background()
	fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText(), OutputTokens: 42}}
	w := newWired(t, 1000, fake)

	w.store.SeedRow(ContentTypeVideo, 1, RowData{"title": "Film A", "type": "Sci-Fi"})
	w.store.SeedRow(ContentTypeVideo, 2, RowData{"title": "Film B", "type": "Drama"})
	before := w.store.Snapshot()

	res, err := w.svc.Batch(ctx, 7, ContentTypeVideo, []int64{1, 2, 999})
	if err != nil {
		t.Fatalf("Batch() error = %v", err)
	}
	if res.Processed != 2 || res.Succeeded != 2 {
		t.Fatalf("processed=%d succeeded=%d, want 2/2", res.Processed, res.Succeeded)
	}
	if len(res.Items) != 2 {
		t.Fatalf("items = %d, want 2 (missing id 999 skipped)", len(res.Items))
	}
	for _, it := range res.Items {
		if !it.Success || it.Result == nil || it.TaskID == nil {
			t.Fatalf("item %+v: want success with result and task_id", it)
		}
	}

	after := w.store.Snapshot()
	if len(after) != len(before) {
		t.Fatalf("content rows changed after batch: %d → %d", len(before), len(after))
	}
}

func TestBatchOverBudgetAbortsRemaining(t *testing.T) {
	ctx := context.Background()
	fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText(), OutputTokens: 42}}
	// Daily call limit 2: two items open tasks (counts 1 and 2), the third aborts.
	w := newWired(t, 2, fake)

	w.store.SeedRow(ContentTypeVideo, 1, RowData{"title": "A", "type": "X"})
	w.store.SeedRow(ContentTypeVideo, 2, RowData{"title": "B", "type": "X"})
	w.store.SeedRow(ContentTypeVideo, 3, RowData{"title": "C", "type": "X"})

	_, err := w.svc.Batch(ctx, 7, ContentTypeVideo, []int64{1, 2, 3})
	if Code(err) != CodeDailyQuotaExceeded {
		t.Fatalf("code = %q, want %q (err=%v)", Code(err), CodeDailyQuotaExceeded, err)
	}
}

// ───────────────────── models ─────────────────────

func TestModels(t *testing.T) {
	w := newWired(t, 1000, nil)
	items, err := w.svc.Models("openai")
	if err != nil || len(items) != 4 {
		t.Fatalf("Models(openai) = (%d, %v), want 4 items", len(items), err)
	}
	if items[0].ID != "gpt-4o" {
		t.Fatalf("first model id = %q, want gpt-4o", items[0].ID)
	}

	if _, err := w.svc.Models("unknown"); Code(err) != CodeValidationFailed {
		t.Fatalf("Models(unknown) code = %q, want validation_failed", Code(err))
	}
}

// ───────────────────── test channel probe ─────────────────────

func TestTestChannel(t *testing.T) {
	ctx := context.Background()

	t.Run("not_configured", func(t *testing.T) {
		repo := task.NewMemoryRepository()
		jobs := task.New(repo, nil)
		bdg := budget.New(budget.NewMemoryStore(), budgetConfig(1000), nil)
		svc := New(nil, func() Config { return Config{} }, jobs, repo, bdg, &driver.FakeDriver{}, NewMemoryStore())

		res, err := svc.Test(ctx, 7)
		if err != nil {
			t.Fatalf("Test() error = %v", err)
		}
		if res.OK || res.Reason != "not_configured" {
			t.Fatalf("Test() = %+v, want ok=false reason=not_configured", res)
		}
	})

	t.Run("ok_when_model_returns_text", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: "OK"}}
		w := newWired(t, 1000, fake)
		res, err := w.svc.Test(ctx, 7)
		if err != nil {
			t.Fatalf("Test() error = %v", err)
		}
		if !res.OK || res.Reason != "" {
			t.Fatalf("Test() = %+v, want ok=true", res)
		}
		if len(fake.Calls) != 1 || fake.Calls[0].Prompt != TestPrompt {
			t.Fatalf("driver call = %+v, want one call with the probe prompt", fake.Calls)
		}
	})

	t.Run("invalid_response_when_empty_text", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: ""}}
		w := newWired(t, 1000, fake)
		res, err := w.svc.Test(ctx, 7)
		if err != nil {
			t.Fatalf("Test() error = %v", err)
		}
		if res.OK || res.Reason != "invalid_response" {
			t.Fatalf("Test() = %+v, want reason=invalid_response", res)
		}
	})
}

// ───────────────────── task status ─────────────────────

func TestTaskStatus(t *testing.T) {
	ctx := context.Background()

	t.Run("done_task_returns_decoded_result", func(t *testing.T) {
		w := newWired(t, 1000, nil)
		// Stage a done ai_content task directly.
		id, err := w.svc.jobs.Enqueue(ctx, task.EnqueueInput{
			Prompt:        "p",
			PromptVersion: PromptVersion,
			Scope:         ScopeAIContent,
			Driver:        driver.DriverOpenAICompatible,
			Model:         "gpt-4o-mini",
		})
		if err != nil {
			t.Fatalf("Enqueue() error = %v", err)
		}
		if _, err := w.repo.MarkProcessing(ctx, id); err != nil {
			t.Fatalf("MarkProcessing() error = %v", err)
		}
		if _, err := w.repo.MarkDone(ctx, id, task.DoneInput{Output: `{"description":"d","tags":["a"],"seo_title":"s"}`}); err != nil {
			t.Fatalf("MarkDone() error = %v", err)
		}

		got, err := w.svc.TaskStatus(ctx, id)
		if err != nil {
			t.Fatalf("TaskStatus() error = %v", err)
		}
		if got.State != "done" {
			t.Fatalf("state = %q, want done", got.State)
		}
		m, ok := got.Result.(map[string]any)
		if !ok || m["description"] != "d" {
			t.Fatalf("result = %#v, want decoded map", got.Result)
		}
	})

	t.Run("missing_or_non_content_scope_is_not_found", func(t *testing.T) {
		w := newWired(t, 1000, nil)
		if _, err := w.svc.TaskStatus(ctx, 4242); Code(err) != CodeNotFound {
			t.Fatalf("missing code = %q, want not_found", Code(err))
		}
	})
}

// ───────────────────── parse/build helpers ─────────────────────

func TestParseResponse(t *testing.T) {
	got := parseResponse("```json\n" + jsonModelText() + "\n```")
	if got.Description != "A lone astronaut drifts through a wormhole." {
		t.Fatalf("description = %q", got.Description)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "sci-fi" {
		t.Fatalf("tags = %v", got.Tags)
	}
	if got.SeoTitle != "Interstellar (2014)" {
		t.Fatalf("seo_title = %q", got.SeoTitle)
	}

	plain := parseResponse("just a paragraph")
	if plain.Description != "just a paragraph" || len(plain.Tags) != 0 || plain.SeoTitle != "" {
		t.Fatalf("plain = %+v", plain)
	}
}

func TestBuildPromptFillsPlaceholdersAndDefaults(t *testing.T) {
	cfg := Config{}
	got := buildPrompt(map[string]string{
		"title": "Film", "type": "Sci-Fi", "year": "2014", "area": "USA",
		"actor": "A", "director": "D",
	}, ContentTypeVideo, cfg)
	for _, want := range []string{"Film", "Sci-Fi", "2014", "USA", "A", "D"} {
		if !strings.Contains(got, want) {
			t.Fatalf("prompt missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "{") {
		t.Fatalf("prompt still has placeholders: %s", got)
	}
}

// ───────────────────── fakes ─────────────────────

type fakeRateLimiter struct{ err error }

func (f fakeRateLimiter) Assert(context.Context, string, string, int, int) error { return f.err }
