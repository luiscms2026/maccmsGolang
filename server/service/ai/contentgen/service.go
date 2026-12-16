package contentgen

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
)

// Jobs is the ai_task enqueue boundary (server/service/ai/task; task.Service
// satisfies it). Enqueue validates shape (scope / prompt / prompt_version /
// context) and writes one queued row, returning its id. The daily-call budget
// is NOT asserted here — the service asserts it before calling Enqueue (v11
// AiJobService::enqueue does both; this package splits them because the Go
// task slice left the budget to the caller).
type Jobs interface {
	Enqueue(ctx context.Context, in task.EnqueueInput) (int64, error)
}

// TaskStore is the ai_task state-machine + read boundary (task.Repository
// satisfies it). MarkProcessing claims the queued row; MarkDone/MarkFailed
// transition a processing row to its terminal state (both conditional updates,
// silently skipping a row that is no longer processing); Find loads the row for
// the public task view.
type TaskStore interface {
	MarkProcessing(ctx context.Context, id int64) (bool, error)
	MarkDone(ctx context.Context, id int64, out task.DoneInput) (bool, error)
	MarkFailed(ctx context.Context, id int64, reason string) (bool, error)
	Find(ctx context.Context, id int64) (*task.Task, bool, error)
}

// BudgetGuard is the site-level daily-call budget boundary (budget.Service
// satisfies it). AssertDailyCallBudget counts one call and rejects at/over the
// ceiling (ai_daily_quota_exceeded) — the service calls it before enqueue and
// before the synchronous content_id==0 call. ClampOutputTokens / CostForOutputTokens
// / RecordSpend meter the single call's output cap and its spend.
type BudgetGuard interface {
	ClampOutputTokens(ctx context.Context, scope string, requested int) int
	AssertDailyCallBudget(ctx context.Context, scope string) error
	CostForOutputTokens(scope string, outputTokens int) int
	RecordSpend(ctx context.Context, scope string, costCents int) error
}

// Service implements the D14 AI content synchronous generation slice.
type Service struct {
	rate   RateLimiter
	config ConfigProvider
	jobs   Jobs
	tasks  TaskStore
	budget BudgetGuard
	driver driver.Driver
	store  Store
}

// New returns a Service over the injected boundaries. Any nil dependency fails
// closed rather than silently degrading:
//
//   - nil rate limiter → an in-memory limiter (local dev only; production must
//     wire the shared SocialRateLimiter);
//   - nil config → zero Config → assistant_no_key (no endpoint/secret);
//   - nil jobs → every enqueue returns validation_failed (no task written);
//   - nil tasks → no state transition is possible;
//   - nil budget → every call rejected ai_daily_quota_exceeded;
//   - nil driver → the synchronous call fails assistant_upstream_failed;
//   - nil store → Batch reads no rows (empty result).
//
// Production wires the resolved ai_content ConfigProvider, the real ai/task
// service + repository, the real budget.Service, the real driver and the
// content-row Store.
func New(rate RateLimiter, config ConfigProvider, jobs Jobs, tasks TaskStore, budget BudgetGuard, drv driver.Driver, store Store) *Service {
	if rate == nil {
		rate = NewMemoryRateLimiter()
	}
	if config == nil {
		config = func() Config { return Config{} }
	}
	if jobs == nil {
		jobs = failClosedJobs{}
	}
	if tasks == nil {
		tasks = failClosedTaskStore{}
	}
	if budget == nil {
		budget = failClosedBudget{}
	}
	if drv == nil {
		drv = failClosedDriver{}
	}
	if store == nil {
		store = NewMemoryStore()
	}
	return &Service{
		rate:   rate,
		config: config,
		jobs:   jobs,
		tasks:  tasks,
		budget: budget,
		driver: drv,
		store:  store,
	}
}

