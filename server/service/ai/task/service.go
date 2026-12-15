package task

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Task is the ai_task row view the state machine reads and writes. The GORM
// adapter maps the v11 column shapes (20260920000601 plus the scope /
// system_prompt / task_kind / params / result alters); the in-memory
// repository stores the same shape. Only ID / Status / Attempts and the
// request columns drive the state machine; the remaining fields round-trip for
// observability and the 16D suggestion table's ai_task_id trace.
type Task struct {
	ID              int64
	Status          Status
	Attempts        int
	Scope           string
	Driver          string
	Model           string
	Prompt          string
	PromptVersion   string
	MaxOutputTokens int
	SystemPrompt    string
	TaskKind        string
	Context         string
	Params          string
	Output          string
	OutputTokens    int
	CostCents       int
	Result          string
	Error           string
	CreatedAt       string
	UpdatedAt       string
}

// EnqueueInput is what Enqueue needs to write a queued ai_task row. Driver and
// Model are the values resolved at enqueue time (config.ai.driver / model);
// Scope selects the config scope whose budget/credentials the outbound call
// uses (v11 enqueue default "ai"). Params is caller-encoded JSON (may be
// empty).
type EnqueueInput struct {
	Prompt          string
	PromptVersion   string
	MaxOutputTokens int
	Scope           string
	Driver          string
	Model           string
	Context         string
	SystemPrompt    string
	TaskKind        string
	Params          string
}

// DoneInput is what MarkDone writes on a successful completion. Result is the
// optional business post-processing product (issue #26); nil means "no
// post-processing result" (column stays NULL).
type DoneInput struct {
	Output       string
	OutputTokens int
	CostCents    int
	Result       *string
}

// Request is the outbound completion request assembled from a task row.
type Request struct {
	Driver          string
	Model           string
	Prompt          string
	MaxOutputTokens int
	SystemPrompt    string // empty = no system prompt
}

// Result is the successful completion result returned by an Executor.
type Result struct {
	Text         string
	OutputTokens int
}

// Repository is the persistence boundary for the ai_task table. The integrator
// implements it against that table; tests use in-memory and SQLite
// implementations. The atomic conditional-update semantics are the contract: a
// real adapter must implement MarkProcessing / MarkDone / MarkFailed each as a
// single UPDATE with the stated WHERE status guard (and inspect RowsAffected),
// never read-then-write.
type Repository interface {
	// Insert writes a queued (status=0, attempts=0) row and returns its id,
	// mirroring v11 enqueue's insertGetId.
	Insert(ctx context.Context, in EnqueueInput) (int64, error)

	// Find loads a task row by id (WHERE id=?). A missing row returns
	// found=false.
	Find(ctx context.Context, id int64) (*Task, bool, error)

	// MarkProcessing performs the guarded claim:
	//
	//	UPDATE ai_task SET status=1, updated_at=? WHERE id=? AND status=0
	//
	// It returns whether the update matched (the row was queued). The status=0
	// guard is the concurrency mutex: only one racing worker can claim a queued
	// task.
	MarkProcessing(ctx context.Context, id int64) (bool, error)

	// MarkDone performs the guarded completion:
	//
	//	UPDATE ai_task SET status=2, output=?, output_tokens=?, cost_cents=?,
	//	 result=?, updated_at=? WHERE id=? AND status=1
	//
	// It returns whether the update matched (the row was still processing), so
	// a late duplicate delivery cannot overwrite an already-terminal task.
	MarkDone(ctx context.Context, id int64, out DoneInput) (bool, error)

	// MarkFailed performs the guarded failure:
	//
	//	UPDATE ai_task SET status=3, error=?, updated_at=? WHERE id=? AND status=1
	//
	// It returns whether the update matched (the row was still processing).
	MarkFailed(ctx context.Context, id int64, reason string) (bool, error)

	// RecordTransientError records a retryable failure without changing the
	// status (the task stays processing while waiting for re-delivery):
	//
	//	UPDATE ai_task SET error=?, attempts=attempts+1, updated_at=?
	//	 WHERE id=? AND status=1
	//
	// attempts is the cumulative count of retryable errors so far, which the
	// service reads back on the next delivery to compute the attempt number.
	RecordTransientError(ctx context.Context, id int64, reason string) error
}

// retryClaimer is the optional conditional-claim extension used to serialize
// re-delivery of a processing task that is waiting for a retry. It is matched
// against the existing error/attempts columns so the task schema stays
// unchanged: the winning worker clears the recorded transient error (CAS on
// status=processing, attempts and the previous error text); concurrent
// duplicate deliveries then see no recorded error and skip.
type retryClaimer interface {
	ClaimRetry(ctx context.Context, id int64, expectedAttempts int, expectedError string) (bool, error)
}

