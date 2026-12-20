package userajaxinfo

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

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member fragment must not emit page.canonical:\n%s", got)
	}
}

func noScript(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("fragment must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderFragmentShape locks the structural contract: the 基本资料 output is
// a bare fragment (stylesheet link + .user-info-sheet snippet), NOT a standalone
// HTML document — v11 ajax_info.twig 不套页面布局.
func TestRenderFragmentShape(t *testing.T) {
	got := render(t, Page{Member: Member{Name: "demo"}})

	if strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("fragment must not render a document shell:\n%s", got)
	}
	if strings.Contains(got, "<html") || strings.Contains(got, "<head") || strings.Contains(got, "<body") {
		t.Errorf("fragment must not render document shell tags:\n%s", got)
	}
	noScript(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/default/asset/css/user-info.css">`) {
		t.Errorf("user-info stylesheet link missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-info-sheet user-ajax-info" data-user-ajax-info>`) {
		t.Errorf("user-ajax-info container hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3 class="user-info-sheet__title" data-lang="user_base_info">基本资料</h3>`) {
		t.Errorf("user_base_info heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-info-sheet__body">`) {
		t.Errorf("user-info-sheet body missing:\n%s", got)
	}
}

// TestRenderStaticRows locks the twelve read-only rows and their data-lang keys
// and labels in v11 order.
func TestRenderStaticRows(t *testing.T) {
	got := render(t, Page{Member: Member{
		Name: "demo", NickName: "演示", GroupID: 3, GroupName: "VIP会员",
		Points: 120, EndTime: "2026-12-31 23:59:59", QQ: "123456",
		Email: "demo@example.test", RegTime: "2026-01-01 00:00:00",
		LastLoginAt: "2026-12-01 08:00:00", LoginCount: 42,
		LoginIP: "203.0.113.9", LoginAt: "2026-12-20 09:00:00",
	}})

	wantLabels := []struct{ lang, text string }{
		{"user_name", "用户名"},
		{"user_nickname", "昵称"},
		{"user_huiyuanzu", "所属会员组"},
		{"user_zhanghaojifen", "账户金币"},
		{"ui_8e51e48da9", "会员期限"},
		{"user_qq", "QQ号码"},
		{"user_email", "Email地址"},
		{"user_zctime", "注册时间"},
		{"user_scdl", "上次登录"},
		{"user_dlcs", "登录次数"},
		{"user_dlIp", "登录IP"},
		{"user_dlshijian", "登录时间"},
	}
	for _, l := range wantLabels {
		if !strings.Contains(got, `data-lang="`+l.lang+`">`+l.text+`</span>`) {
			t.Errorf("row %q missing:\n%s", l.text, got)
		}
	}

	// Values (text context).
	for _, v := range []string{"demo", "演示", "VIP会员", "120", "2026-12-31 23:59:59", "123456", "demo@example.test", "2026-01-01 00:00:00", "2026-12-01 08:00:00", "42", "203.0.113.9", "2026-12-20 09:00:00"} {
		if !strings.Contains(got, v) {
			t.Errorf("row value %q missing:\n%s", v, got)
		}
	}
}

// TestRenderVIPGroup locks the paid-group (group_id >= 3) branch: the VIP icon
// precedes the group name with no space (v11 `{% if group_id >= 3 %}<i>…</i>{% endif %}{{ group_name }}`),
// and the expiry renders the date rather than 永久有效.
func TestRenderVIPGroup(t *testing.T) {
	got := render(t, Page{Member: Member{Name: "demo", GroupID: 3, GroupName: "VIP会员", EndTime: "2026-12-31 23:59:59"}})

	if !strings.Contains(got, `<i class="iconfont user_vip" aria-hidden="true">&#xe638;</i>VIP会员`) {
		t.Errorf("VIP icon + group name (no space) missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-31 23:59:59") {
		t.Errorf("paid-group expiry missing:\n%s", got)
	}
	if strings.Contains(got, "永久有效") {
		t.Errorf("paid group must not render 永久有效:\n%s", got)
	}
}

// TestRenderFreeGroup locks the free-group (group_id < 3) branch: 永久有效 with
// the user_valid data-lang, no VIP icon, and no end_time.
func TestRenderFreeGroup(t *testing.T) {
	got := render(t, Page{Member: Member{Name: "demo", GroupID: 2, GroupName: "默认会员"}})

	if !strings.Contains(got, `<span data-lang="user_valid">永久有效</span>`) {
		t.Errorf("free-group 永久有效 marker missing:\n%s", got)
	}
	if strings.Contains(got, "iconfont user_vip") {
		t.Errorf("free group must not render the VIP icon:\n%s", got)
	}
}

// TestRenderEmptyPlaceholders locks the v11 elvis fallback: empty nick_name/qq/
// email render 暂无 and the value span gains data-lang="string_type_no_data".
func TestRenderEmptyPlaceholders(t *testing.T) {
	got := render(t, Page{Member: Member{Name: "demo"}})

	if !strings.Contains(got, `data-lang="string_type_no_data"`) {
		t.Errorf("empty-field no-data marker missing:\n%s", got)
	}
	if strings.Count(got, "暂无") != 3 {
		t.Errorf("expected exactly 3 暂无 placeholders (nick_name/qq/email), got %d:\n%s", strings.Count(got, "暂无"), got)
	}
	// The marker must be on the three elvis fields only, not on name.
	if !strings.Contains(got, `<span class="user-info-row__value member-field-text" data-lang="string_type_no_data">暂无</span>`) {
		t.Errorf("empty-value span with no-data marker missing:\n%s", got)
	}
}

// TestRenderVisitLink locks the conditional 访问链接 row: present when
// visit_link is non-empty, omitted (and no data-lang marker) when empty.
func TestRenderVisitLink(t *testing.T) {
	with := render(t, Page{
		Member:    Member{Name: "demo"},
		VisitLink: "https://example.test/user/visit?uid=7",
	})
	if !strings.Contains(with, `data-lang="user_fwlink">访问链接</span>`) {
		t.Errorf("visit-link row missing:\n%s", with)
	}
	if !strings.Contains(with, "https://example.test/user/visit?uid=7") {
		t.Errorf("visit-link value missing:\n%s", with)
	}

	without := render(t, Page{Member: Member{Name: "demo"}})
	if strings.Contains(without, "user_fwlink") || strings.Contains(without, "访问链接") {
		t.Errorf("empty visit_link must omit the row:\n%s", without)
	}
}

// TestRenderNavLink locks the fixed 修改资料 nav link to /user/info (no caller
// URL is ever interpolated).
func TestRenderNavLink(t *testing.T) {
	got := render(t, Page{Member: Member{Name: "demo"}})

	if !strings.Contains(got, `<a class="user-info-row user-info-row--nav" href="/user/info">`) {
		t.Errorf("nav link to /user/info missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="user_change_info">修改资料</span>`) {
		t.Errorf("nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `<i class="iconfont user-info-row__chev" aria-hidden="true">&#xe625;</i>`) {
		t.Errorf("nav chevron missing:\n%s", got)
	}
}

// TestRenderEscapesContent is the negative case: hostile member fields are
// escaped in text context, never emitted as live markup or script.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		Member: Member{
			Name:      `demo<script>alert(1)</script>`,
			NickName:  `昵称<img src=x onerror=alert(2)>`,
			GroupName: `VIP"><script>alert(3)</script>`,
			QQ:        `<b>123</b>`,
			Email:     `a&b"c'<d>`,
			LoginIP:   `1.2.3.4' OR '1'='1`,
		},
		VisitLink: `https://example.test/user/visit?uid=<script>alert(4)</script>`,
	})

	noScript(t, got)
	if strings.Contains(got, "<img") || strings.Contains(got, "<b>") {
		t.Errorf("hostile input produced live markup:\n%s", got)
	}
	if !strings.Contains(got, "demo&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("name script not escaped:\n%s", got)
	}
	if !strings.Contains(got, "昵称&lt;img src=x onerror=alert(2)&gt;") {
		t.Errorf("nickname markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "VIP&#34;&gt;&lt;script&gt;alert(3)&lt;/script&gt;") {
		t.Errorf("group name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "a&amp;b") {
		t.Errorf("email ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, "1.2.3.4&#39; OR &#39;1&#39;=&#39;1") {
		t.Errorf("login ip quote not escaped:\n%s", got)
	}
	if !strings.Contains(got, "uid=&lt;script&gt;alert(4)&lt;/script&gt;") {
		t.Errorf("visit link script not escaped:\n%s", got)
	}
}

// TestRenderNoJSURLLeak asserts the only emitted href is the fixed /user/info
// and the fixed stylesheet path — no caller URL ever lands in an attribute.
func TestRenderNoJSURLLeak(t *testing.T) {
	got := render(t, Page{Member: Member{Name: "demo"}})

	if strings.Contains(got, "javascript:") {
		t.Errorf("fragment emitted a javascript: URL:\n%s", got)
	}
	if strings.Count(got, "href=") != 2 {
		t.Errorf("expected exactly 2 hrefs (stylesheet + /user/info), got %d:\n%s", strings.Count(got, "href="), got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("ajax_info.html"), the name the shared renderer must dispatch
// to once the embed glob includes templates/default/html-user-ajax_info-twig/*.
func TestRenderTemplateName(t *testing.T) {
	if fragmentTmpl.Name() != "ajax_info.html" {
		t.Errorf("template base name = %q, want %q", fragmentTmpl.Name(), "ajax_info.html")
	}
	if fragmentTmpl.Lookup("ajax_info.html") == nil {
		t.Errorf("Lookup(%q) is nil", "ajax_info.html")
	}
}

// TestMemberHelpers locks the group/vip and elvis helpers.
func TestMemberHelpers(t *testing.T) {
	if got := (Member{GroupID: 3}).IsVIP(); !got {
		t.Errorf("IsVIP(3) = false, want true")
	}
	if got := (Member{GroupID: 2}).IsVIP(); got {
		t.Errorf("IsVIP(2) = true, want false")
	}
	if got := (Member{GroupID: 2}).GroupIsFree(); !got {
		t.Errorf("GroupIsFree(2) = false, want true")
	}
	if got := (Member{GroupID: 3}).GroupIsFree(); got {
		t.Errorf("GroupIsFree(3) = true, want false")
	}
	if got := (Member{}).NickNameOr(); got != "暂无" {
		t.Errorf("NickNameOr(empty) = %q, want 暂无", got)
	}
	if got := (Member{NickName: "演示"}).NickNameOr(); got != "演示" {
		t.Errorf("NickNameOr(演示) = %q, want 演示", got)
	}
	if got := (Member{}).QQOr(); got != "暂无" {
		t.Errorf("QQOr(empty) = %q, want 暂无", got)
	}
	if got := (Member{}).EmailOr(); got != "暂无" {
		t.Errorf("EmailOr(empty) = %q, want 暂无", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the 基本资料 fragment, and that it round-trips losslessly. There is no
// canonical field (see the package doc).
func TestPageJSONContract(t *testing.T) {
	p := Page{
		Member: Member{
			Name: "demo", NickName: "演示", GroupID: 3, GroupName: "VIP会员",
			Points: 120, EndTime: "2026-12-31 23:59:59", QQ: "123456",
			Email: "demo@example.test", RegTime: "2026-01-01 00:00:00",
			LastLoginAt: "2026-12-01 08:00:00", LoginCount: 42,
			LoginIP: "203.0.113.9", LoginAt: "2026-12-20 09:00:00",
		},
		VisitLink: "https://example.test/user/visit?uid=7",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"member":{"name":"demo","nick_name":"演示","group_id":3,"group_name":"VIP会员","points":120,"end_time":"2026-12-31 23:59:59","qq":"123456","email":"demo@example.test","reg_time":"2026-01-01 00:00:00","last_login_at":"2026-12-01 08:00:00","login_count":42,"login_ip":"203.0.113.9","login_at":"2026-12-20 09:00:00"},"visit_link":"https://example.test/user/visit?uid=7"}`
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
