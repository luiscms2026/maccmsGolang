package portraittwig

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p PortraitPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderPortraitNoJSFirstScreen asserts the portrait first screen is a
// standalone HTML document whose mine-shell compact header (back/title/theme
// toggle), the k-formcard (title/desc/avatar ring/upload form) and the two page
// CSS links are served server-side, with no blocking or inline <script> (the
// upload/reset handlers are theme-JS progressive enhancement, which this slice
// does not embed).
func TestRenderPortraitNoJSFirstScreen(t *testing.T) {
	got := render(t, PortraitPage{
		SiteName:       "噜噜视频",
		PortraitStatus: true,
		User:           User{ID: 1, Name: "alice"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<title>头像设置 - 噜噜视频</title>`) {
		t.Errorf("composed title missing:\n%s", got)
	}

	// Compact header: back button (chevronL icon) to /user/info, page title,
	// theme-toggle button (moon icon).
	if !strings.Contains(got, `<header class="mine-shell-header" data-mine-compact-bar>`) {
		t.Errorf("mine-shell compact header missing:\n%s", got)
	}
	if !strings.Contains(got, `class="site-header__compact-button is-back is-previous" href="/user/info" aria-label="返回上一层" title="返回上一层"`) {
		t.Errorf("back button missing:\n%s", got)
	}
	if !strings.Contains(got, `stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>`) {
		t.Errorf("chevronL icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">头像设置</strong>`) {
		t.Errorf("header title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-theme-toggle aria-label="切换主题" title="切换主题"`) {
		t.Errorf("theme-toggle button missing:\n%s", got)
	}

	// Form card head.
	if !strings.Contains(got, `<h1 class="k-formcard__title">头像设置</h1>`) {
		t.Errorf("h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-formcard__desc">上传正方形图片效果最佳。</p>`) {
		t.Errorf("desc missing:\n%s", got)
	}

	// Avatar ring: no custom portrait → placeholder SVG visible (no hidden),
	// hidden <img>.
	if !strings.Contains(got, `class="lulu-member-avatar-icon" data-k-portrait-placeholder aria-hidden="true"`) {
		t.Errorf("visible placeholder avatar icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="lulu-member-avatar__photo" id="macPortraitPreview" hidden alt="" width="120" height="120" decoding="async">`) {
		t.Errorf("hidden portrait img missing:\n%s", got)
	}

	// Upload form present (portrait_status=true).
	if !strings.Contains(got, `id="macPortraitForm" class="k-form" data-portrait-upload enctype="multipart/form-data" onsubmit="return false;"`) {
		t.Errorf("upload form missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="file" id="macPortraitFile" name="file" accept="image/*">`) {
		t.Errorf("file input missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-portrait__pick">选择图片</span>`) {
		t.Errorf("pick text missing:\n%s", got)
	}
	if !strings.Contains(got, `data-empty="未选择文件">未选择文件</span>`) {
		t.Errorf("empty file label missing:\n%s", got)
	}
	// No custom portrait → reset action hidden.
	if !strings.Contains(got, `class="k-form__actions k-portrait__actions" data-k-portrait-actions hidden>`) {
		t.Errorf("reset actions must be hidden when no custom portrait:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-form__err" id="macPortraitTip" hidden></p>`) {
		t.Errorf("error tip missing:\n%s", got)
	}

	// The two v11 page_css links.
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-mine.css?v=1797643200">`) {
		t.Errorf("lulu-mine.css link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-user-info.css?v=1797643300">`) {
		t.Errorf("lulu-user-info.css link missing:\n%s", got)
	}

	// No <script> tag (theme JS is out of scope).
	if strings.Contains(got, "<script") {
		t.Errorf("must not emit a <script> tag:\n%s", got)
	}
	// No canonical / robots / alternates (member page).
	if strings.Contains(got, "rel=\"canonical\"") {
		t.Errorf("member page must not emit canonical:\n%s", got)
	}
	if strings.Contains(got, `<meta name="robots"`) {
		t.Errorf("member page must not emit robots:\n%s", got)
	}
	if strings.Contains(got, "rel=\"alternate\"") {
		t.Errorf("member page must not emit alternates:\n%s", got)
	}
}

// TestRenderPortraitWithCustomPortrait asserts a custom portrait renders the
// resolved img (placeholder SVG hidden) and un-hides the reset action.
func TestRenderPortraitWithCustomPortrait(t *testing.T) {
	got := render(t, PortraitPage{
		SiteName:       "噜噜视频",
		PortraitStatus: true,
		User:           User{ID: 1, Name: "alice", Portrait: "https://img.example.test/u/1.jpg"},
	})

	if !strings.Contains(got, `class="lulu-member-avatar-icon" data-k-portrait-placeholder hidden aria-hidden="true"`) {
		t.Errorf("placeholder avatar icon must be hidden with a custom portrait:\n%s", got)
	}
	if !strings.Contains(got, `<img class="vv-image__element lulu-member-avatar__photo" id="macPortraitPreview" src="https://img.example.test/u/1.jpg" alt="" width="120" height="120" loading="eager" decoding="async">`) {
		t.Errorf("custom portrait img missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-form__actions k-portrait__actions" data-k-portrait-actions>`) {
		t.Errorf("reset action must be visible with a custom portrait:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--ghost" id="macPortraitRemove">恢复默认头像</button>`) {
		t.Errorf("reset button missing:\n%s", got)
	}
}

// TestRenderPortraitDefaultPortrait asserts the v11 touxiang.png marker is
// treated as "no custom portrait": placeholder visible, img hidden, reset
// action hidden.
func TestRenderPortraitDefaultPortrait(t *testing.T) {
	got := render(t, PortraitPage{
		SiteName:       "噜噜视频",
		PortraitStatus: true,
		User:           User{ID: 1, Portrait: "https://img.example.test/touxiang.png"},
	})

	if !strings.Contains(got, `class="lulu-member-avatar-icon" data-k-portrait-placeholder aria-hidden="true"`) {
		t.Errorf("default portrait must show the placeholder icon:\n%s", got)
	}
	if strings.Contains(got, `class="vv-image__element lulu-member-avatar__photo"`) {
		t.Errorf("default portrait must not render a visible photo:\n%s", got)
	}
	if !strings.Contains(got, `class="k-form__actions k-portrait__actions" data-k-portrait-actions hidden>`) {
		t.Errorf("default portrait must keep the reset action hidden:\n%s", got)
	}
}

// TestRenderPortraitDisabled asserts portrait_status=false suppresses the
// upload form and renders the 头像上传已关闭 notice.
func TestRenderPortraitDisabled(t *testing.T) {
	got := render(t, PortraitPage{
		SiteName:       "噜噜视频",
		PortraitStatus: false,
		User:           User{ID: 1, Name: "alice"},
	})

	if !strings.Contains(got, `<p class="k-formcard__desc">头像上传已关闭</p>`) {
		t.Errorf("disabled notice missing:\n%s", got)
	}
	if strings.Contains(got, "macPortraitForm") {
		t.Errorf("disabled page must not render the upload form:\n%s", got)
	}
	if strings.Contains(got, "macPortraitFile") {
		t.Errorf("disabled page must not render the file input:\n%s", got)
	}
	if strings.Contains(got, "macPortraitRemove") {
		t.Errorf("disabled page must not render the reset button:\n%s", got)
	}
}

// TestRenderPortraitPortraitFallback locks the v11 _portrait chain:
// portrait_thumb wins over portrait.
func TestRenderPortraitPortraitFallback(t *testing.T) {
	thumb := render(t, PortraitPage{
		SiteName:       "噜噜视频",
		PortraitStatus: true,
		User: User{
			ID:            1,
			Portrait:      "https://img.example.test/u/1.jpg",
			PortraitThumb: "https://img.example.test/u/1_t.jpg",
		},
	})
	if !strings.Contains(thumb, `src="https://img.example.test/u/1_t.jpg"`) {
		t.Errorf("portrait_thumb must win over portrait:\n%s", thumb)
	}
	if strings.Contains(thumb, `src="https://img.example.test/u/1.jpg"`) {
		t.Errorf("portrait must not render when portrait_thumb is set:\n%s", thumb)
	}

	only := render(t, PortraitPage{
		SiteName:       "噜噜视频",
		PortraitStatus: true,
		User:           User{ID: 1, Portrait: "https://img.example.test/u/1.jpg"},
	})
	if !strings.Contains(only, `src="https://img.example.test/u/1.jpg"`) {
		t.Errorf("portrait must render when portrait_thumb is empty:\n%s", only)
	}
}

// TestRenderPortraitEscapes asserts page title, desc, helper texts and the
// portrait URL are escaped, and unsafe URL schemes are neutralized by
// html/template's contextual URL filtering.
func TestRenderPortraitEscapes(t *testing.T) {
	got := render(t, PortraitPage{
		SiteName:       `噜噜 <视频> & "站"`,
		PageTitle:      `头像设置 <b>位</b>`,
		DescText:       `上传 <script>alert(1)</script> 图`,
		PortraitStatus: true,
		User:           User{ID: 1, Name: `alice <x>`, Portrait: "javascript:alert(1)"},
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("embedded script payload was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `上传 &lt;script&gt;alert(1)&lt;/script&gt; 图`) {
		t.Errorf("escaped desc missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe portrait URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe portrait URL scheme not neutralized:\n%s", got)
	}
	// Header/h1 title escaped.
	if !strings.Contains(got, `<strong class="site-header__compact-title">头像设置 &lt;b&gt;位&lt;/b&gt;</strong>`) {
		t.Errorf("escaped header title missing:\n%s", got)
	}
	// SiteName escaped in composed title.
	if !strings.Contains(got, `噜噜 &lt;视频&gt; &amp; &#34;站&#34;`) {
		t.Errorf("escaped site name missing from title:\n%s", got)
	}
}

// TestRenderPortraitDocTitleFallback locks the <title> composition: explicit
// Title wins, then "{PageTitle} - {SiteName}", then PageTitle alone.
func TestRenderPortraitDocTitleFallback(t *testing.T) {
	explicit := render(t, PortraitPage{SiteName: "噜噜视频", PageTitle: "头像设置", Title: "自定义标题"})
	if !strings.Contains(explicit, "<title>自定义标题</title>") {
		t.Errorf("explicit title missing:\n%s", explicit)
	}
	composed := render(t, PortraitPage{SiteName: "噜噜视频", PageTitle: "头像设置"})
	if !strings.Contains(composed, "<title>头像设置 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", composed)
	}
	bare := render(t, PortraitPage{})
	if !strings.Contains(bare, "<title>头像设置</title>") {
		t.Errorf("bare title missing:\n%s", bare)
	}
}

// TestRenderPortraitDefaultTexts asserts empty helper-text fields fall back to
// the v11 zh-Hans defaults and the default lang attribute is emitted.
func TestRenderPortraitDefaultTexts(t *testing.T) {
	got := render(t, PortraitPage{PortraitStatus: true})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	for _, want := range []string{"头像设置", "上传正方形图片效果最佳。", "选择图片", "未选择文件", "恢复默认头像"} {
		if !strings.Contains(got, want) {
			t.Errorf("default text %q missing:\n%s", want, got)
		}
	}
}

// TestRenderPortraitCustomTextsOverrides asserts overridable helper texts are
// used verbatim (the internal page API supplies per-language translations).
func TestRenderPortraitCustomTextsOverrides(t *testing.T) {
	got := render(t, PortraitPage{
		Lang:           "en",
		PageTitle:      "Avatar",
		DescText:       "Square images look best.",
		PickText:       "Choose image",
		EmptyText:      "No file selected",
		ResetText:      "Reset avatar",
		OffText:        "Avatar upload is disabled",
		PortraitStatus: false,
	})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("lang override missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>Avatar</title>`) {
		t.Errorf("overridden title missing:\n%s", got)
	}
	if !strings.Contains(got, "Square images look best.") {
		t.Errorf("overridden desc missing:\n%s", got)
	}
	if !strings.Contains(got, "Avatar upload is disabled") {
		t.Errorf("overridden off text missing:\n%s", got)
	}
}

// TestRenderPortraitDescriptionMeta asserts an explicit Description emits the
// meta tag and an empty one omits it.
func TestRenderPortraitDescriptionMeta(t *testing.T) {
	withDesc := render(t, PortraitPage{SiteName: "噜噜视频", Description: "合成描述"})
	if !strings.Contains(withDesc, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", withDesc)
	}
	without := render(t, PortraitPage{SiteName: "噜噜视频"})
	if strings.Contains(without, `<meta name="description"`) {
		t.Errorf("empty description must omit the meta tag:\n%s", without)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu portrait page: round-trips and carries site_name/title/lang/
// page_title/portrait_status/user{id,name,portrait,portrait_thumb} and the
// i18n helper-text overrides.
func TestPageJSONContract(t *testing.T) {
	p := PortraitPage{
		SiteName:       "噜噜视频",
		Title:          "头像设置 - 噜噜视频",
		Description:    "合成描述",
		Lang:           "zh-Hans",
		PageTitle:      "头像设置",
		PortraitStatus: true,
		User: User{
			ID:            42,
			Name:          "alice",
			Portrait:      "https://img.example.test/u/42.jpg",
			PortraitThumb: "https://img.example.test/u/42_t.jpg",
		},
		DescText:  "上传正方形图片效果最佳。",
		PickText:  "选择图片",
		EmptyText: "未选择文件",
		ResetText: "恢复默认头像",
		OffText:   "头像上传已关闭",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"头像设置 - 噜噜视频"`,
		`"page_title":"头像设置"`,
		`"portrait_status":true`,
		`"id":42`,
		`"name":"alice"`,
		`"portrait":"https://img.example.test/u/42.jpg"`,
		`"portrait_thumb":"https://img.example.test/u/42_t.jpg"`,
		`"desc_text":"上传正方形图片效果最佳。"`,
		`"reset_text":"恢复默认头像"`,
		`"off_text":"头像上传已关闭"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}

	var back PortraitPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestHasCustomPortraitLocks the v11 touxiang.png / trim semantics: a resolved
// portrait with leading/trailing spaces is trimmed, and any URL containing the
// touxiang.png marker (even with surrounding text) is not custom.
func TestHasCustomPortrait(t *testing.T) {
	cases := []struct {
		name       string
		thumb      string
		portrait   string
		wantCustom bool
		wantURL    string
	}{
		{"empty", "", "", false, ""},
		{"portrait only", "", "https://x/u/1.jpg", true, "https://x/u/1.jpg"},
		{"thumb wins", "https://x/u/1_t.jpg", "https://x/u/1.jpg", true, "https://x/u/1_t.jpg"},
		{"touxiang marker", "", "https://x/touxiang.png", false, ""},
		{"touxiang in path", "", "https://x/a/touxiang.png/1.jpg", false, ""},
		{"spaces trimmed", "", "  https://x/u/1.jpg  ", true, "https://x/u/1.jpg"},
	}
	for _, c := range cases {
		p := PortraitPage{User: User{Portrait: c.portrait, PortraitThumb: c.thumb}}
		if got := p.HasCustomPortrait(); got != c.wantCustom {
			t.Errorf("%s: HasCustomPortrait() = %v, want %v", c.name, got, c.wantCustom)
		}
		if got := p.CustomPortrait(); got != c.wantURL {
			t.Errorf("%s: CustomPortrait() = %q, want %q", c.name, got, c.wantURL)
		}
	}
}
