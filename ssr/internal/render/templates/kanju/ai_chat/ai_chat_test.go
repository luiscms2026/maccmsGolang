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

func renderSession(t *testing.T, p SessionPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderSession(&sb, p); err != nil {
		t.Fatalf("RenderSession: %v", err)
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
		SiteName:    "看剧站",
		Description: "合成描述",
		Keywords:    "AI,对话",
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
			PromptEmpty:        "今天你想看什么？",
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
		SuggestChips: []string{"兰香如故", "无可替代", "沧元图"},
	}
}

// --- 302 redirect decision (kanju 差异，14-ai.md E 节) ---

// TestOffRedirect locks the /ai-chat kanju 302 decision (v11
// AiSearchEntryService::offRedirect): AI search enabled renders; disabled
// redirects to /search carrying wd (falling back to q), with the default
// language prefix stripped and a non-default language prefixed.
func TestOffRedirect(t *testing.T) {
	zh := Config{Enabled: false, ResponsesEnabled: false, DefaultLang: "zh-Hans"}

	if got := OffRedirect(Config{Enabled: true, DefaultLang: "zh-Hans"}, "", "科幻", ""); got != "" {
		t.Errorf("enabled must render (no redirect), got %q", got)
	}
	if got := OffRedirect(zh, "", "", ""); got != "/search" {
		t.Errorf("disabled, no wd: got %q, want /search", got)
	}
	if got := OffRedirect(zh, "", "科幻", ""); got != "/search?wd=%E7%A7%91%E5%B9%BB" {
		t.Errorf("disabled, wd: got %q", got)
	}
	if got := OffRedirect(zh, "", "", "悬疑"); got != "/search?wd=%E6%82%AC%E7%96%91" {
		t.Errorf("disabled, q fallback: got %q", got)
	}
	// wd wins over q.
	if got := OffRedirect(zh, "", "科幻", "悬疑"); got != "/search?wd=%E7%A7%91%E5%B9%BB" {
		t.Errorf("wd must win over q: got %q", got)
	}
	// whitespace-only wd/q fall through to the bare /search.
	if got := OffRedirect(zh, "", "  ", " \t "); got != "/search" {
		t.Errorf("whitespace wd/q must be trimmed to empty: got %q", got)
	}
	// non-default language prefixes.
	if got := OffRedirect(zh, "en", "科幻", ""); got != "/en/search?wd=%E7%A7%91%E5%B9%BB" {
		t.Errorf("non-default lang prefix: got %q, want /en/search?wd=%%E7%%A7%%91%%E5%%B9%%BB", got)
	}
	// default language prefix is stripped.
	if got := OffRedirect(zh, "zh-Hans", "科幻", ""); got != "/search?wd=%E7%A7%91%E5%B9%BB" {
		t.Errorf("default lang must not prefix: got %q, want /search?wd=%%E7%%A7%%91%%E5%%B9%%BB", got)
	}
}

// TestOffRedirectRFC3986 locks the RFC 3986 query encoding (space → %20, & → %26)
// used by the redirect target, matching PHP_QUERY_RFC3986.
func TestOffRedirectRFC3986(t *testing.T) {
	zh := Config{Enabled: false, DefaultLang: "zh-Hans"}
	if got := OffRedirect(zh, "", "a&b c", ""); got != "/search?wd=a%26b%20c" {
		t.Errorf("RFC3986 encoding: got %q, want /search?wd=a%%26b%%20c", got)
	}
	if strings.Contains(OffRedirect(zh, "", "a&b c", ""), "+") {
		t.Errorf("space must be %%20, not '+': %q", OffRedirect(zh, "", "a&b c", ""))
	}
}

