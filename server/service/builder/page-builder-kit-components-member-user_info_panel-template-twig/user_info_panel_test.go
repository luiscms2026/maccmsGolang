package userinfopaneltemplate

import (
	"bytes"
	"html/template"
	"strconv"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "user_info_panel" {
		t.Fatalf("ID = %q, want user_info_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_info_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("Category/Kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if got := m.PageTypes; len(got) != 1 || got[0] != "member" {
		t.Fatalf("PageTypes = %v, want [member]", got)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Requires)
	}
}

func TestSchemaPropsEmpty(t *testing.T) {
	s := Schema()
	if len(s) != 0 {
		t.Fatalf("schema prop count = %d, want 0 (component.json props = {})", len(s))
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("Validate() on empty props = %v, want nil", err)
	}
}

// ---- render: positive ------------------------------------------------------

func TestRenderDefaultMarkup(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, want := range []string{
		`data-component="user_info_panel"`,
		`id="mac-user-info-root"`,
		`data-url-info="/user/info"`,
		`data-url-unbind="/user/unbind"`,
		`data-url-portrait="/user/portrait"`,
		`id="mac-user-info-form"`,
		`id="mac-user-pwd-form"`,
		`id="mac-user-portrait"`,
		`id="mac-user-pwd"`,
		`id="btn_info_submit"`,
		`id="btn_pwd_submit"`,
		`name="user_nick_name"`,
		`name="user_qq"`,
		`name="user_question"`,
		`name="user_answer"`,
		`name="user_pwd"`,
		`name="user_pwd1"`,
		`name="user_pwd2"`,
		`资料修改`,
		`修改密码`,
		`保存`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in default output", want)
		}
	}
}

func TestRenderBothFormsPostToUserInfo(t *testing.T) {
	out := render(t, DefaultConfig())
	if n := strings.Count(out, `method="post" action="/user/info" novalidate`); n != 2 {
		t.Fatalf("form action=/user/info count = %d, want 2 (profile + password forms)", n)
	}
}

func TestRenderUserValues(t *testing.T) {
	cfg := Config{
		User: User{
			UserID:       42,
			UserEmail:    "a@example.com",
			UserPhone:    "13800000000",
			UserNickName: "小明",
			UserName:     "user_abc",
			UserQQ:       "123456",
			UserQuestion: "我的宠物叫什么",
		},
		CSRFToken: "tok-123",
	}
	out := render(t, cfg)
	for _, want := range []string{
		`<p class="member-form__static">user_abc</p>`,
		`name="user_nick_name" value="小明"`,
		`name="user_qq" value="123456"`,
		`name="user_question" value="我的宠物叫什么"`,
		`name="__token__" value="tok-123"`,
		// bound email/phone rows: static value + 解绑 button.
		`<span class="member-form__static">a@example.com</span>`,
		`data-ac="email"`,
		`<span class="member-form__static">13800000000</span>`,
		`data-ac="phone"`,
		`解绑`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in user-value output", want)
		}
	}
	// The security answer is never prefilled: value is always empty.
	if !strings.Contains(out, `name="user_answer" value=""`) {
		t.Fatalf("user_answer input must be empty (value=\"\")")
	}
}

func TestRenderBoundRowsShowUnbindNotBind(t *testing.T) {
	out := render(t, Config{User: User{UserEmail: "a@example.com", UserPhone: "13800000000"}})
	if strings.Contains(out, `user_binding`) {
		t.Fatalf("bound rows must not render the 绑定 link")
	}
	if strings.Contains(out, `member-form__static--empty`) {
		t.Fatalf("bound rows must not render the 未绑定 marker")
	}
	if n := strings.Count(out, `js-unbind`); n != 2 {
		t.Fatalf("js-unbind button count = %d, want 2", n)
	}
}

func TestRenderChannelsEnabledUnboundShowsBind(t *testing.T) {
	// Channel enabled but no bound value → 未绑定 marker + 绑定 link.
	out := render(t, Config{Channels: MsgChannels{Email: true, Phone: true}})
	if !strings.Contains(out, `member-form__static--empty`) {
		t.Fatalf("missing 未绑定 empty marker")
	}
	if !strings.Contains(out, `href="/user/bind?ac=email"`) {
		t.Fatalf("missing email bind link")
	}
	if !strings.Contains(out, `href="/user/bind?ac=phone"`) {
		t.Fatalf("missing phone bind link")
	}
	if strings.Contains(out, `js-unbind`) {
		t.Fatalf("unbound rows must not render the 解绑 button")
	}
}

func TestRenderChannelEnablesRowEvenWhenBoundEmpty(t *testing.T) {
	// msg_ch.email true alone shows the row; phone false + empty stays hidden.
	out := render(t, Config{Channels: MsgChannels{Email: true, Phone: false}})
	if !strings.Contains(out, `href="/user/bind?ac=email"`) {
		t.Fatalf("email channel enabled must show the email bind row")
	}
	if strings.Contains(out, `href="/user/bind?ac=phone"`) {
		t.Fatalf("phone channel disabled + unbound must hide the phone row")
	}
}

// ---- render: negative ------------------------------------------------------

func TestRenderNoBindRowsWhenDisabledAndUnbound(t *testing.T) {
	out := render(t, DefaultConfig())
	if strings.Contains(out, `member-form__field--bind`) {
		t.Fatalf("no bind rows expected when channels disabled and values empty")
	}
	if strings.Contains(out, `user_binding`) || strings.Contains(out, `js-unbind`) {
		t.Fatalf("no bind row content expected")
	}
}

