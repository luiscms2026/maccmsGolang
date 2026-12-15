// Package t08_test is the wave-6 cross-package verification of the read-only
// integration slice server/integration/vodsource (「播放/下载线路空档」联测).
// That slice is a test-only package (it owns no importable symbols), so it
// cannot be imported; this package therefore re-composes the same three service
// slices — server/service/vod/sources (generic validation + gap-preserving
// sid/nid allocation), server/service/vod/download (the download facade) and
// server/service/vod/player (enable flag + exact-code matching + player_sort
// ordering) — and independently re-confirms the claims the read-only module
// documents, plus the cross-module seams its inline inputs could not exercise.
//
// It owns no rule and no production code: everything is a real call into the
// existing packages. The only glue is the same (SID, Flag) projection the
// matching slice consumes. All inputs are synthetic fixtures under testdata/;
// no database, cache, network or HTTP adapter is involved.
//
// New cross-module seams verified here (not covered by the read-only module or
// the per-package unit tests): the pure-digit flag "123" → "123_" rewrite
// interacting with exact-code matching, case-sensitive flag matching through
// the full normalize → match pipeline, player_sort sid tie-break in the
// presence of sid gaps, nid-gap survival through the match projection, the
// obfuscated-scheme guard wired into the normalize pipeline (not just
// IsAllowedScheme in isolation), and the 2F fill-after-max rule yielding the
// identical allocation through both the play engine and the download facade.
package t08_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/download"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/player"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// fixture is the shape of testdata/fixture.json: one vod's raw play_sources and
// down_sources fields, each carrying sid/nid gaps.
type fixture struct {
	PlaySources json.RawMessage `json:"play_sources"`
	DownSources json.RawMessage `json:"down_sources"`
}

// loadFixture reads testdata/fixture.json and returns its raw JSON fields.
func loadFixture(t *testing.T) fixture {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "fixture.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	return f
}

// normalizePlay runs a raw play_sources value through the generic engine with
// the play URL scheme whitelist (the play write path has no facade).
func normalizePlay(t *testing.T, raw json.RawMessage) []sources.Source {
	t.Helper()
	src, err := sources.NormalizeSourceList(raw, sources.PlayURLSchemes)
	if err != nil {
		t.Fatalf("NormalizeSourceList(play) = %v, want nil", err)
	}
	return src
}

// normalizeDown runs a raw down_sources value through the download facade.
func normalizeDown(t *testing.T, raw json.RawMessage) []sources.Source {
	t.Helper()
	src, err := download.Normalize(raw)
	if err != nil {
		t.Fatalf("download.Normalize = %v, want nil", err)
	}
	return src
}

// toPlayerSources projects normalized sources to the (SID, Flag) pair the
// matching slice consumes — the columns v11 buildSources reads.
func toPlayerSources(src []sources.Source) []player.Source {
	out := make([]player.Source, len(src))
	for i, s := range src {
		out[i] = player.Source{SID: s.SID, Flag: s.Flag}
	}
	return out
}

func sids(src []sources.Source) []int {
	out := make([]int, len(src))
	for i, s := range src {
		out[i] = s.SID
	}
	return out
}

func nids(src []sources.Source, i int) []int {
	out := make([]int, len(src[i].URLs))
	for j, u := range src[i].URLs {
		out[j] = u.NID
	}
	return out
}

func matchedSids(matched []player.Matched) []int {
	out := make([]int, len(matched))
	for i, m := range matched {
		out[i] = m.SID
	}
	return out
}

// TestD02 is the domain-02 integration entry for this verification slice. It is
// selected by `go test -run '^TestD02$'`; the G02 subtree holds the
// 「播放/下载线路空档」 re-confirmations.
func TestD02(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("fixture_gaps_survive_play_and_down_pipeline", testFixtureGapsSurvivePipeline)
		t.Run("pure_digit_flag_matches_normalized_code", testPureDigitFlagMatches)
		t.Run("case_sensitive_flag_no_match", testCaseSensitiveFlagNoMatch)
		t.Run("player_sort_tie_breaks_by_sid_with_gaps", testPlayerSortTieBreaksBySID)
		t.Run("nid_gap_survives_match_projection", testNIDGapSurvivesMatch)
		t.Run("obfuscated_scheme_rejected_cross_module", testObfuscatedSchemeRejected)
		t.Run("2f_fill_after_max_identical_through_play_and_down", test2FFillAfterMaxIdentical)
	})
}

