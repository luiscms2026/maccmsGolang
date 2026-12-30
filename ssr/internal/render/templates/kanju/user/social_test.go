package user

import (
	"strings"
	"testing"
)

func renderSocialComments(t *testing.T, p SocialPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderMemberComments(&sb, p); err != nil {
		t.Fatalf("RenderMemberComments: %v", err)
	}
	return sb.String()
}

func renderSocialGbook(t *testing.T, p SocialPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderMemberGbook(&sb, p); err != nil {
		t.Fatalf("RenderMemberGbook: %v", err)
	}
	return sb.String()
}

// TestRenderMemberComments asserts the "我的评论" member shell renders the
// title + the faithful v11 empty state, with no <script>.
func TestRenderMemberComments(t *testing.T) {
	got := renderSocialComments(t, SocialPage{Envelope: Envelope{SiteName: "看剧站"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">我的评论</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>我的评论 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	// Faithful v11 empty state: UserSocialPage passes `comment`, not `items`.
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的我的评论</div>`) {
		t.Errorf("faithful empty state missing:\n%s", got)
	}
}

// TestRenderMemberGbook asserts the "我的留言" member shell and its empty state.
func TestRenderMemberGbook(t *testing.T) {
	got := renderSocialGbook(t, SocialPage{Envelope: Envelope{SiteName: "看剧站"}})

	if !strings.Contains(got, `<span class="k-page__bar-title">我的留言</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的我的留言</div>`) {
		t.Errorf("faithful empty state missing:\n%s", got)
	}
}

// TestRenderMemberSocialEscapes asserts the title/empty-text are escaped and a
// custom EmptyText overrides the v11 default.
func TestRenderMemberSocialEscapes(t *testing.T) {
	got := renderSocialComments(t, SocialPage{
		Envelope:  Envelope{SiteName: "看剧站", Title: `我的 <评论> & "留言"`},
		EmptyText: "暂无 <b>内容</b>",
	})

	if !strings.Contains(got, `<span class="k-page__bar-title">我的 &lt;评论&gt; &amp; &#34;留言&#34;</span>`) {
		t.Errorf("escaped bar title missing:\n%s", got)
	}
	if strings.Contains(got, "<评论>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无 &lt;b&gt;内容&lt;/b&gt;</div>`) {
		t.Errorf("escaped custom empty text missing:\n%s", got)
	}
}
