package driver

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestUsesTools(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		want bool
	}{
		{"empty", Request{}, false},
		{"tools list", Request{Tools: []Tool{{Name: "catalog_search"}}}, true},
		{"history tool result", Request{History: []Turn{{Role: "tool", ToolCallID: "call_1"}}}, true},
		{"history tool call turn", Request{History: []Turn{{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_1", Name: "f"}}}}}, true},
		{"history plain turns", Request{History: []Turn{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hey"}}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.req.UsesTools(); got != c.want {
				t.Fatalf("UsesTools() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestFakeDriverCompleteRecordsRequestAndReturnsResult(t *testing.T) {
	f := &FakeDriver{
		Result: Result{Text: "你好呀", OutputTokens: 7, FinishReason: "stop"},
	}

	req := Request{
		Endpoint:        "https://203.0.113.5/v1/chat/completions",
		Secret:          "sk-test-secret-should-never-leak",
		Model:           "gpt-4o-mini",
		Prompt:          "给我一句问候语",
		MaxOutputTokens: 256,
		TimeoutSeconds:  20.0,
	}

	got, err := f.Complete(context.Background(), req)
	if err != nil {
		t.Fatalf("Complete error = %v, want nil", err)
	}
	if got.Text != "你好呀" || got.OutputTokens != 7 || got.FinishReason != "stop" {
		t.Fatalf("Complete result = %+v, want configured result", got)
	}

	if len(f.Calls) != 1 {
		t.Fatalf("Calls length = %d, want 1", len(f.Calls))
	}
	c := f.Calls[0]
	// The driver receives the assembled request shape (model / prompt /
	// max_tokens) — the G01 FakeDriver observation point.
	if c.Model != "gpt-4o-mini" || c.Prompt != "给我一句问候语" || c.MaxOutputTokens != 256 {
		t.Fatalf("recorded request = %+v, want model/prompt/max_tokens filled", c)
	}
}

func TestFakeDriverCompleteReturnsError(t *testing.T) {
	want := &ResponseInvalidError{Reason: "missing choices[0].message.content"}
	f := &FakeDriver{Err: want}

	_, err := f.Complete(context.Background(), Request{Model: "m", Prompt: "p"})
	if !errors.Is(err, want) {
		t.Fatalf("Complete error = %v, want the configured error", err)
	}
	if len(f.Calls) != 1 {
		t.Fatalf("Calls length = %d, want 1 (recorded even on error)", len(f.Calls))
	}
}

func TestFakeDriverStreamEmitsEvents(t *testing.T) {
	f := &FakeDriver{
		Result:       Result{Text: "科幻片推荐", OutputTokens: 12, FinishReason: "stop"},
		StreamEvents: DefaultStreamEvents(Result{Text: "科幻片推荐", OutputTokens: 12, FinishReason: "stop"}),
	}

	var got []Event
	_, err := f.Stream(context.Background(), Request{Model: "m", Prompt: "p"}, func(ev Event) error {
		got = append(got, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream error = %v, want nil", err)
	}

	if len(got) != 3 {
		t.Fatalf("events = %d, want 3", len(got))
	}
	if got[0].Type != EventTextDelta || got[0].Text != "科幻片推荐" {
		t.Fatalf("event[0] = %+v, want text_delta", got[0])
	}
	if got[1].Type != EventUsage || got[1].OutputTokens != 12 {
		t.Fatalf("event[1] = %+v, want usage", got[1])
	}
	if got[2].Type != EventDone || got[2].FinishReason != "stop" {
		t.Fatalf("event[2] = %+v, want done", got[2])
	}
	if len(f.StreamCalls) != 1 {
		t.Fatalf("StreamCalls length = %d, want 1", len(f.StreamCalls))
	}
}

func TestAssertNotTestEnvironment(t *testing.T) {
	if err := AssertNotTestEnvironment(AppEnvTesting); !errors.Is(err, ErrTestEnvironmentBlocked) {
		t.Fatalf("AssertNotTestEnvironment(testing) = %v, want ErrTestEnvironmentBlocked", err)
	}
	for _, env := range []string{"production", "development", "local", ""} {
		if err := AssertNotTestEnvironment(env); err != nil {
			t.Fatalf("AssertNotTestEnvironment(%q) = %v, want nil", env, err)
		}
	}
}

func TestAuthorizationOnlyBearer(t *testing.T) {
	const secret = "sk-test-secret-should-never-leak"

	if got := AuthorizationBearer(secret); got != "Bearer "+secret {
		t.Fatalf("AuthorizationBearer = %q, want %q", got, "Bearer "+secret)
	}

	h := Headers(secret)
	if h[AuthorizationHeader] != "Bearer "+secret {
		t.Fatalf("Headers Authorization = %q, want %q", h[AuthorizationHeader], "Bearer "+secret)
	}
	if h[ContentTypeHeader] != ContentTypeJSON {
		t.Fatalf("Headers Content-Type = %q, want %q", h[ContentTypeHeader], ContentTypeJSON)
	}

	// The secret must appear in exactly one header value (Authorization), and
	// nowhere else in the header map.
	occurrences := 0
	for name, value := range h {
		occurrences += strings.Count(value, secret)
		_ = name
	}
	if occurrences != 1 {
		t.Fatalf("secret appears %d times across headers, want exactly 1 (Authorization only)", occurrences)
	}
}

func TestSecretNeverInErrorMessages(t *testing.T) {
	const secret = "sk-test-secret-should-never-leak"

	errs := []error{
		ErrTestEnvironmentBlocked,
		&BlockedURLError{URL: "https://203.0.113.5/v1/chat/completions", Reason: "private ip"},
		&NetworkError{Kind: KindClientError, URL: "https://203.0.113.5/v1/chat/completions", StatusCode: 401},
		&NetworkError{Kind: KindTimeout, URL: "https://203.0.113.5/v1/chat/completions"},
		&NetworkError{Kind: KindConnectionFailed, URL: "https://203.0.113.5/x", Reason: "dns resolution failed"},
		&CapabilityUnsupportedError{Driver: DriverAnthropic, Capability: "tools"},
		&ResponseInvalidError{Reason: "missing choices[0].message.content"},
	}

	for _, err := range errs {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error %q leaks the secret", err.Error())
		}
	}
}

func TestURLCredentialsMaskedInErrors(t *testing.T) {
	// A configured endpoint could carry userinfo or app keys in its query
	// string. Those must be masked in error output (v11 CredentialMask). The AI
	// secret itself never enters the URL — it travels only in the Authorization
	// header — but userinfo/query credentials are a separate, real leak vector.
	raw := "https://user:supersecret@api.example.com/v1/chat/completions?token=abc123&appkey=zzz&mode=x"

	errs := []string{
		(&NetworkError{Kind: KindClientError, URL: raw, StatusCode: 401}).Error(),
		(&NetworkError{Kind: KindTimeout, URL: raw}).Error(),
		(&NetworkError{Kind: KindConnectionFailed, URL: raw, Reason: "refused"}).Error(),
		(&BlockedURLError{URL: raw, Reason: "private ip"}).Error(),
	}

	for _, msg := range errs {
		if strings.Contains(msg, "supersecret") {
			t.Fatalf("error message leaks userinfo password: %q", msg)
		}
		if strings.Contains(msg, "abc123") || strings.Contains(msg, "zzz") {
			t.Fatalf("error message leaks query credential: %q", msg)
		}
		if !strings.Contains(msg, "***") {
			t.Fatalf("error message does not mask credentials: %q", msg)
		}
		if !strings.Contains(msg, "api.example.com") {
			t.Fatalf("error message lost the host: %q", msg)
		}
	}
}

func TestErrorKindRetryable(t *testing.T) {
	cases := []struct {
		kind ErrorKind
		want bool
	}{
		{KindTimeout, true},
		{KindServerError, true},
		{KindConnectionFailed, true},
		{KindClientError, false},
	}
	for _, c := range cases {
		if got := c.kind.Retryable(); got != c.want {
			t.Errorf("%s.Retryable() = %v, want %v", c.kind, got, c.want)
		}
	}
}
