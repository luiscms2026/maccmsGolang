package ai

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderIndexNoJSFirstScreen asserts the AI 中心 first screen is a
// standalone HTML document whose title/SEO metadata, intro (AI 中心 + tool
// menu) and showcase cases are served server-side, with only the deferred
// Alpine script (no blocking inline <script>).
func TestRenderIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `AI 中心 <影片> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/ai",
		Robots:      "index,follow",
		ToolID:      "43",
		ToolName:    "AI 生图",
		Tools:       []Tool{{ID: "43", Name: "AI 生图"}},
		Cases: []Case{{
			ID:       "ai-case-1",
			Title:    "第一张案例",
			Prompt:   "一只在月球上散步的猫",
			Result:   "/img/case-1.jpg",
			ToolName: "AI 生图",
		}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}

	const escaped = "AI 中心 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/ai"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}

	// Intro header: AI 中心 + resolved tool label + create/cases links.
	if !strings.Contains(got, `<h1>AI 中心</h1>`) {
		t.Errorf("AI 中心 h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-ai="center"`) {
		t.Errorf("data-lulu-ai=center marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-tool-id="43"`) {
		t.Errorf("data-tool-id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-online="1"`) {
		t.Errorf("data-online=1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="ai-cases-title">AI 生图案例</h2>`) {
		t.Errorf("cases title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/ai/create/43"`) {
		t.Errorf("create href missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/ai/cases/43"`) {
		t.Errorf("cases href missing:\n%s", got)
	}

	// Server-rendered case card.
	if !strings.Contains(got, `class="ai-page__case-card"`) {
		t.Errorf("case card missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3>第一张案例</h3>`) {
		t.Errorf("case title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>一只在月球上散步的猫</p>`) {
		t.Errorf("case prompt missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/case-1.jpg"`) {
		t.Errorf("case result image missing:\n%s", got)
	}

	// Alpine progressive enhancement: carousel x-data + dots + deferred script,
	// and no blocking inline <script>.
	if !strings.Contains(got, `x-data=`) {
		t.Errorf("Alpine x-data missing:\n%s", got)
	}
	if !strings.Contains(got, `x-init="go(0)"`) {
		t.Errorf("Alpine x-init missing:\n%s", got)
	}
	if !strings.Contains(got, `<script defer src="/theme/lulu/js/alpine.min.js"></script>`) {
		t.Errorf("deferred Alpine script missing:\n%s", got)
	}
	if strings.Contains(got, "<script") && !strings.Contains(got, "<script defer") {
		t.Errorf("must not emit a blocking inline <script>:\n%s", got)
	}
}

// TestRenderEscapesContent asserts tool names, case titles/prompts and the
// error text are escaped, and unsafe URL schemes are neutralized by
// html/template's contextual URL filtering on the real img src.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		ToolName: `AI <生图> & "视频"`,
		Cases: []Case{
			{
				ID:       "ai-case-1",
				Title:    `案例 <b>危险</b>`,
				Prompt:   `提示词 <script>alert(1)</script> & 续集`,
				Result:   "/img/1.jpg",
				ToolName: `AI <生图>`,
			},
			{
				ID:     "ai-case-2",
				Title:  "危险协议",
				Result: "javascript:alert(1)",
			},
		},
	})

	// Tool name escaped in the title attribute and the label text.
	if strings.Contains(got, `<生图>`) {
		t.Errorf("tool name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `title="AI &lt;生图&gt; &amp; &#34;视频&#34;"`) {
		t.Errorf("escaped tool name missing from title attribute:\n%s", got)
	}
	if !strings.Contains(got, `>AI &lt;生图&gt; &amp; &#34;视频&#34;<`) {
		t.Errorf("escaped tool name missing from label text:\n%s", got)
	}

	// Case title escaped in the h3 and the preview title attribute.
	if strings.Contains(got, `<b>危险</b>`) {
		t.Errorf("embedded case title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `案例 &lt;b&gt;危险&lt;/b&gt;`) {
		t.Errorf("escaped case title missing:\n%s", got)
	}

	// Case prompt escaped in the paragraph and the data-lulu-ai-prompt
	// attribute (script payload must never surface verbatim).
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("embedded script payload was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `提示词 &lt;script&gt;alert(1)&lt;/script&gt; &amp; 续集`) {
		t.Errorf("escaped case prompt missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-ai-prompt="提示词 &lt;script&gt;alert(1)&lt;/script&gt; &amp; 续集"`) {
		t.Errorf("escaped data-lulu-ai-prompt missing:\n%s", got)
	}

	// Unsafe URL scheme in the real img src must be neutralized to #ZgotmplZ.
	if !strings.Contains(got, `src="#ZgotmplZ"`) {
		t.Errorf("unsafe URL scheme not neutralized in img src:\n%s", got)
	}
	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe URL scheme emitted verbatim in img src:\n%s", got)
	}
}

// TestRenderEmptyState asserts a case-less AI 中心 renders the server-side
// empty state and neither the carousel nor the dots.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		ToolName: "AI 生图",
	})

	if !strings.Contains(got, `class="ai-page__cases-empty" role="status"`) {
		t.Errorf("empty-state container missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3>还没有案例</h3>`) {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, "文生图可直接写提示词创作；有案例后会在这里轮播展示。") {
		t.Errorf("empty-state hint missing:\n%s", got)
	}
	if strings.Contains(got, "ai-page__carousel") {
		t.Errorf("empty cases must not render the carousel:\n%s", got)
	}
	if strings.Contains(got, "ai-page__case-card") {
		t.Errorf("empty cases must not render any case card:\n%s", got)
	}
	// The create/cases footer links still render (v11 renders them regardless).
	if !strings.Contains(got, `href="/ai/cases/43"`) {
		t.Errorf("all-cases footer link missing in empty state:\n%s", got)
	}
	if !strings.Contains(got, `href="/ai/create/43"`) {
		t.Errorf("create footer link missing in empty state:\n%s", got)
	}
}

// TestRenderOfflineState asserts the offline (tool_online=false) state renders
// the 不存在/已下线 panel and suppresses the cases workspace.
func TestRenderOfflineState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		ToolName:   "未知工具",
		ToolOnline: OnlineOff(),
		Cases:      []Case{{ID: "x", Title: "不该出现"}},
	})

	if !strings.Contains(got, `data-online="0"`) {
		t.Errorf("offline page must carry data-online=0:\n%s", got)
	}
	if !strings.Contains(got, `<h2>这个 AI 工具不存在或已下线</h2>`) {
		t.Errorf("offline state heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="ai-page__back" href="/ai">返回 AI 中心</a>`) {
		t.Errorf("offline back link missing:\n%s", got)
	}
	if strings.Contains(got, "同款创作") || strings.Contains(got, "还没有案例") {
		t.Errorf("offline state must suppress the cases workspace:\n%s", got)
	}
	if strings.Contains(got, "不该出现") {
		t.Errorf("offline state must not render any case:\n%s", got)
	}
}

// TestRenderErrorState asserts the controlled failure state suppresses all
// normal content, carries role=alert and escapes the error message.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Error:    `上游 <服务> "不可用"`,
		Cases:    []Case{{ID: "x", Title: "不该出现"}},
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must carry role=alert:\n%s", got)
	}
	if !strings.Contains(got, "页面加载失败") {
		t.Errorf("error title missing:\n%s", got)
	}
	if !strings.Contains(got, `上游 &lt;服务&gt; &#34;不可用&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "<h1>AI 中心</h1>") {
		t.Errorf("error state must suppress the intro header:\n%s", got)
	}
	if strings.Contains(got, "不该出现") {
		t.Errorf("error state must suppress case content:\n%s", got)
	}
	if strings.Contains(got, "同款创作") {
		t.Errorf("error state must suppress the cases workspace:\n%s", got)
	}
}

// TestRenderCaseMedia locks the v11 case media fallback: original + result both
// present → is-comparison; result falls back to thumb; a missing result renders
// the placeholder instead of an img.
func TestRenderCaseMedia(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		ToolName: "AI 生图",
		Cases: []Case{
			{ID: "a", Title: "对比", Original: "/o/1.jpg", Result: "/r/1.jpg"},
			{ID: "b", Title: "只有缩略", Thumb: "/t/2.jpg"},
			{ID: "c", Title: "无图"},
		},
	})

	if !strings.Contains(got, "is-comparison") {
		t.Errorf("comparison class missing when original+result present:\n%s", got)
	}
	if !strings.Contains(got, `src="/o/1.jpg"`) {
		t.Errorf("original image missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/r/1.jpg"`) {
		t.Errorf("result image missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/t/2.jpg"`) {
		t.Errorf("result→thumb fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "ai-page__case-media-placeholder") {
		t.Errorf("no-image placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "原图") {
		t.Errorf("原图 badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="ai-page__case-badge ai-page__case-badge--result">AI 生图</span>`) {
		t.Errorf("result badge missing:\n%s", got)
	}
}

// TestRenderCarouselDots asserts dots render only when there is more than one
// case, with the 1-based aria-label (v11 loop.index).
func TestRenderCarouselDots(t *testing.T) {
	single := render(t, Page{
		SiteName: "噜噜视频",
		Cases:    []Case{{ID: "a", Title: "一"}},
	})
	if strings.Contains(single, "ai-page__carousel-dots") {
		t.Errorf("single case must not render dots:\n%s", single)
	}

	multi := render(t, Page{
		SiteName: "噜噜视频",
		Cases: []Case{
			{ID: "a", Title: "一"},
			{ID: "b", Title: "二"},
		},
	})
	if !strings.Contains(multi, `class="ai-page__carousel-dots"`) {
		t.Errorf("multi-case dots missing:\n%s", multi)
	}
	if !strings.Contains(multi, `aria-label="查看第 1 个案例"`) {
		t.Errorf("1-based dot aria-label missing:\n%s", multi)
	}
	if !strings.Contains(multi, `aria-label="查看第 2 个案例"`) {
		t.Errorf("1-based dot aria-label missing:\n%s", multi)
	}
}

// TestDocumentTitleFallback locks the <title> composition: explicit Title wins,
// then "AI 中心 - {SiteName}", then "AI 中心".
func TestDocumentTitleFallback(t *testing.T) {
	explicit := render(t, Page{SiteName: "噜噜视频", Title: "自定义标题"})
	if !strings.Contains(explicit, "<title>自定义标题</title>") {
		t.Errorf("explicit title missing:\n%s", explicit)
	}
	composed := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(composed, "<title>AI 中心 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", composed)
	}
	bare := render(t, Page{})
	if !strings.Contains(bare, "<title>AI 中心</title>") {
		t.Errorf("bare title missing:\n%s", bare)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu AI 中心: round-trips and carries tool_online as an explicit
// boolean when set.
func TestPageJSONContract(t *testing.T) {
	online := true
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "AI 中心 - 噜噜视频",
		Description: "示例描述",
		Canonical:   "https://example.test/ai",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		ToolID:      "43",
		ToolName:    "AI 生图",
		ToolOnline:  &online,
		View:        "tools",
		Tools:       []Tool{{ID: "43", Name: "AI 生图"}},
		Cases: []Case{{
			ID:         "ai-case-1",
			Title:      "第一张",
			Prompt:     "提示词",
			ToolName:   "AI 生图",
			Original:   "/o/1.jpg",
			Result:     "/r/1.jpg",
			Thumb:      "/t/1.jpg",
			CreateHref: "/ai/create/43",
		}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"title":"AI 中心 - 噜噜视频"`,
		`"canonical":"https://example.test/ai"`,
		`"tool_id":"43"`,
		`"tool_name":"AI 生图"`,
		`"tool_online":true`,
		`"view":"tools"`,
		`"create_href":"/ai/create/43"`,
		`"result":"/r/1.jpg"`,
		`"thumb":"/t/1.jpg"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
	if back.ToolOnline == nil || !*back.ToolOnline {
		t.Errorf("explicit tool_online=true must round-trip as non-nil true")
	}
}

// TestPageJSONToolOnlineDefaultOmitted locks the default: an unset tool_online
// switch is omitted from the wire, decodes to nil, and still resolves to online
// via IsOnline — the faithful translation of v11's tool_online default of true.
func TestPageJSONToolOnlineDefaultOmitted(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "tool_online") {
		t.Errorf("nil ToolOnline must be omitted, got: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.ToolOnline != nil {
		t.Errorf("unmarshaled tool_online should be nil, got %v", back.ToolOnline)
	}
	if !back.IsOnline() {
		t.Errorf("default (nil) ToolOnline must resolve to online")
	}
}

// TestRenderToolMenu locks the v11 tool dropdown: hidden when at most one tool,
// rendered with role=menu when more than one.
func TestRenderToolMenu(t *testing.T) {
	one := render(t, Page{SiteName: "噜噜视频", Tools: []Tool{{ID: "43", Name: "AI 生图"}}})
	if strings.Contains(one, "ai-page__tool-list") {
		t.Errorf("single tool must not render the tool list:\n%s", one)
	}
	if !strings.Contains(one, `aria-haspopup="menu"`) {
		t.Errorf("tool menu trigger must carry aria-haspopup=menu:\n%s", one)
	}

	many := render(t, Page{
		SiteName: "噜噜视频",
		Tools: []Tool{
			{ID: "43", Name: "AI 生图"},
			{ID: "44", Name: "AI 配音"},
		},
	})
	if !strings.Contains(many, `class="ai-page__tool-list" role="menu"`) {
		t.Errorf("multi-tool list missing:\n%s", many)
	}
	if !strings.Contains(many, `data-tool-id="44"`) {
		t.Errorf("second tool entry missing:\n%s", many)
	}
	if !strings.Contains(many, `>AI 配音<`) {
		t.Errorf("second tool name missing:\n%s", many)
	}
}
