package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	cinemadetailstage "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-cinema_detail_stage-template-twig"
)

// TestPB30 is the PB30 entry: it locks the cinema_detail_stage component wiring
// — the page-tree -> typed-props -> HTML chain through the cinemadetailstage
// component — under stable sub-test names so `go test -run '^TestPB30$'`
// selects every case instead of matching zero tests.
func TestPB30(t *testing.T) {
	t.Run("obj_zero_renders_nothing", testCinemaStageZero)
	t.Run("render_hero", testCinemaStageHero)
	t.Run("play_url_toggles_playable", testCinemaStagePlay)
	t.Run("score_badge", testCinemaStageScore)
	t.Run("escaping_name", testCinemaStageEscaping)
	t.Run("sanitizer_preserves", testCinemaStageSanitizerPreserves)
}

func renderCinemaStageBlock(t *testing.T, block map[string]any, rt CinemaDetailStageRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderCinemaDetailStage(&buf, block, rt); err != nil {
		t.Fatalf("RenderCinemaDetailStage: %v", err)
	}
	return buf.String()
}

func cinemaStageObj() cinemadetailstage.Detail {
	return cinemadetailstage.Detail{
		VODID:    9,
		Name:     "示例影片",
		Blurb:    "简介",
		TypeName: "电影",
		Year:     2024,
		Area:     "中国",
	}
}

func testCinemaStageZero(t *testing.T) {
	rt := CinemaDetailStageRuntime{Obj: cinemadetailstage.Detail{VODID: 0}}
	if out := renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, rt); out != "" {
		t.Fatalf("vod_id 0 must render nothing, got %q", out)
	}
}

func testCinemaStageHero(t *testing.T) {
	rt := CinemaDetailStageRuntime{Obj: cinemaStageObj(), PlayURL: "/vod/9/1"}
	out := renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, rt)
	for _, want := range []string{
		`data-component="cinema_detail_stage"`,
		"示例影片",
		"电影",
		"2024",
		"中国",
		`data-lang="string_play"`, // play action (when play source exists)
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("hero missing %q\nfull: %s", want, out)
		}
	}
	// tab bar with 选集/简介(if content)/评论/推荐.
	if !strings.Contains(out, `data-lang="string_vod_bfdz"`) {
		t.Fatal("tab bar missing 选集")
	}
}

func testCinemaStagePlay(t *testing.T) {
	// PlayURL empty -> no playable poster / no play action.
	rt := CinemaDetailStageRuntime{Obj: cinemaStageObj()}
	out := renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, rt)
	if strings.Contains(out, "is-playable") {
		t.Fatal("empty play URL must not render the playable poster")
	}
	// PlayURL set -> playable poster + play action.
	rt.PlayURL = "/vod/9/1"
	out = renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, rt)
	if !strings.Contains(out, "is-playable") {
		t.Fatal("play URL must render the playable poster")
	}
	if !strings.Contains(out, `href="/vod/9/1"`) {
		t.Fatal("play URL must be the play action href")
	}
}

func testCinemaStageScore(t *testing.T) {
	obj := cinemaStageObj()
	obj.Score = "8.5"
	rt := CinemaDetailStageRuntime{Obj: obj}
	out := renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, rt)
	if !strings.Contains(out, "8.5") || !strings.Contains(out, "评分") {
		t.Fatal("non-zero score must render the rating badge")
	}
	// score "0.0" -> no badge.
	obj.Score = "0.0"
	out = renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, CinemaDetailStageRuntime{Obj: obj})
	if strings.Contains(out, "评分") {
		t.Fatal("score 0.0 must hide the rating badge")
	}
}

func testCinemaStageEscaping(t *testing.T) {
	obj := cinemaStageObj()
	obj.Name = `<script>alert(1)</script>`
	rt := CinemaDetailStageRuntime{Obj: obj}
	out := renderCinemaStageBlock(t, map[string]any{"component": "cinema_detail_stage"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("vod name must be HTML-escaped")
	}
}

func testCinemaStageSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "cinema_detail_stage", "props": {}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "cinema_detail_stage")
	if b == nil {
		t.Fatal("cinema_detail_stage block dropped from content")
	}
	if b["component"] != "cinema_detail_stage" {
		t.Fatalf("component = %v, want cinema_detail_stage", b["component"])
	}
}
