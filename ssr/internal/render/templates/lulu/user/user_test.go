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

// TestRenderIndexGuestBranch asserts the /user/index 游客 branch is a
// standalone, JS-free first screen: 未登录/游客/去登录/登录后同步 copy, wallet
// zero balance, shortcuts, and no canonical link (G08).
func TestRenderIndexGuestBranch(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope:  Envelope{SiteName: "噜噜视频"},
		Shortcuts: []page.Item{{Title: "观看记录", URL: "/user/plays"}, {Title: "我的收藏", URL: "/user/favs"}},
	})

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

	if !strings.Contains(got, `<title>我的 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	for _, want := range []string{"游客", "去登录", "登录后同步余额、记录与账号设置"} {
		if !strings.Contains(got, want) {
			t.Errorf("guest branch copy %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `class="mine-page__points">0</strong>`) {
		t.Errorf("guest wallet zero balance missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/login"`) {
		t.Errorf("guest 去登录 link missing:\n%s", got)
	}
	for _, want := range []string{"观看记录", "我的收藏", "/user/plays", "/user/favs"} {
		if !strings.Contains(got, want) {
			t.Errorf("shortcut %q missing:\n%s", want, got)
		}
	}
	// Guest must not render member-only rows.
	if strings.Contains(got, "已登录") {
		t.Errorf("guest branch must not render the 已登录 status:\n%s", got)
	}
	if strings.Contains(got, "退出登录") {
		t.Errorf("guest branch must not render 退出登录:\n%s", got)
	}
}

// TestRenderIndexMemberBranch asserts the logged-in /user/index branch renders
// 已登录, group label, ID, points and the active-VIP membership copy.
func TestRenderIndexMemberBranch(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope: Envelope{SiteName: "噜噜视频"},
		User: &User{
			ID:        42,
			NickName:  "小噜",
			Points:    1200,
			GroupName: "VIP会员",
			VipEndAt:  "2026-12-31",
			VipActive: true,
		},
		Shortcuts: []page.Item{{Title: "热播排行", URL: "/label/rank"}},
	})

	for _, want := range []string{
		"已登录", "VIP会员", "ID：42",
		`class="mine-page__points">1200</strong>`,
		"会员权益已生效", "有效期至 2026-12-31", "续费会员",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("member branch %q missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "游客") {
		t.Errorf("member branch must not render 游客:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("member edit link must point to /user/info:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("member branch must render 退出登录 link:\n%s", got)
	}
}

// TestRenderIndexInactiveVipCopy asserts an inactive (or absent) VIP renders
// the 开通会员 copy instead of claiming an active membership.
func TestRenderIndexInactiveVipCopy(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope: Envelope{SiteName: "噜噜视频"},
		User:     &User{ID: 7, Name: "u7", VipActive: false},
	})

	if !strings.Contains(got, "开通会员") {
		t.Errorf("inactive vip must render 开通会员:\n%s", got)
	}
	if !strings.Contains(got, "畅看全站会员专享内容，免试看限制") {
		t.Errorf("inactive vip copy missing:\n%s", got)
	}
	if !strings.Contains(got, "立即开通") {
		t.Errorf("inactive vip CTA missing:\n%s", got)
	}
	if strings.Contains(got, "会员权益已生效") {
		t.Errorf("inactive vip must not claim active membership:\n%s", got)
	}
}

