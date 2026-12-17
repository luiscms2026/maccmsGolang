package assistant

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

func testConfig() Config {
	return Config{
		Enabled:            true,
		AccessScope:        "all",
		Provider:           "openai",
		Model:              "gpt-4o-mini",
		APIBase:            "https://api.example.com/v1",
		APIKey:             "test-api-key",
		Timeout:            30,
		MaxTokens:          1024,
		IncludeEnvSnapshot: true,
		RatePerMinute:      20,
		RetrieveChunks:     3,
	}
}

func testService(cfg Config, drv driver.Driver) (*Service, *driver.FakeDriver) {
	fake, ok := drv.(*driver.FakeDriver)
	if !ok {
		fake = &driver.FakeDriver{}
		drv = fake
	}
	s := New(func() Config { return cfg }, func() []Doc {
		return []Doc{
			{File: "01-vod.md", Title: "影片管理", Content: "# 影片管理\n\n影片 (vod) 表管理影片与线路。"},
			{File: "02-member.md", Title: "会员管理", Content: "# 会员管理\n\n会员 (user) 表管理注册会员。"},
		}
	}, NewMemoryRateLimiter(), drv, func() map[string]any {
		return map[string]any{"lang": "zh-Hans", "site_name": "demo"}
	}, nil)
	return s, fake
}

func TestStatusAccessScopeSuper(t *testing.T) {
	cfg := testConfig()
	cfg.AccessScope = "super"
	s, _ := testService(cfg, nil)

	if _, err := s.Status(context.Background(), Admin{ID: 1, HasStar: false}); Code(err) != CodeForbidden {
		t.Fatalf("Status super without star: code = %q, want forbidden", Code(err))
	}
	got, err := s.Status(context.Background(), Admin{ID: 1, HasStar: true})
	if err != nil {
		t.Fatalf("Status super with star: unexpected err %v", err)
	}
	if !got.Enabled {
		t.Fatalf("Status super with star: enabled = false, want true")
	}
}

func TestStatusDisabledAndNoKey(t *testing.T) {
	cfg := testConfig()
	cfg.Enabled = false
	s, _ := testService(cfg, nil)
	if got, err := s.Status(context.Background(), Admin{ID: 1, HasStar: true}); err != nil || got.Enabled {
		t.Fatalf("disabled: got %+v err %v, want enabled=false", got, err)
	}

	cfg = testConfig()
	cfg.APIKey = ""
	s, _ = testService(cfg, nil)
	if got, err := s.Status(context.Background(), Admin{ID: 1, HasStar: true}); err != nil || got.Enabled {
		t.Fatalf("no key: got %+v err %v, want enabled=false", got, err)
	}
}

func TestChatForbiddenWhenSuperWithoutStar(t *testing.T) {
	cfg := testConfig()
	cfg.AccessScope = "super"
	s, _ := testService(cfg, nil)

	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: false}, "hello", nil, nil, nil)
	if Code(err) != CodeForbidden {
		t.Fatalf("code = %q, want forbidden", Code(err))
	}
}

func TestChatAssistantDisabled(t *testing.T) {
	cfg := testConfig()
	cfg.Enabled = false
	s, _ := testService(cfg, nil)

	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil)
	if Code(err) != CodeAssistantDisabled {
		t.Fatalf("code = %q, want assistant_disabled", Code(err))
	}
}

func TestChatAssistantNoKeyAfterMerge(t *testing.T) {
	cfg := testConfig()
	cfg.APIKey = ""
	cfg.UseAISearchCredentials = true // search api_key also empty
	s, _ := testService(cfg, nil)

	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil)
	if Code(err) != CodeAssistantNoKey {
		t.Fatalf("code = %q, want assistant_no_key", Code(err))
	}
}

func TestChatRateLimited(t *testing.T) {
	cfg := testConfig()
	cfg.RatePerMinute = 2
	fake := &driver.FakeDriver{Result: driver.Result{Text: "hi"}}
	s, _ := testService(cfg, fake)

	for i := 0; i < 2; i++ {
		if _, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil); err != nil {
			t.Fatalf("call %d: unexpected err %v", i, err)
		}
	}
	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil)
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want too_many_requests", Code(err))
	}
	if RetryAfterSeconds(err) < 1 {
		t.Fatalf("Retry-After = %d, want >= 1", RetryAfterSeconds(err))
	}
}

