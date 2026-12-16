package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// --- test fakes ---

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

type fakeCaptcha struct{ ok bool }

func (f *fakeCaptcha) Check(context.Context, string, string) bool { return f.ok }

type fakeSearcher struct {
	rows map[int][]CatalogRow
}

func (f *fakeSearcher) Search(_ context.Context, mid int, _ []string, _ int, _ CatalogFilter, _ bool) ([]CatalogRow, error) {
	return f.rows[mid], nil
}

type captureLogger struct{ lines []string }

func (c *captureLogger) Errorf(format string, args ...any) {
	c.lines = append(c.lines, fmt.Sprintf(format, args...))
}

func (c *captureLogger) String() string { return strings.Join(c.lines, "\n") }

// --- helpers ---

func wiredConfig() Config {
	return Config{
		Enabled:              true,
		MaxQuestionChars:     0, // 0 => 8000 cap
		RequireLogin:         false,
		AnonCaptchaAfter:     3,
		RateLimitEnabled:     false,
		RateLimitWindow:      60,
		RateLimitMax:         10,
		DailyBudget:          0, // unlimited
		CircuitFailThreshold: 2,
		CircuitHoldSeconds:   30,
		ResponseLanguage:     "auto",
		Provider:             "openai",
		APIKey:               "sk-test-secret-key-12345",
		APIBase:              "https://api.openai.com/v1",
		Model:                "gpt-4o-mini",
		MaxOutputTokens:      256,
	}
}

func sciFiRows() map[int][]CatalogRow {
	return map[int][]CatalogRow{
		MidVod: {
			{ID: 101, Name: "星际穿越", Pic: "/img/101.jpg", Hits: 9000, Actor: "马修·麦康纳", TypeID: 7, Year: 2014, Score: 3.1},
			{ID: 102, Name: "流浪地球", Pic: "/img/102.jpg", Hits: 8500, Actor: "吴京", TypeID: 7, Year: 2019, Score: 2.9},
		},
		MidArt:   {{ID: 201, Name: "科幻文学导论", Hits: 120, TypeID: 2, Score: 1.2}},
		MidManga: {{ID: 301, Name: "三体漫画", Hits: 500, TypeID: 3, Score: 1.0}},
	}
}

func newGate(cfg Config, captcha CaptchaVerifier, clock Clock) (*Gate, *MemoryStore) {
	store := NewMemoryStore()
	if clock == nil {
		clock = &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	}
	limiter := NewLimiter(store, clock)
	return NewGate(func() Config { return cfg }, limiter, captcha), store
}

func newService(cfg Config, searcher CatalogSearcher, driver Driver, logger Logger) *Service {
	store := NewMemoryStore()
	limiter := NewLimiter(store, &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)})
	return NewService(func() Config { return cfg }, searcher, driver, limiter, logger)
}

// --- TestD14 (G01 positive + negatives) ---

