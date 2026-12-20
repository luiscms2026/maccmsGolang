package usersocialpanel

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_empty", testSchema)
	t.Run("component_meta", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_no_constraints", testValidate)
	t.Run("props_json_contract", testPropsJSON)
	t.Run("render_positive_default", testRenderDefault)
	t.Run("render_positive_subdir_path", testRenderSubdirPath)
	t.Run("render_positive_user_id", testRenderUserID)
	t.Run("render_positive_empty_path_falls_back", testRenderEmptyPathFallback)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_deterministic", testRenderDeterministic)
	t.Run("render_no_template_artifacts", testRenderNoArtifacts)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func testSchema(t *testing.T) {
	s := Schema()
	// user_social_panel declares "props": {} in component.json — empty schema.
	if len(s) != 0 {
		t.Fatalf("Schema() = %d entries, want 0 (empty props)", len(s))
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "user_social_panel" {
		t.Fatalf("ID = %q, want user_social_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_social_panel" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_user_social_panel", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want member/member/false", m.Category, m.Kind, m.Palette)
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0 (empty props)", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	// no props, no constraints — every Props value is valid.
	if err := (Props{}).Validate(); err != nil {
		t.Fatalf("Props{}.Validate() = %v, want nil", err)
	}
}

func testPropsJSON(t *testing.T) {
	b, err := json.Marshal(Props{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != "{}" {
		t.Fatalf("Props{} marshal = %s, want {}", b)
	}
}

// ---- positive renders ------------------------------------------------------

func testRenderDefault(t *testing.T) {
	out := render(t, DefaultConfig())

	for _, want := range []string{
		// Root shell + the two dynamic values at their v11 defaults.
		`<div class="mac-social" data-component="user_social_panel" data-mac-social data-page="dynamics"`,
		`data-api-base="/api.php"`,
		`data-current-uid="0"`,
		// Header.
		`<h2 class="member-card__title" data-lang="social_circle">我的圈子</h2>`,
		`<p class="mac-social__lead" data-lang="social_circle_lead">分享近况，发现朋友的新动态</p>`,
		// The three view tabs.
		`<nav class="mac-social__tabs" data-lang-aria-label="social_features_aria" aria-label="社交功能">`,
		`class="is-active" data-social-view="dynamics" data-lang="social_circle">我的圈子</button>`,
		`data-social-view="following" data-lang="social_relationships">关系</button>`,
		`data-social-view="messages" data-lang="social_messages">私信</button>`,
		// Workspace section head.
		`data-lang="social_friend_dynamics">好友动态</h3>`,
		`data-lang-aria-label="social_content_filter_aria" aria-label="内容筛选">`,
		// List / loading / empty state (with the inlined shared SVG).
		`<ul class="mac-social__list" data-social-list></ul>`,
		`data-lang="string_topic_feed_loading">加载中…</p>`,
		`class="mac-social__empty member-empty member-empty--social" data-social-empty hidden role="status"`,
		`class="member-empty__art pb-empty-state__art mac-social__empty-art" aria-hidden="true"`,
		`class="pb-empty-state__svg status-page__art-svg"`,
		`data-lang="social_empty_dynamics">暂时没有新动态</p>`,
		`data-lang="social_empty_dynamics_copy">关注的人分享内容后，会出现在这里</p>`,
		// Pager.
		`class="mac-social__pager" data-social-pager hidden`,
		// Conversation composer.
		`class="mac-social__conversation" data-social-conversation hidden`,
		`data-lang="auth_back">返回</button>`,
		`data-lang="social_conversation">私信会话</button>`,
		`data-lang="social_mutual_follow_btn">互相关注 · 点击查看个人主页</button>`,
		`maxlength="500" data-social-message-input data-lang-placeholder="social_message_placeholder" placeholder="输入私信内容">`,
		`data-lang="social_send">发送</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default render missing %q:\n%s", want, out)
		}
	}
}

func testRenderSubdirPath(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Path = "/subdir/"
	out := render(t, cfg)
	// Unlike order_list, this template applies no `|trim('/')`: the path is
	// concatenated verbatim with "api.php", so the trailing slash is kept.
	if !strings.Contains(out, `data-api-base="/subdir/api.php"`) {
		t.Errorf("subdir path must derive a verbatim api_base (no trim):\n%s", out)
	}
	if strings.Contains(out, `data-api-base="/api.php"`) {
		t.Errorf("subdir path must not produce the root api_base:\n%s", out)
	}
}

func testRenderUserID(t *testing.T) {
	cfg := DefaultConfig()
	cfg.UserID = 123456
	out := render(t, cfg)
	if !strings.Contains(out, `data-current-uid="123456"`) {
		t.Errorf("data-current-uid must reflect user.user_id:\n%s", out)
	}
}

func testRenderEmptyPathFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Path = "" // v11 maccms.path is always "/"; empty falls back to "/".
	out := render(t, cfg)
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Errorf("empty path must fall back to the root api_base:\n%s", out)
	}
}

// ---- negative renders ------------------------------------------------------

func testRenderEscape(t *testing.T) {
	cfg := DefaultConfig()
	// Hostile path injected into data-api-base (a data-* attribute, so an
	// attribute break-out is the threat model, not a URL-scheme sanitisation).
	cfg.Path = `"><img src=x onerror=alert(1)>`
	out := render(t, cfg)

	if strings.Contains(out, `<img src=x`) {
		t.Errorf("hostile input was not escaped: <img src=x present in:\n%s", out)
	}
	// The attribute-breaking double quote is neutralised (HTML attribute
	// escaping produces &#34;).
	if !strings.Contains(out, "&#34;") {
		t.Errorf("expected quote escaping to &#34; in output:\n%s", out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func testRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func testRenderNoArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "maccms.path", "user.user_id", "mac_url("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
