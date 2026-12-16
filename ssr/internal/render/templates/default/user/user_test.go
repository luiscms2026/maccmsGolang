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

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

// TestRenderIndexGuestBranchNoCanonical locks acceptance G08 (08-member.md:93):
// GET /user/index 游客分支 renders server-side, has no <script> dependency and
// the response does not contain page.canonical.
func TestRenderIndexGuestBranchNoCanonical(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName: "默认站",
		Title:    "会员中心 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Guest: GuestSection{
			Title:    "会员专享权益",
			Benefits: []string{"免广告打扰", "热门内容优先看"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>会员中心 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="guest-vip-section"`) {
		t.Errorf("guest branch not rendered for a nil Member:\n%s", got)
	}
	if !strings.Contains(got, "会员专享权益") {
		t.Errorf("guest branch title missing:\n%s", got)
	}
	if strings.Contains(got, "user-info-stats") {
		t.Errorf("guest branch must not render the member account overview:\n%s", got)
	}
	if strings.Contains(got, "退出账号") {
		t.Errorf("guest branch must not render the logout link:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
}

// TestRenderIndexMemberBranch asserts the logged-in /user/index renders the
// account overview (金币/到期/会员组), the logout link and no guest branch.
func TestRenderIndexMemberBranch(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName: "默认站",
		Title:    "会员中心 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Member: &Member{
			ID: 7, Name: "demo", NickName: "演示", Points: 120,
			GroupID: 3, GroupName: "VIP会员", EndTime: "2026-12-31 23:59:59",
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `class="user-info-stats"`) {
		t.Errorf("member account overview missing:\n%s", got)
	}
	if !strings.Contains(got, "金币") || !strings.Contains(got, "120") {
		t.Errorf("points card missing:\n%s", got)
	}
	// GroupID 3 is a paid group: render the expiry date, not 永久有效, with
	// the VIP icon.
	if !strings.Contains(got, "2026-12-31 23:59:59") {
		t.Errorf("paid group expiry missing:\n%s", got)
	}
	if strings.Contains(got, "永久有效") {
		t.Errorf("paid group must not render 永久有效:\n%s", got)
	}
	if !strings.Contains(got, `class="iconfont user_vip"`) {
		t.Errorf("paid group VIP icon missing:\n%s", got)
	}
	if !strings.Contains(got, "VIP会员") {
		t.Errorf("group name missing:\n%s", got)
	}
	if strings.Contains(got, "guest-vip-section") {
		t.Errorf("member branch must not render the guest section:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("member branch logout link missing:\n%s", got)
	}
}

// TestRenderIndexFreeGroup asserts a free-group member renders 永久有效 and no
// VIP icon, faithful to v11 `user.group_id < 3`.
func TestRenderIndexFreeGroup(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName: "默认站",
		Member:   &Member{ID: 1, Name: "guest", GroupID: 2, GroupName: "默认会员"},
	})

	if !strings.Contains(got, "永久有效") {
		t.Errorf("free group must render 永久有效:\n%s", got)
	}
	if strings.Contains(got, "iconfont user_vip") {
		t.Errorf("free group must not render the VIP icon:\n%s", got)
	}
}

// TestRenderIndexEscapesContent asserts nav items and guest benefits are
// escaped and unsafe URL schemes are neutralized by html/template.
func TestRenderIndexEscapesContent(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName: "默认站",
		Title:    `合成 <会员> "中心" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Guest: GuestSection{Benefits: []string{"免广告 <b>打扰</b>", "热门 & 优先"}},
	})

	const escaped = "合成 &lt;会员&gt; &#34;中心&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>资料</b>") || strings.Contains(got, "<b>打扰</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if !strings.Contains(got, "热门 &amp; 优先") {
		t.Errorf("ampersand in benefit not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderIndexEmptyState asserts the guest branch renders a server-side
// placeholder when it has no benefits and omits the pricing deck when empty,
// still without JavaScript.
func TestRenderIndexEmptyState(t *testing.T) {
	got := renderIndex(t, IndexPage{SiteName: "默认站"})

	if !strings.Contains(got, "暂无会员权益") {
		t.Errorf("guest no-benefit placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "guest-vip-benefit") {
		t.Errorf("empty benefits must not render benefit rows:\n%s", got)
	}
	if strings.Contains(got, "guest-vip-pricing") {
		t.Errorf("empty plans must not render the pricing deck:\n%s", got)
	}
	if !strings.Contains(got, "查看套餐并开通会员") {
		t.Errorf("default CTA label missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderLoginNoJSFirstScreen asserts the login page shell is a standalone
// document with robots noindex,nofollow, no canonical, and no <script>.
func TestRenderLoginNoJSFirstScreen(t *testing.T) {
	got := renderLogin(t, LoginPage{
		SiteName: "默认站",
		Title:    `用户登录 - 默认站`,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<title>用户登录 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("login robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `action="/api/auth/login"`) {
		t.Errorf("login form action missing:\n%s", got)
	}
	if !strings.Contains(got, `name="name"`) || !strings.Contains(got, `name="password"`) {
		t.Errorf("login fields missing:\n%s", got)
	}
	if !strings.Contains(got, `class="auth-ui auth-ui-page"`) {
		t.Errorf("login body class missing:\n%s", got)
	}
}

// TestRenderLoginEscapesContent asserts the title, OAuth error and invite code
// are escaped, and unsafe provider URLs are neutralized.
func TestRenderLoginEscapesContent(t *testing.T) {
	got := renderLogin(t, LoginPage{
		SiteName:       "默认站",
		Title:          `合成 <登录> "标题" & 详情`,
		InviteCode:     `a<b>&"c"`,
		OAuthError:     `<script>alert(1)</script>`,
		OAuthProviders: []string{"weixin", "javascript:alert(1)"},
	})

	const escaped = "合成 &lt;登录&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("oauth error markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `value="a&lt;b&gt;&amp;&#34;c&#34;"`) {
		t.Errorf("invite code value not escaped:\n%s", got)
	}
	// The provider code is prefixed into a relative path, so a scheme-looking
	// code is never emitted as a bare javascript: URL.
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe provider href emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `href="/api/oauth/weixin/authorize"`) {
		t.Errorf("weixin provider link missing:\n%s", got)
	}
}

// TestRenderLoginOAuthBlock asserts the third-party login block is omitted when
// no provider is configured and rendered when one is.
func TestRenderLoginOAuthBlock(t *testing.T) {
	empty := renderLogin(t, LoginPage{SiteName: "默认站"})
	if strings.Contains(empty, "您还可以用以下方式登录") || strings.Contains(empty, "reg-ts") {
		t.Errorf("empty OAuthProviders must omit the third-party login block:\n%s", empty)
	}

	got := renderLogin(t, LoginPage{SiteName: "默认站", OAuthProviders: []string{"weixin", "qq"}})
	if !strings.Contains(got, "您还可以用以下方式登录") {
		t.Errorf("third-party login block missing:\n%s", got)
	}
	if !strings.Contains(got, `class="reg-weixin"`) || !strings.Contains(got, `class="reg-qq"`) {
		t.Errorf("provider links missing:\n%s", got)
	}
}

// TestRenderLoginOAuthErrorAndInvite asserts the optional error tip and invite
// code input appear only when present.
func TestRenderLoginOAuthErrorAndInvite(t *testing.T) {
	plain := renderLogin(t, LoginPage{SiteName: "默认站"})
	if strings.Contains(plain, "error_tip_oauth") {
		t.Errorf("empty OAuthError must omit the error tip:\n%s", plain)
	}
	if strings.Contains(plain, "invite_code") {
		t.Errorf("empty InviteCode must omit the invite input:\n%s", plain)
	}

	got := renderLogin(t, LoginPage{SiteName: "默认站", InviteCode: "INVITE1", OAuthError: "授权失败"})
	if !strings.Contains(got, "授权失败") {
		t.Errorf("oauth error tip missing:\n%s", got)
	}
	if !strings.Contains(got, `name="invite_code"`) || !strings.Contains(got, "INVITE1") {
		t.Errorf("invite code input missing:\n%s", got)
	}
}

// TestRenderInfoNoJSFirstScreen asserts the /user/info profile sheet is a
// standalone document with the member data, bind links and no canonical.
func TestRenderInfoNoJSFirstScreen(t *testing.T) {
	got := renderInfo(t, InfoPage{
		SiteName: "默认站",
		Title:    "我的资料 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Member: Member{
			ID: 7, Name: "demo", NickName: "演示", QQ: "123456",
			Email: "demo@example.test", Phone: "13800000000",
			Points: 120, GroupID: 3, GroupName: "VIP会员", EndTime: "2026-12-31 23:59:59",
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<title>我的资料 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="user-info-page-wrap"`) {
		t.Errorf("info body class missing:\n%s", got)
	}
	if !strings.Contains(got, "demo") || !strings.Contains(got, "演示") {
		t.Errorf("member name/nickname missing:\n%s", got)
	}
	if !strings.Contains(got, `value="123456"`) {
		t.Errorf("member QQ missing:\n%s", got)
	}
	if !strings.Contains(got, "demo@example.test") || !strings.Contains(got, "13800000000") {
		t.Errorf("bound email/phone missing:\n%s", got)
	}
	// A bound contact renders as text (no JS unbind link) — no-JS shell.
	if strings.Contains(got, "javascript:") {
		t.Errorf("no-JS shell must not emit javascript: URLs:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("info logout link missing:\n%s", got)
	}
	// GroupID 3 is a paid group: render the expiry date, not 永久有效.
	if !strings.Contains(got, "2026-12-31 23:59:59") {
		t.Errorf("expiry card missing:\n%s", got)
	}
	if strings.Contains(got, "永久有效") {
		t.Errorf("paid group must not render 永久有效:\n%s", got)
	}
}

// TestRenderInfoEmptyState asserts an empty profile renders server-side with
// bind links for unbound contacts and empty values for the remaining fields.
func TestRenderInfoEmptyState(t *testing.T) {
	got := renderInfo(t, InfoPage{
		SiteName: "默认站",
		Member:   Member{ID: 7, Name: "demo"},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/bind?ac=email"`) {
		t.Errorf("unbound email bind link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/bind?ac=phone"`) {
		t.Errorf("unbound phone bind link missing:\n%s", got)
	}
	// nick_name and qq inputs render with empty values.
	if !strings.Contains(got, `value=""`) {
		t.Errorf("empty profile field values missing:\n%s", got)
	}
}

// TestIndexPageJSONContract locks the wire shape the internal page API must
// produce for /user/index, and proves the model has no canonical field.
func TestIndexPageJSONContract(t *testing.T) {
	m := &Member{ID: 7, Name: "demo", NickName: "演示", QQ: "123456", Email: "a@b.test", Phone: "13800000000", Question: "q", Points: 120, GroupID: 3, GroupName: "VIP会员", EndTime: "2026-12-31 23:59:59"}
	p := IndexPage{
		SiteName: "默认站", Title: "会员中心 - 默认站", Robots: "", Lang: "zh-Hans",
		Nav:    []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Member: m,
		Guest:  GuestSection{Title: "会员专享权益", Benefits: []string{"免广告打扰"}, Plans: []GuestPlan{{Name: "月卡推荐", Tag: "高性价比", Hot: true}}, CTA: "查看套餐并开通会员"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("IndexPage must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"会员中心 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"member":{"id":7,"name":"demo","nick_name":"演示","qq":"123456","email":"a@b.test","phone":"13800000000","question":"q","points":120,"group_id":3,"group_name":"VIP会员","end_time":"2026-12-31 23:59:59"},"guest":{"title":"会员专享权益","benefits":["免广告打扰"],"plans":[{"name":"月卡推荐","tag":"高性价比","hot":true}],"cta":"查看套餐并开通会员"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back IndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestLoginPageJSONContract locks the wire shape for /user/login.
func TestLoginPageJSONContract(t *testing.T) {
	p := LoginPage{
		SiteName: "默认站", Title: "用户登录 - 默认站", Robots: "noindex,nofollow", Lang: "zh-Hans",
		InviteCode: "INVITE1", OAuthError: "", OAuthProviders: []string{"weixin", "qq"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("LoginPage must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"用户登录 - 默认站","robots":"noindex,nofollow","lang":"zh-Hans","invite_code":"INVITE1","oauth_providers":["weixin","qq"]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back LoginPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestInfoPageJSONContract locks the wire shape for /user/info.
func TestInfoPageJSONContract(t *testing.T) {
	p := InfoPage{
		SiteName: "默认站", Title: "我的资料 - 默认站", Lang: "zh-Hans",
		Nav:    []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Member: Member{ID: 7, Name: "demo", NickName: "演示", Points: 0, GroupID: 2, GroupName: "默认会员"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("InfoPage must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"我的资料 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"member":{"id":7,"name":"demo","nick_name":"演示","points":0,"group_id":2,"group_name":"默认会员"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back InfoPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateNames lock the lookup names the render entrypoints use.
func TestTemplateNames(t *testing.T) {
	for _, name := range []string{"index.html", "login.html", "info.html"} {
		if templates.Lookup(name) == nil {
			t.Errorf("Lookup(%q) is nil", name)
		}
	}
}