// Executor is the outbound boundary: it performs the actual completion call
// (v11 AiDriverInterface::complete). A retryable failure must be returned as a
// *NetworkError carrying a Retryable() ErrorKind; a non-network failure
// (blocked URL, invalid response, test-environment guard) or a non-retryable
// ClientError is returned as any other error and fails the task immediately.
type Executor interface {
	Complete(ctx context.Context, req Request) (Result, error)
}

// JobService is the D14 generic ai_task service contract (v11 AiJobService).
type JobService interface {
	// Enqueue validates and writes a queued task row, returning its id.
	Enqueue(ctx context.Context, in EnqueueInput) (int64, error)
	// Deliver runs one delivery attempt: claim if queued, skip if terminal,
	// execute the outbound call, then MarkDone / retry / MarkFailed.
	Deliver(ctx context.Context, taskID int64) error
	MarkProcessing(ctx context.Context, taskID int64) (bool, error)
	MarkDone(ctx context.Context, taskID int64, out DoneInput) (bool, error)
	MarkFailed(ctx context.Context, taskID int64, reason string) error
}

// Service implements JobService over a Repository and an Executor. CostCents
// on completion is computed by the optional costFor hook (default 0); the
// production integrator wires AiBudgetGuard's cost-per-1k-output-tokens here.
type Service struct {
	repo Repository
	exec Executor
	// costFor converts a successful completion's output-token count to its
	// spend in cents for the task's scope (v11
	// AiBudgetGuard::costForOutputTokens). The default is 0 (budget accounting
	// is a separate D14 slice).
	costFor func(scope string, outputTokens int) int
}

// New returns a Service backed by repo and exec. costFor defaults to 0.
func New(repo Repository, exec Executor) *Service {
	return &Service{
		repo:    repo,
		exec:    exec,
		costFor: func(string, int) int { return 0 },
	}
}

// SetCostFor overrides the cost computation for completed calls. It is the
// integrator's hook for AiBudgetGuard; tests use it to assert the cost column.
func (s *Service) SetCostFor(fn func(scope string, outputTokens int) int) {
	if fn != nil {
		s.costFor = fn
	}
}

var _ JobService = (*Service)(nil)

// Enqueue validates the input and writes a queued ai_task row, mirroring the
// shape validation in v11 AiJobService::enqueue (scope/task-kind whitelists,
// prompt/system-prompt/params/version/context caps and the disallowed-character
// guard). Driver registry and daily-call budget remain separate D14 slices and
// are applied by the caller before reaching this package. An empty scope
// defaults to "ai".
func (s *Service) Enqueue(ctx context.Context, in EnqueueInput) (int64, error) {
	if strings.TrimSpace(in.Scope) == "" {
		in.Scope = "ai"
	}
	if !validScope(in.Scope) {
		return 0, &Error{Code: CodeValidationFailed}
	}

	in.Prompt = strings.TrimSpace(in.Prompt)
	maxPromptLen := 8000
	if in.TaskKind == "theme_a" {
		maxPromptLen = 32000
	}
	if in.Prompt == "" || utf8.RuneCountInString(in.Prompt) > maxPromptLen || hasDisallowedMultilineChar(in.Prompt) {
		return 0, &Error{Code: CodeValidationFailed}
	}
	if !validTaskKind(in.TaskKind) {
		return 0, &Error{Code: CodeValidationFailed}
	}

	if in.SystemPrompt != "" {
		in.SystemPrompt = strings.TrimSpace(in.SystemPrompt)
		if in.SystemPrompt == "" || utf8.RuneCountInString(in.SystemPrompt) > 32000 || hasDisallowedMultilineChar(in.SystemPrompt) {
			return 0, &Error{Code: CodeValidationFailed}
		}
	}
	if in.Params != "" {
		maxParamsLen := 20000
		if in.TaskKind == "theme_a" {
			maxParamsLen = 11000000
		}
		if utf8.RuneCountInString(in.Params) > maxParamsLen {
			return 0, &Error{Code: CodeValidationFailed}
		}
	}

	in.PromptVersion = strings.TrimSpace(in.PromptVersion)
	if in.PromptVersion == "" || utf8.RuneCountInString(in.PromptVersion) > 40 || hasDisallowedChar(in.PromptVersion) {
		return 0, &Error{Code: CodeValidationFailed}
	}
	if in.Context != "" && (utf8.RuneCountInString(in.Context) > 500 || hasDisallowedChar(in.Context)) {
		return 0, &Error{Code: CodeValidationFailed}
	}
	return s.repo.Insert(ctx, in)
}

func validScope(scope string) bool {
	switch scope {
	case "ai", "ai_content", "theme_ai":
		return true
	default:
		return false
	}
}

