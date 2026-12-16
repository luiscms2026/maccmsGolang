// Package memberasr implements the D14 member voice-transcription slice of
// MemberAsrService (v11 app/common/service/ai/MemberAsrService.php): the
// Transcribe operation behind POST /api/ai/voice/transcriptions (multipart
// `file` / `language?` / `duration?`), plus the per-member in-flight
// concurrency gate (v11 MemberAsrConcurrencyGate, issue #2008) in gate.go and
// the content-sniffed MIME allowlist + detector in mime.go.
//
// The core invariants, mirroring v11:
//
//   - Every validation is reject-style (422 validation_failed) and happens
//     before any outbound call: audio non-empty and size ≤ asr_max_bytes, the
//     content-sniffed MIME ∈ MIMEAllowlist (never trusting a client
//     declaration), language shape `[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})?`, and
//     0 < duration ≤ asr_max_seconds.
//   - config.ai asr_endpoint / asr_secret unset (or blank) → 503
//     ai_asr_unavailable.
//   - the in-flight slot is reserved before the audio is read into memory; at
//     or above asr_concurrency the gate rejects 429 ai_asr_busy, and a Valkey
//     failure fails closed 503 dependency_unavailable. The slot is released in
//     every path (finally).
//   - a site-level spend-budget stop (HasSpendBudgetRemaining) runs before the
//     daily call count and the member-quota charge; an exhausted spend returns
//     429 ai_daily_quota_exceeded without counting a call or charging quota.
//   - an upstream failure returns 502 ai_asr_failed, refunds the member-quota
//     ledger (refund-once: the adapter flips status 1→2 and never re-credits)
//     and does not record any spend; only a successful transcription records
//     spend (config asr_cost_cents, default 0 = not metered).
//
// The slice is pure logic over injected boundaries (ConfigProvider,
// BudgetGuard, QuotaService, Client, Gate, MIME detector). No MySQL / Valkey /
// network / model call is made here; the concrete Valkey-backed Gate lives in
// gate.go and production wiring (HTTP route, GORM / ASR / quota adapters) is
// left to the integrator. The refund runs on a context detached from the
// request so an upstream failure still re-credits the quota even when the
// caller has already cancelled.
package memberasr

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

// ScopeAI and PurposeASR mirror the v11 config scope and ledger purpose the
// member ASR path uses (ConfigService::get('ai'); AiMemberQuotaService::charge
// purpose 'ai_asr').
const (
	ScopeAI    = "ai"
	PurposeASR = "ai_asr"
)

// languageRe mirrors MemberAsrService's language check
// `/\A[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})?\z/` (ISO-639 base code plus an
// optional `-` script/region subtag, e.g. "en", "zh-Hans", "pt-BR").
var languageRe = regexp.MustCompile(`\A[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})?\z`)

// Config is the resolved `ai` config scope read by the service (v11
// ConfigService::get('ai')). It carries only the asr_* keys the service itself
// consults; asr_concurrency is consumed by the Gate at wiring time
// (clampConcurrency in gate.go). Zero values mean "not configured" and are
// interpreted fail-closed (empty endpoint/secret → 503 ai_asr_unavailable; a
// zero MaxBytes / MaxSeconds rejects every non-empty input).
type Config struct {
	// ASREndpoint is config.ai.asr_endpoint (trimmed). Empty → unconfigured.
	ASREndpoint string
	// ASRSecret is config.ai.asr_secret (trimmed). Empty → unconfigured.
	ASRSecret string
	// ASRModel is config.ai.asr_model (passed to the upstream client).
	ASRModel string
	// ASRMaxBytes is config.ai.asr_max_bytes (reject-size upper bound; 0
	// rejects every non-empty upload, matching v11 `(int)` semantics).
	ASRMaxBytes int
	// ASRMaxSeconds is config.ai.asr_max_seconds (reject-duration upper bound).
	ASRMaxSeconds int
	// ASRCostCents is config.ai.asr_cost_cents (recorded only on success; 0 =
	// not metered, v11 issue #2009).
	ASRCostCents int
}

