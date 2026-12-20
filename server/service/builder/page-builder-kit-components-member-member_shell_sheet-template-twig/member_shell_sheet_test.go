package membershellsheet

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// fixedHTML returns a renderer that writes html verbatim.
func fixedHTML(html string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, html)
		return err
	}
}

// loggedUser returns the default config with a logged-in user.
func loggedUser(t *testing.T) Config {
	t.Helper()
	cfg := DefaultConfig()
	cfg.User = User{UserID: 1, UserName: "测试用户", GroupName: "VIP会员", UserPoints: 100}
	return cfg
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "member_shell_sheet" {
		t.Fatalf("ID = %q, want member_shell_sheet", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_member_shell_sheet" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("Category/Kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false")
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if len(m.Slots) != 1 || len(m.Slots["body"]) != 0 {
		t.Fatalf("Slots = %v, want {body:[]}", m.Slots)
	}
	if got := m.Context.PageTypes; len(got) != 1 || got[0] != "member" {
		t.Fatalf("PageTypes = %v, want [member]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("schema prop count = %d, want 4", len(s))
	}

	title := s["title"]
	if title.Type != "string" || title.Trait != "title" {
		t.Fatalf("title schema = %+v", title)
	}
	if title.Default != "个人中心" {
		t.Fatalf("title default = %v, want 个人中心", title.Default)
	}

	showHub := s["show_hub"]
	if showHub.Type != "boolean" || showHub.Trait != "show_hub" {
		t.Fatalf("show_hub schema = %+v", showHub)
	}
	if showHub.Default != true {
		t.Fatalf("show_hub default = %v, want true", showHub.Default)
	}

	requireLogin := s["require_login"]
	if requireLogin.Type != "boolean" || requireLogin.Trait != "require_login" {
		t.Fatalf("require_login schema = %+v", requireLogin)
	}
	if requireLogin.Default != true {
		t.Fatalf("require_login default = %v, want true", requireLogin.Default)
	}

	active := s["active"]
	if active.Type != "string" || active.Trait != "member_active" {
		t.Fatalf("active schema = %+v", active)
	}
	if active.Default != "index" {
		t.Fatalf("active default = %v, want index", active.Default)
	}
}

// ---- guest redirect (default, not logged in) -------------------------------

func TestRenderGuestRedirectDefault(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `data-component="member_shell_sheet"`) {
		t.Fatalf("guest render missing data-component")
	}
	if !strings.Contains(out, `pb-member-shell--guest`) {
		t.Fatalf("guest render missing the guest modifier: %q", out)
	}
	if !strings.Contains(out, `member-guest-redirect`) {
		t.Fatalf("guest render missing the redirect panel")
	}
	// no external auth URL → in-page #login links (two of them)
	if got := strings.Count(out, `href="#login"`); got != 2 {
		t.Fatalf("guest render #login href count = %d, want 2", got)
	}
	if strings.Contains(out, `target="_blank"`) {
		t.Fatalf("guest render must not emit external-auth links without user_auth_external_url")
	}
	// crown image with the default empty path_tpl
	if !strings.Contains(out, `src="asset/img/dialogs/crown.webp"`) {
		t.Fatalf("guest render missing crown image src")
	}
	if strings.Contains(out, "member-mnav") {
		t.Fatalf("guest render must not emit the logged-in shell")
	}
}

func TestRenderGuestRedirectExternalAuth(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Routes.UserAuthExternalURL = "  https://example.com/login  "
	out := render(t, cfg)
	if !strings.Contains(out, `href="https://example.com/login"`) {
		t.Fatalf("external auth URL must be trimmed and used as the CTA href: %q", out)
	}
	if got := strings.Count(out, `target="_blank" rel="noopener noreferrer"`); got != 2 {
		t.Fatalf("external auth links must carry target=_blank rel=noopener, got %d", got)
	}
	if strings.Contains(out, `href="#login"`) {
		t.Fatalf("external auth URL must suppress the #login links")
	}
}

// ---- logged-in shell -------------------------------------------------------

func TestRenderLoggedInShell(t *testing.T) {
	out := render(t, loggedUser(t))
	if strings.Contains(out, `pb-member-shell--guest`) {
		t.Fatalf("logged-in render must not carry the guest modifier")
	}
	if strings.Contains(out, "member-guest-redirect") {
		t.Fatalf("logged-in render must not emit the redirect panel")
	}
	for _, want := range []string{
		`data-member-active="index"`,
		`class="member-mnav"`,
		`class="member-hub"`,
		`class="member-main"`,
		`class="member-card"`,
		`class="side member-side pb-member-shell__side"`,
		`class="member-side__promo"`,
		`href="/user/upgrade"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("logged-in render missing %q", want)
		}
	}
	// hub hero content
	for _, want := range []string{"测试用户", "VIP会员", "金币", "100"} {
		if !strings.Contains(out, want) {
			t.Fatalf("logged-in render missing %q", want)
		}
	}
	// no future end time → 未开通会员 stat
	if !strings.Contains(out, `data-lang="user_vip_not_open"`) {
		t.Fatalf("logged-in render must show 未开通会员 when end time is not in the future")
	}
	if strings.Contains(out, "到期时间") {
		t.Fatalf("logged-in render must not show 到期时间 when end time is not in the future")
	}
	// default avatar fallback (no Avatar renderer wired)
	if !strings.Contains(out, `pb-avatar-fallback`) {
		t.Fatalf("logged-in render must emit the default avatar fallback")
	}
}

// ---- show_hub toggle -------------------------------------------------------

func TestRenderShowHubFalseUsesUserIndexBack(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.Active = "plays"
	cfg.Props.Title = strPtr("播放记录")
	out := render(t, cfg)
	// show_hub defaults to (active == 'index') → false here
	if strings.Contains(out, `class="member-hub"`) {
		t.Fatalf("show_hub=false must omit the hub section")
	}
	if !strings.Contains(out, `href="/user/index"`) {
		t.Fatalf("show_hub=false back link must be mac_url(user/index)")
	}
	if !strings.Contains(out, "播放记录") {
		t.Fatalf("show_hub=false title must render")
	}
	// title defined → no data-lang on the h1 title
	if strings.Contains(out, `data-lang="user_grzx">播放记录`) {
		t.Fatalf("custom title must not carry data-lang=user_grzx")
	}
}

func TestRenderShowHubExplicitFalse(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.ShowHub = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `class="member-hub"`) {
		t.Fatalf("explicit show_hub=false must omit the hub section")
	}
	if !strings.Contains(out, `href="/user/index"`) {
		t.Fatalf("explicit show_hub=false back link must be user/index")
	}
}

func TestRenderShowHubExplicitTrueOverridesActive(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.Active = "plays" // default show_hub would be false
	cfg.Props.ShowHub = boolPtr(true)
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-hub"`) {
		t.Fatalf("explicit show_hub=true must keep the hub section")
	}
	if !strings.Contains(out, `href="/"`) {
		t.Fatalf("show_hub=true back link must be maccms.path (/)")
	}
}

// ---- title lang (show_hub=false branch) ------------------------------------

func TestRenderDefaultTitleLangKey(t *testing.T) {
	// Neither props.title nor legacy title is defined → title defaults to 个人中心
	// and title_lang defaults to user_grzx, so the h1 carries data-lang.
	cfg := loggedUser(t)
	cfg.Props.Active = "plays" // show_hub false
	cfg.Props.Title = nil
	cfg.Legacy = Legacy{}
	out := render(t, cfg)
	if !strings.Contains(out, `data-lang="user_grzx">个人中心`) {
		t.Fatalf("undefined title must default to 个人中心 with data-lang=user_grzx: %q", out)
	}
}

func TestRenderCustomTitleLangMismatchDropsDataLang(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.Active = "plays"
	cfg.Props.Title = strPtr("自定义标题")
	cfg.Props.TitleLang = strPtr("user_grzx")
	out := render(t, cfg)
	if !strings.Contains(out, "自定义标题") {
		t.Fatalf("custom title missing")
	}
	// mac_i18n_key("自定义标题", "user_grzx") is empty → no data-lang
	if strings.Contains(out, `data-lang="user_grzx">自定义标题`) {
		t.Fatalf("mismatched title must not carry data-lang")
	}
}

// ---- header search action --------------------------------------------------

func TestRenderMnavSearchAction(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.MnavAction = "search"
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-mnav__action member-mnav__action--search"`) {
		t.Fatalf("mnav_action=search must render the search button")
	}
	if !strings.Contains(out, `data-plays-search-toggle`) {
		t.Fatalf("search button missing data-plays-search-toggle")
	}
	if !strings.Contains(out, `aria-controls="plays-list-search"`) {
		t.Fatalf("search button missing aria-controls")
	}
}

func TestRenderNoSearchByDefault(t *testing.T) {
	out := render(t, loggedUser(t))
	if strings.Contains(out, "member-mnav__action--search") {
		t.Fatalf("default mnav_action must not render the search button")
	}
}

// ---- stats: vip expiry -----------------------------------------------------

func TestRenderVipExpiryShowsExpiryDate(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	cfg.User.UserEndTime = time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC).Unix()
	out := render(t, cfg)
	if !strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("future end time must show 到期时间")
	}
	if !strings.Contains(out, "2027-03-15") {
		t.Fatalf("expiry date must be formatted Y-m-d, got %q", out)
	}
	if strings.Contains(out, `data-lang="user_vip_not_open"`) {
		t.Fatalf("future end time must not show 未开通会员")
	}
}