func validTaskKind(kind string) bool {
	switch kind {
	case "", "theme_a", "theme_image", "member_image", "member_playlist":
		return true
	default:
		return false
	}
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar (single-line
// fields): reject ASCII controls/DEL, U+2028/U+2029 and Unicode Cf except the
// three explicitly allowed formatting characters.
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// hasDisallowedMultilineChar mirrors v11 FormatCharGuard::hasDisallowedMultilineChar:
// LF is allowed, every other control/DEL/U+2028/U+2029/Cf (same exceptions) is rejected.
func hasDisallowedMultilineChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F && r != '\n' {
			return true
		}
		if r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// Deliver runs one delivery attempt for taskID, mirroring v11
// AiJobService::deliver plus TaskJob's retry classification:
//
//  1. a missing task is a no-op (late delivery of a deleted task);
//  2. a queued task is claimed via the guarded MarkProcessing; if the claim
//     loses (0 rows matched, a concurrent worker won), Deliver returns without
//     doing the work;
//  3. an already-processing task (re-delivery after a retryable error) skips
//     the claim and proceeds straight to the work;
//  4. a terminal task (done/failed) is a no-op — the late duplicate delivery
//     must not re-advance it;
//  5. the outbound call runs once; success is MarkDone, a retryable network
//     failure below MaxAttempts records the transient error and returns a
//     *RetryableError, and any other failure (or a retryable failure exhausted)
//     is MarkFailed.
//
// Deliver returns nil when the task reached a terminal state (done, failed, or
// a no-op), *RetryableError when the worker must re-deliver after
// RetryableError.Delay(), and any other error (repository/executor plumbing)
// unchanged.
func (s *Service) Deliver(ctx context.Context, taskID int64) error {
	row, found, err := s.repo.Find(ctx, taskID)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	switch row.Status {
	case StatusQueued:
		ok, err := s.repo.MarkProcessing(ctx, taskID)
		if err != nil {
			return err
		}
		if !ok {
			// A concurrent worker claimed the queued task first.
			return nil
		}
	case StatusProcessing:
		// A task is only re-deliverable when it is waiting for a retry after a
		// recorded transient error (attempts>0 and error non-empty). A
		// processing row without such an error is actively being executed by
		// another worker (or has already been claimed for a retry), so a
		// duplicate delivery must not run the executor a second time.
		if row.Attempts == 0 || row.Error == "" {
			return nil
		}
		if rc, ok := s.repo.(retryClaimer); ok {
			claimed, err := rc.ClaimRetry(ctx, taskID, row.Attempts, row.Error)
			if err != nil {
				return err
			}
			if !claimed {
				return nil
			}
		}
	default:
		// Terminal (done/failed): late duplicate delivery, do not re-advance.
		return nil
	}

	result, err := s.exec.Complete(ctx, Request{
		Driver:          row.Driver,
		Model:           row.Model,
		Prompt:          row.Prompt,
		MaxOutputTokens: row.MaxOutputTokens,
		SystemPrompt:    row.SystemPrompt,
	})
	if err != nil {
		return s.handleCompleteError(ctx, taskID, row, err)
	}

	if _, err := s.repo.MarkDone(ctx, taskID, DoneInput{
		Output:       result.Text,
		OutputTokens: result.OutputTokens,
		CostCents:    s.costFor(row.Scope, result.OutputTokens),
	}); err != nil {
		return err
	}
	return nil
}

// handleCompleteError classifies a failed outbound call. A retryable network
// failure with an attempt below MaxAttempts records the transient error (the
// task stays processing, attempts increments) and returns a *RetryableError;
// anything else — a non-retryable error, or a retryable error exhausted — is
// marked failed and returns nil (the task reached its terminal state).
func (s *Service) handleCompleteError(ctx context.Context, taskID int64, row *Task, err error) error {
	var ne *NetworkError
	if errors.As(err, &ne) && ne.Kind.Retryable() {
		attempt := row.Attempts + 1 // 1-based attempt number
		if attempt < MaxAttempts {
			reason := classifiedReason(err)
			if rerr := s.repo.RecordTransientError(ctx, taskID, reason); rerr != nil {
				return rerr
			}
			return &RetryableError{Kind: ne.Kind, Attempt: attempt, Cause: err}
		}
		// Retryable error but attempts exhausted: fall through to MarkFailed.
	}

	if _, ferr := s.repo.MarkFailed(ctx, taskID, classifiedReason(err)); ferr != nil {
		return ferr
	}
	return nil
}

// MarkProcessing performs the guarded queued→processing claim. It returns
// whether the claim took effect (the task was queued).
func (s *Service) MarkProcessing(ctx context.Context, taskID int64) (bool, error) {
	return s.repo.MarkProcessing(ctx, taskID)
}

// MarkDone performs the guarded processing→done completion. It returns whether
// the completion took effect (the task was processing).
func (s *Service) MarkDone(ctx context.Context, taskID int64, out DoneInput) (bool, error) {
	return s.repo.MarkDone(ctx, taskID, out)
}

// MarkFailed performs the guarded processing→failed transition. A task that is
// not processing (e.g. already done/failed) is left untouched; the no-op is
// silent, mirroring v11 markFailed's void contract.
func (s *Service) MarkFailed(ctx context.Context, taskID int64, reason string) error {
	_, err := s.repo.MarkFailed(ctx, taskID, reason)
	return err
}
