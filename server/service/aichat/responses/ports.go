package responses

import (
	"context"
	"errors"
)

// Config is the resolved `ai_search` config scope read by the service (v11
// ConfigService::get('ai_search')). Only the entries the streaming slice
// consults are modeled; the gate (enabled / rate limit / captcha / daily
// budget / circuit) stays in a separate D14 slice wired by the HTTP adapter.
type Config struct {
	// Enabled is ai_search.enabled; ResponsesEnabled is ai_search.responses_enabled.
	// Enabled() requires both.
	Enabled          bool
	ResponsesEnabled bool
	// Provider / APIKey / APIBase / Model / Timeout / LLMCallCap drive the
	// thinking mode (v11 runThinking).
	Provider   string
	APIKey     string
	APIBase    string
	Model      string
	Timeout    float64 // seconds; clamped to >= 3
	LLMCallCap int     // clamped to >= 1
}

// ConfigProvider returns the resolved ai_search config, read fresh per call.
// A nil provider yields the zero Config (fail-closed: disabled, no model).
type ConfigProvider func() Config

// ThreadStore is the persistence boundary for ai_thread / ai_thread_message
// (v11 AiThreadService). All reads and writes carry the ownership condition
// (ThreadOwner): a thread that is not the caller's own is indistinguishable
// from one that does not exist — both surface as ErrNotFound.
type ThreadStore interface {
	// ResolveForTurn finds the session for a turn: by threadUID, else by
	// previousResponseID (the thread that produced that response), else creates
	// a new one. It returns the thread and whether it was created, or
	// ErrNotFound / ErrThreadMessageLimit (message_count+2 > MaxMessages).
	ResolveForTurn(ctx context.Context, owner ThreadOwner, threadUID, previousResponseID, input, searchMode string) (*Thread, bool, error)

	// DiscardIfEmpty deletes a thread only when it still has zero messages
	// (v11 discardIfEmpty). It is the rollback path for a freshly created,
	// never-written session.
	DiscardIfEmpty(ctx context.Context, threadID int64) error

	// AppendTurn writes one user + one assistant message and bumps
	// message_count by 2, atomically (v11 appendTurn).
	AppendTurn(ctx context.Context, threadID int64, responseID, input, answer string, payload map[string]any, searchMode string) error

	// AppendAssistant writes a single assistant message (resume path) and bumps
	// message_count by 1 (v11 appendAssistant).
	AppendAssistant(ctx context.Context, threadID int64, responseID, answer string, payload map[string]any) error

	// Context returns the recent turns' model-layer messages (role/content),
	// ascending (v11 context()).
	Context(ctx context.Context, threadID int64) ([]Message, error)

	// OwnedByID returns the thread when it belongs to owner, or nil when it
	// does not (v11 ownedById).
	OwnedByID(ctx context.Context, owner ThreadOwner, threadID int64) (*Thread, error)

	// ThreadIDByResponseID returns the thread id of the assistant message with
	// the given response_id, or 0 when none (v11 feedback lookup).
	ThreadIDByResponseID(ctx context.Context, responseID string) (int64, error)
}

// Quota is the member AI-credit boundary (v11 AiMemberQuotaService): the
// thinking mode charges one credit per member turn and refunds on rollback.
type Quota interface {
	// AssertCanSpend fails with ErrMemberQuotaExceeded when the member has no
	// credit left (v11 assertCanSpend).
	AssertCanSpend(ctx context.Context, userID int64) error
	// Charge deducts amount credits and returns a ledger id for a later
	// Refund; it fails with ErrMemberQuotaExceeded on a race/insufficient
	// balance (v11 charge).
	Charge(ctx context.Context, userID int64, purpose string, amount int, refType, refID string) (int64, error)
	// Refund returns the credits of a ledger entry; it is idempotent
	// (refunding twice only returns once). Errors are best-effort on rollback.
	Refund(ctx context.Context, ledgerID int64) error
}

// Recaller is the catalog recall boundary (v11 AiChatService::recall): the
// fast mode's single step and the thinking mode's catalog_search tool.
type Recaller interface {
	Recall(ctx context.Context, query string, terms []string, mid int, limit int, filter CatalogFilter, rerank bool) (RecallResult, error)
}

// Expander is the semantic term expansion boundary (v11 AiSearchService::expandTerms).
type Expander interface {
	ExpandTerms(ctx context.Context, scope, query string) ([]string, error)
}

// Reranker is the vector re-rank boundary (v11 AiEmbeddingRerank::rerank).
type Reranker interface {
	Rerank(ctx context.Context, query string, cards []Card, doc func(Card) string) ([]Card, error)
}

// Federation is the external directory boundary (v11 ExternalFederationService::searchAndStore).
type Federation interface {
	SearchAndStore(ctx context.Context, query, kind string, limit int) ([]ExternalItem, error)
}

// ImageService is the member image boundary (v11 MemberAiImageService):
// Enabled gates the image_generation tool; Create enqueues a task; Statuses
// back-fills task states; PromptMax caps the prompt length.
type ImageService interface {
	Enabled() bool
	PromptMax() int
	Create(ctx context.Context, userID int64, prompt, threadUID string) (ImageTask, error)
	Statuses(ctx context.Context, userID int64, ids []int64) ([]ImageTask, error)
}