// testFixtureGapsSurvivePipeline drives the fixture through the full play and
// download read flows. sid gaps (play 1,3,5 / down 1,3,6) and the nid gap
// (1,2,4) must survive verbatim; the disabled dictionary lines (ghost /
// oldline) are dropped leaving a display gap; player_sort reorders the
// survivors; and TotalURLs accounts for both lists.
func testFixtureGapsSurvivePipeline(t *testing.T) {
	f := loadFixture(t)

	playSrc := normalizePlay(t, f.PlaySources)
	if want := []int{1, 3, 5}; !reflect.DeepEqual(sids(playSrc), want) {
		t.Fatalf("play sids = %v, want %v (sid gaps preserved)", sids(playSrc), want)
	}
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(playSrc, 0), want) {
		t.Fatalf("play source 0 nids = %v, want %v (nid gap preserved)", nids(playSrc, 0), want)
	}

	downSrc := normalizeDown(t, f.DownSources)
	if want := []int{1, 3, 6}; !reflect.DeepEqual(sids(downSrc), want) {
		t.Fatalf("down sids = %v, want %v (sid gaps preserved through facade)", sids(downSrc), want)
	}
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(downSrc, 0), want) {
		t.Fatalf("down source 0 nids = %v, want %v", nids(downSrc, 0), want)
	}

	// Player dictionary: dplayer enabled (sort 30), ikan enabled (sort 10),
	// ghost disabled. player_sort on reorders survivors to ikan(10) then
	// dplayer(30); ghost (sid 5) is dropped, leaving a display gap.
	players := player.Enabled([]player.Entry{
		{Code: "dplayer", Status: player.StatusEnabled, Sort: 30},
		{Code: "ikan", Status: player.StatusEnabled, Sort: 10},
		{Code: "ghost", Status: player.StatusDisabled, Sort: 5},
	})
	playGot := player.Match(toPlayerSources(playSrc), players, true)
	if want := []int{3, 1}; !reflect.DeepEqual(matchedSids(playGot), want) {
		t.Fatalf("play Match(playerSort=true) sids = %v, want %v", matchedSids(playGot), want)
	}
	if playGot[0].Player.Code != "ikan" || playGot[0].Player.Sort != 10 {
		t.Fatalf("first play matched = %+v, want ikan/10", playGot[0].Player)
	}
	if playGot[1].Player.Code != "dplayer" || playGot[1].Player.Sort != 30 {
		t.Fatalf("second play matched = %+v, want dplayer/30", playGot[1].Player)
	}

	// Downloader dictionary: http enabled (sort 20), thunder enabled (sort 5),
	// oldline disabled. player_sort on reorders to thunder(5) then http(20).
	downloaders := player.Enabled([]player.Entry{
		{Code: "http", Status: player.StatusEnabled, Sort: 20},
		{Code: "thunder", Status: player.StatusEnabled, Sort: 5},
		{Code: "oldline", Status: player.StatusDisabled, Sort: 1},
	})
	downGot := player.Match(toPlayerSources(downSrc), downloaders, true)
	if want := []int{3, 1}; !reflect.DeepEqual(matchedSids(downGot), want) {
		t.Fatalf("down Match(playerSort=true) sids = %v, want %v", matchedSids(downGot), want)
	}
	if downGot[0].Player.Code != "thunder" || downGot[0].Player.Sort != 5 {
		t.Fatalf("first down matched = %+v, want thunder/5", downGot[0].Player)
	}

	// Real sid values survive matching: never renumbered to 1,2.
	for _, m := range playGot {
		if m.SID != 1 && m.SID != 3 {
			t.Fatalf("matched play sid = %d, want 1 or 3", m.SID)
		}
	}

	// TotalURLs across both lists: play 5 (3+1+1) + down 5 (3+1+1) = 10.
	if got := sources.TotalURLs(playSrc, downSrc); got != 10 {
		t.Fatalf("TotalURLs(play, down) = %d, want 10", got)
	}
}

