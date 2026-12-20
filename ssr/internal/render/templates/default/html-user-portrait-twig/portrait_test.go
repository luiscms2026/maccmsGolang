package portrait

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func renderPage(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

func noScript(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the /user/portrait first screen is a
// standalone document with the v11 body class, resolved title, member left
// nav, mobile back bar, default-placeholder preview, the upload form (status
// on) and no remove button for an empty portrait — all without JavaScript and
// without a canonical link (v11 member pages omit page.canonical).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := renderPage(t, Page{
		SiteName:       "默认站",
		Title:          "修改头像 - 默认站",
		Nav:            []page.Item{{Title: "我的资料", URL: "/user/info"}},
		PortraitStatus: true,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noScript(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>修改头像 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="page-user-portrait"`) {
		t.Errorf("v11 body class missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("mobile back link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mac-user-portrait-page`) {
		t.Errorf("portrait page data hook missing:\n%s", got)
	}
	// Empty portrait: the preview must fall back to the v11 default placeholder
	// and the remove button must be omitted.
	if !strings.Contains(got, `src="/theme/default/images/member/touxiang.png"`) {
		t.Errorf("default placeholder preview missing:\n%s", got)
	}
	if strings.Contains(got, "macPortraitRemove") {
		t.Errorf("empty portrait must not render the remove button:\n%s", got)
	}
}

// TestRenderUploadForm asserts the upload form carries the v11 ids/data-*
// hooks and the 上传头像 button when portrait_status is on.
func TestRenderUploadForm(t *testing.T) {
	got := renderPage(t, Page{SiteName: "默认站", PortraitStatus: true})

	if !strings.Contains(got, `id="macPortraitForm"`) || !strings.Contains(got, `data-portrait-upload`) {
		t.Errorf("upload form hook missing:\n%s", got)
	}
	if !strings.Contains(got, `enctype="multipart/form-data"`) {
		t.Errorf("upload form enctype missing:\n%s", got)
	}
	if !strings.Contains(got, `id="macPortraitFile"`) || !strings.Contains(got, `name="file"`) || !strings.Contains(got, `accept="image/*"`) {
		t.Errorf("file input attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `id="macPortraitSubmit"`) || !strings.Contains(got, `value="上传头像"`) || !strings.Contains(got, `data-value="user_upload_portrait"`) {
		t.Errorf("upload submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `id="macPortraitTip"`) {
		t.Errorf("error tip hook missing:\n%s", got)
	}
	if strings.Contains(got, "头像上传已关闭") {
		t.Errorf("enabled switch must not render the disabled notice:\n%s", got)
	}
}

// TestRenderCustomPortrait asserts a set portrait renders in the preview src
// and the 恢复默认头像 remove button is shown (v11 `user.portrait != ""`).
func TestRenderCustomPortrait(t *testing.T) {
	got := renderPage(t, Page{
		SiteName:       "默认站",
		Portrait:       "/theme/default/images/member/u7.png",
		PortraitStatus: true,
	})

	if !strings.Contains(got, `src="/theme/default/images/member/u7.png"`) {
		t.Errorf("custom portrait preview missing:\n%s", got)
	}
	if strings.Contains(got, "touxiang.png") {
		t.Errorf("custom portrait must not render the default placeholder:\n%s", got)
	}
	if !strings.Contains(got, `id="macPortraitRemove"`) {
		t.Errorf("remove button missing for a custom portrait:\n%s", got)
	}
	if !strings.Contains(got, "恢复默认头像") || !strings.Contains(got, `data-lang="user_portrait_remove"`) {
		t.Errorf("remove button label/lang missing:\n%s", got)
	}
}

// TestRenderDisabled asserts the portrait_status-off branch hides the upload
// entry and renders the v11 头像上传已关闭 disabled notice (matching the API's
// portrait_disabled 403 gate).
func TestRenderDisabled(t *testing.T) {
	got := renderPage(t, Page{
		SiteName:       "默认站",
		Portrait:       "/theme/default/images/member/u7.png",
		PortraitStatus: false,
	})

	noScript(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, "头像上传已关闭") || !strings.Contains(got, `data-portrait-disabled`) || !strings.Contains(got, `data-lang="ui_8afaaf78c5"`) {
		t.Errorf("disabled notice missing:\n%s", got)
	}
	if strings.Contains(got, "macPortraitForm") || strings.Contains(got, "macPortraitSubmit") {
		t.Errorf("disabled switch must not render the upload form:\n%s", got)
	}
	// The preview still renders the member's existing portrait (v11 renders it
	// regardless of the switch).
	if !strings.Contains(got, `src="/theme/default/images/member/u7.png"`) {
		t.Errorf("disabled branch must still render the current portrait preview:\n%s", got)
	}
}

// TestRenderEscapesContent asserts the title, nav labels and portrait URL are
// contextually escaped and unsafe URL schemes are neutralized by html/template
// (javascript: → #ZgotmplZ).
func TestRenderEscapesContent(t *testing.T) {
	got := renderPage(t, Page{
		SiteName:       "默认站",
		Title:          `合成 <头像> "标题" & 详情`,
		Nav:            []page.Item{{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"}, {Title: "危险", URL: "javascript:alert(1)"}},
		Portrait:       "javascript:alert(1)",
		PortraitStatus: true,
	})

	const escapedTitle = "合成 &lt;头像&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>资料</b>") {
		t.Errorf("embedded nav markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	// The portrait URL is rendered in the src attribute (URL context): a
	// javascript: scheme must be neutralized, never emitted verbatim.
	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe portrait URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe portrait URL scheme not neutralized:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/portrait and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站", Title: "修改头像 - 默认站", Lang: "zh-Hans",
		Nav:            []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Portrait:       "/uploads/avatar.png",
		PortraitStatus: true,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"修改头像 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"portrait":"/uploads/avatar.png","portrait_status":true}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if templates.Lookup("portrait.html") == nil {
		t.Errorf("Lookup(%q) is nil", "portrait.html")
	}
}