// Generate implements POST /admin/ai/content/generate (v11 generate()): rate
// limit → title fallback (content_name when data.title is empty) → empty-title
// 422 → channel credentials (assistant_no_key) → build prompt → open the
// ai_task (content_id>0, budget asserted before enqueue) or assert the daily
// call budget directly (content_id==0) → one synchronous driver call → parse.
// It never writes the content table; an upstream failure is assistant_upstream_failed.
func (s *Service) Generate(ctx context.Context, adminID int64, contentType string, contentID int64, contentName string, data map[string]string) (GenerateResult, error) {
	if err := s.rate.Assert(ctx, rateDomainGenerate, adminIdentity(adminID), GeneratePerMinute, rateWindowSeconds); err != nil {
		return GenerateResult{}, err
	}
	if !IsContentType(contentType) {
		return GenerateResult{}, ErrValidation
	}

	vars := normalizeData(data)
	if strings.TrimSpace(vars["title"]) == "" && strings.TrimSpace(contentName) != "" {
		vars["title"] = contentName
	}
	if strings.TrimSpace(vars["title"]) == "" {
		return GenerateResult{}, ErrValidation
	}

	cfg := s.config()
	if !channelConfigured(cfg) {
		return GenerateResult{}, ErrNoKey
	}

	prompt := buildPrompt(vars, contentType, cfg)

	var taskID int64
	if contentID > 0 {
		id, err := s.openTask(ctx, prompt, contentType, contentID, cfg)
		if err != nil {
			return GenerateResult{}, err
		}
		taskID = id
	} else {
		if err := s.budget.AssertDailyCallBudget(ctx, ScopeAIContent); err != nil {
			return GenerateResult{}, mapBudgetErr(err)
		}
	}

	outcome, failure, err := s.call(ctx, cfg, prompt, taskID)
	if err != nil {
		return GenerateResult{}, err
	}
	if failure != "" {
		return GenerateResult{}, ErrUpstreamFailed
	}

	res := toGenerateResult(outcome)
	if taskID != 0 {
		res.TaskID = &taskID
	}
	return res, nil
}

// Batch implements POST /admin/ai/content/batch (v11 batch()): rate limit →
// content type → channel credentials → dedupe/truncate ids to batch_size →
// load rows (missing skipped) → one task + one synchronous call per row,
// recording each item's success/failure. A budget rejection (ai_daily_quota_exceeded
// or dependency_unavailable) aborts the remaining batch; a prompt-level
// validation failure only marks that item invalid_prompt and continues. The
// content table is never written.
func (s *Service) Batch(ctx context.Context, adminID int64, contentType string, ids []int64) (BatchResult, error) {
	if err := s.rate.Assert(ctx, rateDomainBatch, adminIdentity(adminID), BatchPerMinute, rateWindowSeconds); err != nil {
		return BatchResult{}, err
	}
	if !IsContentType(contentType) {
		return BatchResult{}, ErrValidation
	}

	cfg := s.config()
	if !channelConfigured(cfg) {
		return BatchResult{}, ErrNoKey
	}

	ids = dedupeIDs(ids)
	limit := cfg.BatchSize
	if limit < 1 {
		limit = defaultBatchSize
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}

	rows, err := s.store.LoadRows(ctx, contentType, ids)
	if err != nil {
		return BatchResult{}, err
	}

	out := BatchResult{Items: make([]BatchItem, 0, len(ids))}
	for _, id := range ids {
		data, ok := rows[id]
		if !ok {
			continue // missing row skipped (v11 loadRows skips)
		}
		name := data["title"]
		prompt := buildPrompt(data, contentType, cfg)

		taskID, err := s.openTask(ctx, prompt, contentType, id, cfg)
		if err != nil {
			// A prompt-level validation failure only marks this item invalid
			// and continues; a budget failure aborts the rest (v11 取舍).
			if Code(err) == CodeValidationFailed {
				out.Items = append(out.Items, BatchItem{ID: id, Name: name, Success: false, Error: "invalid_prompt", TaskID: nil})
				continue
			}
			return BatchResult{}, err
		}

		outcome, failure, err := s.call(ctx, cfg, prompt, taskID)
		if err != nil {
			return BatchResult{}, err
		}
		if failure != "" {
			out.Items = append(out.Items, BatchItem{ID: id, Name: name, Success: false, Error: failure, TaskID: &taskID})
			continue
		}
		res := toGenerateResult(outcome)
		res.TaskID = &taskID
		out.Items = append(out.Items, BatchItem{ID: id, Name: name, Success: true, Result: &res, TaskID: &taskID})
	}

	out.Processed = len(out.Items)
	for _, it := range out.Items {
		if it.Success {
			out.Succeeded++
		}
	}
	return out, nil
}

