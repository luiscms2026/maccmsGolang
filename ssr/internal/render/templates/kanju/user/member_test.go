package user

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func renderIndex(t *testing.T, p IndexPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderIndex(&sb, p); err != nil {
		t.Fatalf("RenderIndex: %v", err)
	}
	return sb.String()
}

func renderLogin(t *testing.T, p LoginPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderLogin(&sb, p); err != nil {
		t.Fatalf("RenderLogin: %v", err)
	}
	return sb.String()
}

func renderInfo(t *testing.T, p InfoPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderInfo(&sb, p); err != nil {
		t.Fatalf("RenderInfo: %v", err)
	}
	return sb.String()
}

func assertNoJSAndNoCanonical(t *testing.T, name, got string) {
	t.Helper()
	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("%s: output is not a standalone HTML document", name)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("%s: first screen must not depend on JavaScript", name)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("%s: member page must not render a canonical link (G08)", name)
	}
}

// TestIndexGuestBranch asserts /user/index renders the guest member-privilege
// rail (no user, no canonical, no JS) with the four benefits, three plans and
// the upgrade CTA server-side.
func TestIndexGuestBranch(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope: Envelope{SiteName: "看剧站"},
		Benefits: []page.Item{
			{Title: "免广告打扰"},
			{Title: "热门内容优先看"},
			{Title: "更高清更流畅"},
			{Title: "专属会员标识"},
		},
		Plans: []Plan{
			{Name: "日卡体验", Tag: "低门槛"},
			{Name: "月卡推荐", Tag: "高性价比", Hot: true},
			{Name: "年卡省心", Tag: "长期省钱"},
		},
	})

	assertNoJSAndNoCanonical(t, "index", got)

	if !strings.Contains(got, "<title>会员中心 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-vip-section__title">会员专享权益</h1>`) {
		t.Errorf("guest vip title missing:\n%s", got)
	}
	for _, b := range []string{"免广告打扰", "热门内容优先看", "更高清更流畅", "专属会员标识"} {
		if !strings.Contains(got, b) {
			t.Errorf("benefit %q missing:\n%s", b, got)
		}
	}
	if !strings.Contains(got, `class="k-plan k-plan--hot"`) {
		t.Errorf("hot plan mark missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/upgrade"`) || !strings.Contains(got, "查看套餐并开通会员") {
		t.Errorf("upgrade CTA missing:\n%s", got)
	}
	if strings.Contains(got, "k-formstats") {
		t.Errorf("guest branch must not render account overview:\n%s", got)
	}
}

// TestIndexMemberBranch asserts a signed-in /user/index renders the account
// overview stats instead of the guest rail, and a free group is permanent.
func TestIndexMemberBranch(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope: Envelope{SiteName: "看剧站", Title: "会员中心"},
		User: &User{
			Points:    1234,
			GroupID:   2,
			GroupName: "默认会员",
		},
	})

	assertNoJSAndNoCanonical(t, "index-member", got)

	if !strings.Contains(got, `aria-label="账户概览"`) {
		t.Errorf("account overview missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-formstats__val\">1234</span>") {
		t.Errorf("points value missing:\n%s", got)
	}
	if !strings.Contains(got, "永久有效") {
		t.Errorf("free group must render 永久有效:\n%s", got)
	}
	if strings.Contains(got, "会员专享权益") {
		t.Errorf("member branch must not render the guest vip rail:\n%s", got)
	}
}

// TestIndexEmptyState asserts the guest rail renders the server-side
// placeholder when there are no benefits, still without JS.
func TestIndexEmptyState(t *testing.T) {
	got := renderIndex(t, IndexPage{Envelope: Envelope{SiteName: "看剧站"}})

	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty guest rail placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty guest rail must not depend on JavaScript:\n%s", got)
	}
}

