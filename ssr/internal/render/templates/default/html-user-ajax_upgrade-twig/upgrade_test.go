package ajaxupgrade

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, f Fragment) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, f); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func sampleGroup() Group {
	return Group{
		ID:          3,
		Name:        "黄金会员",
		GroupID:     3,
		GroupName:   "黄金会员",
		PointsDay:   30,
		PointsWeek:  180,
		PointsMonth: 600,
		PointsYear:  5800,
		Price:       "600金币/月",
	}
}

// TestRenderAjaxUpgradeFragment locks the fragment shape: two stylesheet links,
// the .ajax-upgrade-pop wrapper with data-is-login, the shared upgrade panel
// shell (hero, metrics, plans form, coupon mount, submit control) and the v11
// trade-upgrade-api.js script tag. It is a fragment, not a standalone document.
func TestRenderAjaxUpgradeFragment(t *testing.T) {
	got := render(t, Fragment{})

	if strings.HasPrefix(got, "<!DOCTYPE html>") || strings.HasPrefix(got, "<html") {
		t.Errorf("fragment must not be a standalone document:\n%s", got)
	}
	// v11 asset() CSS resolution for the built-in default pack.
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/default/asset/css/user-buy.css">`) {
		t.Errorf("user-buy.css link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/default/asset/css/user-upgrade.css">`) {
		t.Errorf("user-upgrade.css link missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="ajax-upgrade-pop" data-is-login="0">`) {
		t.Errorf("ajax-upgrade-pop wrapper (guest) missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-buy-upgrade-panel user-buy-upgrade-panel--upgrade">`) {
		t.Errorf("upgrade panel shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<form action="" method="post" name="form3" id="form3">`) {
		t.Errorf("upgrade form missing:\n%s", got)
	}
	if !strings.Contains(got, `<div id="mac-user-seckill" class="mac-user-seckill" data-mount="buy-upgrade" hidden>`) {
		t.Errorf("seckill mount point missing:\n%s", got)
	}
	if !strings.Contains(got, `<div id="mac-user-coupon-panel-vip" class="mac-user-coupon-panel" data-scene="vip" data-mount="buy-upgrade" hidden>`) {
		t.Errorf("coupon mount point missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="submit-vip" role="button" tabindex="0"><span data-lang="string_submit">确认</span></div>`) {
		t.Errorf("submit control missing:\n%s", got)
	}
	// The v11 script is a trusted static asset reference and stays exactly once.
	if !strings.Contains(got, `<script src="/theme/default/js/trade-upgrade-api.js"></script>`) {
		t.Errorf("trade-upgrade-api.js script missing:\n%s", got)
	}
	if strings.Count(got, "<script") != 1 {
		t.Errorf("fragment must contain exactly one (static) script tag, got:\n%s", got)
	}
}

// TestRenderDataIsLogin locks the v11 data-is-login branch: the wrapper emits
// "1" only when the optional user envelope is present.
func TestRenderDataIsLogin(t *testing.T) {
	if got := render(t, Fragment{}); !strings.Contains(got, `data-is-login="0"`) {
		t.Errorf("guest must render data-is-login=\"0\":\n%s", got)
	}
	if got := render(t, Fragment{User: &User{ID: 7, Name: "会员甲"}}); !strings.Contains(got, `data-is-login="1"`) {
		t.Errorf("member must render data-is-login=\"1\":\n%s", got)
	}
}

// TestRenderGroupsEscaped locks the group list: each group renders its id/name,
// four plan cards (day/week/month/year) with the v11 data attributes, the first
// group's month card is marked select-vip, and the group name is escaped.
func TestRenderGroupsEscaped(t *testing.T) {
	got := render(t, Fragment{
		Groups: []Group{sampleGroup()},
	})

	if !strings.Contains(got, `<div class="group-block" data-group-id="3">`) {
		t.Errorf("group-block data-group-id missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="group-vip-chip__text">黄金会员</span>`) {
		t.Errorf("group name chip missing:\n%s", got)
	}
	// Four plan cards with v11 data-long values and points.
	for _, want := range []string{
		`data-points="30" data-long="day"`,
		`data-points="180" data-long="week"`,
		`data-points="600" data-long="month"`,
		`data-points="5800" data-long="year"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan card %q missing:\n%s", want, got)
		}
	}
	// First group's month card gets the v11 loop.first select-vip marker.
	if !strings.Contains(got, `data-index="2" class="shengji-item select-vip">`) {
		t.Errorf("first group month card select-vip marker missing:\n%s", got)
	}
	// Paid cards render the points + 金币 unit.
	if !strings.Contains(got, `<span class="point-money">30<span data-lang="string_jf" class="point-money__unit">金币</span></span>`) {
		t.Errorf("day points card missing:\n%s", got)
	}
}

// TestRenderGroupSelectVipOnlyFirst locks loop.first: only the first group's
// month card carries select-vip, subsequent groups do not.
func TestRenderGroupSelectVipOnlyFirst(t *testing.T) {
	got := render(t, Fragment{
		Groups: []Group{
			{GroupID: 3, GroupName: "黄金会员", PointsMonth: 600},
			{GroupID: 4, GroupName: "铂金会员", PointsMonth: 1200},
		},
	})

	if strings.Count(got, `class="shengji-item select-vip"`) != 1 {
		t.Errorf("select-vip must appear exactly once (first group), got:\n%s", got)
	}
	if !strings.Contains(got, `<span class="group-vip-chip__text">铂金会员</span>`) {
		t.Errorf("second group name missing:\n%s", got)
	}
}

// TestRenderGroupFreePlans locks the v11 `points == 0` branch: a zero-duration
// plan renders 免费开通 + is-free instead of a points amount.
func TestRenderGroupFreePlans(t *testing.T) {
	got := render(t, Fragment{
		Groups: []Group{{GroupID: 2, GroupName: "免费组", PointsMonth: 0, PointsYear: 0}},
	})

	if !strings.Contains(got, `<p class="point point--stack is-free"><span data-lang="ui_61de5a3256" class="point-money">免费开通</span></p>`) {
		t.Errorf("free month card missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="point-pill is-free">0<span data-lang="string_jf">金币</span></span>`) {
		t.Errorf("free month pill missing:\n%s", got)
	}
}

// TestRenderEmptyGroups locks the server-side empty state: with no groups the
// fragment renders the 暂无可购买的会员套餐 placeholder and no group blocks.
func TestRenderEmptyGroups(t *testing.T) {
	got := render(t, Fragment{})

	if !strings.Contains(got, `<p data-lang="string_upgrade_no_plans" class="upgrade-groups-loading js-upgrade-groups-loading text_muted">暂无可购买的会员套餐</p>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "group-block") || strings.Contains(got, "shengji-item") {
		t.Errorf("no groups must render no group cards:\n%s", got)
	}
}

// TestRenderXSSEscaping is the negative case: hostile group names must be
// escaped, never emitted as live markup or an injected script.
func TestRenderXSSEscaping(t *testing.T) {
	got := render(t, Fragment{
		Groups: []Group{{GroupID: 1, GroupName: `<img src=x onerror=alert(1)>`, PointsDay: 9}},
	})

	if strings.Contains(got, "<img src=x onerror=alert(1)>") {
		t.Errorf("hostile group name emitted as live markup:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("escaped group name missing:\n%s", got)
	}
	if strings.Count(got, "<script") != 1 {
		t.Errorf("hostile input must not add a script tag (only the static one):\n%s", got)
	}
	if strings.Contains(got, "onerror=alert(1)\">") {
		t.Errorf("hostile attribute break-out was not neutralized:\n%s", got)
	}
}

// TestRenderNoJavascriptURL locks the inert-link convention: the grade links use
// href="#" (never v11's href="javascript:;"), so no javascript: URL is emitted.
func TestRenderNoJavascriptURL(t *testing.T) {
	got := render(t, Fragment{
		Groups: []Group{{GroupID: 3, GroupName: "黄金会员", PointsDay: 30, PointsWeek: 180, PointsMonth: 600, PointsYear: 5800}},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL emitted:\n%s", got)
	}
	if !strings.Contains(got, `<a class="grade" href="#" data-id="3" data-name="黄金会员" data-points="30" data-long="day">`) {
		t.Errorf("inert day grade link missing:\n%s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("upgrade.html"), the name the shared renderer must dispatch to
// once the embed glob includes templates/default/html-user-ajax_upgrade-twig/*.
func TestRenderTemplateName(t *testing.T) {
	if upgradeTmpl.Name() != "upgrade.html" {
		t.Errorf("template base name = %q, want %q", upgradeTmpl.Name(), "upgrade.html")
	}
	if upgradeTmpl.Lookup("upgrade.html") == nil {
		t.Errorf("Lookup(%q) is nil", "upgrade.html")
	}
}

// TestGroupGIDGName locks the v11 default() fallbacks: the canonical
// group_id/group_name win, otherwise id/name.
func TestGroupGIDGName(t *testing.T) {
	if got := (Group{GroupID: 3, ID: 99}).GID(); got != 3 {
		t.Errorf("GID(canonical) = %d, want 3", got)
	}
	if got := (Group{ID: 99}).GID(); got != 99 {
		t.Errorf("GID(fallback) = %d, want 99", got)
	}
	if got := (Group{GroupName: "黄金会员", Name: "别名"}).GName(); got != "黄金会员" {
		t.Errorf("GName(canonical) = %q, want 黄金会员", got)
	}
	if got := (Group{Name: "别名"}).GName(); got != "别名" {
		t.Errorf("GName(fallback) = %q, want 别名", got)
	}
}

// TestFragmentIsLogin locks the v11 user-presence branch.
func TestFragmentIsLogin(t *testing.T) {
	if (Fragment{}).IsLogin() {
		t.Errorf("guest Fragment.IsLogin() = true, want false")
	}
	if !(Fragment{User: &User{ID: 7}}).IsLogin() {
		t.Errorf("member Fragment.IsLogin() = false, want true")
	}
}

// TestFragmentJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly.
func TestFragmentJSONRoundTripContract(t *testing.T) {
	f := Fragment{
		Groups: []Group{sampleGroup()},
		User:   &User{ID: 7, Name: "会员甲"},
	}

	b, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Fragment
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, f) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, f)
	}
}
