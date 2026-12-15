// Package task implements the D14 generic `ai_task` persistent task and its
// conditional state machine: the durable ledger of one AI call plus the
// queued(0) → processing(1) → done(2) | failed(3) transition, driven entirely
// by guarded conditional updates (`WHERE id=? AND status=<old>`).
//
// This is the blocking prerequisite for D14's asynchronous abilities: v11
// `AiJobService` (app/common/service/ai/AiJobService.php) is the generic
// "登记一次 AI 调用 → 排队 → 异步执行 → 记录结果" infrastructure table —
// it carries no business semantics (it does not know whether a call was for
// SEO, summary, theme generation or member image). Business tables such as
// `ai_suggestion` reference `ai_task.id` to trace which call / prompt version
// produced a result.
//
// The state machine is one-directional and never steps back from a terminal
// state:
//
//	queued(0) → processing(1) → done(2)
//	                        └→ failed(3)
//
// Every transition is a conditional update guarded by the expected old status
// (`MarkProcessing` guards status=0, `MarkDone`/`MarkFailed` guard status=1).
// A transition that matches 0 rows is silently skipped. This is the single
// mutex that closes two races under think-queue's at-least-once delivery:
//
//  1. two concurrent workers claiming the same queued task — only one
//     `queued→processing` update matches, the loser re-reads nothing and
//     returns;
//  2. a late duplicate delivery of a task already terminal (done/failed) — the
//     guarded update matches 0 rows and the terminal state is left intact.
//
// Retry classification follows v11 TaskJob (app/common/job/Ai/TaskJob.php):
// `ErrorKind` Timeout / ServerError / ConnectionFailed are retryable, and a
// retryable failure is re-delivered up to MaxAttempts (3) times with an
// exponential-ish fixed backoff of RetryDelaySeconds*attempts (30s, 60s, then
// terminal failure). ClientError and any non-network failure (blocked URL,
// invalid response, test-environment guard) fail the task immediately.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface and the outbound call through the Executor
// interface (see service.go), so a GORM adapter binds the `ai_task` table and
// an `AiClient` adapter binds the driver without editing this package; tests
// run against synthetic in-memory and SQLite implementations. No database,
// network or real content is touched. The outbound `AiDriverInterface` and the
// budget guard (`AiBudgetGuard`) are separate D14 slices wired by the
// integrator through Executor — this package only owns the state machine.
package task

import (
	"errors"
	"fmt"
	"time"
)

// Status is the ai_task.status column: 0=queued, 1=processing, 2=done,
// 3=failed (v11 AiJobService STATUS_* constants).
type Status int8

const (
	// StatusQueued is 0: 已登记，等待队列消费.
	StatusQueued Status = 0
	// StatusProcessing is 1: worker 正在处理，或曾处理但因可重试错误 release
	// 后等待重投.
	StatusProcessing Status = 1
	// StatusDone is 2: 调用成功（终态）.
	StatusDone Status = 2
	// StatusFailed is 3: 失败（终态），失败原因见 error 列.
	StatusFailed Status = 3
)

// Valid reports whether the status is one of the four defined states.
func (s Status) Valid() bool { return s >= StatusQueued && s <= StatusFailed }

// Terminal reports whether the status is one of the two terminal states
// (done/failed), from which no transition can ever step back.
func (s Status) Terminal() bool { return s == StatusDone || s == StatusFailed }

// String returns a stable name for the status, used only in error output and
// the public task view (mirroring v11 contentAiPublicTask's state names).
func (s Status) String() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusProcessing:
		return "processing"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "invalid"
	}
}

// MaxAttempts is the total number of delivery attempts a task is given before
// a retryable network error is treated as a terminal failure (v11 TaskJob
// MAX_ATTEMPTS=3).
const MaxAttempts = 3

// RetryDelaySeconds is the base re-delivery backoff in seconds. The n-th
// attempt (1-based) is re-delivered after RetryDelaySeconds*n seconds, i.e.
// 30s, 60s, then the 3rd failure is terminal (v11 TaskJob
// RETRY_DELAY_SECONDS=30).
const RetryDelaySeconds = 30

