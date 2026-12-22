package play

import (
	"strings"
	"testing"
)

func renderPlayPage(t *testing.T, p PlayPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderPlay(&sb, p); err != nil {
		t.Fatalf("RenderPlay: %v", err)
	}
	return sb.String()
}

// TestRenderPlayPage asserts the full play page first screen: title/sub, the
// player mount (noscript fallback), the line tabs and the episode list, with
// no <script>.
func TestRenderPlayPage(t *testing.T) {
	got := renderPlayPage(t, PlayPage{
		SiteName:   "看剧站",
		Vod:        PlayVod{ID: 1, Name: `合成 <剧> "名" & 详情`, Year: "2026", Area: "大陆"},
		Sources:    []PlaySource{{SID: 1, Name: "高清", URLs: []PlayEpisode{{NID: 1, Name: "第一集"}, {NID: 2}}}},
		CurrentSID: 1,
		CurrentNID: 1,
		Next:       2,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-watch__title">合成 &lt;剧&gt; &#34;名&#34; &amp; 详情</h1>`) {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<剧>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-watch__sub">2026 · 大陆</p>`) {
		t.Errorf("sub line missing:\n%s", got)
	}
	if !strings.Contains(got, `<section class="k-apt" data-k-artplayer>`) {
		t.Errorf("player mount missing:\n%s", got)
	}
	if !strings.Contains(got, `<noscript><p class="k-apt__fallback">播放器需要启用 JavaScript。</p></noscript>`) {
		t.Errorf("noscript fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("episode link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/2.html"`) {
		t.Errorf("next episode link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1.html"`) {
		t.Errorf("back link missing:\n%s", got)
	}
}

// TestRenderPlayPageGate asserts the gate renders instead of the player when
// locked, with the points hint.
func TestRenderPlayPageGate(t *testing.T) {
	got := renderPlayPage(t, PlayPage{
		Vod:  PlayVod{ID: 3, Name: "付费剧"},
		Gate: PlayGate{State: "locked", Points: 50},
	})

	if !strings.Contains(got, `<div class="k-play-gate" data-k-unlock-gate data-k-gate-state="locked"`) {
		t.Errorf("gate missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-play-gate__hint">单次购买需 50 积分</p>`) {
		t.Errorf("points hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary" data-k-unlock>积分购买</button>`) {
		t.Errorf("buy button missing:\n%s", got)
	}
	if strings.Contains(got, "k-apt") {
		t.Errorf("player must be absent when gated:\n%s", got)
	}
}
