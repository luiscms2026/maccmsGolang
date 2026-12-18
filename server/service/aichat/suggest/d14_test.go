package suggest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// --- fakes ---

type fakeTitles struct {
	rows []Title
	err  error
}

func (f *fakeTitles) Titles(context.Context, string, int) ([]Title, error) {
	return f.rows, f.err
}

type fakeHot struct {
	config []string
	hot    []string
	hotErr error
}

func (f *fakeHot) ConfigHotWords(context.Context) ([]string, error) { return f.config, nil }
func (f *fakeHot) HotWords(context.Context, int, int) ([]string, error) {
	return f.hot, f.hotErr
}

type fakeRate struct {
	counts map[string]int64
}

func (f *fakeRate) Incr(_ context.Context, key string, _ int64) (int64, error) {
	if f.counts == nil {
		f.counts = map[string]int64{}
	}
	f.counts[key]++
	return f.counts[key], nil
}

type errRate struct{}

func (errRate) Incr(context.Context, string, int64) (int64, error) {
	return 0, errors.New("valkey down")
}

// --- helpers ---

func newTestService(cfg Config, titles TitleFinder, hot HotWordProvider, rate RateStore) *Service {
	return New(func() Config { return cfg }, titles, hot, rate, WithClock(func() time.Time {
		return time.Unix(1_700_000_000, 0)
	}))
}

func enabledConfig() Config {
	return Config{Enabled: true, ResponsesEnabled: true, SuggestRateIP: 0, SuggestRateWindowSec: 60}
}

// --- TestD14 (V23990: 200/404/422) ---

func TestD14(t *testing.T) {
	t.Run("V23990", func(t *testing.T) {
		t.Run("suggest_returns_items_200", testSuggestReturnsItems)
		t.Run("disabled_404", testDisabled404)
		t.Run("extra_param_422", testExtraParam422)
		t.Run("non_string_q_422", testNonStringQ422)
	})
}

func testSuggestReturnsItems(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(enabledConfig(),
		&fakeTitles{rows: []Title{
			{ID: 2, Name: "星际穿越"},
			{ID: 1, Name: "星际迷航"},
		}},
		&fakeHot{config: []string{"星际穿越", "热门"}, hot: []string{"星际", "星际迷航"}},
		nil,
	)

	res, err := svc.Suggest(ctx, Input{Q: "星际", IP: "1.2.3.4"})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(res.Items) == 0 {
		t.Fatalf("items empty, want non-empty")
	}

	// De-duplication by lower-cased text + every item carries an executable
	// fast plan.
	seen := map[string]bool{}
	for _, it := range res.Items {
		if it.Text == "" {
			t.Fatalf("item has empty text: %+v", it)
		}
		if it.Plan.Input != it.Text {
			t.Fatalf("item plan.input = %q, want %q", it.Plan.Input, it.Text)
		}
		if it.Plan.Metadata.SearchMode != ModeFast {
			t.Fatalf("item plan search_mode = %q, want %q", it.Plan.Metadata.SearchMode, ModeFast)
		}
		k := strings.ToLower(it.Text)
		if seen[k] {
			t.Fatalf("duplicate item %q", it.Text)
		}
		seen[k] = true
	}

	// Titles first (with id), then hot words containing q.
	if res.Items[0].Kind != KindTitle || res.Items[0].ID == nil {
		t.Fatalf("first item = %+v, want a title with id", res.Items[0])
	}
	for _, it := range res.Items[1:] {
		if !strings.Contains(strings.ToLower(it.Text), "星际") {
			t.Fatalf("item %q does not contain q", it.Text)
		}
	}
	// "星际穿越"/"星际迷航" are titles and must not repeat as hot words.
	if len(res.Items) != 3 {
		t.Fatalf("items = %d, want 3 (2 titles + 1 hot word after dedup)", len(res.Items))
	}
}