func TestRenderHostileValuesEscaped(t *testing.T) {
	cfg := Config{
		User: User{
			UserName:     `<script>alert("name")</script>`,
			UserNickName: `"><img src=x onerror=alert(1)>`,
			UserQQ:       `<svg/onload=alert(2)>`,
			UserQuestion: `'; alert(3)//`,
			UserEmail:    `x" onfocus="alert(4)`,
			UserPhone:    `<b>phone</b>`,
		},
		CSRFToken: `" onmouseover="alert(5)`,
	}
	out := render(t, cfg)
	for _, bad := range []string{
		`<script>alert("name")</script>`,
		`"><img src=x onerror=alert(1)>`,
		`<svg/onload=alert(2)>`,
		`'; alert(3)//`,
		`<b>phone</b>`,
	} {
		if strings.Contains(out, bad) {
			t.Fatalf("hostile value leaked unescaped: %q", bad)
		}
	}
	// The csrf token and QQ are in attribute context; a raw quote must be
	// escaped so it cannot break out of the attribute.
	if strings.Contains(out, `value="" onmouseover="alert(5)"`) {
		t.Fatalf("csrf token broke out of the value attribute")
	}
	if strings.Contains(out, `value="<svg/onload=alert(2)>"`) {
		t.Fatalf("QQ value leaked an unescaped attribute payload")
	}
	// The email static value is text context; html/template escapes the quote
	// so the onfocus attribute payload cannot survive.
	if strings.Contains(out, `onfocus="alert(4)`) {
		t.Fatalf("email quote not escaped in text context")
	}
	if !strings.Contains(out, `&#34;`) {
		t.Fatalf("email quote should render as &#34;")
	}
}

// ---- avatar -----------------------------------------------------------------

func TestRenderAvatarFallbackWithoutResolver(t *testing.T) {
	out := render(t, Config{User: User{UserID: 7, UserNickName: "nick"}})
	if !strings.Contains(out, `pb-user-info__avatar-img pb-avatar-fallback`) {
		t.Fatalf("missing fallback avatar class")
	}
	if !strings.Contains(out, `style="width:96px;height:96px;"`) {
		t.Fatalf("missing fallback avatar size style")
	}
	if !strings.Contains(out, `data-pb-avatar-fallback="1"`) {
		t.Fatalf("missing data-pb-avatar-fallback attribute")
	}
	if !strings.Contains(out, `aria-label="nick"`) {
		t.Fatalf("missing fallback avatar aria-label (nick)")
	}
	if !strings.Contains(out, `fill="color-mix(in srgb, var(--c-accent) 55%, #ffffff)"`) {
		t.Fatalf("missing fallback avatar SVG body")
	}
}

func TestRenderAvatarAltChain(t *testing.T) {
	// nick present → alt = nick.
	if out := render(t, Config{User: User{UserNickName: "nick", UserName: "name"}}); !strings.Contains(out, `aria-label="nick"`) {
		t.Fatalf("alt should prefer nick")
	}
	// nick empty → alt = name.
	if out := render(t, Config{User: User{UserName: "name"}}); !strings.Contains(out, `aria-label="name"`) {
		t.Fatalf("alt should fall back to name")
	}
	// both empty → alt = "".
	if out := render(t, DefaultConfig()); !strings.Contains(out, `aria-label=""`) {
		t.Fatalf("alt should be empty when nick/name are empty")
	}
}

func TestRenderAvatarResolverDelegates(t *testing.T) {
	out := render(t, Config{
		User: User{UserID: 9, UserNickName: "nick"},
		Resolvers: &Resolvers{Avatar: func(uid int64, size int, class, alt string) template.HTML {
			if uid != 9 || size != 96 || class != "pb-user-info__avatar-img" || alt != "nick" {
				t.Fatalf("avatar resolver args = (%d,%d,%q,%q), want (9,96,pb-user-info__avatar-img,nick)", uid, size, class, alt)
			}
			return template.HTML(`<img class="` + class + `" src="/portrait/9.png" alt="` + alt + `" width="` + strconv.Itoa(size) + `" height="` + strconv.Itoa(size) + `">`)
		}},
	})
	if !strings.Contains(out, `<img class="pb-user-info__avatar-img" src="/portrait/9.png" alt="nick" width="96" height="96">`) {
		t.Fatalf("resolver avatar output not emitted:\n%s", out)
	}
	if strings.Contains(out, `pb-avatar-fallback`) {
		t.Fatalf("fallback avatar must not render when resolver is present")
	}
}

// ---- URLs -------------------------------------------------------------------

func TestRenderCustomURLResolver(t *testing.T) {
	out := render(t, Config{
		Channels: MsgChannels{Email: true},
		Resolvers: &Resolvers{URL: func(model string) string {
			return "https://cdn.example/x/" + model
		}},
	})
	for _, want := range []string{
		`data-url-info="https://cdn.example/x/user/info"`,
		`data-url-unbind="https://cdn.example/x/user/unbind"`,
		`data-url-portrait="https://cdn.example/x/user/portrait"`,
		`method="post" action="https://cdn.example/x/user/info" novalidate`,
		`href="https://cdn.example/x/user/bind?ac=email"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q with custom URL resolver", want)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{
		User:     User{UserID: 3, UserEmail: "a@example.com", UserNickName: "nick"},
		Channels: MsgChannels{Phone: true},
	}
	a := render(t, cfg)
	b := render(t, cfg)
	if a != b {
		t.Fatalf("Render is not deterministic across equal-input calls")
	}
}
