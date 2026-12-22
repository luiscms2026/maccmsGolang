package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	userinfopanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_info_panel-template-twig"
)

// TestPB83 is the PB83 entry: it locks the user_info_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the userinfopanel component
// — under stable sub-test names so `go test -run '^TestPB83$'` selects every
// case instead of matching zero tests.
func TestPB83(t *testing.T) {
	t.Run("render_info", testUserInfoPanelRender)
	t.Run("sanitizer_preserves", testUserInfoPanelSanitizerPreserves)
}

func renderUserInfoPanelBlock(t *testing.T, block map[string]any, rt UserInfoPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderUserInfoPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderUserInfoPanel: %v", err)
	}
	return buf.String()
}

func testUserInfoPanelRender(t *testing.T) {
	rt := UserInfoPanelRuntime{
		User:      userinfopanel.User{UserID: 7, UserName: "张三", UserNickName: "昵称", UserEmail: "a@b.com"},
		CSRFToken: "tok",
		Channels:  userinfopanel.MsgChannels{Email: true, Phone: true},
		URL:       func(model string) string { return "/" + model },
	}
	block := map[string]any{"component": "user_info_panel"}
	out := renderUserInfoPanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="user_info_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `value="tok"`) {
		t.Fatalf("csrf missing: %s", out)
	}
	if !strings.Contains(out, "a@b.com") {
		t.Fatalf("bound email missing: %s", out)
	}
}

func testUserInfoPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/info",
		"regions": {
			"content": [{"component": "user_info_panel"}]
		}
	}`)
	out := s.SanitizePbPage("user/info", page)
	b := blockByComponent(asPage(out), "content", "user_info_panel")
	if b == nil {
		t.Fatal("user_info_panel block dropped from content")
	}
}
