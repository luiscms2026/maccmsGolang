package pagebuilder

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	memberprofilecard "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_profile_card-template-twig"
)

// TestPB74 is the PB74 entry: it locks the member_profile_card component wiring
// — the page-tree -> typed-props -> HTML chain through the memberprofilecard
// component — under stable sub-test names so `go test -run '^TestPB74$'`
// selects every case instead of matching zero tests.
func TestPB74(t *testing.T) {
	t.Run("render_member", testMemberProfileCardRender)
	t.Run("render_guest", testMemberProfileCardGuest)
	t.Run("sanitizer_preserves", testMemberProfileCardSanitizerPreserves)
}

func renderMemberProfileCardBlock(t *testing.T, block map[string]any, rt MemberProfileCardRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMemberProfileCard(&buf, block, rt); err != nil {
		t.Fatalf("RenderMemberProfileCard: %v", err)
	}
	return buf.String()
}

func testMemberProfileCardRender(t *testing.T) {
	rt := MemberProfileCardRuntime{
		User: memberprofilecard.User{UserID: 7, UserName: "张三", Group: memberprofilecard.Group{GroupName: "黄金会员"}},
		URL:  func(action string) string { return "/" + action },
		Avatar: func(uid int64, class string, size int) string {
			return "<avatar uid=\"" + strconv.FormatInt(uid, 10) + "\">"
		},
	}
	block := map[string]any{"component": "member_profile_card"}
	out := renderMemberProfileCardBlock(t, block, rt)
	if !strings.Contains(out, `data-component="member_profile_card"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "张三") || !strings.Contains(out, "黄金会员") {
		t.Fatalf("profile missing: %s", out)
	}
}

func testMemberProfileCardGuest(t *testing.T) {
	out := renderMemberProfileCardBlock(t, map[string]any{"component": "member_profile_card"}, MemberProfileCardRuntime{})
	if !strings.Contains(out, `data-component="member_profile_card"`) {
		t.Fatalf("guest shell missing: %s", out)
	}
}

func testMemberProfileCardSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "member/index",
		"regions": {
			"content": [{"component": "member_profile_card"}]
		}
	}`)
	out := s.SanitizePbPage("member/index", page)
	b := blockByComponent(asPage(out), "content", "member_profile_card")
	if b == nil {
		t.Fatal("member_profile_card block dropped from content")
	}
}