func testDisabled404(t *testing.T) {
	cfg := enabledConfig()
	cfg.Enabled = false
	svc := newTestService(cfg, nil, nil, nil)
	if svc.Enabled() {
		t.Fatalf("Enabled() = true, want false when ai_search.enabled=false")
	}

	cfg2 := enabledConfig()
	cfg2.ResponsesEnabled = false
	if newTestService(cfg2, nil, nil, nil).Enabled() {
		t.Fatalf("Enabled() = true, want false when responses_enabled=false")
	}

	// The adapter maps the false to ErrDisabled (404 not_found).
	if Code(ErrDisabled) != CodeNotFound || Status(ErrDisabled) != 404 {
		t.Fatalf("ErrDisabled = %q/%d, want %q/404", Code(ErrDisabled), Status(ErrDisabled), CodeNotFound)
	}
}

func testExtraParam422(t *testing.T) {
	err := ValidateQuery(map[string][]string{"q": {"x"}, "foo": {"1"}})
	if err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("extra key: err = %v, want validation_failed", err)
	}
	if Status(ErrValidationFailed) != 422 {
		t.Fatalf("ErrValidationFailed status = %d, want 422", Status(ErrValidationFailed))
	}
}

func testNonStringQ422(t *testing.T) {
	// q passed twice is the Go-side shape of PHP's array-valued q[] (non-string).
	err := ValidateQuery(map[string][]string{"q": {"a", "b"}})
	if err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("array q: err = %v, want validation_failed", err)
	}
}

// --- unit tests ---

func TestValidateQueryAcceptsOnlyQ(t *testing.T) {
	if err := ValidateQuery(map[string][]string{"q": {"x"}}); err != nil {
		t.Fatalf("single q: err = %v, want nil", err)
	}
	if err := ValidateQuery(map[string][]string{}); err != nil {
		t.Fatalf("absent q: err = %v, want nil", err)
	}
	if err := ValidateQuery(map[string][]string{"q": {""}}); err != nil {
		t.Fatalf("empty q: err = %v, want nil (empty string is still a string)", err)
	}
}

func TestSuggestRateLimitReturnsEmpty(t *testing.T) {
	ctx := context.Background()
	cfg := enabledConfig()
	cfg.SuggestRateIP = 1
	cfg.SuggestRateWindowSec = 60
	rate := &fakeRate{}
	svc := newTestService(cfg,
		&fakeTitles{rows: []Title{{ID: 1, Name: "星际"}}},
		&fakeHot{config: []string{"热词"}}, rate)

	first, err := svc.Suggest(ctx, Input{Q: "星际", IP: "9.9.9.9"})
	if err != nil || len(first.Items) == 0 {
		t.Fatalf("first call: items=%v err=%v, want non-empty", first.Items, err)
	}
	second, err := svc.Suggest(ctx, Input{Q: "星际", IP: "9.9.9.9"})
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if len(second.Items) != 0 {
		t.Fatalf("second call items = %v, want empty (rate limited)", second.Items)
	}
}

func TestSuggestRateLimitDisabledWhenZero(t *testing.T) {
	ctx := context.Background()
	rate := &fakeRate{}
	svc := newTestService(enabledConfig(),
		&fakeTitles{rows: []Title{{ID: 1, Name: "星际"}}}, nil, rate)

	for i := 0; i < 5; i++ {
		res, err := svc.Suggest(ctx, Input{Q: "星际", IP: "9.9.9.9"})
		if err != nil || len(res.Items) == 0 {
			t.Fatalf("call %d: items=%v err=%v, want non-empty (rate disabled)", i, res.Items, err)
		}
	}
	if len(rate.counts) != 0 {
		t.Fatalf("rate store touched %v, want untouched (rate_ip=0)", rate.counts)
	}
}

