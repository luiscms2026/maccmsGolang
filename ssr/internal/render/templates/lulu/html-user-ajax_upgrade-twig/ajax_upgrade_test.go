package ajaxupgrade

import (
	"encoding/json"
	"reflect"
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

func sampleGroups() []Group {
	return []Group{
		{
			ID: 3, Name: "黄金会员", GroupID: 3, GroupName: "黄金会员",
			PointsDay: 100, PointsWeek: 500, PointsMonth: 1500, PointsYear: 8000,
			Price: "每月 1500 金币",
		},
		{
			ID: 4, Name: "钻石会员", GroupID: 4, GroupName: "钻石会员",
			PointsDay: 0, PointsWeek: 1200, PointsMonth: 3000, PointsYear: 20000,
			Price: "每月 3000 金币",
		},
	}
}

// TestRenderFragmentShape asserts the lulu ajax_upgrade output is a pure HTML
// fragment (v11 returns json($html) of the twig fragment, not a full document).
func TestRenderFragmentShape(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	if strings.Contains(got, "<!DOCTYPE") || strings.Contains(got, "<html") {
		t.Errorf("fragment must not render a document shell:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("fragment must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="upgrade-page upgrade-page--embed user-buy-upgrade-panel--upgrade" data-mine-upgrade data-logged="0" data-points="0">`) {
		t.Errorf("outer panel shell missing or wrong attributes:\n%s", got)
	}
	if !strings.Contains(got, `<strong>升级会员</strong>`) {
		t.Errorf("embed head title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>选择时长后使用金币开通</p>`) {
		t.Errorf("embed head copy missing:\n%s", got)
	}
}

// TestRenderGuest asserts the guest state: data-logged="0" and data-points="0"
// (v11 user|default() on a nil user).
func TestRenderGuest(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	if !strings.Contains(got, `data-logged="0"`) {
		t.Errorf("guest data-logged must be 0:\n%s", got)
	}
	if !strings.Contains(got, `data-points="0"`) {
		t.Errorf("guest data-points must be 0:\n%s", got)
	}
}

// TestRenderLoggedIn asserts the signed-in state: data-logged="1" and
// data-points carries the member balance.
func TestRenderLoggedIn(t *testing.T) {
	got := render(t, Page{
		User:   &User{ID: 7, Name: "测试用户", Points: 123},
		Groups: sampleGroups(),
	})

	if !strings.Contains(got, `data-logged="1"`) {
		t.Errorf("member data-logged must be 1:\n%s", got)
	}
	if !strings.Contains(got, `data-points="123"`) {
		t.Errorf("member data-points must carry the balance:\n%s", got)
	}
}

// TestRenderPlansStructure locks the per-group plan grid: each group renders a
// section with data-group-id, the group name heading and the four duration
// cards with the correct data-long/data-tag/data-points/data-name.
func TestRenderPlansStructure(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	for _, gid := range []string{`data-group-id="3"`, `data-group-id="4"`} {
		if !strings.Contains(got, gid) {
			t.Errorf("group section %s missing:\n%s", gid, got)
		}
	}
	if !strings.Contains(got, `<h2 class="upgrade-plan-group__title">黄金会员</h2>`) {
		t.Errorf("first group heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="upgrade-plan-group__title">钻石会员</h2>`) {
		t.Errorf("second group heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="upgrade-plan-grid" role="listbox" aria-label="黄金会员">`) {
		t.Errorf("plan grid aria-label missing:\n%s", got)
	}

	for _, card := range []string{
		`data-long="day"`,
		`data-long="week"`,
		`data-long="month"`,
		`data-long="year"`,
	} {
		if strings.Count(got, card) != 2 {
			t.Errorf("%s must appear once per group (2 groups), got %d:\n%s",
				card, strings.Count(got, card), got)
		}
	}

	// First group (黄金会员): day/week/month/year points.
	for _, want := range []string{
		`data-tag="日卡"`,
		`data-points="100"`,
		`data-points="500"`,
		`data-points="1500"`,
		`data-points="8000"`,
		`data-name="黄金会员"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("first group card detail %s missing:\n%s", want, got)
		}
	}

	// Duration captions + plan tags.
	for _, want := range []string{
		`>24 小时<`,
		`>7 天<`,
		`>30 天<`,
		`>365 天<`,
		`>日卡<`,
		`>周卡<`,
		`>月卡<`,
		`>年卡<`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan caption %s missing:\n%s", want, got)
		}
	}
}

// TestRenderFeaturedFirstGroupOnly asserts v11 `featured: loop.first`: only the
// FIRST group's month card gets the is-default class + 推荐 chip; the second
// group's month card gets neither.
func TestRenderFeaturedFirstGroupOnly(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	if strings.Count(got, `class="upgrade-plan-card is-default"`) != 1 {
		t.Errorf("exactly one month card must be the default, got %d:\n%s",
			strings.Count(got, `class="upgrade-plan-card is-default"`), got)
	}
	if strings.Count(got, `<span class="upgrade-plan-card__chip">推荐</span>`) != 1 {
		t.Errorf("exactly one 推荐 chip must render, got %d:\n%s",
			strings.Count(got, `<span class="upgrade-plan-card__chip">推荐</span>`), got)
	}
	// Both groups' year cards carry the 超值 alt badge.
	if strings.Count(got, `<span class="upgrade-plan-card__chip upgrade-plan-card__chip--alt">超值</span>`) != 2 {
		t.Errorf("both year cards must carry the 超值 badge, got %d:\n%s",
			strings.Count(got, `<span class="upgrade-plan-card__chip upgrade-plan-card__chip--alt">超值</span>`), got)
	}
}

// TestRenderFreePlan asserts the 免费 branch: a zero-points plan renders 免费
// with no unit, while positive-points plans render the number + 金币 unit.
func TestRenderFreePlan(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	// 钻石会员 day card has points_day=0 -> 免费.
	if strings.Count(got, `<strong>免费</strong>`) != 1 {
		t.Errorf("exactly one 免费 card must render, got %d:\n%s",
			strings.Count(got, `<strong>免费</strong>`), got)
	}
	if !strings.Contains(got, `<span class="upgrade-plan-card__unit">金币</span>`) {
		t.Errorf("positive-points unit missing:\n%s", got)
	}
	// The free card must not render its points number next to a unit.
	if strings.Contains(got, `<strong>0</strong>`) {
		t.Errorf("free card must not render the 0 number:\n%s", got)
	}
}

// TestRenderEmptyState locks the no-group branch: the neutral empty state
// renders and the submit button + validation element are omitted.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<div class="vv-page-state vv-page-state--neutral">`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="vv-page-state__title">暂无可购买的会员套餐</p>`) {
		t.Errorf("empty state title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="vv-page-state__description">请联系管理员在后台启用付费会员组并设置价格</p>`) {
		t.Errorf("empty state description missing:\n%s", got)
	}
	if strings.Contains(got, "upgrade-plan-group") {
		t.Errorf("empty state must not render plan groups:\n%s", got)
	}
	if strings.Contains(got, "data-mine-upgrade-submit") {
		t.Errorf("empty state must not render the submit button:\n%s", got)
	}
	if strings.Contains(got, "upgrade-page__validation") {
		t.Errorf("empty state must not render the validation element:\n%s", got)
	}
}

// TestRenderSubmitPresent asserts the submit button + hidden validation element
// render only when groups exist.
func TestRenderSubmitPresent(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	if !strings.Contains(got, `<button type="button" class="upgrade-page__submit k-btn k-btn--primary" data-mine-upgrade-submit>升级会员</button>`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="upgrade-page__validation" data-mine-upgrade-msg hidden></p>`) {
		t.Errorf("validation element missing:\n%s", got)
	}
}

// TestRenderEscapesGroupName is the XSS counter-example: a group name carrying
// markup and quotes must be escaped in every context (heading text, grid
// aria-label, card data-name) without emitting raw markup.
func TestRenderEscapesGroupName(t *testing.T) {
	got := render(t, Page{Groups: []Group{{
		GroupID: 9, GroupName: `<script>alert(1)</script>"会员'`,
		PointsDay: 100, PointsWeek: 500, PointsMonth: 1500, PointsYear: 8000,
	}}})

	if strings.Contains(got, "<script") {
		t.Errorf("group name with <script> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped group name missing from output:\n%s", got)
	}
	// The data-name attribute must be HTML-attribute escaped (the double quote
	// becomes &#34;) so it cannot break out of the attribute.
	if !strings.Contains(got, `data-name="&lt;script&gt;alert(1)&lt;/script&gt;&#34;会员&#39;"`) {
		t.Errorf("attribute-escaped data-name missing:\n%s", got)
	}
}

// TestRenderIcons locks the two icon.twig includes: the crownSolid badge at
// size 14 / stroke 0 and the check mark at size 12 / default stroke.
func TestRenderIcons(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="0" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path fill="currentColor" stroke="none" d="M12 2.25 8.8 7.1 3.25 5 4.9 16.5h14.2l1.65-11.5-5.55 2.1L12 2.25z"/><path fill="currentColor" stroke="none" d="M5.75 18.25h12.5v2.75H5.75v-2.75z"/></svg>`) {
		t.Errorf("crownSolid badge (14px, stroke 0) missing:\n%s", got)
	}
	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12.5 4.5 4.5L19 7"/></svg>`) {
		t.Errorf("check mark (12px, default stroke) missing:\n%s", got)
	}
}