// RetryDelay returns the re-delivery delay for a retryable error that occurred
// on the given 1-based attempt number, mirroring v11 TaskJob's
// `release(RETRY_DELAY_SECONDS * attempts())`. attempt is 1-based: the first
// delivery is attempt 1, so its retry delay is 30s.
func RetryDelay(attempt int) time.Duration {
	return RetryDelaySeconds * time.Duration(attempt) * time.Second
}

// ErrorKind is the outbound failure category (v11 NetworkErrorKind). It
// determines whether a failure is retryable.
type ErrorKind string

const (
	// KindTimeout is a timeout (retryable).
	KindTimeout ErrorKind = "timeout"
	// KindServerError is a 5xx upstream response (retryable).
	KindServerError ErrorKind = "server_error"
	// KindConnectionFailed is a broken connection (retryable).
	KindConnectionFailed ErrorKind = "connection_failed"
	// KindClientError is a 4xx upstream response (not retryable).
	KindClientError ErrorKind = "client_error"
)

// Retryable reports whether a failure of this kind should be re-delivered
// (v11 TaskJob: only Timeout / ServerError / ConnectionFailed).
func (k ErrorKind) Retryable() bool {
	switch k {
	case KindTimeout, KindServerError, KindConnectionFailed:
		return true
	default:
		return false
	}
}

// NetworkError is a classified outbound failure returned by an Executor. Kind
// drives the retry decision; Err is the underlying cause. The ai_task.error
// column stores "<kind>: <message>" for these (v11 TaskJob writes
// `$e->kind->value . ': ' . $e->getMessage()`).
type NetworkError struct {
	Kind ErrorKind
	Err  error
}

func (e *NetworkError) Error() string {
	if e == nil || e.Err == nil {
		return string(e.Kind)
	}
	return e.Err.Error()
}

// Unwrap returns the underlying cause, so errors.Is/errors.As can reach it.
func (e *NetworkError) Unwrap() error { return e.Err }

// RetryableError is the Deliver return signal that tells the worker to
// re-deliver the task after Delay(). It is produced when a retryable network
// failure occurred on an attempt below MaxAttempts; Deliver has already
// recorded the transient error and left the task status=processing. The worker
// sleeps Delay() and calls Deliver again for the same task_id (at-least-once
// redelivery of a processing task skips the claim step).
type RetryableError struct {
	// Kind is the retryable network error category that triggered the retry.
	Kind ErrorKind
	// Attempt is the 1-based attempt number on which the retryable error
	// occurred (1 = first delivery). Only attempts 1 and 2 can produce a
	// RetryableError; attempt MaxAttempts fails the task instead.
	Attempt int
	// Cause is the original NetworkError (or its cause).
	Cause error
}

func (e *RetryableError) Error() string {
	return fmt.Sprintf("ai_task retryable %s failure on attempt %d", e.Kind, e.Attempt)
}

// Unwrap returns the original failure so errors.Is/errors.As can reach it.
func (e *RetryableError) Unwrap() error { return e.Cause }

// Delay returns the re-delivery backoff for this retryable failure.
func (e *RetryableError) Delay() time.Duration { return RetryDelay(e.Attempt) }

// Error is a structured service failure. Code is one of the Code* constants and
// mirrors a v11 ErrorCode machine name so the HTTP adapter maps it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one. It is the
// cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings.
const (
	// CodeValidationFailed mirrors v11 `validation_failed` (422): the prompt
	// (or prompt version) is empty, so no task row is written.
	CodeValidationFailed = "validation_failed"
)

// classifiedReason renders the ai_task.error column for a failed outbound
// call: NetworkError kinds are prefixed with their category (v11 TaskJob
// `kind: message`), any other error is stored verbatim.
func classifiedReason(err error) string {
	var ne *NetworkError
	if errors.As(err, &ne) {
		if ne.Err != nil {
			return string(ne.Kind) + ": " + ne.Err.Error()
		}
		return string(ne.Kind)
	}
	return err.Error()
}