// TestRenderLoginNoJSFirstScreen asserts the login page is a standalone HTML
// document with a server-rendered form, no JS and no canonical link.
func TestRenderLoginNoJSFirstScreen(t *testing.T) {
	got := renderLogin(t, LoginPage{Envelope: Envelope{SiteName: "噜噜视频"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
	if !strings.Contains(got, `<title>登录 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	for _, want := range []string{
		`<form method="post" id="fm-login"`,
		`action="/api/auth/login"`,
		`name="name"`,
		`name="password"`,
		"登录 / 注册",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("login form %q missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "您还可以用以下方式登录") {
		t.Errorf("OAuth block must be omitted when no provider is configured:\n%s", got)
	}
}

// TestRenderLoginOAuthAndError asserts the optional invite-code, OAuth error
// and OAuth provider block render only when present, with escaping.
func TestRenderLoginOAuthAndError(t *testing.T) {
	got := renderLogin(t, LoginPage{
		Envelope:   Envelope{SiteName: "噜噜视频"},
		InviteCode: "CODE123",
		OAuthError: `参数错误 & "失效"`,
		OAuthProviders: []OAuthProvider{
			{Code: "weixin", Name: "微信"},
			{Code: "qq", Name: "QQ"},
		},
	})

	if !strings.Contains(got, `value="CODE123"`) {
		t.Errorf("invite code not prefilled:\n%s", got)
	}
	if !strings.Contains(got, "您还可以用以下方式登录") {
		t.Errorf("OAuth block missing:\n%s", got)
	}
	for _, want := range []string{`href="/api/oauth/weixin/authorize"`, `href="/api/oauth/qq/authorize"`, "微信", "QQ"} {
		if !strings.Contains(got, want) {
			t.Errorf("OAuth provider %q missing:\n%s", want, got)
		}
	}
	// OAuthError is text content and must be escaped, not executed.
	if !strings.Contains(got, "参数错误 &amp; &#34;失效&#34;") {
		t.Errorf("OAuth error not escaped:\n%s", got)
	}
	if strings.Contains(got, "& \"失效\"") {
		t.Errorf("OAuth error was emitted raw:\n%s", got)
	}
}

// TestRenderInfoNoJSFirstScreen asserts the /user/info shell renders the
// account overview stats, the profile form and a back link, with no JS and no
// canonical link.
func TestRenderInfoNoJSFirstScreen(t *testing.T) {
	got := renderInfo(t, InfoPage{
		Envelope: Envelope{SiteName: "噜噜视频"},
		User: User{
			ID:        42,
			Name:      "member42",
			NickName:  "小噜",
			QQ:        "10001",
			Points:    500,
			GroupID:   3,
			GroupName: "VIP会员",
			VipEndAt:  "2026-12-31",
			VipActive: true,
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
	if !strings.Contains(got, `<title>资料设置 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	for _, want := range []string{
		`href="/user/index"`, "返回",
		"金币", "500",
		"会员组", "VIP会员",
		"到期", "2026-12-31",
		"个人信息",
		`<span class="k-form__static">member42</span>`,
		`value="小噜"`,
		`value="10001"`,
		`action="/api/user/profile"`,
		`href="/user/portrait"`, "更换头像",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("info shell %q missing:\n%s", want, got)
		}
	}
}

// TestRenderInfoEmptyState asserts a zero-value member renders the fallback
// labels without panicking or leaking markup.
func TestRenderInfoEmptyState(t *testing.T) {
	got := renderInfo(t, InfoPage{Envelope: Envelope{SiteName: "噜噜视频"}})

	if !strings.Contains(got, "普通会员") {
		t.Errorf("empty group must fall back to 普通会员:\n%s", got)
	}
	if !strings.Contains(got, "未开通") {
		t.Errorf("empty vip must render 未开通:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-formstats__val">0</span>`) {
		t.Errorf("empty points must render 0:\n%s", got)
	}
}

// TestRenderIndexEmptyShortcuts asserts the no-shortcut placeholder renders.
func TestRenderIndexEmptyShortcuts(t *testing.T) {
	got := renderIndex(t, IndexPage{Envelope: Envelope{SiteName: "噜噜视频"}})

	if !strings.Contains(got, "暂无快捷入口") {
		t.Errorf("empty shortcuts placeholder missing:\n%s", got)
	}
}

// TestEscapingUserContent asserts member-controlled strings are contextually
// escaped and unsafe URL schemes are neutralized by html/template.
func TestEscapingUserContent(t *testing.T) {
	got := renderIndex(t, IndexPage{
		Envelope: Envelope{
			SiteName:    `噜噜 <b>视频</b> & "伙伴"`,
			Title:       `合成 <title> "标题" & 详情`,
			Description: `描述 & "值"`,
		},
		User: &User{
			ID:        1,
			NickName:  `<script>alert(1)</script>`,
			GroupName: `<i>VIP</i>`,
			Portrait:  "javascript:alert(1)",
		},
		Shortcuts: []page.Item{{Title: `<b>危险</b>`, URL: "javascript:alert(2)"}},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("user content injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>视频</b>") || strings.Contains(got, "<b>危险</b>") || strings.Contains(got, "<i>VIP</i>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("nickname not escaped:\n%s", got)
	}
	// The escaped title appears in <title>.
	if !strings.Contains(got, "合成 &lt;title&gt; &#34;标题&#34; &amp; 详情") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="描述 &amp; &#34;值&#34;"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
}

// TestNoCanonicalAcrossPages asserts every member-center render entry is
// structurally unable to emit a canonical link (G08).
func TestNoCanonicalAcrossPages(t *testing.T) {
	renders := map[string]string{
		"index": renderIndex(t, IndexPage{Envelope: Envelope{SiteName: "噜噜视频", Title: "t"}, User: &User{ID: 1}}),
		"login": renderLogin(t, LoginPage{Envelope: Envelope{SiteName: "噜噜视频", Title: "t"}}),
		"info":  renderInfo(t, InfoPage{Envelope: Envelope{SiteName: "噜噜视频", Title: "t"}}),
	}
	for name, got := range renders {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s page emitted a canonical reference:\n%s", name, got)
		}
	}
}

// TestDocTitleFallback locks the document-title composition across the three
// pages: an explicit Title wins, otherwise "{PageTitle} - {SiteName}".
func TestDocTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"index-default", func() string { return IndexPage{Envelope: Envelope{SiteName: "噜噜视频"}}.DocTitle() }, "我的 - 噜噜视频"},
		{"index-explicit", func() string {
			return IndexPage{Envelope: Envelope{SiteName: "噜噜视频", Title: "显式标题"}}.DocTitle()
		}, "显式标题"},
		{"index-page-title", func() string {
			return IndexPage{Envelope: Envelope{SiteName: "噜噜视频"}, PageTitle: "我的主页"}.DocTitle()
		}, "我的主页 - 噜噜视频"},
		{"login-default", func() string { return LoginPage{Envelope: Envelope{SiteName: "噜噜视频"}}.DocTitle() }, "登录 - 噜噜视频"},
		{"info-default", func() string { return InfoPage{Envelope: Envelope{SiteName: "噜噜视频"}}.DocTitle() }, "资料设置 - 噜噜视频"},
		{"no-site", func() string { return IndexPage{Envelope: Envelope{}}.DocTitle() }, "我的"},
	}
	for _, tc := range cases {
		if got := tc.got(); got != tc.want {
			t.Errorf("%s: DocTitle = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestDisplayNameLocks the v11 name-resolution order for the account overview.
func TestDisplayName(t *testing.T) {
	cases := []struct {
		name string
		u    User
		want string
	}{
		{"nickname", User{NickName: "昵称", Name: "login", ID: 1}, "昵称"},
		{"name-fallback", User{Name: "login", ID: 1}, "login"},
		{"id-fallback", User{ID: 9}, "用户9"},
		{"guest", User{}, "未登录"},
	}
	for _, tc := range cases {
		if got := tc.u.DisplayName(); got != tc.want {
			t.Errorf("%s: DisplayName = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestExpireLabelLocks the 到期 stat resolution.
func TestExpireLabel(t *testing.T) {
	if got := (User{VipActive: true, VipEndAt: "2026-12-31"}).ExpireLabel(); got != "2026-12-31" {
		t.Errorf("active vip ExpireLabel = %q", got)
	}
	if got := (User{}).ExpireLabel(); got != "未开通" {
		t.Errorf("empty ExpireLabel = %q, want 未开通", got)
	}
}

// TestUserJSONContract locks the wire shape of the member summary that the
// internal page API must produce: exact field names, declaration order and
// omitempty behaviour.
func TestUserJSONContract(t *testing.T) {
	u := User{
		ID:        42,
		Name:      "member42",
		NickName:  "小噜",
		QQ:        "10001",
		Question:  "最喜欢的颜色",
		Points:    500,
		GroupID:   3,
		GroupName: "VIP会员",
		VipEndAt:  "2026-12-31",
		VipActive: true,
		Portrait:  "/theme/lulu/asset/avatar.png",
	}

	b, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":42,"name":"member42","nick_name":"小噜","qq":"10001","question":"最喜欢的颜色","points":500,"group_id":3,"group_name":"VIP会员","vip_end_at":"2026-12-31","vip_active":true,"portrait":"/theme/lulu/asset/avatar.png"}`
	if string(b) != want {
		t.Errorf("User marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back User
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, u) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, u)
	}
}

// TestIndexPageJSONContract locks the /user/index guest wire shape, including
// the reuse of page.Item for the shortcut rails.
func TestIndexPageJSONContract(t *testing.T) {
	p := IndexPage{
		Envelope: Envelope{
			SiteName:    "噜噜视频",
			Title:       "我的",
			Description: "描述",
			Lang:        "zh-Hans",
		},
		PageTitle: "我的",
		User:      nil,
		Shortcuts: []page.Item{{Title: "观看记录", URL: "/user/plays"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"我的","description":"描述","lang":"zh-Hans","page_title":"我的","shortcuts":[{"title":"观看记录","url":"/user/plays"}]}`
	if string(b) != want {
		t.Errorf("IndexPage marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back IndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if back.User != nil {
		t.Errorf("guest index must unmarshal to nil User, got %+v", back.User)
	}
	if !reflect.DeepEqual(back.Shortcuts, p.Shortcuts) {
		t.Errorf("shortcuts round-trip mismatch:\n got: %+v\nwant: %+v", back.Shortcuts, p.Shortcuts)
	}
}
