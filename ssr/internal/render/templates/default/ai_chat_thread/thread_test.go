package ai_chat_thread

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ThreadPage) string {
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

// populatedThread returns a resolved, owned session for positive-path assertions.
func populatedThread() ThreadPage {
	return ThreadPage{
		SiteName:     "默认站",
		Description:  "合成描述",
		Keywords:     "AI,对话",
		Canonical:    "",
		Lang:         "zh-Hans",
		DefaultLang:  "zh-Hans",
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

// --- 会话页首屏渲染 ---

// TestRenderNoJSFirstScreen asserts the default 会话详情页 first screen — the
// document shell, SEO title, header back link, brand, the server-rendered seed
// question bubble and the composer — is server-rendered and readable before any
// JavaScript runs. The only <script> is the non-executable #aiChatBoot island.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, populatedThread())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>科幻片推荐 - 默认站</title>`) {
		t.Errorf("resolved title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chat data-k-chat-endpoint="/api/ai/chat"`) {
		t.Errorf("data-k-chat-endpoint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-session-id="thr_0123456789abcdef01234567"`) {
		t.Errorf("session id attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__bar-title k-chat__brand">科幻片推荐</h1>`) {
		t.Errorf("session title brand missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-msg__bubble" data-k-msg-text>找部科幻片</div>`) {
		t.Errorf("server-rendered seed question bubble missing:\n%s", got)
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

// TestRenderMetadata asserts the default document-shell SEO metadata: title,
// description, keywords, canonical and robots directives.
func TestRenderMetadata(t *testing.T) {
	p := populatedThread()
	p.Canonical = "https://example.test/ai-chat/thr_0123456789abcdef01234567"
	p.Robots = "noindex,nofollow"
	got := render(t, p)

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="AI,对话">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/ai-chat/thr_0123456789abcdef01234567">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer-when-downgrade">`) {
		t.Errorf("default referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#40cc92">`) {
		t.Errorf("default theme-color meta missing:\n%s", got)
	}

	// A resolved session must not auto-emit noindex.
	if strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("resolved session must not auto-emit bare noindex:\n%s", got)
	}
}

// TestRenderBootJSON asserts the #aiChatBoot island carries the interface URL,
// max_question_chars and the ai_chat.ui_* copy as parseable JSON.
func TestRenderBootJSON(t *testing.T) {
	got := render(t, populatedThread())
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
	if boot.I18n.NavBrand != "AI找片" || boot.I18n.InputPlaceholder != "输入你想找的影片" ||
		boot.I18n.Send != "发送" {
		t.Errorf("boot i18n copy wrong: %+v", boot.I18n)
	}

	// max_question_chars = 0 falls back to 8000 (v11 controller).
	zero := render(t, ThreadPage{SiteName: "默认站", SessionOK: true, APIURL: "/api/ai/chat"})
	zraw := extractBoot(t, zero)
	var zboot bootConfig
	if err := json.Unmarshal([]byte(zraw), &zboot); err != nil {
		t.Fatalf("zero boot JSON not parseable: %v\nraw: %s", err, zraw)
	}
	if zboot.MaxChars != 8000 {
		t.Errorf("zero max_chars boot = %d, want 8000", zboot.MaxChars)
	}
}

// --- 空态与错误态 ---

// TestRenderThreadEmptyMessages asserts a resolved session without a seed
// question renders the "还没有消息" empty prompt instead of a user bubble.
func TestRenderThreadEmptyMessages(t *testing.T) {
	p := populatedThread()
	p.SeedQuestion = ""
	p.AutoBoot = false
	got := render(t, p)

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

// TestRenderThreadNotFound asserts the invalid/foreign session renders the
// "这段对话已结束" fallback (noindex, no boot island, back home link) and that
// IsNotFound() reports the HTTP 404 the resolver must emit.
func TestRenderThreadNotFound(t *testing.T) {
	p := ThreadPage{SiteName: "默认站", SessionOK: false}
	got := render(t, p)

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

// TestRenderEmptyState asserts the zero-value model (no session) renders the
// not-found fallback and never leaks optional metadata.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, ThreadPage{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("zero model must default lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>这段对话已结束</title>`) {
		t.Errorf("zero model title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("zero model must emit noindex:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("empty model must not emit canonical:\n%s", got)
	}
	if strings.Contains(got, `<meta name="description"`) {
		t.Errorf("empty model must not emit a description meta:\n%s", got)
	}
	if strings.Contains(got, "aiChatBoot") || strings.Contains(got, "<script") {
		t.Errorf("empty model must not emit a boot island or script:\n%s", got)
	}
}

// --- 转义反例 ---

// TestRenderThreadEscapes asserts session title and seed question are escaped
// and cannot break out of attributes or inject markup.
func TestRenderThreadEscapes(t *testing.T) {
	p := populatedThread()
	p.SessionTitle = `科幻 <b>片</b> & "推荐"`
	p.SeedQuestion = `找片</textarea><script>alert(1)</script>`
	p.I18n = I18n{
		NavBrand:         `AI<script>alert(2)</script>找片`,
		InputPlaceholder: `输入"问题"`,
		Send:             `发<送>`,
	}
	got := render(t, p)

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("seed question markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "</textarea><script>") {
		t.Errorf("seed question broke out of the bubble:\n%s", got)
	}
	if !strings.Contains(got, `<title>科幻 &lt;b&gt;片&lt;/b&gt; &amp; &#34;推荐&#34; - 默认站</title>`) {
		t.Errorf("escaped session title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__bar-title k-chat__brand">科幻 &lt;b&gt;片&lt;/b&gt; &amp; &#34;推荐&#34;</h1>`) {
		t.Errorf("escaped session brand missing:\n%s", got)
	}
	// The seed question also lands in data-k-chat-seed-question; html/template
	// must escape the quotes for the attribute context.
	if strings.Contains(got, `data-k-chat-seed-question="找片</textarea>`) {
		t.Errorf("seed question attribute not escaped:\n%s", got)
	}
	// I18n values reach the browser via the boot JSON island, where json.Marshal
	// HTML-escapes '<' as \u003c (never a literal <script>).
	if strings.Contains(got, "<script>alert(2)</script>") {
		t.Errorf("nav_brand markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `AI\u003cscript\u003ealert(2)\u003c/script\u003e找片`) {
		t.Errorf("escaped nav_brand missing from boot JSON:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="输入&#34;问题&#34;"`) {
		t.Errorf("escaped placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `>发&lt;送&gt;</button>`) {
		t.Errorf("escaped send button missing:\n%s", got)
	}
	// A "</script>" value inside the boot island must not close it early.
	if n := strings.Count(got, "</script>"); n != 1 {
		t.Errorf("script island broken out: got %d </script> markers, want 1:\n%s", n, got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, ThreadPage{
		SiteName:  "默认站",
		SessionOK: true,
		Canonical: "https://example.test/ai-chat/x?a=1&b=2",
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/ai-chat/x?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}

	danger := render(t, ThreadPage{SiteName: "默认站", SessionOK: true, Canonical: "javascript:alert(1)"})
	if strings.Contains(danger, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", danger)
	}
	if !strings.Contains(danger, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", danger)
	}
}

// --- JSON 契约与辅助函数 ---

// TestThreadPageJSONContract locks the wire shape the internal page API must
// produce: a stable round-trip and the exact field names.
func TestThreadPageJSONContract(t *testing.T) {
	p := populatedThread()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Top-level field names and declaration order, up to the i18n object.
	wantPrefix := `{"site_name":"默认站","description":"合成描述","keywords":"AI,对话","lang":"zh-Hans","default_lang":"zh-Hans","api_url":"/api/ai/chat","captcha_url":"/api/captcha","verify_url":"/api/verify/check","login_url":"/user/login","search_url":"/search","max_chars":8000,"i18n":`
	if !strings.HasPrefix(string(b), wantPrefix) {
		t.Errorf("page marshal prefix mismatch:\n got: %s\nwant prefix: %s", b, wantPrefix)
	}
	if !strings.Contains(string(b), `"session_id":"thr_0123456789abcdef01234567"`) ||
		!strings.Contains(string(b), `"session_ok":true`) ||
		!strings.Contains(string(b), `"session_title":"科幻片推荐"`) ||
		!strings.Contains(string(b), `"seed_question":"找部科幻片"`) ||
		!strings.Contains(string(b), `"auto_boot":true`) {
		t.Errorf("session fields missing from marshal:\n got: %s", b)
	}

	var back ThreadPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestI18nKeySet locks the full 22-key ai_chat.ui_* surface so no v11 UI key is
// silently dropped from the boot JSON.
func TestI18nKeySet(t *testing.T) {
	b, err := json.Marshal(populatedThread().I18n)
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
	if got := (ThreadPage{SiteName: "默认站", SessionOK: true, SessionTitle: "科幻"}).DocTitle(); got != "科幻 - 默认站" {
		t.Errorf("DocTitle ok+title = %q", got)
	}
	if got := (ThreadPage{SiteName: "默认站", SessionOK: true}).DocTitle(); got != "这段对话已结束 - 默认站" {
		t.Errorf("DocTitle ok+no-title = %q", got)
	}
	if got := (ThreadPage{SiteName: "默认站"}).DocTitle(); got != "这段对话已结束 - 默认站" {
		t.Errorf("DocTitle not-ok = %q", got)
	}
	if got := (ThreadPage{SiteName: "默认站", SessionOK: true, SessionTitle: "科幻", Title: "显式"}).DocTitle(); got != "显式" {
		t.Errorf("DocTitle explicit = %q", got)
	}
	if got := (ThreadPage{SiteName: "默认站", SessionOK: true, SessionTitle: "科幻"}).BarTitle(); got != "科幻" {
		t.Errorf("BarTitle ok+title = %q", got)
	}
	if got := (ThreadPage{SiteName: "默认站", SessionOK: true}).BarTitle(); got != "默认站" {
		t.Errorf("BarTitle ok+no-title = %q", got)
	}
	if got := (ThreadPage{SiteName: "默认站"}).BarTitle(); got != "默认站" {
		t.Errorf("BarTitle not-ok = %q", got)
	}
	if (ThreadPage{}).IsNotFound() != true {
		t.Errorf("IsNotFound(empty) = false, want true")
	}
	if (ThreadPage{SessionOK: true}).IsNotFound() != false {
		t.Errorf("IsNotFound(ok) = true, want false")
	}
	if got := (ThreadPage{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr empty = %q", got)
	}
	if got := (ThreadPage{DefaultLang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr default = %q", got)
	}
	if got := (ThreadPage{Lang: "ja", DefaultLang: "en"}).LangOr(); got != "ja" {
		t.Errorf("LangOr lang+default = %q", got)
	}
	if got := (ThreadPage{}).MaxCharsOr(); got != 8000 {
		t.Errorf("MaxCharsOr(0) = %d, want 8000", got)
	}
	if got := (ThreadPage{MaxChars: 100}).MaxCharsOr(); got != 100 {
		t.Errorf("MaxCharsOr(100) = %d, want 100", got)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its base
// name. A rename here breaks the package Render lookup.
func TestTemplateName(t *testing.T) {
	if threadTmpl.Name() != "thread.html" || threadTmpl.Lookup("thread.html") == nil {
		t.Errorf("template name = %q, want thread.html", threadTmpl.Name())
	}
}
