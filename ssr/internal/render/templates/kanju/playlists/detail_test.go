package playlists

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderDetail(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetail(&sb, p); err != nil {
		t.Fatalf("RenderDetail: %v", err)
	}
	return sb.String()
}

// TestRenderDetailShell asserts the playlist detail first screen: back bar,
// visibility tag, h1 title, meta line and the item grid, with no <script>.
func TestRenderDetailShell(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName:           "看剧站",
		PlaylistID:         "42",
		PlaylistName:       `合成 <片单> "名" & 详情`,
		PlaylistSummary:    "一段简介",
		PlaylistVisibility: 1,
		PlaylistAuthor:     "用户片单",
		PlaylistCount:      2,
		PlaylistFavs:       3,
		PlaylistLikes:      1,
		Items: []DetailItem{
			{ID: 7, Title: "第一集", Meta: "正片", Href: "/play/7/1/1.html"},
			{ID: 8, Title: "第二集", Meta: "第2集"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">片单详情</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-pldet__title">合成 &lt;片单&gt; &#34;名&#34; &amp; 详情</h1>`) {
		t.Errorf("escaped h1 title missing:\n%s", got)
	}
	if strings.Contains(got, "<片单>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__tag">公开</span>`) {
		t.Errorf("visibility tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-pldet__summary">一段简介</p>`) {
		t.Errorf("summary missing:\n%s", got)
	}
	if !strings.Contains(got, `2 部影片`) {
		t.Errorf("item count missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/7/1/1.html"`) {
		t.Errorf("item href missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-pldet__poster" href="/play/8/1/1.html">`) {
		t.Errorf("item url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>第2集</em>`) {
		t.Errorf("item meta missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>合成 &lt;片单&gt; &#34;名&#34; &amp; 详情 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderDetailMissing asserts the missing state and the empty-items state.
func TestRenderDetailMissing(t *testing.T) {
	missing := renderDetail(t, DetailPage{PlaylistID: "none"})
	if !strings.Contains(missing, `<div class="k-pldet__empty" role="status">片单不存在或已删除</div>`) {
		t.Errorf("missing state missing:\n%s", missing)
	}
	if strings.Contains(missing, "k-pldet__title") {
		t.Errorf("head must be absent in missing state:\n%s", missing)
	}

	empty := renderDetail(t, DetailPage{PlaylistID: "42", PlaylistName: "空片单"})
	if !strings.Contains(empty, `<p class="k-plempty__title">此片单暂无影片</p>`) {
		t.Errorf("empty-items state missing:\n%s", empty)
	}
	if strings.Contains(empty, "k-pldet__grid") {
		t.Errorf("grid must be absent when empty:\n%s", empty)
	}
}

// TestRenderDetailEscapes asserts the item title and the fallback poster.
func TestRenderDetailEscapes(t *testing.T) {
	got := renderDetail(t, DetailPage{
		PlaylistID:   "1",
		PlaylistName: "片单",
		Items:        []DetailItem{{ID: 1, Title: `危险 <b>标题</b> & 更多`}},
	})
	if strings.Contains(got, "<b>标题</b>") {
		t.Errorf("item title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "危险 &lt;b&gt;标题&lt;/b&gt; &amp; 更多") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("fallback poster missing:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape and round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:           "看剧站",
		PlaylistID:         "42",
		PlaylistName:       "片单",
		PlaylistSummary:    "简介",
		PlaylistVisibility: 1,
		PlaylistAuthor:     "用户片单",
		PlaylistIsOwner:    true,
		PlaylistIsSaved:    false,
		PlaylistIsSystem:   false,
		PlaylistCount:      2,
		PlaylistFavs:       3,
		PlaylistLikes:      1,
		Items:              []DetailItem{{ID: 7, Title: "第一集", Pic: "/p/7.jpg", Meta: "正片", Href: "/play/7/1/1.html"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"playlist_id"`, `"playlist_name"`, `"playlist_summary"`,
		`"playlist_visibility"`, `"playlist_author"`, `"playlist_is_owner"`,
		`"playlist_count"`, `"playlist_favs"`, `"items"`, `"href"`, `"meta"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing:\n%s", key, b)
		}
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