// Test implements POST /admin/ai/content/test (v11 AiContentProviderService::test):
// rate limit → channel credentials (not_configured, still 200) → one synchronous
// probe with TestPrompt. It never counts into the daily call budget; the result
// carries only a reason code, never the secret / endpoint / provider raw error.
func (s *Service) Test(ctx context.Context, adminID int64) (TestResult, error) {
	if err := s.rate.Assert(ctx, rateDomainTest, adminIdentity(adminID), TestPerMinute, rateWindowSeconds); err != nil {
		return TestResult{}, err
	}

	cfg := s.config()
	if !channelConfigured(cfg) {
		return TestResult{OK: false, Reason: "not_configured", Driver: cfg.Driver, Model: cfg.Model}, nil
	}

	maxTokens := clampTestTokens(cfg.MaxOutputTokens)

	result, err := s.driver.Complete(ctx, driver.Request{
		Endpoint:        cfg.Endpoint,
		Secret:          cfg.Secret,
		Model:           cfg.Model,
		Prompt:          TestPrompt,
		MaxOutputTokens: maxTokens,
		TimeoutSeconds:  float64(cfg.TimeoutSeconds),
		Driver:          cfg.Driver,
	})
	if err != nil {
		return TestResult{OK: false, Reason: classifyDriverError(err), Driver: cfg.Driver, Model: cfg.Model}, nil
	}

	reason := ""
	if strings.TrimSpace(result.Text) == "" {
		reason = "invalid_response"
	}
	return TestResult{OK: reason == "", Reason: reason, Driver: cfg.Driver, Model: cfg.Model}, nil
}

// TaskStatus implements GET /admin/ai/content/tasks/{id} (v11
// contentAiPublicTask): a missing row or a non ai_content/ai/ai_seo/ai_cover
// scope is not_found; otherwise the state/result/error view, never the prompt,
// context or credentials.
func (s *Service) TaskStatus(ctx context.Context, id int64) (TaskStatus, error) {
	row, found, err := s.tasks.Find(ctx, id)
	if err != nil {
		return TaskStatus{}, err
	}
	if !found || !isPublicTaskScope(row.Scope) {
		return TaskStatus{}, ErrNotFound
	}

	var result any
	if strings.TrimSpace(row.Output) != "" {
		var decoded any
		if json.Unmarshal([]byte(row.Output), &decoded) == nil {
			result = decoded
		}
	}

	var errStr *string
	if row.Error != "" {
		errStr = &row.Error
	}

	return TaskStatus{
		ID:     row.ID,
		State:  row.Status.String(),
		Result: result,
		Error:  errStr,
	}, nil
}