// TestSessionRedirect locks the /ai-chat/:id kanju 302 decision (v11
// AiSearchEntryService::sessionRedirect): disabled → /search (no wd); enabled
// but responses disabled → /ai-chat; both enabled → render.
func TestSessionRedirect(t *testing.T) {
	if got := SessionRedirect(Config{Enabled: false, DefaultLang: "zh-Hans"}, ""); got != "/search" {
		t.Errorf("disabled: got %q, want /search", got)
	}
	if got := SessionRedirect(Config{Enabled: false, DefaultLang: "zh-Hans"}, "en"); got != "/en/search" {
		t.Errorf("disabled, non-default lang: got %q, want /en/search", got)
	}
	if got := SessionRedirect(Config{Enabled: true, ResponsesEnabled: false, DefaultLang: "zh-Hans"}, ""); got != "/ai-chat" {
		t.Errorf("enabled, responses disabled: got %q, want /ai-chat", got)
	}
	if got := SessionRedirect(Config{Enabled: true, ResponsesEnabled: false, DefaultLang: "zh-Hans"}, "en"); got != "/en/ai-chat" {
		t.Errorf("enabled, responses disabled, lang: got %q, want /en/ai-chat", got)
	}
	if got := SessionRedirect(Config{Enabled: true, ResponsesEnabled: false, DefaultLang: "zh-Hans"}, "zh-Hans"); got != "/ai-chat" {
		t.Errorf("default lang must not prefix: got %q, want /ai-chat", got)
	}
	if got := SessionRedirect(Config{Enabled: true, ResponsesEnabled: true, DefaultLang: "zh-Hans"}, ""); got != "" {
		t.Errorf("both enabled must render, got %q", got)
	}
	if got := SessionRedirect(Config{Enabled: true, ResponsesEnabled: true, DefaultLang: "zh-Hans"}, "en"); got != "" {
		t.Errorf("both enabled (lang) must render, got %q", got)
	}
}

// --- /ai-chat 首屏渲染 ---

