package findpassmsg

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

// TestRenderDefaultFirstScreen asserts the find-password result page is a
// standalone, JS-free first screen with the default result copy, the exact
// v11 auth-gate markup and no canonical link (G08).
func TestRenderDefaultFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// G08: member pages must never carry a canonical link.
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}

	if !strings.Contains(got, `<title>找回密码 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	// v11 body_attrs: data-boost data-k-auth-gate="findpass-msg".
	if !strings.Contains(got, `<body data-boost data-k-auth-gate="findpass-msg">`) {
		t.Errorf("body attributes not aligned with v11 body_attrs:\n%s", got)
	}
	// v11 fragment: k-auth-gate--panel / k-auth-panel[role=status].
	for _, want := range []string{
		`<div class="k-auth-gate k-auth-gate--panel" data-k-auth-gate="findpass-msg">`,
		`<div class="k-auth-panel" role="status">`,
		`<h1 class="k-auth-panel__title">找回密码</h1>`,
		`<p class="k-auth-panel__desc">若账号存在，重置指引已发送或已生效。</p>`,
		`<a class="k-btn k-btn--primary" href="/user/login">返回登录</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("fragment %q missing:\n%s", want, got)
		}
	}
}

// TestRenderMsgOverride asserts an explicit msg replaces the default result
// copy and is escaped (not executed).
func TestRenderMsgOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Msg: `密码已重置，请使用新密码 <b>登录</b> & "确认"`})

	if !strings.Contains(got, `<p class="k-auth-panel__desc">密码已重置，请使用新密码 &lt;b&gt;登录&lt;/b&gt; &amp; &#34;确认&#34;</p>`) {
		t.Errorf("explicit msg not rendered escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>登录</b>") {
		t.Errorf("msg markup was emitted raw:\n%s", got)
	}
	// Default copy must be gone when an explicit msg is present.
	if strings.Contains(got, "若账号存在，重置指引已发送或已生效。") {
		t.Errorf("default copy rendered alongside explicit msg:\n%s", got)
	}
}

// TestRenderTitleFallback locks the document-title composition.
func TestRenderTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"default", Page{SiteName: "噜噜视频"}, `<title>找回密码 - 噜噜视频</title>`},
		{"explicit", Page{SiteName: "噜噜视频", Title: "重置成功"}, `<title>重置成功</title>`},
		{"no-site", Page{}, `<title>找回密码</title>`},
		{"custom-lang", Page{SiteName: "噜噜视频", Lang: "en"}, `<title>找回密码 - 噜噜视频</title>`},
	}
	for _, tc := range cases {
		got := render(t, tc.p)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: title %q missing:\n%s", tc.name, tc.want, got)
		}
		if tc.p.Lang != "" {
			if !strings.Contains(got, `lang="`+tc.p.Lang+`"`) {
				t.Errorf("%s: lang attr %q missing:\n%s", tc.name, tc.p.Lang, got)
			}
		}
	}
}

// TestRenderDescriptionMeta asserts the optional SEO description meta is
// emitted only when set and is escaped in the attribute context.
func TestRenderDescriptionMeta(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Description: `描述 & "值"`})
	if !strings.Contains(got, `<meta name="description" content="描述 &amp; &#34;值&#34;">`) {
		t.Errorf("description meta not escaped:\n%s", got)
	}

	empty := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(empty, `name="description"`) {
		t.Errorf("description meta must be omitted when unset:\n%s", empty)
	}
}

// TestEscapingUserContent asserts member-controlled strings are contextually
// escaped and unsafe markup/URL schemes are neutralized by html/template.
func TestEscapingUserContent(t *testing.T) {
	got := render(t, Page{
		SiteName:    `噜噜 <b>视频</b> & "伙伴"`,
		Title:       `合成 <title> "标题" & 详情`,
		Description: `描述 & "值"`,
		Msg:         `<script>alert(1)</script>`,
	})

	if strings.Contains(got, "<script") {
		t.Errorf("user content injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>视频</b>") {
		t.Errorf("site name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "合成 &lt;title&gt; &#34;标题&#34; &amp; 详情") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-auth-panel__desc">&lt;script&gt;alert(1)&lt;/script&gt;</p>`) {
		t.Errorf("escaped msg missing:\n%s", got)
	}
}

// TestNoCanonicalAcrossRenders asserts every render path is structurally unable
// to emit a canonical link (G08).
func TestNoCanonicalAcrossRenders(t *testing.T) {
	renders := map[string]string{
		"default": render(t, Page{SiteName: "噜噜视频", Title: "t"}),
		"msg":     render(t, Page{SiteName: "噜噜视频", Msg: "m"}),
		"empty":   render(t, Page{}),
	}
	for name, got := range renders {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s page emitted a canonical reference:\n%s", name, got)
		}
	}
}

// TestDocTitleLocks the document-title composition logic in isolation.
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"default", Page{SiteName: "噜噜视频"}, "找回密码 - 噜噜视频"},
		{"explicit", Page{SiteName: "噜噜视频", Title: "重置成功"}, "重置成功"},
		{"no-site", Page{}, "找回密码"},
	}
	for _, tc := range cases {
		if got := tc.p.DocTitle(); got != tc.want {
			t.Errorf("%s: DocTitle = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestDescLocks the msg|default fallback chain.
func TestDesc(t *testing.T) {
	if got := (Page{}).Desc(); got != defaultDesc {
		t.Errorf("empty Desc = %q, want %q", got, defaultDesc)
	}
	if got := (Page{Msg: "已发送"}).Desc(); got != "已发送" {
		t.Errorf("explicit Desc = %q, want %q", got, "已发送")
	}
}

// TestPageJSONContract locks the wire shape of the page model that the internal
// page API must produce: exact field names, declaration order and omitempty
// behaviour.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "重置成功",
		Description: "描述",
		Lang:        "zh-Hans",
		Msg:         "若账号存在，重置指引已发送或已生效。",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"重置成功","description":"描述","lang":"zh-Hans","msg":"若账号存在，重置指引已发送或已生效。"}`
	if string(b) != want {
		t.Errorf("Page marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONContractEmpty locks omitempty: a bare page marshals to {}.
func TestPageJSONContractEmpty(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{}` {
		t.Errorf("empty Page marshal = %s, want {}", b)
	}
}