// openTask asserts the daily call budget, clamps the output cap, enqueues one
// ai_task row (scope=ai_content, context = {mid, rid, type}) and claims it to
// processing — mirroring v11 openTask (enqueueWithoutTaskJob + markProcessing).
func (s *Service) openTask(ctx context.Context, prompt, contentType string, contentID int64, cfg Config) (int64, error) {
	if err := s.budget.AssertDailyCallBudget(ctx, ScopeAIContent); err != nil {
		return 0, mapBudgetErr(err)
	}

	maxTokens := s.budget.ClampOutputTokens(ctx, ScopeAIContent, cfg.MaxOutputTokens)
	contextJSON, err := json.Marshal(map[string]any{
		"mid":  contentMID(contentType),
		"rid":  contentID,
		"type": contentType,
	})
	if err != nil {
		return 0, ErrValidation
	}

	id, err := s.jobs.Enqueue(ctx, task.EnqueueInput{
		Prompt:          prompt,
		PromptVersion:   PromptVersion,
		MaxOutputTokens: maxTokens,
		Scope:           ScopeAIContent,
		Driver:          cfg.Driver,
		Model:           cfg.Model,
		Context:         string(contextJSON),
	})
	if err != nil {
		// Normalize the ai/task validation_failed to this package's sentinel so
		// Generate/Batch surface a consistent 422 (and Batch can classify it as
		// invalid_prompt rather than aborting the whole batch).
		if task.Code(err) == task.CodeValidationFailed {
			return 0, ErrValidation
		}
		return 0, err
	}

	if _, err := s.tasks.MarkProcessing(ctx, id); err != nil {
		return 0, err
	}
	return id, nil
}

// call performs one synchronous completion. On success it parses the text,
// marks the task done (when taskID != 0) and records the spend. On a classified
// upstream failure it marks the task failed and returns the reason string. The
// test-environment guard (ErrTestEnvironmentBlocked) and a spend-record failure
// are returned as err — the caller surfaces them unchanged rather than mapping
// them to assistant_upstream_failed.
func (s *Service) call(ctx context.Context, cfg Config, prompt string, taskID int64) (Result, string, error) {
	maxTokens := s.budget.ClampOutputTokens(ctx, ScopeAIContent, cfg.MaxOutputTokens)
	if taskID != 0 {
		// Read the task row's clamped cap back, matching v11 call()'s
		// `Db::name('ai_task')->value('max_output_tokens')`.
		if row, found, err := s.tasks.Find(ctx, taskID); err == nil && found {
			maxTokens = row.MaxOutputTokens
		}
	}

	result, err := s.driver.Complete(ctx, driver.Request{
		Endpoint:        cfg.Endpoint,
		Secret:          cfg.Secret,
		Model:           cfg.Model,
		Prompt:          prompt,
		MaxOutputTokens: maxTokens,
		TimeoutSeconds:  float64(cfg.TimeoutSeconds),
		Driver:          cfg.Driver,
	})
	if err != nil {
		if errors.Is(err, driver.ErrTestEnvironmentBlocked) {
			return Result{}, "", err
		}
		reason := classifyDriverError(err)
		s.fail(ctx, taskID, reason)
		return Result{}, reason, nil
	}

	parsed := parseResponse(result.Text)
	costCents := s.budget.CostForOutputTokens(ScopeAIContent, result.OutputTokens)
	if taskID != 0 {
		if _, err := s.tasks.MarkDone(ctx, taskID, task.DoneInput{
			Output:       marshalResult(parsed),
			OutputTokens: result.OutputTokens,
			CostCents:    costCents,
		}); err != nil {
			return Result{}, "", err
		}
	}
	if err := s.budget.RecordSpend(ctx, ScopeAIContent, costCents); err != nil {
		return Result{}, "", mapBudgetErr(err)
	}
	return parsed, "", nil
}

// fail marks the task failed with the classified reason (best-effort, matching
// v11 markFailed's void contract — a task already terminal is left untouched).
func (s *Service) fail(ctx context.Context, taskID int64, reason string) {
	if taskID == 0 {
		return
	}
	_, _ = s.tasks.MarkFailed(ctx, taskID, reason)
}

// channelConfigured mirrors v11 channel(): the ai_content channel must have a
// non-empty secret and endpoint, otherwise assistant_no_key.
func channelConfigured(cfg Config) bool {
	return strings.TrimSpace(cfg.Secret) != "" && strings.TrimSpace(cfg.Endpoint) != ""
}

// normalizeData builds the six DATA_KEYS template variables from the caller's
// data map, defaulting missing keys to "" and trimming every value (v11
// controller's `trim((string) $data[$key])`).
func normalizeData(data map[string]string) map[string]string {
	vars := make(map[string]string, len(dataKeys))
	for _, key := range dataKeys {
		vars[key] = strings.TrimSpace(data[key])
	}
	return vars
}