func TestChatValidationEmptyQuestion(t *testing.T) {
	s, _ := testService(testConfig(), &driver.FakeDriver{Result: driver.Result{Text: "hi"}})
	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "   <b></b>   ", nil, nil, nil)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want validation_failed", Code(err))
	}
}

func TestChatSecretPaste(t *testing.T) {
	s, _ := testService(testConfig(), &driver.FakeDriver{Result: driver.Result{Text: "hi"}})

	cases := []string{
		"my key is sk-abcdefghijklmnop",         // sk- + 16 alnum
		"please api_key=abcdefghijklmno thanks", // api_key= + 15 non-space
		"BEGIN RSA PRIVATE KEY leaked",          // PEM marker (no dashes in test)
	}
	for _, q := range cases {
		_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, q, nil, nil, nil)
		if Code(err) != CodeAssistantSecretPaste {
			t.Fatalf("question %q: code = %q, want assistant_secret_paste", q, Code(err))
		}
	}
}

func TestChatSuccess(t *testing.T) {
	locale := "zh-Hans"
	fake := &driver.FakeDriver{Result: driver.Result{Text: " 这里是回答  "}}
	s, _ := testService(testConfig(), fake)

	got, err := s.Chat(context.Background(), Admin{ID: 7, HasStar: true}, "如何新建影片?", []HistoryInput{
		{Role: "user", Content: "<b>你好</b>"},
		{Role: "assistant", Content: "你好"},
	}, &locale, []string{"内容 → 影片"})
	if err != nil {
		t.Fatalf("Chat err = %v", err)
	}
	if got.Reply != "这里是回答" {
		t.Fatalf("reply = %q, want trimmed reply", got.Reply)
	}
	if len(got.Citations) == 0 {
		t.Fatalf("citations empty, want at least one")
	}

	if len(fake.Calls) != 1 {
		t.Fatalf("driver calls = %d, want 1", len(fake.Calls))
	}
	req := fake.Calls[0]
	if req.Secret != "test-api-key" {
		t.Fatalf("secret = %q, want test-api-key", req.Secret)
	}
	if req.Endpoint != "https://api.example.com/v1/chat/completions" {
		t.Fatalf("endpoint = %q", req.Endpoint)
	}
	if req.Prompt != "如何新建影片?" {
		t.Fatalf("prompt = %q", req.Prompt)
	}
	if len(req.History) != 2 || req.History[0].Content != "你好" {
		t.Fatalf("history = %+v, want sanitized 2 turns", req.History)
	}
	if req.Temperature == nil || *req.Temperature != 0.3 {
		t.Fatalf("temperature = %v, want 0.3", req.Temperature)
	}
	if !req.IncludeMaxTokensInPayload || req.MaxOutputTokens != 1024 {
		t.Fatalf("max_tokens payload: include=%v max=%d, want include=true max=1024 (clamped)", req.IncludeMaxTokensInPayload, req.MaxOutputTokens)
	}
	if !strings.Contains(req.SystemPrompt, "ADMIN_MENU_LABELS (locale=zh-Hans)") {
		t.Fatalf("system prompt missing menu labels block")
	}
	if !strings.Contains(req.SystemPrompt, "Knowledge base excerpts:") {
		t.Fatalf("system prompt missing knowledge excerpts")
	}
	if !strings.Contains(req.SystemPrompt, "- lang: zh-Hans") {
		t.Fatalf("system prompt missing env snapshot")
	}
	if strings.Contains(req.SystemPrompt, "test-api-key") {
		t.Fatalf("system prompt leaked the api key")
	}
}

func TestChatUpstreamFailed(t *testing.T) {
	fake := &driver.FakeDriver{Err: &driver.NetworkError{Kind: driver.KindTimeout, URL: "https://api.example.com/v1"}}
	s, _ := testService(testConfig(), fake)

	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil)
	if Code(err) != CodeAssistantUpstreamFailed {
		t.Fatalf("code = %q, want assistant_upstream_failed", Code(err))
	}
}

func TestChatEmptyReply(t *testing.T) {
	fake := &driver.FakeDriver{Result: driver.Result{Text: "   "}}
	s, _ := testService(testConfig(), fake)

	_, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil)
	if Code(err) != CodeAssistantUpstreamFailed {
		t.Fatalf("code = %q, want assistant_upstream_failed", Code(err))
	}
}

