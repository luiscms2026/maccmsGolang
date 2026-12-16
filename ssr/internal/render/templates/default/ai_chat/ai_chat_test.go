package aichat

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ChatPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// extractBoot returns the raw JSON inside the #aiChatBoot script island.
func extractBoot(t *testing.T, html string) string {
	t.Helper()
	const open = `id="aiChatBoot">`
	i := strings.Index(html, open)
	if i < 0 {
		t.Fatalf("aiChatBoot island missing:\n%s", html)
	}
	rest := html[i+len(open):]
	j := strings.Index(rest, "</script>")
	if j < 0 {
		t.Fatalf("aiChatBoot island unterminated:\n%s", html)
	}
	return strings.TrimSpace(rest[:j])
}

// populated returns a ChatPage with every field set, for the happy path.
func populated() ChatPage {
	return ChatPage{
		SiteName:    "默认站",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Canonical:   "https://example.test/ai-chat",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/ai-chat"},
			{Lang: "en", Href: "https://example.test/en/ai-chat"},
		},
		APIURL:     "/api/ai/chat",
		CaptchaURL: "/api/captcha",
		VerifyURL:  "/api/verify/check",
		LoginURL:   "/user/login",
		SearchURL:  "/search",
		MaxChars:   8000,
		I18n: I18n{
			NavBrand:           "AI找片",
			PromptEmpty:        "告诉我你想看什么",
			InputPlaceholder:   "输入你想找的影片",
			Loading:            "正在思考",
			Done:               "完成",
			Intro:              "你好",
			MatchResults:       "匹配结果",
			OnsiteMatches:      "站内匹配",
			RelatedLinks:       "相关链接",
			SiteLinks:          "站内链接",
			ExternalLinks:      "站外链接",
			EnrichedTitle:      "丰富标题",
			SearchFail:         "搜索失败",
			NoAnswer:           "暂无回答",
			InvalidResponse:    "响应无效",
			Cancelled:          "已取消",
			Stop:               "停止",
			Send:               "发送",
			CaptchaPlaceholder: "输入验证码",
			CaptchaSubmit:      "提交验证",
			NavAll:             "全部",
			NavCancel:          "取消",
		},
	}
}

