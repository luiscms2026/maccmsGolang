package vod_role

import (
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderVodRoleNoJSFirstScreen locks the role page shell: standalone HTML,
// generic detail bar, no <script>, no roles list (lulu does not draw it).
func TestRenderVodRoleNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "噜噜视频",
		Title:     "视频详情 - 噜噜视频",
		Canonical: "https://example.test/vod/role/1",
		Lang:      "zh-Hans",
		PageTitle: "视频详情",
		Vod:       Vod{ID: 1, Name: "三体", Pic: "https://example.test/p/1.jpg"},
		Total:     3,
		Roles: []Role{
			{ID: 1, Name: "叶文洁", ActorName: "王子文"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>视频详情 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/vod/role/1">`,
		`视频详情`,
		// social meta driven by the parent vod.
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="三体">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in vod role HTML:\n%s", want, got)
		}
	}
	// v11 lulu vod/role.twig does NOT render the roles list.
	if strings.Contains(got, "叶文洁") || strings.Contains(got, "王子文") {
		t.Errorf("lulu vod role page must not render the roles list:\n%s", got)
	}
}

// TestRenderVodRoleNoSocialMeta locks the absence of social cards without a
// parent vod.
func TestRenderVodRoleNoSocialMeta(t *testing.T) {
	got := render(t, ShowPage{SiteName: "噜噜视频"})

	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("role page without a parent vod must not emit social meta:\n%s", got)
	}
	if !strings.Contains(got, `<title>视频详情 - 噜噜视频</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
}

// TestRenderVodRoleEscapes asserts the vod name is escaped in social meta.
func TestRenderVodRoleEscapes(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "噜噜视频",
		Vod:      Vod{ID: 1, Name: `三体 <剧> "名" & 详情`},
	})

	if strings.Contains(got, "<剧>") {
		t.Errorf("raw markup in vod name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "三体 &lt;剧&gt;") {
		t.Errorf("escaped vod name missing from og:title:\n%s", got)
	}
}

// TestShowPageHelpers locks the derived helpers.
func TestShowPageHelpers(t *testing.T) {
	if got := (ShowPage{Vod: Vod{ID: 1, Name: "三体"}}).HasSocialMeta(); !got {
		t.Errorf("HasSocialMeta must be true for a named vod, got %v", got)
	}
	if got := (ShowPage{Vod: Vod{ID: 1}}).HasSocialMeta(); got {
		t.Errorf("HasSocialMeta must be false for an unnamed vod, got %v", got)
	}
	if got := (ShowPage{}).DocumentTitle(); got != "视频详情" {
		t.Errorf("empty DocumentTitle must default to 视频详情, got %q", got)
	}
	if got := (ShowPage{SiteName: "噜噜视频"}).DocumentTitle(); got != "视频详情 - 噜噜视频" {
		t.Errorf("fallback title mismatch, got %q", got)
	}
}