// testPureDigitFlagMatches verifies the cross-module seam where sources'
// normalizePlayCode rewrites a pure-digit flag "123" to "123_" at write time,
// and the player dictionary must therefore carry the "_"-suffixed code to
// match. Neither the read-only module nor the per-package unit tests wire these
// two slices together.
func testPureDigitFlagMatches(t *testing.T) {
	raw := json.RawMessage(`[{"sid":1,"flag":"123","urls":[{"url":"https://a.example.com/1"}]}]`)
	src := normalizePlay(t, raw)
	if src[0].Flag != "123_" {
		t.Fatalf("normalized flag = %q, want %q (pure-digit code suffixed)", src[0].Flag, "123_")
	}

	// Dictionary keyed by the rewritten code matches.
	matched := player.Match(toPlayerSources(src),
		player.Enabled([]player.Entry{{Code: "123_", Status: player.StatusEnabled, Sort: 1}}),
		false)
	if want := []int{1}; !reflect.DeepEqual(matchedSids(matched), want) {
		t.Fatalf("Match against '123_' sids = %v, want %v", matchedSids(matched), want)
	}

	// The un-suffixed code does not match: the stored flag is "123_", and the
	// exact-code map lookup is case-/byte-sensitive.
	unmatched := player.Match(toPlayerSources(src),
		player.Enabled([]player.Entry{{Code: "123", Status: player.StatusEnabled, Sort: 1}}),
		false)
	if len(unmatched) != 0 {
		t.Fatalf("Match against '123' = %v, want empty (stored flag is '123_')", matchedSids(unmatched))
	}
}

// testCaseSensitiveFlagNoMatch verifies the exact (case-sensitive) code match
// survives the full normalize → match pipeline: normalizePlayCode does not
// case-fold, so a flag written as "DPlayer" never matches a dictionary keyed
// "dplayer".
func testCaseSensitiveFlagNoMatch(t *testing.T) {
	raw := json.RawMessage(`[{"sid":1,"flag":"DPlayer","urls":[{"url":"https://a.example.com/1"}]}]`)
	src := normalizePlay(t, raw)
	if src[0].Flag != "DPlayer" {
		t.Fatalf("normalized flag = %q, want %q (no case folding)", src[0].Flag, "DPlayer")
	}

	got := player.Match(toPlayerSources(src),
		player.Enabled([]player.Entry{{Code: "dplayer", Status: player.StatusEnabled, Sort: 1}}),
		false)
	if len(got) != 0 {
		t.Fatalf("Match(case mismatch) = %v, want empty", matchedSids(got))
	}

	// The exact-case dictionary entry does match, proving the source line is
	// otherwise valid and the miss is purely the case difference.
	exact := player.Match(toPlayerSources(src),
		player.Enabled([]player.Entry{{Code: "DPlayer", Status: player.StatusEnabled, Sort: 1}}),
		false)
	if want := []int{1}; !reflect.DeepEqual(matchedSids(exact), want) {
		t.Fatalf("Match(exact case) sids = %v, want %v", matchedSids(exact), want)
	}
}

// testPlayerSortTieBreaksBySID verifies the player_sort ordering tie-break
// (sid ascending) in the presence of sid gaps: equal-sort lines with sids 1,3,5
// come back in sid order and keep their gap values.
func testPlayerSortTieBreaksBySID(t *testing.T) {
	raw := json.RawMessage(`[
		{"sid":5,"flag":"c","urls":[{"url":"https://c.example.com/1"}]},
		{"sid":1,"flag":"a","urls":[{"url":"https://a.example.com/1"}]},
		{"sid":3,"flag":"b","urls":[{"url":"https://b.example.com/1"}]}
	]`)
	src := normalizePlay(t, raw)

	players := player.Enabled([]player.Entry{
		{Code: "a", Status: player.StatusEnabled, Sort: 7},
		{Code: "b", Status: player.StatusEnabled, Sort: 7},
		{Code: "c", Status: player.StatusEnabled, Sort: 7},
	})
	got := player.Match(toPlayerSources(src), players, true)
	if want := []int{1, 3, 5}; !reflect.DeepEqual(matchedSids(got), want) {
		t.Fatalf("Match(sort tie) sids = %v, want %v (sid asc, gaps kept)", matchedSids(got), want)
	}
}

