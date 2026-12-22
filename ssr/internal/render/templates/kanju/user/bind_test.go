package user

import (
	"strings"
	"testing"
)

func renderBind(t *testing.T, p BindPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderBind(&sb, p); err != nil {
		t.Fatalf("RenderBind: %v", err)
	}
	return sb.String()
}

// TestRenderBind asserts the binding form renders with the right title/fields,
// escaped, no <script>.
func TestRenderBind(t *testing.T) {
	got := renderBind(t, BindPage{Envelope: Envelope{SiteName: "看剧站"}, AC: "phone"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">绑定手机</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `name="ac" value="phone"`) {
		t.Errorf("ac hidden field missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--ghost" data-k-bind-send>获取验证码</button>`) {
		t.Errorf("send-code button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary" data-k-bind-submit>确认绑定</button>`) {
		t.Errorf("bind submit button missing:\n%s", got)
	}
}

// TestRenderBindReadonly asserts the already-bound readonly state.
func TestRenderBindReadonly(t *testing.T) {
	got := renderBind(t, BindPage{Envelope: Envelope{SiteName: "看剧站"}, AC: "email", Readonly: true, Email: "a@b.c"})

	if !strings.Contains(got, `data-readonly="1"`) {
		t.Errorf("readonly hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" readonly value="a@b.c">`) {
		t.Errorf("readonly value missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/user/info">返回我的资料</a>`) {
		t.Errorf("back-to-info link missing:\n%s", got)
	}
	if strings.Contains(got, "data-k-bind-form") {
		t.Errorf("bind form must be absent in readonly state:\n%s", got)
	}
}

// TestRenderUnbind asserts the unbind member shell.
func TestRenderUnbind(t *testing.T) {
	got := renderMemberShell(t, RenderUnbind, MemberPage{Envelope: Envelope{SiteName: "看剧站"}})
	if !strings.Contains(got, `<span class="k-page__bar-title">解除绑定</span>`) {
		t.Errorf("unbind bar title missing:\n%s", got)
	}
}