func TestD14(t *testing.T) {
	ctx := context.Background()

	t.Run("G01/positive_payload_and_driver_shape", func(t *testing.T) {
		cfg := wiredConfig()
		driver := NewFakeDriver(CompletionResult{Text: "这是对关键词的简要说明。", OutputTokens: 8})
		logger := &captureLogger{}
		svc := newService(cfg, &fakeSearcher{rows: sciFiRows()}, driver, logger)

		res := svc.BuildPayload(ctx, "找部科幻片", 0, 2)

		if !res.CMSHit || res.CMSCount != 2 {
			t.Fatalf("CMSHit=%v CMSCount=%d, want true/2", res.CMSHit, res.CMSCount)
		}
		if len(res.Cards) == 0 || res.Cards[0].Name == "" {
			t.Fatalf("cards empty or unnamed: %+v", res.Cards)
		}
		if strings.TrimSpace(res.Content) == "" {
			t.Fatalf("content empty, want non-empty text")
		}
		if len(res.Suggestions) == 0 {
			t.Fatalf("suggestions empty, want follow-up questions")
		}
		if res.Language != "zh" {
			t.Fatalf("Language = %q, want zh (question has Han chars)", res.Language)
		}

		if driver.Calls() != 1 {
			t.Fatalf("driver calls = %d, want 1", driver.Calls())
		}
		got := driver.Received()[0]
		if got.Model != "gpt-4o-mini" {
			t.Errorf("model = %q, want gpt-4o-mini", got.Model)
		}
		if len(got.Messages) == 0 {
			t.Errorf("messages empty, want model/messages/max_tokens all present")
		}
		if got.MaxTokens != 256 {
			t.Errorf("max_tokens = %d, want 256", got.MaxTokens)
		}
		if got.Secret != cfg.APIKey {
			t.Errorf("secret not propagated to driver request")
		}
		// The key appears only in the Authorization header.
		if h := AuthorizationHeader(got.Secret); !strings.Contains(h, cfg.APIKey) {
			t.Errorf("Authorization header %q does not contain key", h)
		}
		if strings.Contains(logger.String(), cfg.APIKey) {
			t.Errorf("log leaked the API key: %q", logger.String())
		}
	})

	t.Run("G01/negative_disabled_404", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.Enabled = false
		gate, _ := newGate(cfg, &fakeCaptcha{}, nil)
		err := gate.AssertAllowed(ctx, "找部科幻片", "1.2.3.4", true, "")
		assertDeny(t, err, CodeNotFound, 404, 0)
	})

	t.Run("G01/negative_empty_422", func(t *testing.T) {
		cfg := wiredConfig()
		gate, _ := newGate(cfg, &fakeCaptcha{}, nil)
		err := gate.AssertAllowed(ctx, "   ", "1.2.3.4", true, "")
		assertDeny(t, err, CodeValidationFailed, 422, 0)
	})

	t.Run("negative_too_long_422", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.MaxQuestionChars = 5
		gate, _ := newGate(cfg, &fakeCaptcha{}, nil)
		err := gate.AssertAllowed(ctx, "一二三四五六", "1.2.3.4", true, "")
		assertDeny(t, err, CodeValidationFailed, 422, 0)
	})

	t.Run("negative_too_long_fallback_8000", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.MaxQuestionChars = 0
		gate, _ := newGate(cfg, &fakeCaptcha{}, nil)
		// 8001 runes: the fallback cap must apply even though 0 means "no cap".
		err := gate.AssertAllowed(ctx, strings.Repeat("问", 8001), "1.2.3.4", true, "")
		assertDeny(t, err, CodeValidationFailed, 422, 0)
	})

	t.Run("negative_rate_limit_429_retry_after", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.RateLimitEnabled = true
		cfg.RateLimitWindow = 10
		cfg.RateLimitMax = 1
		clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
		gate, store := newGate(cfg, &fakeCaptcha{}, clock)
		ip := "9.9.9.9"

		if err := gate.AssertAllowed(ctx, "第一次", ip, true, ""); err != nil {
			t.Fatalf("first call denied: %v", err)
		}
		// Advance 1s so the two members do not collapse to the same score.
		clock.t = clock.t.Add(time.Second)
		store.SetNow(func() time.Time { return clock.t })
		// window=10, oldest at t0, now=t0+1 ⇒ retry = 10 - 1 = 9.
		err := gate.AssertAllowed(ctx, "第二次", ip, true, "")
		assertDeny(t, err, CodeTooManyRequests, 429, 9)
	})

	t.Run("negative_require_login_401", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.RequireLogin = true
		gate, _ := newGate(cfg, &fakeCaptcha{}, nil)
		err := gate.AssertAllowed(ctx, "找部科幻片", "1.2.3.4", false, "")
		assertDeny(t, err, CodeUnauthenticated, 401, 0)
	})

	t.Run("negative_captcha_403", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.AnonCaptchaAfter = 1
		cfg.RateLimitWindow = 60
		clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
		gate, store := newGate(cfg, &fakeCaptcha{ok: false}, clock)
		ip := "8.8.8.8"

		if err := gate.AssertAllowed(ctx, "第一次匿名", ip, false, ""); err != nil {
			t.Fatalf("first anonymous call denied: %v", err)
		}
		clock.t = clock.t.Add(time.Second)
		store.SetNow(func() time.Time { return clock.t })
		err := gate.AssertAllowed(ctx, "第二次匿名", ip, false, "")
		assertDeny(t, err, CodeAiChatCaptchaRequired, 403, 0)
	})

	t.Run("captcha_valid_token_passes_window", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.AnonCaptchaAfter = 1
		cfg.RateLimitWindow = 60
		clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
		gate, store := newGate(cfg, &fakeCaptcha{ok: true}, clock)
		ip := "7.7.7.7"

		if err := gate.AssertAllowed(ctx, "第一次匿名", ip, false, ""); err != nil {
			t.Fatalf("first anonymous call denied: %v", err)
		}
		clock.t = clock.t.Add(time.Second)
		store.SetNow(func() time.Time { return clock.t })
		// A valid ai_chat token passes the anonymous window gate; the rest
		// (budget/circuit) are unlimited/closed, so the call is allowed.
		if err := gate.AssertAllowed(ctx, "第二次匿名", ip, false, "valid-token"); err != nil {
			t.Fatalf("call with valid token denied: %v", err)
		}
	})

	t.Run("negative_daily_budget_503", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.DailyBudget = 1
		gate, _ := newGate(cfg, &fakeCaptcha{}, nil)
		if err := gate.AssertAllowed(ctx, "第一次", "1.2.3.4", true, ""); err != nil {
			t.Fatalf("first call denied: %v", err)
		}
		err := gate.AssertAllowed(ctx, "第二次", "1.2.3.4", true, "")
		assertDeny(t, err, CodeAiChatDailyExceeded, 503, 0)
	})

	t.Run("negative_circuit_open_503", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.CircuitFailThreshold = 1
		clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
		store := NewMemoryStore()
		limiter := NewLimiter(store, clock)
		gate := NewGate(func() Config { return cfg }, limiter, &fakeCaptcha{})

		// One failed LLM call trips the breaker (threshold=1).
		limiter.RecordLlmCall(ctx, cfg, false, nil)
		err := gate.AssertAllowed(ctx, "找部科幻片", "1.2.3.4", true, "")
		assertDeny(t, err, CodeAiChatCircuitOpen, 503, 0)
	})

	t.Run("negative_valkey_down_fail_closed_503", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.DailyBudget = 5
		gate := NewGate(func() Config { return cfg }, NewLimiter(errStore{}, nil), &fakeCaptcha{})
		err := gate.AssertAllowed(ctx, "找部科幻片", "1.2.3.4", true, "")
		assertDeny(t, err, CodeAiChatCircuitOpen, 503, 0)
	})
}