func TestChatInheritSearchCredentials(t *testing.T) {
	cfg := testConfig()
	cfg.APIBase = ""
	cfg.APIKey = ""
	cfg.Model = ""
	cfg.UseAISearchCredentials = true
	cfg.SearchAPIBase = "https://search.example.com/v1"
	cfg.SearchAPIKey = "search-key"
	cfg.SearchModel = "search-model"

	fake := &driver.FakeDriver{Result: driver.Result{Text: "ok"}}
	s := New(func() Config { return cfg }, func() []Doc { return nil }, NewMemoryRateLimiter(), fake, nil, nil)

	if _, err := s.Chat(context.Background(), Admin{ID: 1, HasStar: true}, "hello", nil, nil, nil); err != nil {
		t.Fatalf("Chat err = %v", err)
	}
	req := fake.Calls[0]
	if req.Secret != "search-key" || req.Endpoint != "https://search.example.com/v1/chat/completions" || req.Model != "search-model" {
		t.Fatalf("inherit failed: secret=%q endpoint=%q model=%q", req.Secret, req.Endpoint, req.Model)
	}
}

func TestMergeConfigDefaults(t *testing.T) {
	cfg := mergeConfig(Config{})
	if cfg.APIBase != DefaultAPIBase {
		t.Fatalf("api_base = %q, want %q", cfg.APIBase, DefaultAPIBase)
	}
	if cfg.Model != DefaultModel {
		t.Fatalf("model = %q, want %q", cfg.Model, DefaultModel)
	}
}

func TestSanitizeQuestion(t *testing.T) {
	if got := sanitizeQuestion("  <b>hi</b> there  "); got != "hi there" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("a", 5000)
	if got := sanitizeQuestion(long); runeLen(got) != maxQuestionLength {
		t.Fatalf("truncated len = %d, want %d", runeLen(got), maxQuestionLength)
	}
}

func TestSanitizeHistory(t *testing.T) {
	// Tail-10 first: 12 valid items → last 10 survive (m2..m11).
	var raw []HistoryInput
	for i := 0; i < 12; i++ {
		raw = append(raw, HistoryInput{Role: "user", Content: "m" + string(rune('0'+i%10))})
	}
	got := sanitizeHistory(raw)
	if len(got) != maxHistoryItems {
		t.Fatalf("len = %d, want %d", len(got), maxHistoryItems)
	}
	if got[0].Content != "m2" {
		t.Fatalf("first = %q, want tail-10 first item m2", got[0].Content)
	}

	// Filtering: invalid role / empty / too-long items are dropped whole.
	filtered := sanitizeHistory([]HistoryInput{
		{Role: "user", Content: "keep me"},
		{Role: "system", Content: "drop role"},
		{Role: "user", Content: "  "},
		{Role: "user", Content: strings.Repeat("x", maxHistoryLength+1)},
		{Role: "assistant", Content: "<b>kept</b>"},
	})
	if len(filtered) != 2 || filtered[0].Content != "keep me" || filtered[1].Content != "kept" {
		t.Fatalf("filtered = %+v", filtered)
	}
}

func TestClampRetrieveChunks(t *testing.T) {
	if clampRetrieveChunks(0) != 1 || clampRetrieveChunks(100) != 12 || clampRetrieveChunks(5) != 5 {
		t.Fatalf("clamp failed: %d %d %d", clampRetrieveChunks(0), clampRetrieveChunks(100), clampRetrieveChunks(5))
	}
}

func TestLooksLikeSecretPaste(t *testing.T) {
	if looksLikeSecretPaste("sk-abcdefghijklmnop") != true {
		t.Fatal("sk- pattern not detected")
	}
	if looksLikeSecretPaste("api_key=abcdefghijklmno") != true {
		t.Fatal("api_key pattern not detected")
	}
	if looksLikeSecretPaste("Api-Key: 1234567890abcdef") != true {
		t.Fatal("api-key case-insensitive pattern not detected")
	}
	if looksLikeSecretPaste("BEGIN RSA PRIVATE KEY") != true {
		t.Fatal("PEM pattern not detected")
	}
	if looksLikeSecretPaste("how do I add a vod?") != false {
		t.Fatal("false positive on normal question")
	}
	if looksLikeSecretPaste("sk-abc") != false { // too short
		t.Fatal("false positive on short sk-")
	}
}