// TestI18nDefaults locks the zh-Hans default labels and the override fields.
func TestI18nDefaults(t *testing.T) {
	got := render(t, Page{Groups: sampleGroups()})

	if !strings.Contains(got, "升级会员") || !strings.Contains(got, "金币") {
		t.Errorf("zh-Hans defaults missing:\n%s", got)
	}

	over := render(t, Page{
		UnlockUpgrade: "Upgrade membership",
		MemberPoints:  "Points",
		Groups:        sampleGroups(),
	})
	if !strings.Contains(over, "Upgrade membership") || !strings.Contains(over, "Points") {
		t.Errorf("i18n overrides missing:\n%s", over)
	}
	if strings.Contains(over, "升级会员") {
		t.Errorf("default label must not leak when overridden:\n%s", over)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu ajax_upgrade fragment: field names, and that it round-trips
// losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		UnlockUpgrade: "升级会员",
		MemberPoints:  "金币",
		User:          &User{ID: 7, Name: "测试用户", Points: 123},
		Groups: []Group{{
			ID: 3, Name: "黄金会员", GroupID: 3, GroupName: "黄金会员",
			PointsDay: 100, PointsWeek: 500, PointsMonth: 1500, PointsYear: 8000,
			Price: "每月 1500 金币",
		}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"unlock_upgrade":"升级会员"`,
		`"member_points":"金币"`,
		`"user":{"id":7,"name":"测试用户","points":123}`,
		`"groups":[{"id":3,"name":"黄金会员","group_id":3,"group_name":"黄金会员"`,
		`"points_day":100`,
		`"points_month":1500`,
		`"points_year":8000`,
		`"price":"每月 1500 金币"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty).
	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestGIDGNameFallbacks locks the group_id/group_name fallback to id/name.
func TestGIDGNameFallbacks(t *testing.T) {
	g := Group{ID: 5, Name: "回退名称"}
	if g.GID() != 5 {
		t.Errorf("GID() fallback = %d, want 5", g.GID())
	}
	if g.GName() != "回退名称" {
		t.Errorf("GName() fallback = %q, want 回退名称", g.GName())
	}

	pref := Group{ID: 5, Name: "旧名", GroupID: 9, GroupName: "新名"}
	if pref.GID() != 9 {
		t.Errorf("GID() must prefer group_id, got %d", pref.GID())
	}
	if pref.GName() != "新名" {
		t.Errorf("GName() must prefer group_name, got %q", pref.GName())
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-user-ajax_upgrade-twig/*.
func TestTemplateName(t *testing.T) {
	if ajaxUpgradeTmpl.Lookup("ajax_upgrade.html") == nil {
		t.Errorf("Lookup(ajax_upgrade.html) is nil")
	}
}