// ConfigProvider returns the resolved `ai` config, read fresh per call. A nil
// provider yields the zero Config (fail-closed: no endpoint/secret → 503
// ai_asr_unavailable). Production wires the real config store.
type ConfigProvider func() Config

// Machine codes returned by this package, matching the v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed mirrors validation_failed (422): empty/oversized
	// audio, disallowed MIME, bad language, or bad duration.
	CodeValidationFailed = "validation_failed"
	// CodeUnavailable mirrors ai_asr_unavailable (503): endpoint/secret unset.
	CodeUnavailable = "ai_asr_unavailable"
	// CodeBusy mirrors ai_asr_busy (429): in-flight above asr_concurrency.
	CodeBusy = "ai_asr_busy"
	// CodeFailed mirrors ai_asr_failed (502): upstream transcription failed.
	CodeFailed = "ai_asr_failed"
	// CodeDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429): the daily
	// spend budget is exhausted, or the daily call count reached its ceiling.
	CodeDailyQuotaExceeded = "ai_daily_quota_exceeded"
	// CodeMemberQuotaExceeded mirrors ai_member_quota_exceeded (429): returned
	// by the member-quota adapter, passed through unchanged by Transcribe.
	CodeMemberQuotaExceeded = "ai_member_quota_exceeded"
	// CodeDependencyUnavailable mirrors dependency_unavailable (503): Valkey
	// failure in the gate/budget or a missing required dependency (fail closed).
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Error is a structured ASR failure. Code carries the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1. Sentinel values are returned
// directly (never minted ad hoc), so errors.Is works with the exported
// sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a memberasr
// Error (possibly wrapped). It is the assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrValidation mirrors validation_failed (422).
	ErrValidation = &Error{Code: CodeValidationFailed}
	// ErrUnavailable mirrors ai_asr_unavailable (503).
	ErrUnavailable = &Error{Code: CodeUnavailable}
	// ErrBusy mirrors ai_asr_busy (429).
	ErrBusy = &Error{Code: CodeBusy}
	// ErrFailed mirrors ai_asr_failed (502).
	ErrFailed = &Error{Code: CodeFailed}
	// ErrDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429).
	ErrDailyQuotaExceeded = &Error{Code: CodeDailyQuotaExceeded}
	// ErrMemberQuotaExceeded mirrors ai_member_quota_exceeded (429).
	ErrMemberQuotaExceeded = &Error{Code: CodeMemberQuotaExceeded}
	// ErrDependencyUnavailable mirrors dependency_unavailable (503, fail closed).
	ErrDependencyUnavailable = &Error{Code: CodeDependencyUnavailable}
)

// BudgetGuard is the site-level triple-ceiling budget boundary the service
// consults (v11 AiBudgetGuard). Production wires the real budget.Service; the
// scope is always ScopeAI here.
type BudgetGuard interface {
	// HasSpendBudgetRemaining reports (read-only) whether the day's spend is
	// still below the limit. false → stop before calling/counting/charging. A
	// non-nil error means the counter cannot be read (fail closed).
	HasSpendBudgetRemaining(ctx context.Context, scope string) (bool, error)
	// AssertDailyCallBudget counts one call and rejects at/over the daily call
	// limit.
	AssertDailyCallBudget(ctx context.Context, scope string) error
	// RecordSpend accumulates costCents into the day's spend counter (success
	// only). A non-positive cost is a no-op.
	RecordSpend(ctx context.Context, scope string, costCents int) error
}

// QuotaService is the member-quota boundary (v11 AiMemberQuotaService). Charge
// reserves one unit of the member's daily quota and writes a ledger row
// (purpose ai_asr); Refund re-credits and flips the ledger status 1→2.
//
// The refund-once contract lives in the adapter, not here: a second Refund on
// the same ledger id must return false and re-credit nothing (v11 refund()
// conditional UPDATE status=1→2). The service calls Refund at most once per
// charged ledger, so a well-formed adapter cannot double-credit.
type QuotaService interface {
	// Charge reserves amount=1 for purpose, returning the ledger id (0 when the
	// quota feature is disabled or the caller is a guest). Insufficient quota
	// is ai_member_quota_exceeded.
	Charge(ctx context.Context, userID int64, purpose string) (int64, error)
	// Refund re-credits ledger id (conditionally status 1→2, refund once).
	// Returns whether it actually refunded.
	Refund(ctx context.Context, ledgerID int64) (bool, error)
}