func TestSuggestEmptyIPSkipsRate(t *testing.T) {
	ctx := context.Background()
	cfg := enabledConfig()
	cfg.SuggestRateIP = 1
	rate := &fakeRate{}
	svc := newTestService(cfg,
		&fakeTitles{rows: []Title{{ID: 1, Name: "星际"}}}, nil, rate)

	res, err := svc.Suggest(ctx, Input{Q: "星际", IP: ""})
	if err != nil || len(res.Items) == 0 {
		t.Fatalf("items=%v err=%v, want non-empty (empty IP skips rate limit)", res.Items, err)
	}
	if len(rate.counts) != 0 {
		t.Fatalf("rate store touched for empty IP")
	}
}

func TestSuggestValkeyDownPassesThrough(t *testing.T) {
	ctx := context.Background()
	cfg := enabledConfig()
	cfg.SuggestRateIP = 5
	svc := newTestService(cfg,
		&fakeTitles{rows: []Title{{ID: 1, Name: "星际"}}}, nil, errRate{})

	res, err := svc.Suggest(ctx, Input{Q: "星际", IP: "9.9.9.9"})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(res.Items) == 0 {
		t.Fatalf("items empty, want non-empty (valkey down passes through)")
	}
}

func TestSuggestEmptyQReturnsHotWords(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(enabledConfig(), nil,
		&fakeHot{config: []string{"热词一", "热词二"}, hot: []string{"热词三"}}, nil)

	res, err := svc.Suggest(ctx, Input{Q: "", IP: ""})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	want := []string{"热词一", "热词二", "热词三"}
	if len(res.Items) != len(want) {
		t.Fatalf("items = %v, want %v", res.Items, want)
	}
	for i, w := range want {
		if res.Items[i].Text != w || res.Items[i].Kind != KindHot || res.Items[i].ID != nil {
			t.Fatalf("item %d = %+v, want hot %q without id", i, res.Items[i], w)
		}
	}
}

func TestSuggestHotLogFailureConfigOnly(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(enabledConfig(), nil,
		&fakeHot{config: []string{"配置词"}, hot: []string{"日志词"}, hotErr: errors.New("search disabled")}, nil)

	res, err := svc.Suggest(ctx, Input{Q: "", IP: ""})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Text != "配置词" {
		t.Fatalf("items = %v, want only config word", res.Items)
	}
}

func TestSuggestCaseInsensitiveDedup(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(enabledConfig(),
		&fakeTitles{rows: []Title{{ID: 1, Name: "Star Wars"}}},
		&fakeHot{config: []string{"star wars"}}, nil)

	res, err := svc.Suggest(ctx, Input{Q: "star", IP: ""})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %v, want 1 (case-insensitive dedup)", res.Items)
	}
	if res.Items[0].Kind != KindTitle || res.Items[0].ID == nil {
		t.Fatalf("item = %+v, want the title to win over the hot word", res.Items[0])
	}
}

func TestSuggestCapsAtLimit8(t *testing.T) {
	ctx := context.Background()
	var titles []Title
	for i := 1; i <= 10; i++ {
		titles = append(titles, Title{ID: int32(i), Name: "片" + string(rune('A'+i-1))})
	}
	svc := newTestService(enabledConfig(), &fakeTitles{rows: titles}, nil, nil)

	res, err := svc.Suggest(ctx, Input{Q: "片", IP: ""})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(res.Items) != Limit {
		t.Fatalf("items = %d, want %d", len(res.Items), Limit)
	}
}

func TestNormalizeQueryTrimsAndTruncates(t *testing.T) {
	if got := normalizeQuery("   "); got != "" {
		t.Fatalf("blank query = %q, want empty", got)
	}
	long := strings.Repeat("星", 45)
	if got := normalizeQuery("  " + long + "  "); len([]rune(got)) != MaxQueryLen {
		t.Fatalf("normalized length = %d, want %d", len([]rune(got)), MaxQueryLen)
	}
	if got := normalizeQuery(long); got != strings.Repeat("星", MaxQueryLen) {
		t.Fatalf("truncation mismatch: got %d runes, want %d", len([]rune(got)), MaxQueryLen)
	}
}