// TestRenderNoJSFirstScreen asserts the kanju 对话页 first screen — document
// shell, SEO title, canonical, hreflang alternates, the header back link, brand
// (site.name), empty prompt, suggest chips and the composer — is server-rendered
// and readable before any JavaScript runs. The only <script> is the
// non-executable #aiChatBoot JSON island.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, populated())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>AI 对话 - 看剧站</title>") {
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
	if !strings.Contains(got, `<a class="k-ais__ctrl k-page__back k-ais__back" href="/"`) {
		t.Errorf("header back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__bar-title k-chat__brand">看剧站</h1>`) {
		t.Errorf("kanju brand (site.name) missing from h1:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat data-k-chat-endpoint="/api/ai/chat"`) {
		t.Errorf("kanju data-k-chat-endpoint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat-empty`) || !strings.Contains(got, "今天你想看什么？") {
		t.Errorf("empty prompt missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="#" data-k-chat-suggest>兰香如故</a>`) {
		t.Errorf("suggest chip missing:\n%s", got)
	}
	if !strings.Contains(got, `name="question"`) || !strings.Contains(got, `maxlength="8000"`) {
		t.Errorf("composer input name/maxlength missing:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="输入你想找的影片"`) {
		t.Errorf("composer placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `>发送</button>`) {
		t.Errorf("send button missing:\n%s", got)
	}
	// Only the boot island may be a <script>; it is non-executable JSON.
	if n := strings.Count(got, "<script"); n != 1 {
		t.Errorf("want exactly one <script> (the boot island), got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `<script type="application/json" id="aiChatBoot">`) {
		t.Errorf("boot island missing or wrong type:\n%s", got)
	}
	if strings.Contains(got, "<script src=") {
		t.Errorf("first screen must not load an executable script:\n%s", got)
	}
}

// TestRenderMetadata asserts the kanju document-shell SEO metadata: title,
// description, keywords, canonical and robots directives, plus the kanju
// referrer/theme-color constants (v11 base.twig: referrer no-referrer,
// theme-color #111214).
func TestRenderMetadata(t *testing.T) {
	p := populated()
	p.Robots = "noindex,nofollow"
	got := render(t, p)

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="AI,对话">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("kanju referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("kanju theme-color meta missing:\n%s", got)
	}

	// A normal page must not auto-emit bare noindex.
	normal := render(t, populated())
	if strings.Contains(normal, `<meta name="robots" content="noindex">`) {
		t.Errorf("normal page must not auto-emit bare noindex:\n%s", normal)
	}
}

// TestRenderBootJSON asserts the #aiChatBoot island carries the interface URL,
// max_question_chars and the ai_chat.ui_* copy as parseable JSON, with the same
// values as the server-rendered shell.
func TestRenderBootJSON(t *testing.T) {
	got := render(t, populated())
	raw := extractBoot(t, got)

	var boot bootConfig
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
	if boot.I18n.NavBrand != "AI找片" || boot.I18n.PromptEmpty != "今天你想看什么？" ||
		boot.I18n.InputPlaceholder != "输入你想找的影片" || boot.I18n.NoAnswer != "暂无回答" {
		t.Errorf("boot i18n copy wrong: %+v", boot.I18n)
	}

	// max_question_chars = 0 falls back to 8000 (v11 controller).
	zero := render(t, ChatPage{SiteName: "看剧站", APIURL: "/api/ai/chat"})
	zraw := extractBoot(t, zero)
	var zboot bootConfig
	if err := json.Unmarshal([]byte(zraw), &zboot); err != nil {
		t.Fatalf("zero boot JSON not parseable: %v\nraw: %s", err, zraw)
	}
	if zboot.MaxChars != 8000 {
		t.Errorf("zero max_chars boot = %d, want 8000", zboot.MaxChars)
	}
}

// TestRenderEscapesContent asserts every user-controlled value (site name,
// nav_brand, placeholder, prompt_empty, suggest chips) is contextually escaped
// and cannot inject markup, and that no string value can break out of the boot
// island.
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
		SearchURL:    "/search?wd=x&y=1",
		SuggestChips: []string{`<script>alert(2)</script>`, `a&b`},
		MaxChars:     100,
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("nav_brand markup was not escaped:\n%s", got)
	}
	// nav_brand only reaches the browser via the boot JSON island, where
	// encoding/json HTML-escapes '<' as \u003c (never a literal <script>).
	if !strings.Contains(got, `AI\u003cscript\u003ealert(1)\u003c/script\u003e找片`) {
		t.Errorf("escaped nav_brand missing from boot JSON:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__bar-title k-chat__brand">站 &amp; &lt;b&gt;名&lt;/b&gt;</h1>`) {
		t.Errorf("escaped brand missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>AI 对话 - 站 &amp; &lt;b&gt;名&lt;/b&gt;</title>`) {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="输入&#34;问题&#34;"`) {
		t.Errorf("escaped placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `>发&lt;送&gt;</button>`) {
		t.Errorf("escaped send button missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="#" data-k-chat-suggest>a&amp;b</a>`) {
		t.Errorf("escaped suggest chip missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(2)</script>") {
		t.Errorf("suggest chip markup was not escaped:\n%s", got)
	}

	// The prompt_empty value contains "</script>": json.Marshal's default HTML
	// escaping turns "<" into \u003c, so the island cannot be closed early.
	if n := strings.Count(got, "</script>"); n != 1 {
		t.Errorf("script island broken out: got %d </script> markers, want 1:\n%s", n, got)
	}
	if strings.Contains(got, "暂无</script>回答") {
		t.Errorf("prompt_empty broke out of the boot island:\n%s", got)
	}
}

// TestRenderEscapesError asserts the error state text is escaped and cannot
// inject markup.
func TestRenderEscapesError(t *testing.T) {
	got := render(t, ChatPage{SiteName: "看剧站", Error: `<b>维护</b><script>alert(1)</script>`})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("error text markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;维护&lt;/b&gt;&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("escaped error text missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, ChatPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/ai-chat?wd=a&b=2",
	})

	if !strings.Contains(got, `href="https://example.test/ai-chat?wd=a&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}

	danger := render(t, ChatPage{SiteName: "看剧站", Canonical: "javascript:alert(1)"})
	if strings.Contains(danger, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", danger)
	}
	if !strings.Contains(danger, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", danger)
	}
}

// TestRenderEmptyState asserts the page renders a full shell even with a
// zero-value model: lang defaults to zh-Hans, the empty prompt div is always
// present, maxlength falls back to 8000, the boot island is emitted and no
// optional metadata leaks.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, ChatPage{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("zero model must default lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>AI 对话</title>`) {
		t.Errorf("zero model title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat-empty`) {
		t.Errorf("empty prompt div missing on empty model:\n%s", got)
	}
	if !strings.Contains(got, `maxlength="8000"`) {
		t.Errorf("empty model must default maxlength to 8000:\n%s", got)
	}
	if !strings.Contains(got, `<script type="application/json" id="aiChatBoot">`) {
		t.Errorf("boot island missing on empty model:\n%s", got)
	}
	// Even a zero-value I18n must serialize all 22 ui_* keys in the boot JSON
	// (PHP fidelity: the i18n object is never key-sparse).
	var zboot struct {
		I18n map[string]string `json:"i18n"`
	}
	if err := json.Unmarshal([]byte(extractBoot(t, got)), &zboot); err != nil {
		t.Fatalf("empty-model boot JSON not parseable: %v", err)
	}
	if len(zboot.I18n) != 22 {
		t.Errorf("empty-model boot i18n key count = %d, want 22: %v", len(zboot.I18n), zboot.I18n)
	}
	if strings.Contains(got, `rel="canonical"`) || strings.Contains(got, `rel="alternate"`) {
		t.Errorf("empty model must not emit canonical/alternate:\n%s", got)
	}
	if strings.Contains(got, `meta name="description"`) || strings.Contains(got, `meta name="keywords"`) {
		t.Errorf("empty model must not emit description/keywords meta:\n%s", got)
	}
	if strings.Contains(got, "k-chips") {
		t.Errorf("empty model must not render the suggest chip rail:\n%s", got)
	}
	if strings.Contains(got, "k-ses") {
		t.Errorf("empty model must not render the error state:\n%s", got)
	}
}

// TestRenderErrorState asserts the server-side error state (Error non-empty)
// renders a role="alert" fallback with noindex and no boot island/composer, and
// that IsError() reports it.
func TestRenderErrorState(t *testing.T) {
	p := ChatPage{SiteName: "看剧站", Error: "系统维护中，请稍后再试"}
	got := render(t, p)

	if !p.IsError() {
		t.Errorf("IsError() = false, want true for Error set")
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("error state must emit noindex:\n%s", got)
	}
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must be a role=alert region:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-ses__title">AI 对话暂不可用</h2>`) {
		t.Errorf("error state heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-ses__desc">系统维护中，请稍后再试</p>`) {
		t.Errorf("error state desc missing:\n%s", got)
	}
	if strings.Contains(got, "aiChatBoot") || strings.Contains(got, "<script") {
		t.Errorf("error state must not emit a boot island or script:\n%s", got)
	}
	if strings.Contains(got, "k-composer") {
		t.Errorf("error state must not render the composer:\n%s", got)
	}
}

// --- /ai-chat/:id 会话页 ---

func populatedSession() SessionPage {
	return SessionPage{
		SiteName:     "看剧站",
		Lang:         "zh-Hans",
		DefaultLang:  "zh-Hans",
		Canonical:    "",
		APIURL:       "/api/ai/chat",
		CaptchaURL:   "/api/captcha",
		VerifyURL:    "/api/verify/check",
		LoginURL:     "/user/login",
		SearchURL:    "/search",
		MaxChars:     8000,
		I18n:         I18n{NavBrand: "AI找片", InputPlaceholder: "输入你想找的影片", Send: "发送"},
		SessionID:    "thr_0123456789abcdef01234567",
		SessionOK:    true,
		SessionTitle: "科幻片推荐",
		SeedQuestion: "找部科幻片",
		AutoBoot:     true,
	}
}

// TestRenderSessionOK asserts the resolved session shell renders server-side:
// session id, autoboot marker, seed question bubble, header brand (session
// title) and the composer, with only the non-executable boot island as <script>.
func TestRenderSessionOK(t *testing.T) {
	got := renderSession(t, populatedSession())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<title>科幻片推荐 - 看剧站</title>`) {
		t.Errorf("session title block missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-session-id="thr_0123456789abcdef01234567"`) {
		t.Errorf("session id attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat-autoboot="1"`) {
		t.Errorf("autoboot marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat-seed-question="找部科幻片"`) {
		t.Errorf("seed question attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__bar-title k-chat__brand">科幻片推荐</h1>`) {
		t.Errorf("session title brand missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-msg__bubble" data-k-msg-text>找部科幻片</div>`) {
		t.Errorf("server-rendered seed question bubble missing:\n%s", got)
	}
	if !strings.Contains(got, `name="question"`) || !strings.Contains(got, `maxlength="8000"`) {
		t.Errorf("session composer missing:\n%s", got)
	}
	if strings.Contains(got, `meta name="robots" content="noindex"`) {
		t.Errorf("resolved session must not emit noindex:\n%s", got)
	}
	if n := strings.Count(got, "<script"); n != 1 {
		t.Errorf("want exactly one <script> (the boot island), got %d:\n%s", n, got)
	}
}

// TestRenderSessionEmptyMessages asserts a resolved session without a seed
// question renders the "还没有消息" empty prompt instead of a user bubble.
func TestRenderSessionEmptyMessages(t *testing.T) {
	p := populatedSession()
	p.SeedQuestion = ""
	p.AutoBoot = false
	got := renderSession(t, p)

	if strings.Contains(got, "k-msg__bubble") {
		t.Errorf("must not render a user bubble when there is no seed question:\n%s", got)
	}
	if !strings.Contains(got, "还没有消息") || !strings.Contains(got, "在下方输入，继续这段对话") {
		t.Errorf("empty-messages prompt missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat-autoboot="0"`) {
		t.Errorf("autoboot marker must be 0 without a seed:\n%s", got)
	}
}

// TestRenderSessionNotFound asserts the invalid/foreign session renders the
// "这段对话已结束" fallback (noindex, no boot island, back home link) and that
// IsNotFound() reports the HTTP 404 the resolver must emit.
func TestRenderSessionNotFound(t *testing.T) {
	p := SessionPage{SiteName: "看剧站", SessionOK: false}
	got := renderSession(t, p)

	if !p.IsNotFound() {
		t.Errorf("IsNotFound() = false, want true for SessionOK=false")
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("invalid session must emit noindex:\n%s", got)
	}
	if !strings.Contains(got, "这段对话已结束") {
		t.Errorf("invalid session fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, "返回首页，继续寻找想看的内容吧。") {
		t.Errorf("invalid session fallback desc missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-ais__ctrl k-ais__edit k-ais__edit--link" href="/ai-chat"`) {
		t.Errorf("invalid session new-chat link missing:\n%s", got)
	}
	if strings.Contains(got, "aiChatBoot") {
		t.Errorf("invalid session must not emit a boot island:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("invalid session must not load any script:\n%s", got)
	}
}

// TestRenderSessionEscapes asserts session title and seed question are escaped
// and cannot break out of attributes or inject markup.
func TestRenderSessionEscapes(t *testing.T) {
	p := populatedSession()
	p.SessionTitle = `科幻 <b>片</b> & "推荐"`
	p.SeedQuestion = `找片</textarea><script>alert(1)</script>`
	got := renderSession(t, p)

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("seed question markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "</textarea><script>") {
		t.Errorf("seed question broke out of the bubble:\n%s", got)
	}
	if !strings.Contains(got, `<title>科幻 &lt;b&gt;片&lt;/b&gt; &amp; &#34;推荐&#34; - 看剧站</title>`) {
		t.Errorf("escaped session title missing:\n%s", got)
	}
	// The seed question also lands in data-k-chat-seed-question; html/template
	// must escape the quotes for the attribute context.
	if strings.Contains(got, `data-k-chat-seed-question="找片</textarea>`) {
		t.Errorf("seed question attribute not escaped:\n%s", got)
	}
}

// --- JSON 契约与辅助函数 ---

// TestChatPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a stable round-trip.
func TestChatPageJSONContract(t *testing.T) {
	p := ChatPage{
		SiteName:    "看剧站",
		Title:       "AI 对话",
		Description: "合成描述",
		Keywords:    "AI,对话",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Canonical:   "/ai-chat",
		Robots:      "noindex,nofollow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/ai-chat"}},
		APIURL:      "/api/ai/chat",
		MaxChars:    8000,
		I18n:        I18n{NavBrand: "AI找片"},
		Error:       "维护中",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Top-level field names and declaration order, up to the i18n object.
	wantPrefix := `{"site_name":"看剧站","title":"AI 对话","description":"合成描述","keywords":"AI,对话","lang":"zh-Hans","default_lang":"zh-Hans","canonical":"/ai-chat","robots":"noindex,nofollow","alternates":[{"lang":"zh-Hans","href":"/ai-chat"}],"api_url":"/api/ai/chat","max_chars":8000,"i18n":`
	if !strings.HasPrefix(string(b), wantPrefix) {
		t.Errorf("page marshal prefix mismatch:\n got: %s\nwant prefix: %s", b, wantPrefix)
	}
	// The i18n object always carries the full 22-key ai_chat.ui_* set (PHP
	// fidelity: lang() falls back to the key name, never an empty/omitted key).
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("unmarshal page: %v", err)
	}
	var i18n map[string]string
	if err := json.Unmarshal(raw["i18n"], &i18n); err != nil {
		t.Fatalf("unmarshal i18n: %v", err)
	}
	if len(i18n) != 22 {
		t.Errorf("i18n key count = %d, want 22: %v", len(i18n), i18n)
	}

	var back ChatPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestSessionPageJSONContract locks the session wire shape round-trip.
func TestSessionPageJSONContract(t *testing.T) {
	p := populatedSession()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back SessionPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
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

// TestHelpers locks the small resolution helpers.
func TestHelpers(t *testing.T) {
	if got := (ChatPage{SiteName: "看剧站"}).TitleOr(); got != "AI 对话 - 看剧站" {
		t.Errorf("TitleOr site = %q", got)
	}
	if got := (ChatPage{Title: "显式", SiteName: "看剧站"}).TitleOr(); got != "显式" {
		t.Errorf("TitleOr explicit = %q", got)
	}
	if got := (ChatPage{}).TitleOr(); got != "AI 对话" {
		t.Errorf("TitleOr empty = %q", got)
	}
	if got := (ChatPage{SiteName: "看剧站", I18n: I18n{NavBrand: "AI找片"}}).BrandOr(); got != "看剧站" {
		t.Errorf("BrandOr site = %q", got)
	}
	if got := (ChatPage{I18n: I18n{NavBrand: "AI找片"}}).BrandOr(); got != "AI找片" {
		t.Errorf("BrandOr fallback = %q", got)
	}
	if got := (ChatPage{}).MaxCharsOr(); got != 8000 {
		t.Errorf("MaxCharsOr(0) = %d, want 8000", got)
	}
	if got := (ChatPage{MaxChars: 100}).MaxCharsOr(); got != 100 {
		t.Errorf("MaxCharsOr(100) = %d, want 100", got)
	}
	if got := (ChatPage{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr empty = %q", got)
	}
	if got := (ChatPage{DefaultLang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr default = %q", got)
	}
	if got := (ChatPage{Lang: "ja", DefaultLang: "en"}).LangOr(); got != "ja" {
		t.Errorf("LangOr lang+default = %q", got)
	}

	if got := (SessionPage{SiteName: "看剧站", SessionOK: true, SessionTitle: "科幻"}).DocTitle(); got != "科幻 - 看剧站" {
		t.Errorf("Session DocTitle ok+title = %q", got)
	}
	if got := (SessionPage{SiteName: "看剧站", SessionOK: true}).DocTitle(); got != "这段对话已结束 - 看剧站" {
		t.Errorf("Session DocTitle ok+no-title = %q", got)
	}
	if got := (SessionPage{SiteName: "看剧站"}).DocTitle(); got != "这段对话已结束 - 看剧站" {
		t.Errorf("Session DocTitle not-ok = %q", got)
	}
	if got := (SessionPage{SiteName: "看剧站", SessionOK: true, SessionTitle: "科幻"}).BarTitle(); got != "科幻" {
		t.Errorf("Session BarTitle ok+title = %q", got)
	}
	if got := (SessionPage{SiteName: "看剧站", SessionOK: true}).BarTitle(); got != "看剧站" {
		t.Errorf("Session BarTitle ok+no-title = %q", got)
	}
	if got := (SessionPage{SiteName: "看剧站"}).BarTitle(); got != "看剧站" {
		t.Errorf("Session BarTitle not-ok = %q", got)
	}
	if (SessionPage{}).IsNotFound() != true {
		t.Errorf("Session IsNotFound(empty) = false, want true")
	}
	if (SessionPage{SessionOK: true}).IsNotFound() != false {
		t.Errorf("Session IsNotFound(ok) = true, want false")
	}
}

// TestTemplateName locks the lookup names: ParseFS names each template by its
// base name. A rename here breaks the package Render lookups.
func TestTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" || indexTmpl.Lookup("index.html") == nil {
		t.Errorf("index template name = %q, want index.html", indexTmpl.Name())
	}
	if sessionTmpl.Name() != "session.html" || sessionTmpl.Lookup("session.html") == nil {
		t.Errorf("session template name = %q, want session.html", sessionTmpl.Name())
	}
}