// TestIndexEscapesContent asserts benefit titles are escaped and the CTA is a
// safe server-rendered link.
func TestIndexEscapesContent(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope: Envelope{SiteName: `看剧 <站> "X" & Co`, Title: `会员 <中心> "A" & B`},
		Benefits: []page.Item{
			{Title: "免广告 <b>打扰</b>"},
			{Title: "专属 & 标识"},
		},
		Plans: []Plan{{Name: "月卡 <推荐>", Tag: "高 & 性价比", Hot: true}},
	})

	if strings.Contains(got, "<b>打扰</b>") {
		t.Errorf("benefit markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "免广告 &lt;b&gt;打扰&lt;/b&gt;") {
		t.Errorf("escaped benefit missing:\n%s", got)
	}
	if !strings.Contains(got, "专属 &amp; 标识") {
		t.Errorf("ampersand in benefit not escaped:\n%s", got)
	}
	if strings.Contains(got, "会员 <中心>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "会员 &lt;中心&gt; &#34;A&#34; &amp; B - 看剧 &lt;站&gt; &#34;X&#34; &amp; Co") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
}

// TestLoginRendersForm asserts /user/login renders the account/password form
// shell, the OAuth entries and the optional OAuth error, with no JS.
func TestLoginRendersForm(t *testing.T) {
	got := renderLogin(t, LoginPage{
		Envelope: Envelope{SiteName: "看剧站"},
		OAuthProviders: []OAuthProvider{
			{Code: "weixin", Name: "微信"},
			{Code: "qq", Name: "QQ"},
		},
		OAuthError: "登录失败",
	})

	assertNoJSAndNoCanonical(t, "login", got)

	if !strings.Contains(got, "<title>登录 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-formcard__title">账号登录</h1>`) {
		t.Errorf("login heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-form" method="post" action="/api/auth/login" data-k-auth-form="login">`) {
		t.Errorf("login form missing:\n%s", got)
	}
	if !strings.Contains(got, `name="name"`) || !strings.Contains(got, `name="password"`) {
		t.Errorf("login fields missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/api/oauth/weixin/authorize"`) || !strings.Contains(got, "微信") {
		t.Errorf("weixin oauth entry missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/api/oauth/qq/authorize"`) || !strings.Contains(got, "QQ") {
		t.Errorf("qq oauth entry missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-form__err">登录失败</p>`) {
		t.Errorf("oauth error message missing:\n%s", got)
	}
}

// TestLoginNoOAuthNoError asserts the OAuth rail and error line are omitted
// entirely when absent, and the invite code row is omitted by default.
func TestLoginNoOAuthNoError(t *testing.T) {
	got := renderLogin(t, LoginPage{Envelope: Envelope{SiteName: "看剧站"}})

	if strings.Contains(got, "k-oauth") {
		t.Errorf("oauth rail must be omitted without providers:\n%s", got)
	}
	if strings.Contains(got, "k-form__err") {
		t.Errorf("error line must be omitted without an error:\n%s", got)
	}
	if strings.Contains(got, "invite_code") {
		t.Errorf("invite code row must be omitted by default:\n%s", got)
	}
}

// TestLoginInviteCodeAndEscaping asserts the invite code is rendered into the
// field (escaped) and the OAuth provider code is URL-escaped in place. The
// provider code is a URL path segment, not the whole href, so html/template
// percent-encodes it (never emitting an executable javascript: scheme at the
// start of the href).
func TestLoginInviteCodeAndEscaping(t *testing.T) {
	got := renderLogin(t, LoginPage{
		Envelope:   Envelope{SiteName: "看剧站"},
		InviteCode: `ABC"123&<x>`,
		OAuthProviders: []OAuthProvider{
			{Code: "javascript:alert(1)", Name: `微信 <b>登录</b>`},
		},
	})

	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("oauth code must not become an executable scheme:\n%s", got)
	}
	if !strings.Contains(got, `href="/api/oauth/javascript:alert%281%29/authorize"`) {
		t.Errorf("oauth code not URL-escaped in the path:\n%s", got)
	}
	if !strings.Contains(got, "微信 &lt;b&gt;登录&lt;/b&gt;") {
		t.Errorf("oauth label not escaped:\n%s", got)
	}
	if !strings.Contains(got, `value="ABC&#34;123&amp;&lt;x&gt;"`) {
		t.Errorf("invite code not escaped into value attribute:\n%s", got)
	}
}

// TestInfoRendersProfile asserts /user/info renders the account overview, the
// profile form fields (server-side values), the bind/unbind links and the
// portrait/save actions, with no JS.
func TestInfoRendersProfile(t *testing.T) {
	got := renderInfo(t, InfoPage{
		Envelope: Envelope{SiteName: "看剧站"},
		User: &User{
			Name:      "会员甲",
			NickName:  "甲甲",
			QQ:        "10001",
			Email:     "a@example.test",
			Phone:     "13800000000",
			Question:  "我的生日",
			Points:    8888,
			GroupID:   3,
			GroupName: "VIP",
			EndTime:   "2026-12-31",
		},
	})

	assertNoJSAndNoCanonical(t, "info", got)

	if !strings.Contains(got, "<title>资料设置 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-formcard__title">个人信息</h1>`) {
		t.Errorf("profile heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-formstats__val">8888</span>`) {
		t.Errorf("points missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-31") {
		t.Errorf("paid group end time missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-form__static">会员甲</span>`) {
		t.Errorf("username missing:\n%s", got)
	}
	if !strings.Contains(got, `value="甲甲"`) || !strings.Contains(got, `value="10001"`) {
		t.Errorf("nickname/qq values missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/unbind?ac=email"`) || !strings.Contains(got, "解绑") {
		t.Errorf("email unbind link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/unbind?ac=phone"`) {
		t.Errorf("phone unbind link missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-form" method="post" action="/api/user/profile" data-k-profile-form>`) {
		t.Errorf("profile form missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/portrait"`) {
		t.Errorf("portrait link missing:\n%s", got)
	}
}

// TestInfoBindFallback asserts an unbound email/phone renders the bind link
// and the "—" placeholder, and a free group renders 永久有效.
func TestInfoBindFallback(t *testing.T) {
	got := renderInfo(t, InfoPage{
		Envelope: Envelope{SiteName: "看剧站"},
		User:     &User{Name: "会员乙", GroupID: 2, GroupName: "默认会员"},
	})

	if !strings.Contains(got, `href="/user/bind?ac=email"`) || !strings.Contains(got, "绑定") {
		t.Errorf("email bind link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/bind?ac=phone"`) {
		t.Errorf("phone bind link missing:\n%s", got)
	}
	if !strings.Contains(got, "永久有效") {
		t.Errorf("free group must render 永久有效:\n%s", got)
	}
}

// TestInfoEmptyState asserts a nil user renders the server-side placeholder.
func TestInfoEmptyState(t *testing.T) {
	got := renderInfo(t, InfoPage{Envelope: Envelope{SiteName: "看剧站"}})

	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty profile placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty profile must not depend on JavaScript:\n%s", got)
	}
}

// TestInfoEscapesContent asserts profile values and links are context-escaped.
func TestInfoEscapesContent(t *testing.T) {
	got := renderInfo(t, InfoPage{
		Envelope: Envelope{SiteName: "看剧站", Title: "资料 <设置> & 更多"},
		User: &User{
			Name:     `会员 <b>甲</b> & 乙`,
			NickName: `昵称 "甲"`,
			QQ:       `100"01`,
			Email:    "a&b@example.test",
		},
	})

	if strings.Contains(got, "<b>甲</b>") {
		t.Errorf("username markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "会员 &lt;b&gt;甲&lt;/b&gt; &amp; 乙") {
		t.Errorf("escaped username missing:\n%s", got)
	}
	if !strings.Contains(got, `value="昵称 &#34;甲&#34;"`) {
		t.Errorf("nickname quote not escaped into value:\n%s", got)
	}
	if !strings.Contains(got, "a&amp;b@example.test") {
		t.Errorf("email ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, "资料 &lt;设置&gt; &amp; 更多 - 看剧站") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
}

// TestExpireLabel locks the membership expiry logic: free groups are
// permanent, paid groups show their end time, and a paid group without an end
// time falls back to "—".
func TestExpireLabel(t *testing.T) {
	cases := []struct {
		name string
		u    User
		want string
	}{
		{"guest-group", User{GroupID: 1}, "永久有效"},
		{"free-group", User{GroupID: 2}, "永久有效"},
		{"paid-with-end", User{GroupID: 3, EndTime: "2026-12-31"}, "2026-12-31"},
		{"paid-no-end", User{GroupID: 3}, "—"},
	}
	for _, c := range cases {
		if got := c.u.ExpireLabel(); got != c.want {
			t.Errorf("%s: ExpireLabel() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestIndexPageJSONContract locks the wire shape the internal page API must
// produce for /user/index: exact field names/order and omitempty, and the
// benefits reuse the shared page.Item wire (title/url).
func TestIndexPageJSONContract(t *testing.T) {
	p := IndexPage{
		Envelope: Envelope{SiteName: "看剧站", Title: "会员中心", Lang: "zh-Hans"},
		Benefits: []page.Item{{Title: "免广告打扰"}},
		Plans:    []Plan{{Name: "月卡推荐", Tag: "高性价比", Hot: true}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","title":"会员中心","lang":"zh-Hans","benefits":[{"title":"免广告打扰"}],"plans":[{"name":"月卡推荐","tag":"高性价比","hot":true}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back IndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestLoginPageJSONContract locks the /user/login wire shape.
func TestLoginPageJSONContract(t *testing.T) {
	p := LoginPage{
		Envelope:       Envelope{SiteName: "看剧站"},
		OAuthProviders: []OAuthProvider{{Code: "weixin", Name: "微信"}},
		OAuthError:     "登录失败",
		InviteCode:     "ABC",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","oauth_providers":[{"code":"weixin","name":"微信"}],"oauth_error":"登录失败","invite_code":"ABC"}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestInfoPageJSONContract locks the /user/info wire shape.
func TestInfoPageJSONContract(t *testing.T) {
	p := InfoPage{
		Envelope: Envelope{SiteName: "看剧站"},
		User: &User{
			Name: "会员甲", NickName: "甲甲", Points: 8888, GroupID: 3,
			GroupName: "VIP", EndTime: "2026-12-31",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","user":{"name":"会员甲","nick_name":"甲甲","points":8888,"group_id":3,"group_name":"VIP","end_time":"2026-12-31"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTemplateNames locks the ParseFS base-name lookup used by RenderIndex/
// RenderLogin/RenderInfo, which is the value the internal page API dispatcher
// must target once the shared renderer learns theme dispatch.
func TestTemplateNames(t *testing.T) {
	for _, name := range []string{"index.html", "login.html", "info.html"} {
		if templates.Lookup(name) == nil {
			t.Errorf("Lookup(%q) is nil", name)
		}
	}
}
