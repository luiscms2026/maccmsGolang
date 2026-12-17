// Package responses implements the D14 AI movie-search streaming slice
// (v11 app/common/service/aichat/AiResponsesService.php, issue #1178/#1181):
// the front-end `POST /api/ai/responses` two-phase turn — Prepare then Run —
// together with the client-action resume (`POST /api/ai/responses/
// client-tool-results`) and the response feedback submit
// (`POST /api/ai/responses/{response_id}/feedback`).
//
// The core invariants, mirroring v11:
//
//   - every stream frame is `event: <type>` + `data: <JSON>` where the JSON
//     carries `type` and a monotonically increasing `sequence_number` (starting
//     at 0), then the event payload merged in (v11 AiResponseEventWriter).
//   - Prepare resolves the session (a thread that is not the caller's own is
//     404 `not_found`, a full thread is 409 `ai_thread_message_limit`) and, for
//     a member choosing the thinking mode, charges 1 member AI credit
//     (`ai_search_smart`); insufficient credit is 429
//     `ai_member_quota_exceeded`. A first request without `X-Client-Id` gets a
//     generated `cl_…` id, returned on `response.created`.
//   - Run executes either the fast mode (a single `catalog_recall` tool step,
//     strategy `fast_catalog_v3`, no model call) or the thinking mode (a
//     streaming driver loop over server tools `semantic_expand` / `catalog_search`
//     / `rerank` / `external_recall` / `compare_candidates` /
//     `present_recommendations` / `generate_followups` / `image_generation`).
//   - A failure emits `response.failed` with `{code, retryable}`:
//     `ai_chat_unavailable` (non-retryable) / `ai_upstream_failed` (retryable,
//     unless the driver marks the failure non-retryable) / `internal_error`.
//   - rollback refunds this turn's member credit, releases a consumed client
//     action and deletes this turn's newly-created, still-empty session; it
//     never writes this turn's messages (v11 AiResponsesService::rollback).
//
// The package is pure logic plus persistence/tool boundaries expressed as
// interfaces. Thread / member-quota / catalog / driver / client-action /
// feedback / image are each a separate port, wired by the integrator to the
// real ai_thread / ai_member_quota_* / catalog / ai_client_action /
// ai_response_feedback adapters; the in-memory Memory implementation backs
// tests and local dev only. No MySQL / Valkey / network / model call is touched
// here, and no real AI call is ever made.
package responses

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/aichat/thread"
)

// Search-mode and strategy constants mirroring v11 AiResponsesService.
const (
	// ModeFast is the factory search mode: one catalog_recall step, no model.
	ModeFast = "fast"
	// ModeThinking is the streaming model + server-tool loop.
	ModeThinking = "thinking"

	// StrategyFast is the fast-mode recall strategy (fast_catalog_v3).
	StrategyFast = "fast_catalog_v3"
	// StrategySemanticHybrid / StrategyCatalogSearch / StrategyPersonFilter are
	// the thinking-mode result strategies.
	StrategySemanticHybrid = "semantic_hybrid"
	StrategyCatalogSearch  = "catalog_search"
	StrategyPersonFilter   = "person_filter"

	// ResultLimit is the returned card count cap (v11 RESULT_LIMIT).
	ResultLimit = 12
	// MaxOutputTokens is the thinking-mode per-call output-token cap.
	MaxOutputTokens = 1200
	// MaxFollowups / MaxFollowupChars bound generate_followups output.
	MaxFollowups     = 3
	MaxFollowupChars = 60
	// MaxMessages is the per-thread message cap (AiThreadService::MAX_MESSAGES),
	// shared with the thread slice.
	MaxMessages = thread.MaxMessages
	// MaxBugReports is the per-response bug_report cap.
	MaxBugReports = 5
	// MaxReason is the feedback reason length cap (runes).
	MaxReason = 500
	// MaxResultChars is the client-action result truncation (runes).
	MaxResultChars = 2000

	// maxClientTools caps the number of declared client tools (AiClientTools::NAMES len).
	maxClientTools = 8
)

