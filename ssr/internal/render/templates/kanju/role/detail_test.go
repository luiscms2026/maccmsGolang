package role

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderDetail(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetail(&sb, p); err != nil {
		t.Fatalf("RenderDetail: %v", err)
	}
	return sb.String()
}

// TestRenderRoleDetailShell locks the kanju role detail document shell: a
// standalone HTML document, the back bar "角色详情", the role name <h1>, the
// remarks badge and the escaped content, with no <script> dependency.
func TestRenderRoleDetailShell(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "看剧站",
		Role: RoleDetail{
			ID:      1,
			Name:    "角色名",
			Pic:     "/pic/role.jpg",
			Remarks: "主演",
			Content: "这是角色的介绍正文。",
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">角色详情</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">角色名</h1>`) {
		t.Errorf("role name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/role.jpg" alt="角色名"`) {
		t.Errorf("role cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__tag">主演</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-detail__content">这是角色的介绍正文。</div>`) {
		t.Errorf("role content missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/role"`) {
		t.Errorf("no-JS back link to /role missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>角色名 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderRoleDetailMeta asserts the SEO head metas (referrer/theme-color/
// keywords/description/canonical/alternates/robots) are emitted once.
func TestRenderRoleDetailMeta(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName:    "看剧站",
		Keywords:    "角色,演员",
		Description: "角色介绍",
		Canonical:   "https://example.test/role/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/role/1.html"}},
		Role:        RoleDetail{Name: "角色名"},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="角色,演员">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="角色介绍">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/role/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/role/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderRoleDetailEscapes asserts the role name/remarks/content are
// contextually escaped and content markup is neutralized (v11 `|raw` is
// replaced by contextual escaping).
func TestRenderRoleDetailEscapes(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/role/1.html?a=1&b=2",
		Role: RoleDetail{
			Name:    `角色 <b>危险</b> & "详情"`,
			Remarks: "主演 & 更多",
			Content: `介绍 <img src=x onerror=alert(1)> & 正文`,
		},
	})

	const escapedName = "角色 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;详情&#34;"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escapedName+"</h1>") {
		t.Errorf("escaped role name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("role name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__tag">主演 &amp; 更多</span>`) {
		t.Errorf("escaped remarks badge missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("content markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "介绍 &lt;img src=x onerror=alert(1)&gt; &amp; 正文") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/role/1.html?a=1&amp;b=2"`) {
		t.Errorf("escaped canonical missing:\n%s", got)
	}
}

// TestRenderRoleDetailEmptyState asserts an empty role renders the placeholder
// poster and the "角色详情" fallback title, with no remarks/content/related.
func TestRenderRoleDetailEmptyState(t *testing.T) {
	got := renderDetail(t, DetailPage{})

	if !strings.Contains(got, `<h1 class="k-detail__title">角色详情</h1>`) {
		t.Errorf("empty role must fall back to 角色详情 in <h1>:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__tag") {
		t.Errorf("remarks tag must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("content block must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-sec") {
		t.Errorf("related section must be absent when Related is empty:\n%s", got)
	}
}

// TestRenderRoleDetailRelated asserts the "相关结果" grid renders cards only
// when Related is non-empty (v11 keeps it empty for role, but the generic
// detail shell supports it).
func TestRenderRoleDetailRelated(t *testing.T) {
	got := renderDetail(t, DetailPage{
		Role: RoleDetail{Name: "角色名"},
		Related: []Card{
			{ID: 2, Name: "相关角色 <一>", Remarks: "更新"},
			{ID: 3, Name: "相关角色二 & 续", URL: "/role/3.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">相关结果</h2>`) {
		t.Errorf("related section heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/2/1/1.html">`) {
		t.Errorf("related card url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/role/3.html">`) {
		t.Errorf("related card explicit URL missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("related card name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "相关角色 &lt;一&gt;") {
		t.Errorf("escaped related card name missing:\n%s", got)
	}
	if !strings.Contains(got, "相关角色二 &amp; 续") {
		t.Errorf("related card name ampersand not escaped:\n%s", got)
	}

	empty := renderDetail(t, DetailPage{Role: RoleDetail{Name: "角色名"}})
	if strings.Contains(empty, "k-sec") || strings.Contains(empty, "相关结果") {
		t.Errorf("related section must be absent when Related is empty:\n%s", empty)
	}
}

// TestRenderRoleDetailErrorState asserts the in-band error state (role=alert)
// suppresses the detail body and escapes the message.
func TestRenderRoleDetailErrorState(t *testing.T) {
	got := renderDetail(t, DetailPage{
		Role:  RoleDetail{Name: "角色名"},
		Error: `加载失败 <b>详情</b>`,
	})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">`) {
		t.Errorf("error alert missing:\n%s", got)
	}
	if !strings.Contains(got, `加载失败 &lt;b&gt;详情&lt;/b&gt;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail") {
		t.Errorf("detail body must be suppressed in error state:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce for the kanju role detail page: snake_case field names and a clean
// round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "看剧站",
		Title:       "角色名 - 看剧站",
		Description: "角色介绍",
		Keywords:    "角色,演员",
		Canonical:   "https://example.test/role/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/role/1.html"}, {Lang: "en", Href: "/en/role/1.html"}},
		Role: RoleDetail{
			ID:      1,
			Name:    "角色名",
			Pic:     "https://example.test/role.jpg",
			Remarks: "主演",
			Content: "介绍正文",
		},
		Related: []Card{{ID: 2, Name: "相关角色", URL: "/role/2.html"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`,
		`"robots"`, `"lang"`, `"alternates"`, `"role"`, `"name"`, `"pic"`,
		`"remarks"`, `"content"`, `"related"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
		}
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestDetailPageJSONZeroShape asserts an empty model still carries the
// always-present role object (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"role":{"id":0}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestRenderRoleDetailTemplateName locks the lookup name ("detail.html").
func TestRenderRoleDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