func TestRenderVipExpiryBoundary(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	// end time equal to now is NOT > now → 未开通会员
	cfg.User.UserEndTime = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("end time equal to now must not show 到期时间")
	}
	if !strings.Contains(out, `data-lang="user_vip_not_open"`) {
		t.Fatalf("end time equal to now must show 未开通会员")
	}
}

// ---- require_login false (guest sees empty shell) --------------------------

func TestRenderRequireLoginFalseGuestEmpty(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.RequireLogin = boolPtr(false)
	out := render(t, cfg)
	// wrapper still present with data-component, but no guest class / shell / redirect
	if !strings.Contains(out, `data-component="member_shell_sheet"`) {
		t.Fatalf("require_login=false must still render the wrapper")
	}
	if strings.Contains(out, `pb-member-shell--guest`) {
		t.Fatalf("require_login=false must not carry the guest modifier")
	}
	if strings.Contains(out, "member-guest-redirect") {
		t.Fatalf("require_login=false must not render the redirect panel")
	}
	if strings.Contains(out, "member-mnav") {
		t.Fatalf("require_login=false (guest) must not render the shell")
	}
}

// ---- sub-block injection ---------------------------------------------------

func TestRenderInjectsSubBlocks(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Avatar = func(w io.Writer, uid int, class string, size int, alt string) error {
		if uid != 1 || class != "member-hub__avatar" || size != 72 {
			t.Fatalf("Avatar args = (%d,%q,%d), want (1,member-hub__avatar,72)", uid, class, size)
		}
		_, _ = io.WriteString(w, `<img class="member-hub__avatar" src="/avatar/1.webp" alt="">`)
		return nil
	}
	cfg.HubMenu = func(w io.Writer, active string) error {
		if active != "index" {
			t.Fatalf("HubMenu active = %q, want index", active)
		}
		_, _ = io.WriteString(w, `<nav class="member-hub-menu" data-component="member_hub_menu"></nav>`)
		return nil
	}
	cfg.ProfileCard = func(w io.Writer, user User) error {
		_, _ = io.WriteString(w, `<a class="member-profile" data-component="member_profile_card"></a>`)
		return nil
	}
	cfg.Nav = func(w io.Writer, active string) error {
		_, _ = io.WriteString(w, `<ul class="member-nav__list" data-component="member_nav"></ul>`)
		return nil
	}
	out := render(t, cfg)
	for _, want := range []string{
		`src="/avatar/1.webp"`,
		`data-component="member_hub_menu"`,
		`data-component="member_profile_card"`,
		`data-component="member_nav"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("injected sub-block missing %q", want)
		}
	}
}

func TestRenderNilSubBlocksRenderEmpty(t *testing.T) {
	out := render(t, loggedUser(t))
	// the three unwired sub-components render nothing (not wired)
	for _, forbidden := range []string{"member_hub_menu", "member_profile_card", "member_nav"} {
		if strings.Contains(out, `data-component="`+forbidden+`"`) {
			t.Fatalf("nil %s renderer must render nothing, got %q", forbidden, out)
		}
	}
	// the shell's own wrappers are still present
	if !strings.Contains(out, `class="member-nav"`) {
		t.Fatalf("the shell-owned member-nav wrapper must still render")
	}
	if !strings.Contains(out, `class="member-side__panel panel"`) {
		t.Fatalf("the shell-owned side panel wrapper must still render")
	}
}

func TestRenderSubBlockErrorSkipsChild(t *testing.T) {
	cfg := loggedUser(t)
	cfg.HubMenu = func(w io.Writer, active string) error {
		return io.ErrClosedPipe
	}
	out := render(t, cfg)
	if strings.Contains(out, `data-component="member_hub_menu"`) {
		t.Fatalf("erroring HubMenu renderer must contribute nothing")
	}
}

// ---- body slot / member_body ----------------------------------------------

func TestRenderSlotsBodyViaBlockRenderer(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Slots = []Block{"a", "b"}
	cfg.Path = "root"
	cfg.Preview = true
	var gotPaths []string
	var gotPreviews []bool
	cfg.Block = func(w io.Writer, block Block, path string, preview bool) error {
		gotPaths = append(gotPaths, path)
		gotPreviews = append(gotPreviews, preview)
		_, _ = io.WriteString(w, "<p>"+block.(string)+"</p>")
		return nil
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<p>a</p>") || !strings.Contains(out, "<p>b</p>") {
		t.Fatalf("slots.body children must render through Block")
	}
	if len(gotPaths) != 2 || gotPaths[0] != "root/body/0" || gotPaths[1] != "root/body/1" {
		t.Fatalf("child paths = %v, want [root/body/0 root/body/1]", gotPaths)
	}
	for _, p := range gotPreviews {
		if !p {
			t.Fatalf("child preview must be true")
		}
	}
}

func TestRenderMemberBodyFallback(t *testing.T) {
	cfg := loggedUser(t)
	cfg.MemberBody = `<div class="legacy-body">raw</div>`
	out := render(t, cfg)
	// no slots → member_body injected verbatim (the v11 `|raw` contract)
	if !strings.Contains(out, `<div class="legacy-body">raw</div>`) {
		t.Fatalf("member_body fallback must be injected verbatim: %q", out)
	}
}

func TestRenderSlotsBeatMemberBody(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Slots = []Block{"x"}
	cfg.MemberBody = `<div class="legacy-body">raw</div>`
	cfg.Block = func(w io.Writer, _ Block, _ string, _ bool) error {
		_, _ = io.WriteString(w, "<p>x</p>")
		return nil
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<p>x</p>") {
		t.Fatalf("slots must win over member_body")
	}
	if strings.Contains(out, "legacy-body") {
		t.Fatalf("member_body must be ignored when slots.body is non-empty")
	}
}

// ---- escaping (negative cases) --------------------------------------------

func TestRenderEscapesTitle(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.Active = "plays"
	cfg.Props.Title = strPtr(`<script>alert(1)</script>`)
	out := render(t, cfg)
	if strings.Contains(out, "<script>") {
		t.Fatalf("title must be escaped, got raw <script>")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("title must be HTML-escaped")
	}
}

func TestRenderEscapesUserNameAndGroup(t *testing.T) {
	cfg := loggedUser(t)
	cfg.User.UserName = `<img src=x onerror=alert(1)>`
	cfg.User.GroupName = `"><svg onload=alert(2)>`
	out := render(t, cfg)
	if strings.Contains(out, `<img src=x`) || strings.Contains(out, `<svg onload=`) {
		t.Fatalf("user name/group must be escaped: %q", out)
	}
	if !strings.Contains(out, "&lt;img src=x") {
		t.Fatalf("user name must be HTML-escaped")
	}
}

func TestRenderEscapesActiveAttribute(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Props.Active = `x" onmouseover="alert(1)`
	out := render(t, cfg)
	if strings.Contains(out, `onmouseover="`) {
		t.Fatalf("active must be attribute-escaped: %q", out)
	}
	if !strings.Contains(out, `&#34;`) {
		t.Fatalf("expected quote escaping to &#34;")
	}
}

func TestRenderEscapesAuthExtURL(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Routes.UserAuthExternalURL = `https://example.com/a b<script>`
	out := render(t, cfg)
	if strings.Contains(out, `<script>`) {
		t.Fatalf("external auth URL must not inject markup")
	}
}

// ---- legacy aliases --------------------------------------------------------

func TestRenderLegacyActiveAndTitle(t *testing.T) {
	cfg := Config{
		Legacy: Legacy{Active: "plays", Title: strPtr("旧标题"), ShowHub: boolPtr(false)},
		User:   User{UserID: 2, UserName: "旧用户"},
		Routes: DefaultRoutes(),
	}
	out := render(t, cfg)
	if !strings.Contains(out, `data-member-active="plays"`) {
		t.Fatalf("legacy active must be honored")
	}
	if !strings.Contains(out, "旧标题") {
		t.Fatalf("legacy title must be honored")
	}
	if strings.Contains(out, `class="member-hub"`) {
		t.Fatalf("legacy show_hub=false must omit the hub")
	}
}

func TestRenderLegacyMnavAction(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Legacy.MnavAction = "search"
	out := render(t, cfg)
	if !strings.Contains(out, "member-mnav__action--search") {
		t.Fatalf("legacy mnav_action=search must render the search button")
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := loggedUser(t)
	cfg.Now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, loggedUser(t))
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_i18n_key(", "mac_get_user_portrait("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
