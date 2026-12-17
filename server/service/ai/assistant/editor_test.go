package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

func editorConfig() EditorConfig {
	return EditorConfig{
		Enabled:  true,
		Provider: "openai",
		Model:    "gpt-4o-mini",
		APIBase:  "https://api.example.com/v1",
		APIKey:   "seo-key",
		Timeout:  30,
	}
}

func newEditor(cfg EditorConfig, drv driver.Driver) (*EditorService, *driver.FakeDriver) {
	fake, ok := drv.(*driver.FakeDriver)
	if !ok {
		fake = &driver.FakeDriver{}
		drv = fake
	}
	return NewEditor(func() EditorConfig { return cfg }, NewMemoryRateLimiter(), drv, nil), fake
}

func TestEditorDisabled(t *testing.T) {
	cfg := editorConfig()
	cfg.Enabled = false
	s, _ := newEditor(cfg, nil)
	_, err := s.Generate(context.Background(), 1, "sys", "user")
	if Code(err) != CodeEditorAiDisabled {
		t.Fatalf("code = %q, want editor_ai_disabled", Code(err))
	}
}

func TestEditorNoKey(t *testing.T) {
	cfg := editorConfig()
	cfg.APIKey = ""
	s, _ := newEditor(cfg, nil)
	_, err := s.Generate(context.Background(), 1, "sys", "user")
	if Code(err) != CodeAssistantNoKey {
		t.Fatalf("code = %q, want assistant_no_key", Code(err))
	}
}

func TestEditorBothEmptyValidation(t *testing.T) {
	s, _ := newEditor(editorConfig(), &driver.FakeDriver{Result: driver.Result{Text: "ok"}})
	_, err := s.Generate(context.Background(), 1, "   ", "  ")
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want validation_failed", Code(err))
	}
}

func TestEditorRateLimit(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok"}}
	s, _ := newEditor(editorConfig(), fake)
	for i := 0; i < editorRatePerWindow; i++ {
		if _, err := s.Generate(context.Background(), 1, "sys", "user"); err != nil {
			t.Fatalf("call %d: err %v", i, err)
		}
	}
	_, err := s.Generate(context.Background(), 1, "sys", "user")
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want too_many_requests", Code(err))
	}
}

func TestEditorOpenAIShape(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "result"}}
	s, _ := newEditor(editorConfig(), fake)

	if _, err := s.Generate(context.Background(), 1, "sys", "user"); err != nil {
		t.Fatalf("err = %v", err)
	}
	req := fake.Calls[0]
	if req.Endpoint != "https://api.example.com/v1/chat/completions" {
		t.Fatalf("endpoint = %q", req.Endpoint)
	}
	if req.IncludeMaxTokensInPayload {
		t.Fatalf("openai must not emit max_tokens")
	}
	if req.Temperature == nil || *req.Temperature != editorOpenAITemp {
		t.Fatalf("temperature = %v, want %v", req.Temperature, editorOpenAITemp)
	}
	if req.SystemPrompt != "sys" {
		t.Fatalf("system prompt = %q, want sys", req.SystemPrompt)
	}
	if req.Prompt != "user" {
		t.Fatalf("prompt = %q, want user", req.Prompt)
	}
}

func TestEditorAnthropicShape(t *testing.T) {
	cfg := editorConfig()
	cfg.Provider = "claude"
	fake := &driver.FakeDriver{Result: driver.Result{Text: "result"}}
	s, _ := newEditor(cfg, fake)

	if _, err := s.Generate(context.Background(), 1, "sys", "user"); err != nil {
		t.Fatalf("err = %v", err)
	}
	req := fake.Calls[0]
	if req.Endpoint != "https://api.example.com/v1/messages" {
		t.Fatalf("endpoint = %q", req.Endpoint)
	}
	if !req.IncludeMaxTokensInPayload || req.MaxOutputTokens != editorAnthropicMaxTok {
		t.Fatalf("anthropic must emit max_tokens=4096: include=%v max=%d", req.IncludeMaxTokensInPayload, req.MaxOutputTokens)
	}
	if req.Temperature != nil {
		t.Fatalf("anthropic must not carry temperature")
	}
	if req.SystemPrompt != "sys" {
		t.Fatalf("system prompt = %q, want sys (both non-empty)", req.SystemPrompt)
	}
}

func TestEditorAnthropicSystemOnlyWhenBothNonEmpty(t *testing.T) {
	cfg := editorConfig()
	cfg.Provider = "claude"
	fake := &driver.FakeDriver{Result: driver.Result{Text: "result"}}
	s, _ := newEditor(cfg, fake)

	// Only user_prompt non-empty → system is dropped.
	if _, err := s.Generate(context.Background(), 1, "", "user only"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if req := fake.Calls[0]; req.SystemPrompt != "" {
		t.Fatalf("system prompt = %q, want empty", req.SystemPrompt)
	}
}

func TestEditorUpstreamFailed(t *testing.T) {
	fake := &driver.FakeDriver{Err: &driver.NetworkError{Kind: driver.KindServerError, URL: "https://api.example.com/v1"}}
	s, _ := newEditor(editorConfig(), fake)
	_, err := s.Generate(context.Background(), 1, "sys", "user")
	if Code(err) != CodeAssistantUpstreamFailed {
		t.Fatalf("code = %q, want assistant_upstream_failed", Code(err))
	}
}

func TestEditorTruncatePrompts(t *testing.T) {
	cfg := editorConfig()
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok"}}
	s, _ := newEditor(cfg, fake)

	long := strings.Repeat("x", editorMaxPromptLength+100)
	if _, err := s.Generate(context.Background(), 1, long, "user"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if got := fake.Calls[0].SystemPrompt; runeLen(got) != editorMaxPromptLength {
		t.Fatalf("system prompt len = %d, want %d", runeLen(got), editorMaxPromptLength)
	}
}
