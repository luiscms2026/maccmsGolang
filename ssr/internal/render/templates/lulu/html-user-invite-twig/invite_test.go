package invite

import (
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

// sampleInvitee returns a fully-populated level-1 downline for positive tests.
func sampleInvitee() Invitee {
	return Invitee{
		ID:          101,
		Name:        "下线一号",
		UserName:    "昵称一号",
		InviteCount: 7,
		SubCount:    2,
		CreatedAt:   "2026-12-01 10:00:00",
	}
}

// TestRenderNoJSFirstScreen asserts the invite page is a standalone HTML
// document whose title, page bar, invite card (kicker/code/UID link/code link),
// stats head and downline list all render server-side without any <script>
// dependency, and that the chevronL back icon is emitted.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Keywords:    "邀请,会员",
		InviteCode:  "ABC123",
		UserID:      42,
		Total:       2,
		InviteCount: 2,
		Invitees: []Invitee{
			sampleInvitee(),
			{ID: 102, Name: "下线二号", InviteCount: 0, SubCount: 0, CreatedAt: "2026-12-02 11:00:00"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<title>邀请好友 - 噜噜视频</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="邀请,会员">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}

	if !strings.Contains(got, `<div class="k-page k-invite" data-k-invite>`) {
		t.Errorf("k-page k-invite wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back button missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="m15 18-6-6 6-6"/>`) {
		t.Errorf("chevronL icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">邀请好友</span>`) {
		t.Errorf("page bar title missing:\n%s", got)
	}

	if !strings.Contains(got, `<p class="k-invite__kicker">我的推广信息</p>`) {
		t.Errorf("kicker missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="k-invite__code" data-k-invite-code>ABC123</strong>`) {
		t.Errorf("invite code missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/reg?uid=42"`) {
		t.Errorf("UID invite link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-invite-uid-link`) {
		t.Errorf("UID link marker missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/reg?invite_code=ABC123"`) {
		t.Errorf("code invite link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-invite-code-link`) {
		t.Errorf("code link marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-invite-gen hidden`) {
		t.Errorf("generate button must be hidden when a code exists (v11 hides it):\n%s", got)
	}
	if strings.Contains(got, `data-k-invite-code-block hidden`) {
		t.Errorf("code-link block must not be hidden when a code exists:\n%s", got)
	}

	if !strings.Contains(got, `<strong data-k-invite-total>2</strong>`) {
		t.Errorf("stats total missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>下线一号</strong>`) {
		t.Errorf("downline name missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>UID 101</em>`) {
		t.Errorf("downline UID missing:\n%s", got)
	}
	if !strings.Contains(got, `<time class="k-invite__time">2026-12-01 10:00:00</time>`) {
		t.Errorf("downline time missing:\n%s", got)
	}
	if !strings.Contains(got, "邀请 7") || !strings.Contains(got, "二级 2") {
		t.Errorf("downline invite/sub counts missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts the invite code and downline names are
// escaped in their distinct contexts (strong text, href attribute, anchor text,
// list <strong>) so a malicious code or name cannot inject markup, and unsafe
// URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		InviteCode: `ABC<script>alert(1)</script>`,
		UserID:     42,
		Invitees: []Invitee{{
			ID:   1,
			Name: `危险 <b>下线</b> & 同伙`,
		}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	// The code strong and the downline <strong> are two distinct escaping
	// contexts; assert each independently.
	if !strings.Contains(got, `<strong class="k-invite__code" data-k-invite-code>ABC&lt;script&gt;alert(1)&lt;/script&gt;</strong>`) {
		t.Errorf("escaped invite code missing from <strong>:\n%s", got)
	}
	if strings.Contains(got, "ABC<script>alert(1)</script>") {
		t.Errorf("raw invite code markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "<strong>危险 &lt;b&gt;下线&lt;/b&gt; &amp; 同伙</strong>") {
		t.Errorf("escaped downline name missing from <strong>:\n%s", got)
	}
	if strings.Contains(got, "<strong>危险 <b>下线</b>") {
		t.Errorf("raw downline name markup was not escaped:\n%s", got)
	}

	// The code link must carry the (escaped) code in both href and text, and
	// never leak raw markup into the attribute.
	if !strings.Contains(got, `data-k-invite-code-link`) {
		t.Errorf("code link marker missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/reg?invite_code=`) {
		t.Errorf("code link href missing:\n%s", got)
	}
	if strings.Contains(got, `href="/user/reg?invite_code=ABC<script`) {
		t.Errorf("raw code markup leaked into href:\n%s", got)
	}
}

// TestRenderNoCode asserts the empty-code branch: the code renders the "—"
// em dash, the generate button is visible, the code-link block is hidden and
// its link falls back to "#".
func TestRenderNoCode(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", UserID: 7})

	if !strings.Contains(got, `<strong class="k-invite__code" data-k-invite-code>—</strong>`) {
		t.Errorf("empty code must render the em dash:\n%s", got)
	}
	if !strings.Contains(got, `data-k-invite-gen`) {
		t.Errorf("generate button missing:\n%s", got)
	}
	if strings.Contains(got, "data-k-invite-gen hidden") {
		t.Errorf("generate button must be visible when no code exists:\n%s", got)
	}
	if !strings.Contains(got, "data-k-invite-code-block hidden") {
		t.Errorf("code-link block must be hidden when no code exists:\n%s", got)
	}
	if !strings.Contains(got, `data-k-invite-code-link href="#"`) {
		t.Errorf("empty code-link must fall back to \"#\":\n%s", got)
	}
	if !strings.Contains(got, `href="/user/reg?uid=7"`) {
		t.Errorf("UID link must render even without a code:\n%s", got)
	}
}

// TestRenderEmptyState asserts the no-downline branch renders the empty
// placeholder and no list leaks.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", InviteCode: "X", UserID: 3})

	if !strings.Contains(got, `<strong data-k-invite-total>0</strong>`) {
		t.Errorf("empty stats total must be 0:\n%s", got)
	}
	if !strings.Contains(got, `<p>暂时还没有邀请人，快发起邀请吧</p>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `class="k-invite__list"`) {
		t.Errorf("empty page must not render the downline list:\n%s", got)
	}
	if strings.Contains(got, `class="k-invite__item"`) {
		t.Errorf("empty page must not render a downline item:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderTotalFallback asserts the v11 total fallback: when invitees.total
// is 0, the stats head shows summary.milestone.invite_count instead.
func TestRenderTotalFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Total:       0,
		InviteCount: 5,
	})

	if !strings.Contains(got, `<strong data-k-invite-total>5</strong>`) {
		t.Errorf("total must fall back to invite_count when 0:\n%s", got)
	}
}

// TestRenderUIDFallback asserts the downline UID label falls back to an empty
// suffix (rendering the literal "UID " prefix) when the row has no id.
func TestRenderUIDFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Invitees: []Invitee{{Name: "无ID下线", UserName: "昵称", CreatedAt: "2026-12-01 00:00:00"}},
	})

	if !strings.Contains(got, `<strong>无ID下线</strong>`) {
		t.Errorf("downline name missing:\n%s", got)
	}
	if strings.Contains(got, "<em>UID 0</em>") {
		t.Errorf("zero id must not render as UID 0:\n%s", got)
	}
}

// TestRenderNameFallback asserts the downline display-name chain
// name → user_name → "—".
func TestRenderNameFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Invitees: []Invitee{
			{ID: 1, UserName: "只有昵称"},
			{ID: 2},
		},
	})

	if !strings.Contains(got, `<strong>只有昵称</strong>`) {
		t.Errorf("user_name fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>—</strong>`) {
		t.Errorf("em-dash fallback missing:\n%s", got)
	}
}

// TestRenderTrimCode asserts the invite code is trimmed before display, matching
// v11's `|trim`, so surrounding whitespace never reaches the markup.
func TestRenderTrimCode(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", InviteCode: "  CODE9  ", UserID: 1})

	if !strings.Contains(got, `<strong class="k-invite__code" data-k-invite-code>CODE9</strong>`) {
		t.Errorf("code must be trimmed:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/reg?invite_code=CODE9"`) {
		t.Errorf("code link must use the trimmed code:\n%s", got)
	}
}