// TestD14DriverSecretNotLeaked verifies v11 取舍 4: the API key appears only in
// the Authorization header, never in an upstream error message or a service log
// line, even on the failure path.
func TestD14DriverSecretNotLeaked(t *testing.T) {
	ctx := context.Background()
	secret := "sk-super-secret-do-not-log"
	endpoint := "https://api.openai.com/v1/chat/completions"

	upstream := &UpstreamError{Status: 500, Endpoint: endpoint}
	if strings.Contains(upstream.Error(), secret) {
		t.Fatalf("UpstreamError leaked the key: %q", upstream.Error())
	}

	cfg := wiredConfig()
	cfg.APIKey = secret
	driver := NewFakeDriver(CompletionResult{})
	driver.SetError(upstream)
	logger := &captureLogger{}
	svc := newService(cfg, &fakeSearcher{rows: sciFiRows()}, driver, logger)

	res := svc.BuildPayload(ctx, "找部科幻片", 0, 2)
	if res.Content != "" {
		t.Fatalf("content = %q, want empty on driver failure", res.Content)
	}
	if strings.Contains(logger.String(), secret) {
		t.Fatalf("service log leaked the key: %q", logger.String())
	}
	if !strings.Contains(AuthorizationHeader(secret), secret) {
		t.Fatalf("AuthorizationHeader does not contain the key")
	}
	// The driver still received the request shape (model/messages/max_tokens),
	// which is where the key is attached for the header.
	req := driver.Received()[0]
	if req.Secret != secret || req.Model == "" || len(req.Messages) == 0 || req.MaxTokens <= 0 {
		t.Fatalf("driver request shape missing: %+v", req)
	}
}

