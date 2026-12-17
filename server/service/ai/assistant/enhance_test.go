package assistant

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

type fakeBudget struct {
	assertErr error
	clampVal  int
	costCents int
	recordErr error

	clampedRequest int
	recordedCents  int
	asserted       bool
}

func (f *fakeBudget) ClampOutputTokens(_ context.Context, _ string, requested int) int {
	f.clampedRequest = requested
	return f.clampVal
}
func (f *fakeBudget) AssertDailyCallBudget(_ context.Context, _ string) error {
	f.asserted = true
	return f.assertErr
}
func (f *fakeBudget) CostForOutputTokens(_ string, _ int) int { return f.costCents }
func (f *fakeBudget) RecordSpend(_ context.Context, _ string, costCents int) error {
	f.recordedCents = costCents
	return f.recordErr
}

func enhanceConfig() EnhanceConfig {
	return EnhanceConfig{
		Driver:          driver.DriverOpenAICompatible,
		Endpoint:        "https://api.example.com/v1/chat/completions",
		Secret:          "content-key",
		Model:           "gpt-4o-mini",
		MaxOutputTokens: 2048,
		TimeoutSeconds:  30,
	}
}

func newEnhance(plugin bool, cfg EnhanceConfig, b *fakeBudget, drv driver.Driver) *EnhanceService {
	fake, ok := drv.(*driver.FakeDriver)
	if !ok {
		fake = &driver.FakeDriver{}
		drv = fake
	}
	return NewEnhance(func() bool { return plugin }, func() string { return "zh-cn" },
		func() EnhanceConfig { return cfg }, NewMemoryRateLimiter(), b, drv)
}

func TestEnhanceStatus(t *testing.T) {
	s := newEnhance(true, enhanceConfig(), &fakeBudget{}, nil)
	if !s.Status().Available {
		t.Fatal("available = false, want true")
	}
	s = newEnhance(false, enhanceConfig(), &fakeBudget{}, nil)
	if s.Status().Available {
		t.Fatal("available = true, want false (plugin disabled)")
	}
	cfg := enhanceConfig()
	cfg.Secret = ""
	s = newEnhance(true, cfg, &fakeBudget{}, nil)
	if s.Status().Available {
		t.Fatal("available = true, want false (no secret)")
	}
}

func TestEnhancePluginNotEnabled(t *testing.T) {
	s := newEnhance(false, enhanceConfig(), &fakeBudget{}, nil)
	_, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video")
	if Code(err) != CodePluginNotEnabled {
		t.Fatalf("code = %q, want plugin_not_enabled", Code(err))
	}
}

func TestEnhanceRateLimit(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok", OutputTokens: 10}}
	s := newEnhance(true, enhanceConfig(), &fakeBudget{clampVal: 100}, fake)
	for i := 0; i < enhancePerMinute; i++ {
		if _, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video"); err != nil {
			t.Fatalf("call %d: err %v", i, err)
		}
	}
	_, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video")
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want too_many_requests", Code(err))
	}
}

func TestEnhanceEmptyDraft(t *testing.T) {
	s := newEnhance(true, enhanceConfig(), &fakeBudget{}, nil)
	_, err := s.Enhance(context.Background(), 1, "   ", "blurb", "title", "video")
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want validation_failed", Code(err))
	}
}

func TestEnhanceNoKey(t *testing.T) {
	cfg := enhanceConfig()
	cfg.Secret = ""
	s := newEnhance(true, cfg, &fakeBudget{}, nil)
	_, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video")
	if Code(err) != CodeAssistantNoKey {
		t.Fatalf("code = %q, want assistant_no_key", Code(err))
	}
}

func TestEnhanceDailyQuotaExceeded(t *testing.T) {
	b := &fakeBudget{assertErr: budget.ErrDailyQuotaExceeded}
	s := newEnhance(true, enhanceConfig(), b, nil)
	_, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video")
	if Code(err) != CodeAiDailyQuotaExceeded {
		t.Fatalf("code = %q, want ai_daily_quota_exceeded", Code(err))
	}
}

func TestEnhanceDependencyUnavailable(t *testing.T) {
	b := &fakeBudget{assertErr: errors.New("valkey down")}
	s := newEnhance(true, enhanceConfig(), b, nil)
	_, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video")
	if Code(err) != CodeDependencyUnavailable {
		t.Fatalf("code = %q, want dependency_unavailable", Code(err))
	}
}

func TestEnhanceUpstreamFailed(t *testing.T) {
	fake := &driver.FakeDriver{Err: &driver.NetworkError{Kind: driver.KindTimeout, URL: "https://api.example.com"}}
	b := &fakeBudget{clampVal: 100}
	s := newEnhance(true, enhanceConfig(), b, fake)
	_, err := s.Enhance(context.Background(), 1, "draft", "blurb", "title", "video")
	if Code(err) != CodeAssistantUpstreamFailed {
		t.Fatalf("code = %q, want assistant_upstream_failed", Code(err))
	}
}

func TestEnhanceSuccessRecordsSpend(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "polished", OutputTokens: 42}}
	b := &fakeBudget{clampVal: 128, costCents: 7}
	s := newEnhance(true, enhanceConfig(), b, fake)

	got, err := s.Enhance(context.Background(), 3, "  draft text  ", "content", "My Title", "article")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got.Text != "polished" {
		t.Fatalf("text = %q", got.Text)
	}
	if !b.asserted {
		t.Fatal("daily call budget not asserted")
	}
	if b.clampedRequest != 2048 {
		t.Fatalf("clamp requested = %d, want 2048", b.clampedRequest)
	}
	if b.recordedCents != 7 {
		t.Fatalf("recorded spend = %d, want 7", b.recordedCents)
	}

	req := fake.Calls[0]
	if req.Secret != "content-key" {
		t.Fatalf("secret = %q", req.Secret)
	}
	if req.MaxOutputTokens != 128 {
		t.Fatalf("max output tokens = %d, want 128", req.MaxOutputTokens)
	}
	if !req.IncludeMaxTokensInPayload {
		t.Fatalf("IncludeMaxTokensInPayload = false, want true (max_tokens emitted)")
	}
	if !strings.Contains(req.Prompt, "full description") || !strings.Contains(req.Prompt, "article") {
		t.Fatalf("prompt shape wrong: %q", req.Prompt)
	}
	if strings.Contains(req.Prompt, "content-key") {
		t.Fatalf("prompt leaked the channel secret")
	}
}

func TestBuildEnhancePrompt(t *testing.T) {
	p := BuildEnhancePrompt("draft", "content", "T", "article", "zh-cn")
	if !strings.Contains(p, "full description") || !strings.Contains(p, "article") || !strings.Contains(p, "中文") {
		t.Fatalf("zh/article/content shape wrong: %q", p)
	}
	p = BuildEnhancePrompt("draft", "blurb", "T", "video", "en-us")
	if !strings.Contains(p, "short summary") || !strings.Contains(p, "video/film") || !strings.Contains(p, "EN-US") {
		t.Fatalf("en/video/blurb shape wrong: %q", p)
	}
	if !strings.Contains(p, "titled \"T\"") {
		t.Fatalf("title clause missing: %q", p)
	}
}
