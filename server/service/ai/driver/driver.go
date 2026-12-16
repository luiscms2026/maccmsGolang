// Package driver implements the D14 outbound AI driver contract (v11
// app/common/service/ai/AiDriverInterface.php + AiDriverRegistry.php): the
// single interface every AI driver implements, the explicit registry of
// registered driver codes and their capability bits (streaming / tools), the
// test-environment guard, the pre-send SSRF boundary, and a FakeDriver
// stand-in so no test ever performs a real outbound call.
//
// The production OpenAI-compatible client (v11 AiClient + CurlAiTransport) is
// deliberately NOT part of this package: real third-party calls are out of
// scope for the evaluation and remain to be wired by the integrator after
// authorization. This package owns only the contract and the boundaries the
// production client must respect:
//
//   - every driver implements Driver (Complete), and optionally StreamingDriver
//     (Stream) when the registry marks it streaming-capable;
//   - Capabilities mirrors AiDriverRegistry::CAPABILITIES: only
//     openai_compatible currently supports streaming and tools; the other
//     registered codes (anthropic, gemini) are not implemented, so callers must
//     downgrade rather than silently drop tools or use the stream path;
//   - before any send, the endpoint must pass ValidateForSend (http/https
//     protocol whitelist + private/loopback/link-local/reserved IP blacklist,
//     with a DNS re-check of every candidate), otherwise the request never
//     leaves the process;
//   - the secret is used exclusively to build the Authorization: Bearer header
//     and never appears in a request body, an exception message or a log line;
//   - the production transport must call AssertNotTestEnvironment as its very
//     first step and refuse real outbound under app_env=testing
//     (ErrTestEnvironmentBlocked), so an accidentally un-mocked driver cannot
//     make a real, paid call from a test.
//
// The package is pure logic plus an injectable Resolver boundary: no database,
// network or real model call is performed here, and tests run entirely
// in-memory against the FakeDriver.
package driver

import "context"

// DefaultIdleTimeoutSeconds is the streaming idle-timeout default (v11
// AiCompletionRequest::DEFAULT_IDLE_TIMEOUT_SECONDS): a thinking model can be
// silent for many seconds before the first delta, so 30 is chosen.
const DefaultIdleTimeoutSeconds = 30.0

// Request is one AI completion call's full parameter set (v11
// AiCompletionRequest). Endpoint / Secret / Model are read fresh per call by
// the job/transport layer from the config scope (not cached on a long-lived
// object); MaxOutputTokens is the budget-clamped value; TimeoutSeconds is the
// single-call wall-clock cap. Driver defaults to DriverOpenAICompatible.
type Request struct {
	Endpoint        string
	Secret          string
	Model           string
	Prompt          string
	MaxOutputTokens int
	TimeoutSeconds  float64

	// Driver is the registered driver code (default DriverOpenAICompatible).
	Driver string

	// SystemPrompt is the optional system prompt; "" means none.
	SystemPrompt string
	// Images are image inputs (data:image/...;base64,... or https://...).
	Images []string
	// History are the prior turns (system → history → current prompt).
	History []Turn
	// Temperature, when non-nil, is written to the OpenAI-compatible body.
	Temperature *float64
	// IncludeMaxTokensInPayload controls whether max_tokens is emitted.
	IncludeMaxTokensInPayload bool
	// JSONObject requests a json_object response_format.
	JSONObject bool
	// Tools are the callable function definitions (empty = no tools key).
	Tools []Tool
	// ToolChoice is "auto"/"none"/"required" or a function name (nil = omit).
	ToolChoice *string
	// IdleTimeoutSeconds is the streaming idle cap (0 means DefaultIdleTimeoutSeconds).
	IdleTimeoutSeconds float64
}

// Turn is one history message (v11 AiCompletionRequest history entry). A tool
// call turn has Role "assistant" with ToolCalls set and (usually) empty
// Content; a tool result turn has Role "tool" with ToolCallID set.
type Turn struct {
	Role       string // user / assistant / tool
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// Tool is a callable function definition (v11 AiCompletionRequest tools entry):
// {name, description?, parameters?(JSON Schema)}.
type Tool struct {
	Name        string
	Description string
	Parameters  any
}

// ToolCall is one model-initiated tool call (v11 AiToolCall). Arguments is the
// raw JSON string as the model produced it — the driver never decodes it.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// UsesTools reports whether the request carries tool-call material: a non-empty
// tools list, or any history turn that is a tool result (role "tool") or a
// tool-call turn (ToolCalls non-empty). v11 AiCompletionRequest::usesTools.
//
// v11 tests `isset($turn['tool_calls'])`, which is true for an empty PHP array;
// Go cannot distinguish "the key is absent" from "an empty slice", so a Turn
// whose ToolCalls is an empty (non-nil) slice is treated as having no tool
// calls. This is the only representable reading and has no practical effect:
// a tool-call turn always carries at least one ToolCall, and an empty slice is
// the idiomatic "absent" value.
func (r Request) UsesTools() bool {
	if len(r.Tools) > 0 {
		return true
	}
	for _, t := range r.History {
		if t.Role == "tool" || len(t.ToolCalls) > 0 {
			return true
		}
	}
	return false
}

// Result is the successful completion result (v11 AiCompletionResult). Text may
// be empty when the model answered with tool calls only; OutputTokens is the
// real token count the driver extracted (0 when it could not). FinishReason is
// "" when the provider gave none.
type Result struct {
	Text         string
	OutputTokens int
	ToolCalls    []ToolCall
	FinishReason string
}

// Driver is the outbound AI driver contract (v11 AiDriverInterface). AiJobService
// depends only on this interface and never knows how a concrete driver sends a
// request. Errors are one of the driver-specific types in errors.go (blocked
// URL, invalid response, capability unsupported, test-environment guard) or a
// network-layer failure classified by the shared http layer.
type Driver interface {
	// Complete performs one non-streaming completion call.
	Complete(ctx context.Context, req Request) (Result, error)
}

// StreamingDriver is the optional streaming extension (v11
// AiStreamingDriverInterface). It is a separate interface so plain drivers and
// fakes implement only Complete. A driver that the registry does not mark
// streaming-capable must not be used through this interface.
type StreamingDriver interface {
	Driver

	// Stream performs a streaming completion call, delivering normalized events
	// in arrival order to onEvent; a normal end is signalled by a final
	// EventDone. It returns the aggregated result. onEvent returning an error
	// aborts the stream and is returned unchanged.
	Stream(ctx context.Context, req Request, onEvent func(Event) error) (Result, error)
}

// EventType is the type of one normalized stream event (v11 AiStreamEvent).
type EventType string

// Stream event types (v11 AiStreamEvent constants). A normal stream ends with
// exactly one EventDone as its last event.
const (
	EventTextDelta      EventType = "text_delta"
	EventReasoningDelta EventType = "reasoning_delta"
	EventToolCallDelta  EventType = "tool_call_delta"
	EventToolCallDone   EventType = "tool_call_done"
	EventUsage          EventType = "usage"
	EventDone           EventType = "done"
)

// Event is one normalized stream event (v11 AiStreamEvent). Only the fields of
// its own Type are meaningful: Text for the text/reasoning deltas; ToolIndex
// and ToolCall for tool deltas/done; OutputTokens for usage; FinishReason for
// done.
type Event struct {
	Type         EventType
	Text         string
	ToolIndex    int
	ToolCall     *ToolCall
	OutputTokens int
	FinishReason string
}
