package chat

import (
	"context"
	"fmt"
	"sync"
)

// Message is one OpenAI-compatible chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompletionRequest is one OpenAI-compatible completion call assembled by the
// service: model, messages (system/user) and max_tokens. Secret is the API key
// from config.ai_search.api_key — a secret that may appear only in the
// Authorization header (AuthorizationHeader), never in an error or a log line
// (v11 取舍 4). Endpoint is the API base URL.
type CompletionRequest struct {
	Model     string
	Messages  []Message
	MaxTokens int
	Secret    string
	Endpoint  string
}

// CompletionResult is the successful completion result (v11 AiCompletionResult).
type CompletionResult struct {
	Text         string
	OutputTokens int
}

// Driver is the OpenAI-compatible completion boundary (v11 AiDriverInterface
// for the chat path, exercised through AiSearchLlm). The production
// implementation performs the HTTP call and maps non-2xx to an *UpstreamError
// that never contains the secret; tests use FakeDriver. It must never return
// an error whose message contains the secret.
type Driver interface {
	Complete(ctx context.Context, req CompletionRequest) (CompletionResult, error)
}

// AuthorizationHeader builds the only place the API key is allowed to appear:
// the `Authorization: Bearer <secret>` header (v11 AiSearchLlm::post).
func AuthorizationHeader(secret string) string {
	return "Bearer " + secret
}

// UpstreamError is a classified upstream failure. Its Error() string contains
// only the HTTP status and the endpoint — never the secret, never the request
// body or headers (v11 取舍 4). The 4xx/5xx distinction mirrors NetworkError
// so callers could classify retryability.
type UpstreamError struct {
	Status   int
	Endpoint string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("ai driver upstream: status %d %s", e.Status, e.Endpoint)
}

// Retryable reports whether this upstream failure is retryable (5xx), mirroring
// v11 NetworkException serverError vs clientError.
func (e *UpstreamError) Retryable() bool { return e.Status >= 500 }

// FakeDriver is the in-test Driver. It records every received request (so a
// test can assert model/messages/max_tokens) and returns a canned result or
// error. Its errors never contain the secret — a test sets Err to a secret-free
// *UpstreamError.
type FakeDriver struct {
	mu       sync.Mutex
	received []CompletionRequest
	result   CompletionResult
	err      error
}

// NewFakeDriver returns a FakeDriver that answers every call with result.
func NewFakeDriver(result CompletionResult) *FakeDriver {
	return &FakeDriver{result: result}
}

// Complete implements Driver.
func (f *FakeDriver) Complete(_ context.Context, req CompletionRequest) (CompletionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.received = append(f.received, req)
	return f.result, f.err
}

// SetResult overrides the canned result for subsequent calls.
func (f *FakeDriver) SetResult(r CompletionResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.result = r
}

// SetError overrides the canned error for subsequent calls.
func (f *FakeDriver) SetError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// Received returns a copy of every recorded request, in call order.
func (f *FakeDriver) Received() []CompletionRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]CompletionRequest, len(f.received))
	copy(out, f.received)
	return out
}

// Calls returns the number of recorded calls.
func (f *FakeDriver) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.received)
}