// dedupeIDs returns the unique ids in first-occurrence order, dropping
// non-positive entries (v11 array_unique(array_map('intval', $ids))).
func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// toGenerateResult lifts a parsed Result into the public GenerateResult shape.
func toGenerateResult(r Result) GenerateResult {
	return GenerateResult{
		Description: r.Description,
		Tags:        r.Tags,
		SeoTitle:    r.SeoTitle,
		Raw:         r.Raw,
	}
}

// marshalResult JSON-encodes a parsed result for the ai_task.output column
// (v11 `json_encode($parsed, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES)`).
func marshalResult(r Result) string {
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	return string(b)
}

// clampTestTokens clamps the probe's output cap into [16, 256] (v11
// `max(16, min(256, cfg['max_output_tokens'] ?? 256))`).
func clampTestTokens(n int) int {
	if n < 16 {
		n = 16
	}
	if n > 256 {
		n = 256
	}
	return n
}

// classifyDriverError maps a driver failure to the v11 failure reason code.
// ErrTestEnvironmentBlocked is not classified here (call re-throws it first).
func classifyDriverError(err error) string {
	var blocked *driver.BlockedURLError
	if errors.As(err, &blocked) {
		return "blocked"
	}
	var ne *driver.NetworkError
	if errors.As(err, &ne) {
		switch ne.Kind {
		case driver.KindClientError:
			return "client_error"
		case driver.KindServerError:
			return "server_error"
		case driver.KindTimeout:
			return "timeout"
		default:
			return "connection_failed"
		}
	}
	var invalid *driver.ResponseInvalidError
	if errors.As(err, &invalid) {
		return "invalid_response"
	}
	return "connection_failed"
}

// mapBudgetErr maps a budget-package failure to this package's sentinel:
// ai_daily_quota_exceeded → ErrDailyQuotaExceeded, anything else (a Valkey
// failure) → ErrDependencyUnavailable (fail closed).
func mapBudgetErr(err error) error {
	if budget.Code(err) == budget.CodeDailyQuotaExceeded {
		return ErrDailyQuotaExceeded
	}
	return ErrDependencyUnavailable
}

// isPublicTaskScope reports whether scope is one the public task view may read
// (v11 contentAiPublicTask: ai_seo / ai_cover / ai / ai_content).
func isPublicTaskScope(scope string) bool {
	_, ok := taskScopes[scope]
	return ok
}

// ───────────────────── fail-closed fallbacks ─────────────────────

type failClosedJobs struct{}

func (failClosedJobs) Enqueue(context.Context, task.EnqueueInput) (int64, error) {
	return 0, ErrValidation
}

type failClosedTaskStore struct{}

func (failClosedTaskStore) MarkProcessing(context.Context, int64) (bool, error) {
	return false, ErrDependencyUnavailable
}
func (failClosedTaskStore) MarkDone(context.Context, int64, task.DoneInput) (bool, error) {
	return false, ErrDependencyUnavailable
}
func (failClosedTaskStore) MarkFailed(context.Context, int64, string) (bool, error) {
	return false, ErrDependencyUnavailable
}
func (failClosedTaskStore) Find(context.Context, int64) (*task.Task, bool, error) {
	return nil, false, ErrDependencyUnavailable
}

type failClosedBudget struct{}

func (failClosedBudget) ClampOutputTokens(context.Context, string, int) int { return 1 }
func (failClosedBudget) AssertDailyCallBudget(context.Context, string) error {
	return ErrDailyQuotaExceeded
}
func (failClosedBudget) CostForOutputTokens(string, int) int { return 0 }
func (failClosedBudget) RecordSpend(context.Context, string, int) error {
	return ErrDependencyUnavailable
}

type failClosedDriver struct{}

func (failClosedDriver) Complete(context.Context, driver.Request) (driver.Result, error) {
	return driver.Result{}, &driver.ResponseInvalidError{Reason: "no driver wired"}
}
