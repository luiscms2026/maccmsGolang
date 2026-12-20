package userinvitepanel

import (
	"bytes"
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
	if m.ID != "user_invite_panel" {
		t.Fatalf("ID = %q, want user_invite_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_invite_panel" {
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
		`data-component="user_invite_panel"`,
		`data-mac-user-invite`,
		`data-api-base="/api.php"`,
		`data-reg-path="/user/reg"`,
		`data-limit="20"`,
		`data-text-no-code="暂未生成（请重新登录）"`,
		`邀请好友`,
		`我的推广信息`,
		`邀请码`,
		`邀请链接`,
		`推广链接（UID）`,
		`推广链接（邀请码）`,
		`复制`,
		`邀请奖励`,
		`href="/user/notify"`,
		`去查看`,
		`mac-invite-total`,
		`mac-invite-tbody`,
		`invite-mobile-list`,
		`member-page`,
		`mac-invite-reward`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in default output", want)
		}
	}
	// The total defaults to 0 and both promotion links default to href "#".
	if !strings.Contains(out, `>0</strong>`) {
		t.Fatalf("total must render as 0 by default:\n%s", out)
	}
	if !strings.Contains(out, `mac-invite-link-uid" href="#"`) {
		t.Fatalf("UID link must default to href=#")
	}
	if !strings.Contains(out, `mac-invite-link-code" href="#"`) {
		t.Fatalf("code link must default to href=#")
	}
}

func TestRenderInviteValues(t *testing.T) {
	cfg := Config{
		InviteCode:     "ABC123",
		InviteLinkUID:  "https://site.example/reg?uid=42",
		InviteLinkCode: "https://site.example/reg?invite_code=ABC123",
		Total:          7,
	}
	out := render(t, cfg)
	for _, want := range []string{
		`<span class="invite-code-value mac-invite-code">ABC123</span>`,
		`mac-invite-link-uid" href="https://site.example/reg?uid=42"`,
		`>https://site.example/reg?uid=42</a>`,
		`mac-invite-link-code" href="https://site.example/reg?invite_code=ABC123"`,
		`>https://site.example/reg?invite_code=ABC123</a>`,
		`>7</strong>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in invite-value output:\n%s", want, out)
		}
	}
}

func TestRenderCodeRowVisibleWhenLinkSet(t *testing.T) {
	out := render(t, Config{InviteLinkCode: "https://site.example/reg?invite_code=X"})
	// The code row must not be hidden, and its link must be present.
	if strings.Contains(out, `mac-invite-row-code" style="display:none"`) {
		t.Fatalf("code row must not be hidden when invite_link_code is set")
	}
	if !strings.Contains(out, `mac-invite-link-code" href="https://site.example/reg?invite_code=X"`) {
		t.Fatalf("code link must render its href when set")
	}
}

func TestRenderSubdirPath(t *testing.T) {
	// maccms.path ~ 'api.php' concatenates directly (no trim, no inserted "/"),
	// so "/subdir/" yields "/subdir/api.php" — unlike order_list's trim+"/".
	out := render(t, Config{Path: "/subdir/"})
	if !strings.Contains(out, `data-api-base="/subdir/api.php"`) {
		t.Fatalf("subdir path must yield /subdir/api.php:\n%s", out)
	}
}

func TestRenderCustomURLResolver(t *testing.T) {
	out := render(t, Config{
		Resolvers: &Resolvers{URL: func(model string) string {
			return "https://cdn.example/x/" + model
		}},
	})
	for _, want := range []string{
		`data-reg-path="https://cdn.example/x/user/reg"`,
		`href="https://cdn.example/x/user/notify"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q with custom URL resolver", want)
		}
	}
}

// ---- render: negative ------------------------------------------------------

func TestRenderCodeRowHiddenWhenLinkEmpty(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `mac-invite-row-code" style="display:none"`) {
		t.Fatalf("code row must be hidden when invite_link_code is empty:\n%s", out)
	}
	// Both links fall back to href "#" and empty text.
	if !strings.Contains(out, `mac-invite-link-uid" href="#"`) {
		t.Fatalf("UID link must default to href=#")
	}
	if !strings.Contains(out, `mac-invite-link-code" href="#"`) {
		t.Fatalf("code link must default to href=#")
	}
}

func TestRenderHostileValuesEscaped(t *testing.T) {
	cfg := Config{
		InviteCode:     `<script>alert("code")</script>`,
		InviteLinkUID:  `javascript:alert(1)`,
		InviteLinkCode: `"><img src=x onerror=alert(2)>`,
	}
	out := render(t, cfg)
	// Raw markup / unsafe URL schemes must never survive: the href of the
	// javascript: link is neutralised (html/template emits #ZgotmplZ), and the
	// <script>/<img> payloads are escaped in text context.
	for _, bad := range []string{
		`href="javascript:alert(1)"`,     // href must be neutralised, not the raw scheme
		`<script>alert("code")</script>`, // raw script tag must not survive
		`<img src=x onerror=alert(2)>`,   // raw img tag must not survive
	} {
		if strings.Contains(out, bad) {
			t.Fatalf("hostile value leaked unescaped: %q in:\n%s", bad, out)
		}
	}
	// Escaping must actually have happened: the invite code text renders the
	// HTML-escaped tag, and the code-link text escapes the quote and brackets.
	if !strings.Contains(out, `&lt;script&gt;`) {
		t.Fatalf("invite code <script> tag must be HTML-escaped")
	}
	if !strings.Contains(out, `&lt;img src=x onerror=alert(2)&gt;`) {
		t.Fatalf("code link text must be HTML-escaped")
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{
		InviteCode:     "ABC",
		InviteLinkUID:  "https://site.example/reg?uid=1",
		InviteLinkCode: "https://site.example/reg?invite_code=ABC",
		Total:          3,
		Resolvers:      &Resolvers{URL: func(model string) string { return "/u/" + model }},
	}
	a := render(t, cfg)
	b := render(t, cfg)
	if a != b {
		t.Fatalf("Render is not deterministic across equal-input calls")
	}
}
