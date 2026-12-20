package usercheckin

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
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

// TestRenderGuestFirstScreen asserts the default theme 每日签到 page renders a
// standalone no-JS document for a guest: hero shows 0 points + default avatar,
// the milestone guest message is visible, the milestone grid is hidden, the CTA
// is the guest 登录后签到 link, and the guest daily rule is rendered.
func TestRenderGuestFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Nav:      []page.Item{{Title: "登录", URL: "/user/login"}},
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
	if !strings.Contains(got, `<title>每日签到 - 会员中心 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-checkin-wrap user-checkin-page"`) {
		t.Errorf("body class missing:\n%s", got)
	}
	if !strings.Contains(got, `id="mac-user-checkin-root"`) {
		t.Errorf("root id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-url-get-sign-info="/api/sign/info"`) {
		t.Errorf("sign info endpoint attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-url-daily-sign="/api/sign/checkin"`) {
		t.Errorf("daily sign endpoint attribute missing:\n%s", got)
	}

	// Guest hero: default avatar + 0 points.
	if !strings.Contains(got, `src="/theme/default/images/member/touxiang.png"`) {
		t.Errorf("default hero avatar missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="uc-hero__num">0</span>`) {
		t.Errorf("guest hero points must be 0:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="uc-streak__num" id="mac-checkin-serial">0</strong>`) {
		t.Errorf("guest streak must be 0:\n%s", got)
	}

	// Guest milestone message visible, grid hidden.
	if !strings.Contains(got, `id="mac-checkin-milestones-guest" data-lang="user_checkin_milestones_login">登录后查看签到里程碑</p>`) {
		t.Errorf("guest milestone message missing or not visible:\n%s", got)
	}
	if !strings.Contains(got, `id="mac-checkin-milestones-root" hidden`) {
		t.Errorf("guest milestone grid must be hidden:\n%s", got)
	}

	// Guest CTA.
	if !strings.Contains(got, `id="mac-checkin-cta-login" role="button" data-url-login="/user/login"`) {
		t.Errorf("guest CTA missing:\n%s", got)
	}
	if !strings.Contains(got, "登录后签到") {
		t.Errorf("guest CTA label missing:\n%s", got)
	}

	// Guest rule list: no signed-in daily rule, but the guest rule and the
	// fixed rules are present.
	if !strings.Contains(got, "每日签到可获得金币；连续签到可领取对应阶梯奖励。") {
		t.Errorf("guest daily rule missing:\n%s", got)
	}
	if strings.Contains(got, "每日签到自动获得") {
		t.Errorf("guest page must not render the member daily rule:\n%s", got)
	}
	if !strings.Contains(got, "若中断签到，连续天数将重新计算。") {
		t.Errorf("reset rule missing:\n%s", got)
	}
	if !strings.Contains(got, "本活动解释权归平台所有。") {
		t.Errorf("final rule missing:\n%s", got)
	}

	// Guest page must not render a logout link.
	if strings.Contains(got, "退出账号") {
		t.Errorf("guest page must not render a logout link:\n%s", got)
	}
}

// TestRenderMemberFirstScreen asserts a signed-in member renders the streak,
// milestone grid (visible), claim buttons, the member daily rule and the
// 今日签到 CTA button.
func TestRenderMemberFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		User:     &Member{Portrait: "/uploads/portrait/a.png", Points: 128},
		Sign: &SignInfo{
			SignedToday:   false,
			SerialDays:    2,
			CheckinPoints: 5,
			Milestones: []Milestone{
				{ID: 1, Name: "连签3天", Days: 3, Points: 10, Claimed: false, Claimable: false},
				{ID: 2, Name: "连签7天", Days: 7, Points: 30, Claimed: false, Claimable: true},
				{ID: 3, Name: "连签15天", Days: 15, Points: 80, Claimed: true, Claimable: false},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	// Member hero: portrait + balance.
	if !strings.Contains(got, `src="/uploads/portrait/a.png"`) {
		t.Errorf("member hero portrait missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="uc-hero__num">128</span>`) {
		t.Errorf("member hero points missing:\n%s", got)
	}

	// Streak.
	if !strings.Contains(got, `<strong class="uc-streak__num" id="mac-checkin-serial">2</strong>`) {
		t.Errorf("member streak missing:\n%s", got)
	}

	// Member milestone message hidden, grid visible.
	if !strings.Contains(got, `id="mac-checkin-milestones-guest" data-lang="user_checkin_milestones_login" hidden`) {
		t.Errorf("member milestone message must be hidden:\n%s", got)
	}
	if strings.Contains(got, `id="mac-checkin-milestones-root" hidden`) {
		t.Errorf("member milestone grid must be visible:\n%s", got)
	}

	// Milestone statuses.
	if !strings.Contains(got, `class="uc-mile uc-mile--status-0" data-milestone-id="1"`) {
		t.Errorf("locked milestone status-0 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="uc-mile uc-mile--status-1" data-milestone-id="2"`) {
		t.Errorf("claimable milestone status-1 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="uc-mile uc-mile--status-2" data-milestone-id="3"`) {
		t.Errorf("claimed milestone status-2 missing:\n%s", got)
	}

	// Claim button only for claimable milestone.
	if !strings.Contains(got, `<button type="button" class="uc-mile__claim" data-milestone-id="2" data-lang="user_checkin_milestone_claim">领取</button>`) {
		t.Errorf("claim button missing for claimable milestone:\n%s", got)
	}
	if !strings.Contains(got, `<span class="uc-mile__claimed-label" data-lang="user_checkin_milestone_claimed">已领取</span>`) {
		t.Errorf("claimed label missing for claimed milestone:\n%s", got)
	}

	// Member CTA (not signed today).
	if !strings.Contains(got, `<button type="button" id="mac-checkin-cta-btn" class="uc-cta uc-cta--guest" data-lang="user_checkin_btn_sign">今日签到</button>`) {
		t.Errorf("member 今日签到 CTA missing:\n%s", got)
	}

	// Member daily rule with points.
	if !strings.Contains(got, `<span data-lang="ui_319efd55a9">每日签到自动获得</span> 5 <span data-lang="ui_dc0bb28bf7">个金币；连续签到可领取对应阶梯奖励。</span>`) {
		t.Errorf("member daily rule missing:\n%s", got)
	}

	// Cycle rule (max days = 15).
	if !strings.Contains(got, `<span data-lang="ui_7b02185dcc">一个周期为</span> 15 <span data-lang="ui_f074145fd7">天，第</span> 16 <span data-lang="ui_2aa8c34257">天起从第 1 天重新计数。</span>`) {
		t.Errorf("cycle rule missing or wrong:\n%s", got)
	}

	// Logout link for member.
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("member logout link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("mobile back-to-member-center link missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts milestone name, nav labels, site name and
// title are escaped once by html/template, and unsafe URL schemes in the
// dynamic portrait src are neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `默认 <站> & "名"`,
		Title:    `合成 <标题> "签到" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
		},
		User: &Member{Portrait: "javascript:alert(1)", Points: 7},
		Sign: &SignInfo{
			SerialDays:    1,
			CheckinPoints: 5,
			Milestones: []Milestone{
				{ID: 1, Name: `<script>alert("xss")</script>`, Days: 99, Points: 10, Claimed: true},
			},
		},
	})

	if strings.Contains(got, "<script>alert") {
		t.Errorf("milestone name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;") {
		t.Errorf("escaped milestone name missing:\n%s", got)
	}
	if strings.Contains(got, "<b>资料</b>") {
		t.Errorf("embedded nav markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe portrait URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe portrait URL not neutralized:\n%s", got)
	}

	const escapedTitle = "合成 &lt;标题&gt; &#34;签到&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
}

// TestRenderMilestoneAriaAndLangVars asserts the claimed milestone renders the
// aria-label, data-aria-label and data-lang-vars attributes, and that the JSON
// payload quotes are escaped in the attribute context.
func TestRenderMilestoneAriaAndLangVars(t *testing.T) {
	got := render(t, Page{
		Sign: &SignInfo{
			Milestones: []Milestone{
				{ID: 3, Name: "连签15天", Days: 15, Points: 80, Claimed: true},
			},
		},
	})

	if !strings.Contains(got, `aria-label="连签15天 已领取"`) {
		t.Errorf("claimed milestone aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `data-aria-label="user_checkin_claimed_of"`) {
		t.Errorf("claimed milestone data-aria-label missing:\n%s", got)
	}
	// json.Marshal → {"name":"连签15天"}, html/template escapes " → &#34;.
	if !strings.Contains(got, `data-lang-vars="{&#34;name&#34;:&#34;连签15天&#34;}"`) {
		t.Errorf("claimed milestone data-lang-vars missing or mis-escaped:\n%s", got)
	}
}

// TestRenderCaptionSplit locks the v11 name|split(days) caption highlight: a
// name embedding the day number renders prefix + <span>day</span> + suffix,
// while a name without the number renders verbatim.
func TestRenderCaptionSplit(t *testing.T) {
	got := render(t, Page{
		Sign: &SignInfo{
			Milestones: []Milestone{
				{ID: 1, Name: "连签3天", Days: 3, Points: 10},
				{ID: 2, Name: "周年礼", Days: 30, Points: 50},
			},
		},
	})

	if !strings.Contains(got, `连签<span class="uc-mile__caption-num">3</span>天`) {
		t.Errorf("split caption highlight missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="uc-mile__caption">周年礼</div>`) {
		t.Errorf("non-split caption must render verbatim:\n%s", got)
	}
}

// TestRenderSignedTodayButton asserts the CTA button reflects the signed_today
// state: disabled + 今日已签到 when already signed, 今日签到 otherwise.
func TestRenderSignedTodayButton(t *testing.T) {
	signed := render(t, Page{
		Sign: &SignInfo{SignedToday: true},
	})
	if !strings.Contains(signed, `<button type="button" id="mac-checkin-cta-btn" class="uc-cta uc-cta--done" disabled data-lang="ui_8a99351a34">今日已签到</button>`) {
		t.Errorf("signed-today CTA missing or wrong:\n%s", signed)
	}

	open := render(t, Page{
		Sign: &SignInfo{SignedToday: false},
	})
	if !strings.Contains(open, `<button type="button" id="mac-checkin-cta-btn" class="uc-cta uc-cta--guest" data-lang="user_checkin_btn_sign">今日签到</button>`) {
		t.Errorf("open CTA missing or wrong:\n%s", open)
	}
}

// TestRenderNextHint asserts the streak hint shows the gap and points of the
// next milestone only when one exists.
func TestRenderNextHint(t *testing.T) {
	got := render(t, Page{
		Sign: &SignInfo{
			SerialDays: 2,
			Milestones: []Milestone{
				{ID: 1, Name: "连签3天", Days: 3, Points: 10},
			},
		},
	})
	if !strings.Contains(got, `<span class="uc-streak__hint-num">1</span><span data-lang="ui_abd58cdde6">天可领取</span><span class="uc-streak__hint-num">10</span>`) {
		t.Errorf("next-milestone hint missing:\n%s", got)
	}

	// No milestone beyond the streak → empty hint.
	none := render(t, Page{
		Sign: &SignInfo{SerialDays: 7},
	})
	if !strings.Contains(none, `<p class="uc-streak__hint" id="mac-checkin-next-hint">`) {
		t.Errorf("empty hint element missing:\n%s", none)
	}
	if strings.Contains(none, "再连续签到") {
		t.Errorf("hint text must be absent when no next milestone:\n%s", none)
	}
}

// TestRenderRulesCycle asserts the cycle rule is omitted when there are no
// milestones.
func TestRenderRulesCycle(t *testing.T) {
	got := render(t, Page{
		Sign: &SignInfo{SerialDays: 1},
	})
	if strings.Contains(got, "一个周期为") {
		t.Errorf("cycle rule must be omitted without milestones:\n%s", got)
	}

	with := render(t, Page{
		Sign: &SignInfo{Milestones: []Milestone{{ID: 1, Name: "连签3天", Days: 3, Points: 10}}},
	})
	if !strings.Contains(with, "一个周期为") {
		t.Errorf("cycle rule missing when milestones exist:\n%s", with)
	}
}

// TestMilestoneStatus locks the v11 _status mapping.
func TestMilestoneStatus(t *testing.T) {
	cases := []struct {
		m    Milestone
		want int
	}{
		{Milestone{}, 0},
		{Milestone{Claimable: true}, 1},
		{Milestone{Claimed: true}, 2},
		{Milestone{Claimed: true, Claimable: true}, 2}, // claimed wins
	}
	for _, c := range cases {
		if got := c.m.Status(); got != c.want {
			t.Errorf("Status(%+v) = %d, want %d", c.m, got, c.want)
		}
	}
}

// TestCaptionParts locks the name|split(days) helper behaviour.
func TestCaptionParts(t *testing.T) {
	m := Milestone{Name: "连签3天", Days: 3}
	if !m.CaptionSplits() {
		t.Errorf("CaptionSplits = false, want true for 连签3天/3")
	}
	if m.CaptionBefore() != "连签" || m.CaptionAfter() != "天" {
		t.Errorf("caption parts = %q/%q, want 连签/天", m.CaptionBefore(), m.CaptionAfter())
	}

	// No embedded number → no split.
	no := Milestone{Name: "周年礼", Days: 30}
	if no.CaptionSplits() {
		t.Errorf("CaptionSplits = true, want false for 周年礼/30")
	}
	// Day number appears more than once → no split (v11 length != 2).
	multi := Milestone{Name: "3连签3天", Days: 3}
	if multi.CaptionSplits() {
		t.Errorf("CaptionSplits = true, want false for 3连签3天/3")
	}
	// Empty name → no split.
	if (Milestone{Name: "", Days: 3}).CaptionSplits() {
		t.Errorf("empty name must not split")
	}
}

// TestNextMilestoneAndGap locks the next-milestone derivation.
func TestNextMilestoneAndGap(t *testing.T) {
	p := Page{Sign: &SignInfo{
		SerialDays: 2,
		Milestones: []Milestone{
			{ID: 1, Name: "连签3天", Days: 3, Points: 10},
			{ID: 2, Name: "连签7天", Days: 7, Points: 30},
		},
	}}
	if n := p.NextMilestone(); n == nil || n.ID != 1 {
		t.Errorf("NextMilestone = %+v, want id 1", n)
	}
	if p.NextGap() != 1 {
		t.Errorf("NextGap = %d, want 1", p.NextGap())
	}

	// All milestones reached → no next.
	all := Page{Sign: &SignInfo{SerialDays: 7, Milestones: p.Sign.Milestones}}
	if all.NextMilestone() != nil {
		t.Errorf("NextMilestone must be nil when streak reached all")
	}
	if all.NextGap() != 0 {
		t.Errorf("NextGap = %d, want 0", all.NextGap())
	}
}

// TestMaxMilestoneDaysAndCycleResetDay locks the rules cycle helpers.
func TestMaxMilestoneDaysAndCycleResetDay(t *testing.T) {
	p := Page{Sign: &SignInfo{Milestones: []Milestone{
		{Name: "连签3天", Days: 3},
		{Name: "连签7天", Days: 7},
		{Name: "连签15天", Days: 15},
	}}}
	if p.MaxMilestoneDays() != 15 {
		t.Errorf("MaxMilestoneDays = %d, want 15", p.MaxMilestoneDays())
	}
	if p.CycleResetDay() != 16 {
		t.Errorf("CycleResetDay = %d, want 16", p.CycleResetDay())
	}

	var empty Page
	if empty.MaxMilestoneDays() != 0 {
		t.Errorf("empty MaxMilestoneDays = %d, want 0", empty.MaxMilestoneDays())
	}
	if empty.CycleResetDay() != 1 {
		t.Errorf("empty CycleResetDay = %d, want 1", empty.CycleResetDay())
	}
}

// TestMilestoneBands locks the v11 batch(3) grouping.
func TestMilestoneBands(t *testing.T) {
	ms := []Milestone{
		{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}, {ID: 5}, {ID: 6}, {ID: 7},
	}
	p := Page{Sign: &SignInfo{Milestones: ms}}
	bands := p.MilestoneBands()
	if len(bands) != 3 {
		t.Fatalf("MilestoneBands = %d bands, want 3", len(bands))
	}
	if len(bands[0]) != 3 || len(bands[1]) != 3 || len(bands[2]) != 1 {
		t.Errorf("band sizes = %d/%d/%d, want 3/3/1", len(bands[0]), len(bands[1]), len(bands[2]))
	}
	if bands[2][0].ID != 7 {
		t.Errorf("last band first ID = %d, want 7", bands[2][0].ID)
	}

	var empty Page
	if empty.MilestoneBands() != nil {
		t.Errorf("empty MilestoneBands = %v, want nil", empty.MilestoneBands())
	}
}

// TestDocumentTitle locks the resolved <title> composition.
func TestDocumentTitle(t *testing.T) {
	p := Page{SiteName: "默认站"}
	if got := p.DocumentTitle(); got != "每日签到 - 会员中心 - 默认站" {
		t.Errorf("DocumentTitle = %q, want full composition", got)
	}
	p.Title = "自定义标题"
	if got := p.DocumentTitle(); got != "自定义标题" {
		t.Errorf("DocumentTitle = %q, want explicit title", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for GET /user/checkin, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站",
		Title:    "每日签到 - 会员中心 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		User:     &Member{Portrait: "/uploads/portrait/a.png", Points: 128},
		Sign: &SignInfo{
			SignedToday:   false,
			SerialDays:    2,
			CheckinPoints: 5,
			Milestones: []Milestone{
				{ID: 1, Name: "连签3天", Days: 3, Points: 10, Claimed: false, Claimable: true},
			},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"每日签到 - 会员中心 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"user":{"portrait":"/uploads/portrait/a.png","points":128},"sign":{"signed_today":false,"serial_days":2,"checkin_points":5,"milestones":[{"id":1,"name":"连签3天","days":3,"points":10,"claimed":false,"claimable":true}]}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestSignInfoMirrorsReadModel locks the SignInfo field set to the v11
// SignInService::info() subset the page renders.
func TestSignInfoMirrorsReadModel(t *testing.T) {
	s := SignInfo{SignedToday: true, SerialDays: 3, CheckinPoints: 5}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"signed_today":true,"serial_days":3,"checkin_points":5}`
	if string(b) != want {
		t.Errorf("SignInfo marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestMilestoneMirrorsReadModel locks the Milestone field set to the v11
// milestoneStatuses() subset the page renders.
func TestMilestoneMirrorsReadModel(t *testing.T) {
	m := Milestone{ID: 7, Name: "连签7天", Days: 7, Points: 30, Claimed: true, Claimable: false}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"name":"连签7天","days":7,"points":30,"claimed":true,"claimable":false}`
	if string(b) != want {
		t.Errorf("Milestone marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if templates.Lookup("checkin.html") == nil {
		t.Errorf("Lookup(%q) is nil", "checkin.html")
	}
}