// testNIDGapSurvivesMatch verifies the nid gap survives the whole read flow:
// after matching, the surviving line's original source still carries nids
// [1,2,4] (never renumbered to 1,2,3) and the episode addresses are untouched.
func testNIDGapSurvivesMatch(t *testing.T) {
	raw := json.RawMessage(`[
		{"sid":1,"flag":"dplayer","urls":[
			{"nid":1,"name":"第1集","url":"https://a.example.com/1"},
			{"nid":2,"name":"第2集","url":"https://a.example.com/2"},
			{"nid":4,"name":"第4集","url":"https://a.example.com/4"}]},
		{"sid":3,"flag":"ghost","urls":[{"nid":1,"name":"第1集","url":"https://c.example.com/1"}]}
	]`)
	src := normalizePlay(t, raw)

	matched := player.Match(toPlayerSources(src),
		player.Enabled([]player.Entry{{Code: "dplayer", Status: player.StatusEnabled, Sort: 1}}),
		false)
	if want := []int{1}; !reflect.DeepEqual(matchedSids(matched), want) {
		t.Fatalf("matched sids = %v, want %v (ghost dropped)", matchedSids(matched), want)
	}

	// The surviving source (sid 1) keeps its nid gap and its episode payload.
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("surviving source nids = %v, want %v", nids(src, 0), want)
	}
	if src[0].URLs[2].NID != 4 || src[0].URLs[2].URL != "https://a.example.com/4" {
		t.Fatalf("surviving episode 4 = %+v, want nid=4 url kept", src[0].URLs[2])
	}
}

// testObfuscatedSchemeRejected verifies the obfuscated-scheme guard is wired
// into the normalize pipeline for both play and download paths, not just
// IsAllowedScheme in isolation: HTML-entity / percent / full-width encodings of
// javascript: must be rejected with validation_failed.
func testObfuscatedSchemeRejected(t *testing.T) {
	payloads := []string{
		"javascript:alert(1)",
		"javascript&#58;alert(1)",
		"javascript&#x3a;alert(1)",
		"javascript&#x3aalert(1)",
		"javascript%3Aalert(1)",
		"javascript：alert(1)",
	}
	for _, p := range payloads {
		raw := json.RawMessage(`[{"flag":"a","urls":[{"url":"` + p + `"}]}]`)
		if _, err := sources.NormalizeSourceList(raw, sources.PlayURLSchemes); err == nil {
			t.Fatalf("play normalize url=%q = nil, want validation_failed", p)
		}
		if _, err := download.Normalize(raw); err == nil || download.ValidationCode(err) != download.CodeValidationFailed {
			t.Fatalf("down normalize url=%q = %v, want validation_failed", p, err)
		}
	}
}

// test2FFillAfterMaxIdentical re-confirms the 2F allocation rule ([1,0,3,0] →
// [1,4,3,5], never filling the gap at 2) and proves the download facade does
// not diverge from the generic play engine: the same gap-bearing batch yields
// the identical sid/nid allocation through both paths.
func test2FFillAfterMaxIdentical(t *testing.T) {
	raw := json.RawMessage(`[
		{"sid":1,"flag":"a","urls":[{"nid":1,"url":"https://a.example.com/1"}]},
		{"flag":"new-a","urls":[{"url":"https://n.example.com/1"}]},
		{"sid":3,"flag":"c","urls":[
			{"nid":1,"url":"https://c.example.com/1"},
			{"url":"https://c.example.com/2"},
			{"nid":3,"url":"https://c.example.com/3"}]},
		{"flag":"new-b","urls":[{"url":"https://n.example.com/2"}]}
	]`)

	play := normalizePlay(t, raw)
	down := normalizeDown(t, raw)

	if want := []int{1, 4, 3, 5}; !reflect.DeepEqual(sids(play), want) {
		t.Fatalf("play sids = %v, want %v", sids(play), want)
	}
	if !reflect.DeepEqual(sids(play), sids(down)) {
		t.Fatalf("play sids %v != down sids %v (facade diverged)", sids(play), sids(down))
	}
	if want := []int{1, 4, 3}; !reflect.DeepEqual(nids(play, 2), want) {
		t.Fatalf("play source 2 nids = %v, want %v", nids(play, 2), want)
	}
	if !reflect.DeepEqual(nids(play, 2), nids(down, 2)) {
		t.Fatalf("play nids %v != down nids %v", nids(play, 2), nids(down, 2))
	}
}