func TestRetrieveFrom(t *testing.T) {
	docs := []Doc{
		{File: "a.md", Title: "A", Content: "nothing relevant"},
		{File: "b.md", Title: "B", Content: "影片管理 covers vod and lines"},
	}
	// Whole-sentence hit on the second doc's title+content ("影片管理").
	got := retrieveFrom(docs, "影片管理", 1)
	if len(got) != 1 || got[0].File != "b.md" {
		t.Fatalf("retrieve = %+v, want [b.md]", got)
	}

	// All scores zero → fall back to original order, first k.
	got = retrieveFrom(docs, "zzzz", 1)
	if len(got) != 1 || got[0].File != "a.md" {
		t.Fatalf("fallback = %+v, want [a.md]", got)
	}
}

func TestExtractTerms(t *testing.T) {
	terms := extractTerms("Videos 搜索影片")
	joined := strings.Join(terms, ",")
	if !strings.Contains(joined, "videos") || !strings.Contains(joined, "video") {
		t.Fatalf("english plural de-suffix missing: %v", terms)
	}
	if !strings.Contains(joined, "搜索") || !strings.Contains(joined, "索影") || !strings.Contains(joined, "影片") {
		t.Fatalf("han bigrams missing: %v", terms)
	}

	// Apostrophe is a split separator (v11 split regex carries \'): "user's"
	// becomes "user" + "s", never a single "user's" term.
	joined = strings.Join(extractTerms("user's video"), ",")
	if strings.Contains(joined, "user's") {
		t.Fatalf("apostrophe not split: %q", joined)
	}
	if !strings.Contains(joined, "user") || !strings.Contains(joined, "video") {
		t.Fatalf("apostrophe split terms missing: %q", joined)
	}
}

func TestSanitizeMenuLabels(t *testing.T) {
	got, err := sanitizeMenuLabels([]string{" 内容 → 影片 ", "会员 → 列表"})
	if err != nil || len(got) != 2 || got[0] != "内容 → 影片" {
		t.Fatalf("valid: got %v err %v", got, err)
	}

	if _, err := sanitizeMenuLabels(make([]string, maxMenuLabels+1)); Code(err) != CodeValidationFailed {
		t.Fatalf("too many: code = %q", Code(err))
	}
	if _, err := sanitizeMenuLabels([]string{"bad\nlabel"}); Code(err) != CodeValidationFailed {
		t.Fatalf("newline: code = %q", Code(err))
	}
	if _, err := sanitizeMenuLabels([]string{""}); Code(err) != CodeValidationFailed {
		t.Fatalf("empty: code = %q", Code(err))
	}
	if _, err := sanitizeMenuLabels([]string{strings.Repeat("x", maxMenuLabelLength+1)}); Code(err) != CodeValidationFailed {
		t.Fatalf("too long: code = %q", Code(err))
	}
}

func TestBuildSystemPrompt(t *testing.T) {
	locale := "en"
	p := buildSystemPrompt([]Doc{{File: "00.md", Title: "TOC", Content: "intro"}}, map[string]any{"lang": "en", "search": true}, &locale, []string{"Home → VOD"})
	for _, want := range []string{
		"admin backend assistant",
		"ADMIN_MENU_LABELS (locale=en)",
		"- Home → VOD",
		"- lang: en",
		"- search: true",
		"## TOC (00.md)",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
}

func TestDirDocs(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "02-b.md"), []byte("# 标题B\n\n正文B"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "01-a.md"), []byte("# 标题A\n\n正文A"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("not md"), 0o644)

	docs := DirDocs(dir)()
	if len(docs) != 2 {
		t.Fatalf("docs = %d, want 2", len(docs))
	}
	if docs[0].File != "01-a.md" || docs[0].Title != "标题A" {
		t.Fatalf("sorted order wrong: %+v", docs[0])
	}
	if docs[1].File != "02-b.md" || docs[1].Title != "标题B" {
		t.Fatalf("sorted order wrong: %+v", docs[1])
	}
}

func TestExtractTitle(t *testing.T) {
	if got := extractTitle("intro\n# 标题\nbody"); got != "标题" {
		t.Fatalf("got %q", got)
	}
	if got := extractTitle("no heading"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := extractTitle("intro\r\n# CRLF 标题\r\nbody"); got != "CRLF 标题" {
		t.Fatalf("CRLF: got %q", got)
	}
	if got := extractTitle("old line\r# Bare CR 标题"); got != "Bare CR 标题" {
		t.Fatalf("bare CR: got %q", got)
	}
}