// TranscribeInput is the typed outbound-call input (v11 AiAsrClient::transcribe).
type TranscribeInput struct {
	Endpoint string
	Secret   string
	Model    string
	Audio    []byte
	MIME     string
	Language *string
}

// Client is the outbound ASR boundary (v11 AiAsrClient). Any non-nil error
// from Transcribe is treated as an upstream failure → 502 ai_asr_failed and a
// quota refund.
type Client interface {
	Transcribe(ctx context.Context, in TranscribeInput) (string, error)
}

// AsrResult is the transcription payload (v11 `['text' => $text]`).
type AsrResult struct {
	Text string `json:"text"`
}

// MemberAsrService is the D14 member voice-transcription service contract
// (v11 MemberAsrService::transcribe). It is the interface the HTTP adapter
// depends on; *Service below is the concrete implementation.
type MemberAsrService interface {
	Transcribe(ctx context.Context, userID int64, audio []byte, language *string, duration *float64) (AsrResult, error)
}

// Service implements MemberAsrService over injected boundaries.
type Service struct {
	config ConfigProvider
	budget BudgetGuard
	quota  QuotaService
	client Client
	gate   Gate
	detect MIMEDetector
}

var _ MemberAsrService = (*Service)(nil)

// New returns a Service over the injected boundaries. Any nil dependency fails
// closed rather than silently degrading to an unprotected path:
//
//   - nil config → zero Config → 503 ai_asr_unavailable;
//   - nil budget → every call rejected 503 dependency_unavailable;
//   - nil quota → every call rejected 503 dependency_unavailable;
//   - nil client → the upstream call fails 502 ai_asr_failed (and the charged
//     quota is refunded);
//   - nil gate → every call rejected 503 dependency_unavailable (no unguarded
//     concurrency);
//   - nil detect → the default magic-byte detector (DetectMIME).
//
// Production wires the resolved ai config, the real budget.Service, the
// member-quota adapter, the real ASR client, a Valkey-backed gate and (optionally)
// a finfo-equivalent MIME detector.
func New(config ConfigProvider, budget BudgetGuard, quota QuotaService, client Client, gate Gate, detect MIMEDetector) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if budget == nil {
		budget = failClosedBudget{}
	}
	if quota == nil {
		quota = failClosedQuota{}
	}
	if client == nil {
		client = unavailableClient{}
	}
	if gate == nil {
		gate = failClosedGate{}
	}
	if detect == nil {
		detect = DetectMIME
	}
	return &Service{config: config, budget: budget, quota: quota, client: client, gate: gate, detect: detect}
}