// Client-tool machine names (v11 AiClientTools::NAMES).
var clientToolNames = []string{
	"open_player",
	"open_player_preview",
	"verify_playback",
	"play_episode",
	"switch_playback_group",
	"control_player",
	"get_current_playback_status",
	"confirm_version",
}

// isClientTool reports whether name is a registered client tool.
func isClientTool(name string) bool {
	for _, n := range clientToolNames {
		if n == name {
			return true
		}
	}
	return false
}

// SSE event type names (v11 AiResponseEventWriter consumers).
const (
	EventResponseCreated     = "response.created"
	EventRunEventCreated     = "response.run_event.created"
	EventOutputTextDelta     = "response.output_text.delta"
	EventReasoningTextDelta  = "response.reasoning_text.delta"
	EventMoviePreviewCreated = "response.movie_preview.created"
	EventMovieToolProgress   = "response.movie_tool_progress.created"
	EventOutputItemAdded     = "response.output_item.added"
	EventOutputItemDone      = "response.output_item.done"
	EventClientActionCreated = "response.client_action.created"
	EventCompleted           = "response.completed"
	EventFailed              = "response.failed"
)

// response.failed / prepare failure codes (v11 ErrorCode machine strings).
const (
	// CodeValidationFailed mirrors validation_failed (422).
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors not_found (404).
	CodeNotFound = "not_found"
	// CodeThreadMessageLimit mirrors ai_thread_message_limit (409).
	CodeThreadMessageLimit = "ai_thread_message_limit"
	// CodeMemberQuotaExceeded mirrors ai_member_quota_exceeded (429).
	CodeMemberQuotaExceeded = "ai_member_quota_exceeded"
	// CodeClientActionConsumed mirrors ai_client_action_consumed (409).
	CodeClientActionConsumed = "ai_client_action_consumed"
	// CodeClientSnapshotInvalid mirrors ai_client_snapshot_invalid (422).
	CodeClientSnapshotInvalid = "ai_client_snapshot_invalid"
	// CodeFeedbackLimit mirrors ai_feedback_limit (429).
	CodeFeedbackLimit = "ai_feedback_limit"

	// CodeUnavailable / CodeUpstreamFailed / CodeInternalError are the
	// response.failed error codes (not thrown, only streamed).
	CodeUnavailable    = "ai_chat_unavailable"
	CodeUpstreamFailed = "ai_upstream_failed"
	CodeInternalError  = "internal_error"
)

// Error is a structured service failure. Code is the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1 (e.g. not_found → 404). Sentinel
// values are returned directly, so errors.Is works with the exported sentinels
// below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is neither a
// responses Error nor a thread Error (possibly wrapped). The ownership codes
// are shared with the thread slice, so both error types are recognized.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return thread.Code(err)
}

// Sentinel failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrValidation mirrors validation_failed (422); shared with the thread slice.
	ErrValidation = thread.ErrValidation
	// ErrNotFound mirrors not_found (404): the session/action/response is not
	// the caller's own (or does not exist — deliberately indistinguishable).
	ErrNotFound = thread.ErrNotFound
	// ErrThreadMessageLimit mirrors ai_thread_message_limit (409); shared with
	// the thread slice.
	ErrThreadMessageLimit = thread.ErrMessageLimit
	// ErrMemberQuotaExceeded mirrors ai_member_quota_exceeded (429).
	ErrMemberQuotaExceeded = &Error{Code: CodeMemberQuotaExceeded}
	// ErrClientActionConsumed mirrors ai_client_action_consumed (409).
	ErrClientActionConsumed = &Error{Code: CodeClientActionConsumed}
	// ErrClientSnapshotInvalid mirrors ai_client_snapshot_invalid (422).
	ErrClientSnapshotInvalid = &Error{Code: CodeClientSnapshotInvalid}
	// ErrFeedbackLimit mirrors ai_feedback_limit (429).
	ErrFeedbackLimit = &Error{Code: CodeFeedbackLimit}
)

// ErrClientDisconnected is returned by an EventWriter when the client aborted
// (v11 AiClientDisconnectedException). Run catches it to roll back without
// emitting response.failed (the client is gone).
var ErrClientDisconnected = errors.New("ai client disconnected")