// assertDeny asserts err carries the expected machine code, HTTP status and
// Retry-After.
func assertDeny(t *testing.T, err error, code string, status, retryAfter int) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want %s (%d)", code, status)
	}
	if got := Code(err); got != code {
		t.Fatalf("code = %q, want %q", got, code)
	}
	if got := Status(err); got != status {
		t.Fatalf("status = %d, want %d", got, status)
	}
	if got := RetryAfter(err); got != retryAfter {
		t.Fatalf("retry-after = %d, want %d", got, retryAfter)
	}
}

// --- limiter unit tests (atomic semantics) ---

type errStore struct{}

func (errStore) Sliding(context.Context, string, int64, int64, int64, string) (bool, int64, int64, error) {
	return false, 0, 0, fmt.Errorf("valkey down")
}
func (errStore) DailyBudget(context.Context, string, int64) (bool, int64, error) {
	return false, 0, fmt.Errorf("valkey down")
}
func (errStore) CircuitCheck(context.Context, string, int64, int64) (bool, string, error) {
	return false, "", fmt.Errorf("valkey down")
}
func (errStore) CircuitRecord(context.Context, string, bool, int64, int64, int64) error {
	return fmt.Errorf("valkey down")
}

func TestD14CircuitHalfOpenAllowsOneProbe(t *testing.T) {
	ctx := context.Background()
	clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	store := NewMemoryStore()
	store.SetNow(func() time.Time { return clock.t })
	limiter := NewLimiter(store, clock)
	cfg := wiredConfig()
	cfg.CircuitFailThreshold = 2
	cfg.CircuitHoldSeconds = 30

	// Closed at first.
	closed, err := limiter.checkCircuit(ctx, cfg)
	if err != nil || !closed {
		t.Fatalf("initial circuit closed=%v err=%v, want closed", closed, err)
	}
	// Two failures trip it open.
	limiter.RecordLlmCall(ctx, cfg, false, nil)
	limiter.RecordLlmCall(ctx, cfg, false, nil)
	closed, _ = limiter.checkCircuit(ctx, cfg)
	if closed {
		t.Fatalf("circuit should be open after threshold failures")
	}
	// A success after the hold window resets the streak.
	clock.t = clock.t.Add(31 * time.Second)
	closed, reason, _ := store.CircuitCheck(ctx, circuitKey, clock.t.Unix(), 2)
	if !closed || reason != "half_open" {
		t.Fatalf("after hold, closed=%v reason=%q, want half_open", closed, reason)
	}
	limiter.RecordLlmCall(ctx, cfg, true, nil)
	closed, _ = limiter.checkCircuit(ctx, cfg)
	if !closed {
		t.Fatalf("circuit should be closed after a success reset")
	}
}

func TestD14DailyBudgetConcurrentNoOvershoot(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	limiter := NewLimiter(store, &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)})
	cfg := wiredConfig()
	cfg.DailyBudget = 3

	var allowed int
	// Run 10 concurrent budget checks; exactly 3 must pass.
	results := make([]bool, 10)
	done := make(chan int, 10)
	for i := 0; i < 10; i++ {
		go func(i int) {
			ok, err := limiter.checkDailyBudget(ctx, cfg)
			if err != nil {
				results[i] = false
				done <- i
				return
			}
			results[i] = ok
			done <- i
		}(i)
	}
	for i := 0; i < 10; i++ {
		idx := <-done
		if results[idx] {
			allowed++
		}
	}
	if allowed != 3 {
		t.Fatalf("allowed = %d, want exactly 3", allowed)
	}
}
