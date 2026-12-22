package user

import (
	"strings"
	"testing"
)

func renderFavs(t *testing.T, p FavsPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderFavs(&sb, p); err != nil {
		t.Fatalf("RenderFavs: %v", err)
	}
	return sb.String()
}

func renderDynamics(t *testing.T, p DynamicsPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDynamics(&sb, p); err != nil {
		t.Fatalf("RenderDynamics: %v", err)
	}
	return sb.String()
}

// TestRenderFavs asserts the favorites chrome (title, data-k-favs-* hooks,
// manage/clear/search/loading) renders server-side with no <script>.
func TestRenderFavs(t *testing.T) {
	got := renderFavs(t, FavsPage{Envelope: Envelope{SiteName: "看剧站"}, Mid: 1, PageN: 2, PerPage: 30})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-favs" data-k-favs-page data-k-favs-api="1"`) {
		t.Errorf("k-favs chrome missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-favs-mid="1"`) {
		t.Errorf("data-k-favs-mid missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-favs-page-n="2"`) {
		t.Errorf("data-k-favs-page-n missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-favs-per-page="30"`) {
		t.Errorf("data-k-favs-per-page missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">我的收藏</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-hist__manage" data-k-favs-manage aria-pressed="false">管理</button>`) {
		t.Errorf("manage button missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-lib__empty" data-k-favs-loading role="status">加载中…</p>`) {
		t.Errorf("loading placeholder missing:\n%s", got)
	}
}

// TestRenderFavsDefaults asserts per_page falls back to 20 and page to 1.
func TestRenderFavsDefaults(t *testing.T) {
	got := renderFavs(t, FavsPage{})
	if !strings.Contains(got, `data-k-favs-per-page="20"`) {
		t.Errorf("per_page default 20 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-favs-page-n="1"`) {
		t.Errorf("page default 1 missing:\n%s", got)
	}
}

// TestRenderDynamics asserts the sessions chrome and empty state, with the AI
// entry only when enabled.
func TestRenderDynamics(t *testing.T) {
	got := renderDynamics(t, DynamicsPage{Envelope: Envelope{SiteName: "看剧站"}, AIEnabled: true})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-sess" data-k-dynamics-sessions>`) {
		t.Errorf("k-sess chrome missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">会话记录</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-sess__empty-title">还没有会话记录</p>`) {
		t.Errorf("empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary k-btn--sm" href="/ai-chat">去AI聊天</a>`) {
		t.Errorf("AI entry missing:\n%s", got)
	}

	off := renderDynamics(t, DynamicsPage{})
	if strings.Contains(off, "/ai-chat") {
		t.Errorf("AI entry must be absent when disabled:\n%s", off)
	}
}
