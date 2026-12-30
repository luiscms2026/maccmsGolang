package render

import (
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func TestPublicDispatch(t *testing.T) {
	lists := strings.Fields("index vod_index vod_show vod_last vod_search type_index art_index art_show role_index map label_rank manga_index manga_show plot_index live_index topic_index website_index")
	details := strings.Fields("vod_detail role_detail art_detail art_read manga_detail manga_read plot_detail live_detail topic_detail website_detail play down vod_role search_hub user_index user_info user_bind user_login user_reg user_findpass user_findpass-msg ai_chat comment gbook")
	for _, theme := range []string{"default", "kanju", "lulu"} {
		for index, name := range append(lists, details...) {
			model := page.Model{Template: theme + "/" + name, Title: "测试标题", DocumentTitle: "SEO <标题>", Canonical: "/sample", Language: &i18n.Routing{Lang: "zh-Hans", Theme: theme}, Data: page.Data{GateState: "ok", Member: &page.Member{ID: 42, Name: "测试会员"}, Chat: &page.Chat{APIURL: "/api/ai/chat"}, Discussion: &page.Discussion{Mid: 1, Rid: 42, Messages: []page.Message{{ID: 1, Content: "测试评论"}}}, ID: 42, Name: "内容标题", SiteName: "站点", Page: 1, TotalPages: 2, Total: 25, Query: "词", SID: 1, NID: 1, Next: "/sample?page=2", ChannelNav: `<a href="/actor">演员</a>`, Items: []page.Item{{ID: 42, Title: "项目<内容>", URL: "/example/42", Pic: "/img.jpg"}}}}
			var output strings.Builder
			if err := Render(&output, model); err != nil {
				t.Errorf("%s: %v", model.Template, err)
				continue
			}
			head, body, ok := strings.Cut(output.String(), "</head>")
			if !ok || !strings.Contains(head, "SEO &lt;标题&gt;") || !strings.Contains(head, `rel="canonical" href="/sample"`) || !strings.Contains(body, `href="/actor"`) || !strings.Contains(body, `href="/sample?page=2"`) {
				t.Errorf("%s: missing chrome, pagination or metadata", model.Template)
			}
			if index < len(lists) && (!strings.Contains(body, `href="/example/42"`) || !strings.Contains(body, "项目&lt;内容&gt;")) {
				t.Errorf("%s: missing escaped item or detail link", model.Template)
			}
		}
	}
}