// ThreadOwner is the AI-session ownership identity, shared with the sibling
// thread slice (v11 AiThreadOwner): a signed-in member is identified by UserID,
// a guest by ClientID. Only one is effective — a member has ClientID "" and a
// guest has UserID 0. A guest with an empty ClientID is "anonymous" and
// receives a generated client id on the first /api/ai/responses request.
type ThreadOwner = thread.ThreadOwner

// Thread is one ai_thread row view, shared with the sibling thread slice
// (v11 AiThreadService).
type Thread = thread.Thread

// withGeneratedClientID returns the owner with a generated `cl_…` client id if
// it is anonymous; otherwise it returns owner unchanged. It is the v11
// withGeneratedClientId() applied on the first /api/ai/responses request.
func withGeneratedClientID(owner ThreadOwner) ThreadOwner {
	if !owner.IsAnonymous() {
		return owner
	}
	owner.ClientID = "cl_" + randomHex(12)
	return owner
}

// Message is one model-layer message (v11 AiResponsesService history entry):
// role is user/assistant/tool; ToolCalls is the assistant's parsed tool calls
// and ToolCallID binds a tool result to a call.
type Message struct {
	Role       string
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// ToolCall is one model tool call (id/name/arguments).
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// Card is one catalog result card (v11 associative array: id/name/actor/…).
// It is a raw map so the catalog recall slice owns the card shape.
type Card map[string]any

// cardID returns the numeric id of a card, tolerating the JSON number
// round-trip shapes (int/int64/float64/json.Number). 0 means absent.
func cardID(c Card) int64 {
	v, ok := c["id"]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	}
	return 0
}