// Transcribe implements POST /api/ai/voice/transcriptions (v11 transcribe(),
// MemberAsrService.php:54): unconfigured → 503 ai_asr_unavailable; reserve the
// in-flight slot (429 ai_asr_busy above asr_concurrency); then reject-style 422
// for size / MIME / language / duration; then the site spend stop (429
// ai_daily_quota_exceeded), the daily call count and the member-quota charge;
// then the upstream call — on failure refund the quota ledger (on a detached
// context) and return 502 ai_asr_failed without recording spend; on success
// record spend and return the text. The slot is released in every path.
func (s *Service) Transcribe(ctx context.Context, userID int64, audio []byte, language *string, duration *float64) (AsrResult, error) {
	cfg := s.config()
	if strings.TrimSpace(cfg.ASREndpoint) == "" || strings.TrimSpace(cfg.ASRSecret) == "" {
		return AsrResult{}, ErrUnavailable
	}

	// issue #2008: reserve the slot before the audio is read into memory and
	// release it in every path (finally).
	if err := s.gate.Acquire(ctx, userID); err != nil {
		return AsrResult{}, err
	}
	defer s.gate.Release(ctx, userID)

	// Reject-style validation, in v11 order, before any outbound call.
	if len(audio) == 0 || len(audio) > cfg.ASRMaxBytes {
		return AsrResult{}, ErrValidation
	}

	mime := s.detect(audio)
	if !mimeAllowed(mime) {
		return AsrResult{}, ErrValidation
	}

	if language != nil && !languageRe.MatchString(*language) {
		return AsrResult{}, ErrValidation
	}

	if duration != nil && (*duration <= 0 || *duration > float64(cfg.ASRMaxSeconds)) {
		return AsrResult{}, ErrValidation
	}

	// issue #2009: the spend-budget stop runs before the call count and the
	// member-quota charge — an exhausted budget makes no call, counts no call
	// and charges no quota.
	remaining, err := s.budget.HasSpendBudgetRemaining(ctx, ScopeAI)
	if err != nil {
		return AsrResult{}, ErrDependencyUnavailable
	}
	if !remaining {
		return AsrResult{}, ErrDailyQuotaExceeded
	}
	if err := s.budget.AssertDailyCallBudget(ctx, ScopeAI); err != nil {
		if errCode(err) == CodeDailyQuotaExceeded {
			return AsrResult{}, ErrDailyQuotaExceeded
		}
		return AsrResult{}, ErrDependencyUnavailable
	}

	ledgerID, err := s.quota.Charge(ctx, userID, PurposeASR)
	if err != nil {
		return AsrResult{}, err
	}

	text, err := s.client.Transcribe(ctx, TranscribeInput{
		Endpoint: cfg.ASREndpoint,
		Secret:   cfg.ASRSecret,
		Model:    cfg.ASRModel,
		Audio:    audio,
		MIME:     mime,
		Language: language,
	})
	if err != nil {
		s.refund(ctx, ledgerID)
		return AsrResult{}, ErrFailed
	}

	// issue #2009: only a successful transcription records spend; default 0 is
	// a no-op inside the budget guard.
	if err := s.budget.RecordSpend(ctx, ScopeAI, cfg.ASRCostCents); err != nil {
		return AsrResult{}, ErrDependencyUnavailable
	}

	return AsrResult{Text: text}, nil
}

// refund re-credits a charged ledger on a context detached from the request,
// with a short timeout, so an upstream failure still releases the reserved
// quota even after the caller has cancelled. The refund-once invariant is the
// adapter's; the service calls Refund at most once per ledger id.
func (s *Service) refund(ctx context.Context, ledgerID int64) {
	if ledgerID <= 0 {
		return
	}
	refundCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = s.quota.Refund(refundCtx, ledgerID)
}

// errCode extracts the v11 machine code carried by err. It prefers this
// package's structured *Error, then falls back to the bare Error() string: the
// budget package's *Error also implements Error() as the bare code string, so
// the string is the cross-package signal used to map ai_daily_quota_exceeded
// vs dependency_unavailable. Anything unrecognised fails closed as
// dependency_unavailable.
func errCode(err error) string {
	if c := Code(err); c != "" {
		return c
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// failClosedBudget rejects every call when no budget guard is wired (fail
// closed: no calls, no spend).
type failClosedBudget struct{}

func (failClosedBudget) HasSpendBudgetRemaining(context.Context, string) (bool, error) {
	return false, ErrDependencyUnavailable
}
func (failClosedBudget) AssertDailyCallBudget(context.Context, string) error {
	return ErrDependencyUnavailable
}
func (failClosedBudget) RecordSpend(context.Context, string, int) error {
	return ErrDependencyUnavailable
}

// failClosedQuota rejects every charge when no member-quota adapter is wired
// (fail closed: no un-metered transcription). A *configured* adapter reports
// quota-disabled / guest by returning ledger 0 with a nil error instead.
type failClosedQuota struct{}

func (failClosedQuota) Charge(context.Context, int64, string) (int64, error) {
	return 0, ErrDependencyUnavailable
}
func (failClosedQuota) Refund(context.Context, int64) (bool, error) { return false, nil }

// unavailableClient fails every transcription when no ASR client is wired
// (the upstream call cannot happen → 502 ai_asr_failed, quota refunded).
type unavailableClient struct{}

func (unavailableClient) Transcribe(context.Context, TranscribeInput) (string, error) {
	return "", ErrFailed
}