// TestRenderNoJSFirstScreen asserts the default theme 前台 AI 找片对话页 first
// screen — document shell, SEO title, canonical, hreflang alternates, the chat
// header, 全部 link, empty prompt and input form — is server-rendered, so it is
// fully readable before any JavaScript runs (the only scripts are the
// non-executable boot JSON island and the progressive-enhancement ai-chat.js
// reference).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, populated())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans" data-lang-routed="1">`) {
		t.Errorf("default document lang / lang-routed marker missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>AI找片 - 默认站</title>") {
		t.Errorf("resolved title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/ai-chat">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/ai-chat">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/ai-chat">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="ai-chat__title">AI找片</h1>`) {
		t.Errorf("chat header title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="ai-chat__all" id="aiChatAll" href="/search">全部</a>`) {
		t.Errorf("全部 link (search_url) missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `id="aiChatEmpty">告诉我你想看什么`) {
		t.Errorf("empty prompt missing:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="输入你想找的影片"`) {
		t.Errorf("input placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `maxlength="8000"`) {
		t.Errorf("input maxlength missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="submit" class="ai-chat__send" id="aiChatSend">发送</button>`) {
		t.Errorf("send button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="ai-chat__cancel" id="aiChatCancel">取消</button>`) {
		t.Errorf("cancel button missing:\n%s", got)
	}
}

// TestRenderBootJSON asserts the #aiChatBoot island carries the interface URL,
// max_question_chars and the ai_chat.ui_* copy as parseable JSON, with the same
// values as the server-rendered shell.
func TestRenderBootJSON(t *testing.T) {
	got := render(t, populated())
	raw := extractBoot(t, got)

	var boot Boot
	if err := json.Unmarshal([]byte(raw), &boot); err != nil {
		t.Fatalf("boot JSON is not parseable: %v\nraw: %s", err, raw)
	}
	if boot.APIURL != "/api/ai/chat" {
		t.Errorf("boot api_url = %q, want /api/ai/chat", boot.APIURL)
	}
	if boot.CaptchaURL != "/api/captcha" || boot.VerifyURL != "/api/verify/check" ||
		boot.LoginURL != "/user/login" || boot.SearchURL != "/search" {
		t.Errorf("boot endpoint URLs wrong: %+v", boot)
	}
	if boot.MaxChars != 8000 {
		t.Errorf("boot max_chars = %d, want 8000", boot.MaxChars)
	}
	if boot.I18n.NavBrand != "AI找片" || boot.I18n.PromptEmpty != "告诉我你想看什么" ||
		boot.I18n.InputPlaceholder != "输入你想找的影片" || boot.I18n.NoAnswer != "暂无回答" {
		t.Errorf("boot i18n copy wrong: %+v", boot.I18n)
	}

	// max_question_chars = 0 falls back to 8000 (v11 controller).
	zero := render(t, ChatPage{SiteName: "默认站", APIURL: "/api/ai/chat"})
	zraw := extractBoot(t, zero)
	var zboot Boot
	if err := json.Unmarshal([]byte(zraw), &zboot); err != nil {
		t.Fatalf("zero boot JSON not parseable: %v\nraw: %s", err, zraw)
	}
	if zboot.MaxChars != 8000 {
		t.Errorf("zero max_chars boot = %d, want 8000", zboot.MaxChars)
	}
}

// TestRenderEscapesContent asserts every user-controlled value (site name,
// nav_brand, placeholder, prompt_empty) is contextually escaped and cannot
// inject markup, and that no string value can break out of the boot island.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, ChatPage{
		SiteName: `站 & <b>名</b>`,
		I18n: I18n{
			NavBrand:         `AI<script>alert(1)</script>找片`,
			PromptEmpty:      `暂无</script>回答`,
			InputPlaceholder: `输入"问题"`,
			Send:             `发<送>`,
			NavAll:           `全部 & 更多`,
		},
		SearchURL: "/search?wd=x&y=1",
		MaxChars:  100,
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("nav_brand markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "AI&lt;script&gt;alert(1)&lt;/script&gt;找片") {
		t.Errorf("escaped nav_brand missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>AI&lt;script&gt;alert(1)&lt;/script&gt;找片 - 站 &amp; &lt;b&gt;名&lt;/b&gt;</title>`) {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="输入&#34;问题&#34;"`) {
		t.Errorf("escaped placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="ai-chat__all" id="aiChatAll" href="/search?wd=x&amp;y=1">全部 &amp; 更多</a>`) {
		t.Errorf("escaped 全部 link missing:\n%s", got)
	}

	// The prompt_empty value contains "</script>": json.Marshal's default HTML
	// escaping turns the "<" into \u003c, so it must not add a third </script>.
	if n := strings.Count(got, "</script>"); n != 2 {
		t.Errorf("script island broken out: got %d </script> markers, want 2:\n%s", n, got)
	}
	if strings.Contains(got, "暂无</script>回答") {
		t.Errorf("prompt_empty broke out of the boot island:\n%s", got)
	}
}

// TestRenderEmptyState asserts the page renders a full shell even with a
// zero-value model: lang defaults to zh-Hans, the empty prompt div is always
// present, maxlength falls back to 8000 and no data field crashes rendering.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, ChatPage{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("zero model must default lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `id="aiChatEmpty">`) {
		t.Errorf("empty prompt div missing on empty model:\n%s", got)
	}
	if !strings.Contains(got, `maxlength="8000"`) {
		t.Errorf("empty model must default maxlength to 8000:\n%s", got)
	}
	if !strings.Contains(got, `<script type="application/json" id="aiChatBoot">`) {
		t.Errorf("boot island missing on empty model:\n%s", got)
	}
	if strings.Contains(got, `data-lang-routed`) {
		t.Errorf("empty model must not emit data-lang-routed:\n%s", got)
	}
}

// TestChatPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and order for the page, the boot payload and the
// ai_chat.ui_* copy.
func TestChatPageJSONContract(t *testing.T) {
	p := ChatPage{
		SiteName:    "默认站",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Canonical:   "/ai-chat",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/ai-chat"}},
		APIURL:      "/api/ai/chat",
		MaxChars:    8000,
		I18n:        I18n{NavBrand: "AI找片"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","lang":"zh-Hans","default_lang":"zh-Hans","canonical":"/ai-chat","alternates":[{"lang":"zh-Hans","href":"/ai-chat"}],"api_url":"/api/ai/chat","max_chars":8000,"i18n":{"nav_brand":"AI找片"}}`
	if string(b) != want {
		t.Errorf("page marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ChatPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// Boot payload contract (the #aiChatBoot JSON).
	boot := Boot{
		APIURL:     "/api/ai/chat",
		CaptchaURL: "/api/captcha",
		VerifyURL:  "/api/verify/check",
		LoginURL:   "/user/login",
		SearchURL:  "/search",
		MaxChars:   8000,
		I18n:       I18n{NavBrand: "AI找片", NoAnswer: "暂无回答"},
	}
	bb, err := json.Marshal(boot)
	if err != nil {
		t.Fatalf("marshal boot: %v", err)
	}
	bwant := `{"api_url":"/api/ai/chat","captcha_url":"/api/captcha","verify_url":"/api/verify/check","login_url":"/user/login","search_url":"/search","max_chars":8000,"i18n":{"nav_brand":"AI找片","no_answer":"暂无回答"}}`
	if string(bb) != bwant {
		t.Errorf("boot marshal contract mismatch:\n got: %s\nwant: %s", bb, bwant)
	}
}

// TestI18nKeySet locks the full 22-key ai_chat.ui_* surface so no v11 UI key is
// silently dropped from the boot JSON.
func TestI18nKeySet(t *testing.T) {
	b, err := json.Marshal(populated().I18n)
	if err != nil {
		t.Fatalf("marshal i18n: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal i18n: %v", err)
	}
	want := []string{
		"nav_brand", "prompt_empty", "input_placeholder", "loading", "done", "intro",
		"match_results", "onsite_matches", "related_links", "site_links", "external_links",
		"enriched_title", "search_fail", "no_answer", "invalid_response", "cancelled",
		"stop", "send", "captcha_placeholder", "captcha_submit", "nav_all", "nav_cancel",
	}
	if len(m) != len(want) {
		t.Fatalf("i18n key count = %d, want %d: %v", len(m), len(want), m)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Errorf("i18n key %q missing: %v", k, m)
		}
	}
}

// TestTitleOrMaxCharsLangOr locks the small resolution helpers.
func TestTitleOrMaxCharsLangOr(t *testing.T) {
	if got := (ChatPage{SiteName: "站", I18n: I18n{NavBrand: "AI找片"}}).TitleOr(); got != "AI找片 - 站" {
		t.Errorf("TitleOr brand+site = %q, want %q", got, "AI找片 - 站")
	}
	if got := (ChatPage{I18n: I18n{NavBrand: "AI找片"}}).TitleOr(); got != "AI找片" {
		t.Errorf("TitleOr brand only = %q, want %q", got, "AI找片")
	}
	if got := (ChatPage{SiteName: "站"}).TitleOr(); got != "站" {
		t.Errorf("TitleOr site only = %q, want %q", got, "站")
	}
	if got := (ChatPage{}).TitleOr(); got != "" {
		t.Errorf("TitleOr empty = %q, want empty", got)
	}

	if got := (ChatPage{}).MaxCharsOr(); got != 8000 {
		t.Errorf("MaxCharsOr(0) = %d, want 8000", got)
	}
	if got := (ChatPage{MaxChars: 100}).MaxCharsOr(); got != 100 {
		t.Errorf("MaxCharsOr(100) = %d, want 100", got)
	}

	if got := (ChatPage{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr(empty) = %q, want zh-Hans", got)
	}
	if got := (ChatPage{DefaultLang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr(default) = %q, want en", got)
	}
	if got := (ChatPage{Lang: "ja", DefaultLang: "en"}).LangOr(); got != "ja" {
		t.Errorf("LangOr(lang+default) = %q, want ja", got)
	}
}