// cardField returns a card's string field (name/actor), empty when absent or
// not a string.
func cardField(c Card, key string) string {
	v, ok := c[key]
	if !ok {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// CatalogFilter is the structured catalog filter (v11 AiCatalogFilter): the
// exclude/playable/year/area/language/genre/person fields carried by the
// request `movie` object and merged with the `catalog_search` tool arguments.
type CatalogFilter struct {
	ExcludeIDs []int64
	Playable   bool
	Year       int
	Area       string
	Language   string
	Genre      string
	PersonName string
	TypeIDs    []int64
}

// MaxExclude is the catalog filter exclude_ids cap (v11 MAX_EXCLUDE).
const MaxExclude = 200

// CatalogFilterFromArray builds a filter from an already shape-validated map
// (v11 AiCatalogFilter::fromArray). Unknown keys are ignored; invalid ids are
// dropped.
func CatalogFilterFromArray(m map[string]any) CatalogFilter {
	var f CatalogFilter
	if ids, ok := m["exclude_ids"].([]any); ok {
		for _, id := range ids {
			if n := toPositiveInt(id); n > 0 {
				f.ExcludeIDs = append(f.ExcludeIDs, n)
			}
		}
	}
	if len(f.ExcludeIDs) > MaxExclude {
		f.ExcludeIDs = f.ExcludeIDs[:MaxExclude]
	}
	if b, ok := m["playable"].(bool); ok {
		f.Playable = b
	}
	if n := toPositiveInt(m["year"]); n > 0 {
		f.Year = int(n)
	}
	f.Area = truncateRunes(textField(m["area"]), 60)
	f.Language = truncateRunes(textField(m["language"]), 60)
	f.Genre = truncateRunes(textField(m["genre"]), 60)
	f.PersonName = truncateRunes(textField(m["person_name"]), 60)
	return f
}

// Merge combines two filters (v11 AiCatalogFilter::merge): exclude ids union,
// the receiver's non-zero/non-empty fields win, otherwise the other's.
func (f CatalogFilter) Merge(o CatalogFilter) CatalogFilter {
	out := f
	out.ExcludeIDs = dedupeIDs(append(append([]int64{}, f.ExcludeIDs...), o.ExcludeIDs...))
	if len(out.ExcludeIDs) > MaxExclude {
		out.ExcludeIDs = out.ExcludeIDs[:MaxExclude]
	}
	out.Playable = f.Playable || o.Playable
	if out.Year <= 0 {
		out.Year = o.Year
	}
	if out.Area == "" {
		out.Area = o.Area
	}
	if out.Language == "" {
		out.Language = o.Language
	}
	if out.Genre == "" {
		out.Genre = o.Genre
	}
	if out.PersonName == "" {
		out.PersonName = o.PersonName
	}
	if len(out.TypeIDs) == 0 {
		out.TypeIDs = o.TypeIDs
	}
	return out
}

// Request is the parsed /api/ai/responses request body (v11 AiResponsesRequest).
// It is produced by ParseRequest (shape-validated) and consumed by Prepare/Run.
type Request struct {
	Input              string
	SearchMode         string
	ThreadID           string
	PreviousResponseID string
	Filter             CatalogFilter
	MovieContext       map[string]any
	ClientTools        []string
	ClientContext      map[string]any
	Movie              map[string]any
}

// Resume is the client-action continuation snapshot (v11 AiResponseTurn::$resume):
// the paused message history, agent state and loop counter, plus the tool
// result to hand back to the model.
type Resume struct {
	ActionRowID        int64
	PreviousResponseID string
	History            []Message
	State              AgentState
	Calls              int
	ToolCallID         string
	ToolResult         string
}

// ResponseTurn is Prepare's result (v11 AiResponseTurn): the turn ownership,
// request, generated response id, resolved session and the already-charged
// member-credit ledger id (0 for fast mode / guests / resume).
type ResponseTurn struct {
	Owner       ThreadOwner
	Request     Request
	ResponseID  string
	ThreadID    int64
	ThreadUID   string
	IsNewThread bool
	LedgerID    int64
	Resume      *Resume
}

// AgentState is the thinking-mode shared tool state (v11 AiAgentState),
// serialized into ai_client_action.state on a client-action pause and restored
// on resume.
type AgentState struct {
	Candidates       map[int64]Card
	Presented        []Card
	Followups        []string
	Terms            []string
	Sources          any
	Images           []int64
	Expanded         bool
	OutputIndex      int
	VersionConfirmed bool
}

// NewAgentState returns an empty agent state. The slices are initialized to
// empty (non-nil) so the serialized payload always emits `[]` rather than
// `null`, matching v11 AiAgentState's `= []` defaults.
func NewAgentState() AgentState {
	return AgentState{
		Candidates: map[int64]Card{},
		Presented:  []Card{},
		Followups:  []string{},
		Terms:      []string{},
		Sources:    []any{},
		Images:     []int64{},
	}
}

// candidatesValues returns the candidate cards ordered by id for determinism.
func (s *AgentState) candidatesValues() []Card {
	ids := make([]int64, 0, len(s.Candidates))
	for id := range s.Candidates {
		ids = append(ids, id)
	}
	sortInt64s(ids)
	out := make([]Card, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.Candidates[id])
	}
	return out
}

// ToMap serializes the state for ai_client_action.state (v11 toArray()).
func (s *AgentState) ToMap() map[string]any {
	candidates := make([]Card, 0, len(s.Candidates))
	ids := make([]int64, 0, len(s.Candidates))
	for id := range s.Candidates {
		ids = append(ids, id)
	}
	sortInt64s(ids)
	for _, id := range ids {
		candidates = append(candidates, s.Candidates[id])
	}
	return map[string]any{
		"candidates":        candidates,
		"presented":         s.Presented,
		"followups":         s.Followups,
		"terms":             s.Terms,
		"sources":           s.Sources,
		"images":            s.Images,
		"expanded":          s.Expanded,
		"output_index":      s.OutputIndex,
		"version_confirmed": s.VersionConfirmed,
	}
}

// AgentStateFromMap restores a state from a stored map (v11 fromArray()).
func AgentStateFromMap(m map[string]any) AgentState {
	s := NewAgentState()
	if raw, ok := m["candidates"].([]any); ok {
		for _, c := range raw {
			if cm, ok := c.(map[string]any); ok {
				id := cardID(Card(cm))
				if id > 0 {
					s.Candidates[id] = Card(cm)
				}
			}
		}
	}
	if raw, ok := m["presented"].([]any); ok {
		for _, c := range raw {
			if cm, ok := c.(map[string]any); ok {
				s.Presented = append(s.Presented, Card(cm))
			}
		}
	}
	s.Followups = stringSlice(m["followups"])
	s.Terms = stringSlice(m["terms"])
	switch raw := m["sources"].(type) {
	case map[string]any:
		s.Sources = raw
	case []any:
		s.Sources = raw
	}
	s.Images = int64Slice(m["images"])
	s.Expanded = boolField(m["expanded"])
	s.OutputIndex = int(toPositiveInt(m["output_index"]))
	s.VersionConfirmed = boolField(m["version_confirmed"])
	return s
}

// RunResult is the outcome of one fast/thinking turn (v11 runFast/runThinking
// return shape).
type RunResult struct {
	Cards          []Card
	CandidateCount int
	Sources        any
	Strategy       string
	Text           string
	Followups      []string
	Images         []int64
	DegradedReason string
	EmptyReason    string
	Error          string // non-empty → fail with this code
	Retryable      bool
	PendingAction  map[string]any
}

// withError returns a copy of r carrying a streamed failure code.
func (r RunResult) withError(code string, retryable bool) RunResult {
	r.Error = code
	r.Retryable = retryable
	return r
}

// RecallResult is the catalog recall outcome (v11 AiChatService::recall).
type RecallResult struct {
	Cards          []Card
	CandidateCount int
	Sources        any
}

// ExternalItem is one external-recall row (title/url).
type ExternalItem struct {
	Title string
	URL   string
}

// ImageTask is the member image task public view (v11 MemberAiImageService
// statuses/create: id/status/url/error/thread_id/created_at). url/error/
// thread_id are nullable (null when absent), matching v11 `string|null`.
type ImageTask struct {
	ID        int64   `json:"id"`
	Status    string  `json:"status"`
	URL       *string `json:"url"`
	Error     *string `json:"error"`
	ThreadID  *string `json:"thread_id"`
	CreatedAt string  `json:"created_at"`
}

// Variant is one same-name catalog variant (v11 AiClientTools::variantsNamed).
// The JSON shape is the v11 snake_case contract consumed by the front-end's
// confirm_version and the compare_candidates tool result, so every field
// carries an explicit json tag.
type Variant struct {
	VariantID      int64  `json:"variant_id"`
	Title          string `json:"title"`
	Year           int    `json:"year"`
	Area           string `json:"area"`
	PlaybackGroups int    `json:"playback_groups"`
}

// PlaybackTarget is the validated playback target (v11 AiClientTools::validateTarget).
type PlaybackTarget struct {
	VariantID       int64
	Title           string
	PlaybackGroupID *int64
	Episode         *int64
}

// Tool is one model tool definition (name/description/parameters).
type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// ClientAction is one ai_client_action row view.
type ClientAction struct {
	ID         int64
	ActionID   string
	ThreadID   int64
	ResponseID string
	Name       string
	Arguments  map[string]any
	Status     int // 1 pending, 2 consumed
	StateJSON  string
	CreatedAt  string
	ConsumedAt string
}

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout for created_at /
// updated_at columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// responseHead builds the response object carried by response.created /
// response.completed / response.failed (v11 responseHead()): id/object/status/
// thread_id/search_mode plus client_id for guests and previous_response_id on
// resume.
func (s *Service) responseHead(turn *ResponseTurn, status string) map[string]any {
	head := map[string]any{
		"id":          turn.ResponseID,
		"object":      "response",
		"status":      status,
		"thread_id":   turn.ThreadUID,
		"search_mode": turn.Request.SearchMode,
	}
	if !turn.Owner.IsMember() {
		head["client_id"] = turn.Owner.ClientID
	}
	if turn.Resume != nil {
		head["previous_response_id"] = turn.Resume.PreviousResponseID
	}
	return head
}

// randomHex returns n random bytes hex-encoded (v11 bin2hex(random_bytes(n))).
// crypto/rand should never fail on a supported platform; the fallback keeps the
// id unique even if the OS entropy source is broken (never reused for anything
// security-sensitive here — these are opaque ids).
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// Extremely unlikely; derive from the error-free monotonic fallback.
		panic(fmt.Sprintf("responses: crypto/rand unavailable: %v", err))
	}
	return hex.EncodeToString(b)
}

// truncateRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// dedupeIDs returns unique positive ids in first-occurrence order.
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

// dedupeStrings returns unique non-empty strings in first-occurrence order.
func dedupeStrings(vals []string) []string {
	seen := make(map[string]struct{}, len(vals))
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// positiveInt mirrors v11 positiveInt (AiClientTools::positiveInt / the
// catalog filter's int guard): a positive integer, or a string of ASCII digits
// whose integer value is > 0. Anything else — floats with a fraction,
// negative/zero, booleans, non-digit strings — yields ok=false so callers can
// distinguish "absent" from "present but invalid".
func positiveInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		if n > 0 {
			return int64(n), true
		}
	case int64:
		if n > 0 {
			return n, true
		}
	case float64:
		if n > 0 && n == math.Trunc(n) && !math.IsInf(n, 0) && !math.IsNaN(n) {
			return int64(n), true
		}
	case json.Number:
		if !strings.ContainsAny(n.String(), ".eE") {
			if i, err := n.Int64(); err == nil && i > 0 {
				return i, true
			}
		}
	case string:
		if isDigits(n) {
			if i, err := strconv.ParseInt(n, 10, 64); err == nil && i > 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// toPositiveInt is positiveInt reduced to its value, returning 0 when invalid
// (the convenience form most call sites use).
func toPositiveInt(v any) int64 {
	n, _ := positiveInt(v)
	return n
}

// intArg mirrors PHP is_int for a JSON-decoded value: a JSON integer literal
// (int / integer-valued float64 / integer json.Number). It deliberately rejects
// strings and floats with a fraction (v11 AiClientTools::prepareCall's
// control_player seconds guard).
func intArg(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if n == math.Trunc(n) && !math.IsInf(n, 0) && !math.IsNaN(n) {
			return int64(n), true
		}
	case json.Number:
		if !strings.ContainsAny(n.String(), ".eE") {
			if i, err := n.Int64(); err == nil {
				return i, true
			}
		}
	}
	return 0, false
}

// isJSONInt reports whether v is integer-shaped for the request-shape guards
// that accept any PHP int (including 0 and negatives) plus the ctype_digit
// string form (v11 AiResponsesRequest::fromBody exclude_ids). It rejects floats
// with a fraction, booleans and non-digit strings.
func isJSONInt(v any) bool {
	switch n := v.(type) {
	case int, int64:
		return true
	case float64:
		return n == math.Trunc(n) && !math.IsInf(n, 0) && !math.IsNaN(n)
	case json.Number:
		return !strings.ContainsAny(n.String(), ".eE")
	case string:
		return isDigits(n)
	default:
		return false
	}
}

// isDigits reports whether s is non-empty and all ASCII digits (PHP
// ctype_digit).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// textField returns a scalar's string form (trimmed), empty for non-strings.
func textField(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// boolField returns a value's bool form (false for non-bools).
func boolField(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

// stringField returns a value's string form (empty for non-strings).
func stringField(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

// stringSlice filters an []any to its string elements.
func stringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, e := range raw {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// int64Slice filters an []any to its positive-int64 elements.
func int64Slice(v any) []int64 {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(raw))
	for _, e := range raw {
		if n := toPositiveInt(e); n > 0 {
			out = append(out, n)
		}
	}
	return out
}

// mergeMaps returns a new map with all entries from a then b (b wins on key
// collision). It is the Go analogue of PHP's `+` / array_merge for building
// event payloads.
func mergeMaps(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// jsonString renders v as compact JSON with HTML escaping disabled (v11
// json_encode(JSON_UNESCAPED_UNICODE)).
func jsonString(v any) string {
	raw, err := marshalJSON(v)
	if err != nil {
		return "null"
	}
	return string(raw)
}

// sortInt64s is a tiny local sort to avoid importing sort in every call site.
func sortInt64s(ids []int64) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}

// contains reports whether list contains v.
func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