// Driver is the streaming model boundary for the thinking mode (v11
// AiStreamingDriverInterface::stream). on receives text/reasoning deltas and
// must return any writer error (disconnect) so Stream stops; Stream returns the
// accumulated text plus the model's tool calls.
type Driver interface {
	Stream(ctx context.Context, req DriverRequest, on func(DriverEvent) error) (DriverResult, error)
}

// DriverRequest is the outbound completion request assembled by runThinking.
type DriverRequest struct {
	Endpoint        string
	Secret          string
	Model           string
	SystemPrompt    string
	MaxOutputTokens int
	TimeoutSeconds  float64
	History         []Message
	Tools           []Tool
	Temperature     float64
	ToolChoice      string
}

// DriverEvent is one streamed delta (text or reasoning).
type DriverEvent struct {
	Type string // "text_delta" | "reasoning_delta"
	Text string
}

// DriverResult is the finished stream result (text + tool calls).
type DriverResult struct {
	Text      string
	ToolCalls []ToolCall
}

// Limiter records the outcome of each thinking-mode model call for the circuit
// breaker / LLM-call ledger (v11 AiChatLimiter::recordLlmCall). A nil limiter
// is a no-op.
type Limiter interface {
	RecordLlmCall(success bool)
}

// ActionStore is the persistence boundary for ai_client_action (v11
// AiClientActionService): the pending client action created when the model
// calls a client tool, and the conditional claim (pending→consumed) on resume.
type ActionStore interface {
	// Find loads a pending action by (action_id, response_id); ok=false when
	// absent.
	Find(ctx context.Context, actionID, responseID string) (*ClientAction, bool, error)
	// Consume performs the guarded claim `UPDATE ... WHERE status=pending`;
	// matched=false when a concurrent request already consumed it.
	Consume(ctx context.Context, id int64) (bool, error)
	// Create records a pending action and returns its action_id.
	Create(ctx context.Context, in ClientActionInput) (string, error)
	// Release returns a consumed action to pending (resume failed/disconnected).
	Release(ctx context.Context, id int64) error
}

// ClientActionInput is what ActionStore.Create needs to record one pending
// action, including the serialized resume snapshot (history/agent/calls/
// tool_call_id/request).
type ClientActionInput struct {
	ThreadID   int64
	ResponseID string
	Name       string
	Arguments  map[string]any
	StateJSON  string
	CreatedAt  string
}

// FeedbackStore is the persistence boundary for ai_response_feedback (v11
// AiResponseFeedbackService). feedback is one-row-per-caller (update on
// resubmit); bug_report is append-only up to MaxBugReports.
type FeedbackStore interface {
	// FindFeedbackID returns the existing feedback row id and created_at for
	// (response_id, kind, owner), or (0, "", false) when none.
	FindFeedbackID(ctx context.Context, responseID, kind string, owner ThreadOwner) (id int64, createdAt string, found bool, err error)
	// Insert writes one feedback/bug-report row and returns its id.
	Insert(ctx context.Context, in FeedbackInput) (int64, error)
	// Update overwrites an existing feedback row (rating/reason/detail).
	Update(ctx context.Context, id int64, rating, reason string, detail map[string]any) error
	// CountBugReports counts the bug_report rows for (response_id, owner).
	CountBugReports(ctx context.Context, responseID string, owner ThreadOwner) (int, error)
}

// FeedbackInput is what FeedbackStore.Insert needs to write one row.
type FeedbackInput struct {
	ResponseID string
	ThreadID   int64
	UserID     int64
	ClientID   string
	Kind       string
	Rating     string
	Reason     string
	Detail     map[string]any
	CreatedAt  string
	UpdatedAt  string
}

// FeedbackRow is one ai_response_feedback row view.
type FeedbackRow struct {
	ID         int64
	ResponseID string
	ThreadID   int64
	UserID     int64
	ClientID   string
	Kind       string
	Rating     string
	Reason     string
	Detail     map[string]any
	CreatedAt  string
	UpdatedAt  string
}

// VariantResolver is the catalog boundary used by compare_candidates and the
// client-action snapshot validation (v11 AiClientTools::sameNameVariants /
// variantsNamed / validateTarget).
type VariantResolver interface {
	// ValidateTarget checks that a title (variantID) is visible and that the
	// optional group/episode belong to it, returning the normalized target or
	// (nil, nil) when invalid.
	ValidateTarget(ctx context.Context, variantID *int64, groupID, episode *int64) (*PlaybackTarget, error)
	// SameNameVariants lists the visible same-name titles of variantID.
	SameNameVariants(ctx context.Context, variantID int64) ([]Variant, error)
	// VariantsNamed lists the visible titles exactly named title.
	VariantsNamed(ctx context.Context, title string) ([]Variant, error)
}

// NonRetryable wraps an upstream driver failure that must not be retried
// (v11 AiTestEnvironmentBlockedException / AiCapabilityUnsupportedException /
// BlockedUrlException). Any other driver error is retryable (NetworkException /
// AiStreamInterruptedException / AiResponseInvalidException).
type NonRetryable struct {
	Err error
}

func (e *NonRetryable) Error() string {
	if e == nil || e.Err == nil {
		return "non-retryable upstream failure"
	}
	return e.Err.Error()
}

// Unwrap returns the wrapped cause.
func (e *NonRetryable) Unwrap() error { return e.Err }

// upstreamRetryable reports whether a driver failure is retryable (v11
// runThinking retryable classification).
func upstreamRetryable(err error) bool {
	var nr *NonRetryable
	return !errors.As(err, &nr)
}
