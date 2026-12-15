// Package vodsource is the D02 integration slice for the play / download
// source-line gap ("空档") behavior. It composes the three service slices that
// own the rules — server/service/vod/sources (generic validation + the
// gap-preserving sid/nid allocation), server/service/vod/download (the
// download facade over that engine) and server/service/vod/player (enable flag
// + exact-code matching + player_sort display ordering) — into the single read
// flow v11 VodPublicService::buildSources performs for both play (dict=player)
// and download (dict=downloader) lines.
//
// It owns no rule of its own: the only glue written here is the trivial
// []sources.Source → []player.Source projection (SID + Flag) that the matching
// slice consumes, exactly the columns buildSources reads. Everything else is a
// real call into the existing packages. No database, cache, network or HTTP
// adapter is involved; values are synthetic.
//
// Scope / 待联调 (pending wiring): the episodePage "locate sid/nid, emit an
// empty line/episode when missing" behavior (v11 issue #1089) and buildSources'
// display-field enrichment (show_name / tip / target / parse_url / i18n) are
// not implemented in any service slice yet; they are out of scope here and
// remain integration-layer wiring items. This package only verifies that the
// sid/nid gaps and the enabled-dict matching survive the full
// normalize → match → order pipeline for both play and download lines.
package vodsource

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/download"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/player"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// normalizePlay runs a raw play_sources field value through the generic
// sources engine with the play URL scheme whitelist (the play write path has no
// facade package; it calls the engine directly).
func normalizePlay(t *testing.T, raw string) []sources.Source {
	t.Helper()
	src, err := sources.NormalizeSourceList(json.RawMessage(raw), sources.PlayURLSchemes)
	if err != nil {
		t.Fatalf("NormalizeSourceList(play) = %v, want nil", err)
	}
	return src
}

// normalizeDown runs a raw down_sources field value through the download
// facade (download.Normalize wires the download URL scheme whitelist).
func normalizeDown(t *testing.T, raw string) []sources.Source {
	t.Helper()
	src, err := download.Normalize(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("download.Normalize = %v, want nil", err)
	}
	return src
}

// toPlayerSources projects the normalized sources to the (SID, Flag) pair the
// matching slice consumes — the same columns v11 buildSources reads from
// vod_play_source / vod_down_source.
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

// TestD02 is the domain-02 entry for this slice. It groups the nine
// play/download line-gap cases under the G02 subtree so
// `go test -run '^TestD02$'` selects every case instead of silently matching
// zero tests (a bare -run that finds no test still exits 0, which the evidence
// rules reject).
func TestD02(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("play_line_gap_survives_normalize_match_order", testPlayLineGapSurvivesNormalizeMatchOrder)
		t.Run("down_line_gap_survives_facade_match_order", testDownLineGapSurvivesFacadeMatchOrder)
		t.Run("play_down_gap_allocation_consistent", testPlayDownGapAllocationConsistent)
		t.Run("gap_rule_no_renumber_on_edit", testGapRuleNoRenumberOnEdit)
		t.Run("gap_rule_rejects_duplicate_sid_through_facade", testGapRuleRejectsDuplicateSidThroughFacade)
		t.Run("gap_rule_rejects_fill_overflow_through_facade", testGapRuleRejectsFillOverflowThroughFacade)
		t.Run("gap_rule_rejects_duplicate_nid_through_facade", testGapRuleRejectsDuplicateNidThroughFacade)
		t.Run("gap_rule_rejects_nid_fill_overflow_through_facade", testGapRuleRejectsNidFillOverflowThroughFacade)
		t.Run("download_whitelist_rejects_play_only_scheme", testDownloadWhitelistRejectsPlayOnlyScheme)
		t.Run("match_drops_unmatched_line_across_dicts", testMatchDropsUnmatchedLineAcrossDicts)
		t.Run("sort_canonical_order_through_both_paths", testSortCanonicalOrderThroughBothPaths)
	})
}

// testPlayLineGapSurvivesNormalizeMatchOrder drives the full play read flow:
// a raw play_sources field with sid gaps (1,3,5 — missing 2,4) and an nid gap
// (1,2,4 — missing 3) is normalized, matched against the enabled player
// dictionary and ordered by player_sort. The gaps must survive verbatim: the
// real sid values are never renumbered, the dropped line (flag matches a
// disabled player) leaves a display gap, and player_sort reorders the survivors
// by (player sort asc, sid asc).
func testPlayLineGapSurvivesNormalizeMatchOrder(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"dplayer","note":"高清","urls":[
			{"nid":1,"name":"第1集","url":"https://a.example.com/1"},
			{"nid":2,"name":"第2集","url":"https://a.example.com/2"},
			{"nid":4,"name":"第4集","url":"https://a.example.com/4"}]},
		{"sid":3,"flag":"ikan","urls":[{"nid":1,"name":"第1集","url":"https://b.example.com/1"}]},
		{"sid":5,"flag":"ghost","urls":[{"nid":1,"name":"第1集","url":"https://c.example.com/1"}]}
	]`

	src := normalizePlay(t, raw)
	// Gap preservation before matching: sid 2,4 are absent and stay absent.
	if want := []int{1, 3, 5}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("normalized sids = %v, want %v (gaps must be preserved)", sids(src), want)
	}
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("source 0 nids = %v, want %v (nid gap preserved)", nids(src, 0), want)
	}

	// Dictionary: dplayer enabled (sort 30), ikan enabled (sort 10), ghost
	// DISABLED (sort 5). Only enabled entries participate in matching.
	entries := []player.Entry{
		{Code: "dplayer", Status: player.StatusEnabled, Sort: 30},
		{Code: "ikan", Status: player.StatusEnabled, Sort: 10},
		{Code: "ghost", Status: player.StatusDisabled, Sort: 5},
	}
	players := player.Enabled(entries)

	// player_sort on: survivors reorder by (sort asc, sid asc) → ikan(10, sid 3)
	// then dplayer(30, sid 1). The disabled ghost line is dropped, so sid 5 is a
	// display gap.
	got := player.Match(toPlayerSources(src), players, true)
	if want := []int{3, 1}; !reflect.DeepEqual(matchedSids(got), want) {
		t.Fatalf("Match(playerSort=true) sids = %v, want %v", matchedSids(got), want)
	}
	// Real sid values survive: the survivors carry their original sid (1, 3),
	// never a renumbered 1,2.
	for _, m := range got {
		if m.SID != 1 && m.SID != 3 {
			t.Fatalf("matched sid = %d, want 1 or 3 (no renumber)", m.SID)
		}
	}
	if got[0].Player.Code != "ikan" || got[0].Player.Sort != 10 {
		t.Fatalf("first matched player = %+v, want ikan/10", got[0].Player)
	}

	// player_sort off: survivors keep sid-ascending order, gaps still preserved.
	gotOff := player.Match(toPlayerSources(src), players, false)
	if want := []int{1, 3}; !reflect.DeepEqual(matchedSids(gotOff), want) {
		t.Fatalf("Match(playerSort=false) sids = %v, want %v", matchedSids(gotOff), want)
	}
}

// TestDownLineGapSurvivesFacadeMatchOrder drives the download read flow through
// the download facade (which wires the download URL scheme whitelist) and the
// same matching slice over the downloader dictionary. sid/nid gaps survive the
// facade and the download-only schemes (ftp/magnet/ed2k/thunder) are accepted.
func testDownLineGapSurvivesFacadeMatchOrder(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"http","note":"HTTP","urls":[
			{"nid":1,"name":"第1集","url":"ftp://a.example.com/1"},
			{"nid":2,"name":"第2集","url":"magnet:?xt=urn:btih:abc"},
			{"nid":4,"name":"第4集","url":"ed2k://|file|x|1|abc|/"}]},
		{"sid":3,"flag":"thunder","urls":[{"nid":1,"name":"全片","url":"thunder://QUFodHRw"}]},
		{"sid":6,"flag":"oldline","urls":[{"nid":1,"name":"旧源","url":"https://d.example.com/1"}]}
	]`

	src := normalizeDown(t, raw)
	if want := []int{1, 3, 6}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("down sids = %v, want %v (gaps preserved through facade)", sids(src), want)
	}
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("down source 0 nids = %v, want %v", nids(src, 0), want)
	}

	// Downloader dictionary: http enabled, thunder enabled, oldline disabled.
	entries := []player.Entry{
		{Code: "http", Status: player.StatusEnabled, Sort: 20},
		{Code: "thunder", Status: player.StatusEnabled, Sort: 5},
		{Code: "oldline", Status: player.StatusDisabled, Sort: 1},
	}
	downloaders := player.Enabled(entries)

	// player_sort on: thunder(5, sid 3) then http(20, sid 1); oldline dropped.
	got := player.Match(toPlayerSources(src), downloaders, true)
	if want := []int{3, 1}; !reflect.DeepEqual(matchedSids(got), want) {
		t.Fatalf("down Match(playerSort=true) sids = %v, want %v", matchedSids(got), want)
	}
}

// TestPlayDownGapAllocationConsistent proves the download facade does not
// diverge from the generic engine: the same gap shape allocated through the
// play path (sources.NormalizeSourceList) and the download path
// (download.Normalize) yields identical sid/nid sequences, differing only in
// the scheme whitelist each path enforces.
func testPlayDownGapAllocationConsistent(t *testing.T) {
	shape := func(url string) string {
		return `[
			{"sid":1,"flag":"a","urls":[
				{"nid":1,"url":"` + url + `"},
				{"nid":2,"url":"` + url + `"},
				{"nid":4,"url":"` + url + `"}]},
			{"sid":3,"flag":"b","urls":[]}
		]`
	}

	play := normalizePlay(t, shape("https://a.example.com/x"))
	down := normalizeDown(t, shape("https://a.example.com/x"))

	if !reflect.DeepEqual(sids(play), sids(down)) {
		t.Fatalf("play sids %v != down sids %v", sids(play), sids(down))
	}
	if !reflect.DeepEqual(nids(play, 0), nids(down, 0)) {
		t.Fatalf("play nids %v != down nids %v", nids(play, 0), nids(down, 0))
	}
	if want := []int{1, 3}; !reflect.DeepEqual(sids(play), want) {
		t.Fatalf("sids = %v, want %v", sids(play), want)
	}
}

// TestGapRuleNoRenumberOnEdit pins the 2F rule end to end: when a batch mixes
// explicitly-given gaps with lines that omit their sequence number, the new
// lines are allocated AFTER the batch maximum (skipping used values), never
// filling the existing gap. [1,0,3,0] → [1,4,3,5], not [1,2,3,4].
func testGapRuleNoRenumberOnEdit(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"a","urls":[{"nid":1,"url":"https://a/1"}]},
		{"flag":"new-a","urls":[{"url":"https://n/1"}]},
		{"sid":3,"flag":"c","urls":[
			{"nid":1,"url":"https://c/1"},
			{"url":"https://c/2"},
			{"nid":3,"url":"https://c/3"}]},
		{"flag":"new-b","urls":[{"url":"https://n/2"}]}
	]`

	src := normalizePlay(t, raw)
	if want := []int{1, 4, 3, 5}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("sids = %v, want %v (gap at 2 must be kept, new lines fill after max)", sids(src), want)
	}
	if want := []int{1, 4, 3}; !reflect.DeepEqual(nids(src, 2), want) {
		t.Fatalf("source 2 nids = %v, want %v (nid gap at 2 kept)", nids(src, 2), want)
	}
}

// TestGapRuleRejectsDuplicateSidThroughFacade is the counter-example proving
// the gap rule's dedup still fires through the download facade: two lines
// claiming the same sid are validation_failed, never silently renumbered.
func testGapRuleRejectsDuplicateSidThroughFacade(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"a","urls":[{"url":"https://a/1"}]},
		{"sid":1,"flag":"b","urls":[{"url":"https://b/1"}]}
	]`
	_, err := download.Normalize(json.RawMessage(raw))
	if err == nil {
		t.Fatal("download.Normalize(duplicate sid) = nil, want validation_failed")
	}
	if got := download.ValidationCode(err); got != download.CodeValidationFailed {
		t.Fatalf("download.Normalize(duplicate sid) code = %q, want %q", got, download.CodeValidationFailed)
	}
}

// TestGapRuleRejectsFillOverflowThroughFacade pins the other terminal branch of
// the allocator: a line at the sid maximum followed by one that omits its sid
// cannot be filled and is rejected rather than wrapped or dropped.
func testGapRuleRejectsFillOverflowThroughFacade(t *testing.T) {
	raw := `[
		{"sid":255,"flag":"a","urls":[{"url":"https://a/1"}]},
		{"flag":"b","urls":[{"url":"https://b/1"}]}
	]`
	_, err := download.Normalize(json.RawMessage(raw))
	if err == nil {
		t.Fatal("download.Normalize(sid fill overflow) = nil, want validation_failed")
	}
	if got := download.ValidationCode(err); got != download.CodeValidationFailed {
		t.Fatalf("download.Normalize(fill overflow) code = %q, want %q", got, download.CodeValidationFailed)
	}
}

// testGapRuleRejectsDuplicateNidThroughFacade is the nid analogue of the sid
// duplicate counter-example: the gap-preserving allocator runs a separate
// AllocateSequence over each line's urls, so two episodes inside one line
// claiming the same nid are validation_failed through the download facade,
// never silently renumbered.
func testGapRuleRejectsDuplicateNidThroughFacade(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"a","urls":[
			{"nid":1,"url":"https://a/1"},
			{"nid":1,"url":"https://a/2"}]}
	]`
	_, err := download.Normalize(json.RawMessage(raw))
	if err == nil {
		t.Fatal("download.Normalize(duplicate nid) = nil, want validation_failed")
	}
	if got := download.ValidationCode(err); got != download.CodeValidationFailed {
		t.Fatalf("download.Normalize(duplicate nid) code = %q, want %q", got, download.CodeValidationFailed)
	}
}

// testGapRuleRejectsNidFillOverflowThroughFacade pins the nid terminal branch
// of the allocator: an episode at the nid maximum followed by one that omits
// its nid cannot be filled and is rejected rather than wrapped or dropped.
func testGapRuleRejectsNidFillOverflowThroughFacade(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"a","urls":[
			{"nid":65535,"url":"https://a/1"},
			{"url":"https://a/2"}]}
	]`
	_, err := download.Normalize(json.RawMessage(raw))
	if err == nil {
		t.Fatal("download.Normalize(nid fill overflow) = nil, want validation_failed")
	}
	if got := download.ValidationCode(err); got != download.CodeValidationFailed {
		t.Fatalf("download.Normalize(nid fill overflow) code = %q, want %q", got, download.CodeValidationFailed)
	}
}

// TestDownloadWhitelistRejectsPlayOnlyScheme verifies the play/download split
// at the integration seam: the same magnet URL the download facade accepts is
// rejected by the play engine, and the play-only rtmp scheme is rejected by the
// download facade. This is the cross-scheme boundary both facades must uphold.
func testDownloadWhitelistRejectsPlayOnlyScheme(t *testing.T) {
	// magnet is download-only: accepted by down, rejected by play.
	downSrc := normalizeDown(t, `[{"flag":"a","urls":[{"url":"magnet:?xt=urn:btih:abc"}]}]`)
	if len(downSrc) != 1 {
		t.Fatalf("down magnet normalize = %v, want 1 source", downSrc)
	}
	if _, err := sources.NormalizeSourceList(
		json.RawMessage(`[{"flag":"a","urls":[{"url":"magnet:?xt=urn:btih:abc"}]}]`),
		sources.PlayURLSchemes,
	); err == nil {
		t.Fatal("play magnet normalize = nil, want validation_failed")
	}

	// rtmp is play-only: rejected by the download facade.
	if _, err := download.Normalize(
		json.RawMessage(`[{"flag":"a","urls":[{"url":"rtmp://live.example.com/stream"}]}]`),
	); err == nil || download.ValidationCode(err) != download.CodeValidationFailed {
		t.Fatalf("down rtmp normalize = %v, want validation_failed", err)
	}
}

// TestMatchDropsUnmatchedLineAcrossDicts proves the matching slice drops a line
// whose flag matches no enabled dictionary entry for both play and download
// (the v11 buildSources `continue`), leaving that sid as a display gap while
// the other lines keep their real sid values.
func testMatchDropsUnmatchedLineAcrossDicts(t *testing.T) {
	raw := `[
		{"sid":1,"flag":"known","urls":[{"url":"https://a/1"}]},
		{"sid":3,"flag":"unknown","urls":[{"url":"https://b/1"}]}
	]`

	playSrc := normalizePlay(t, raw)
	playEntries := []player.Entry{{Code: "known", Status: player.StatusEnabled, Sort: 1}}
	playGot := player.Match(toPlayerSources(playSrc), player.Enabled(playEntries), false)
	if want := []int{1}; !reflect.DeepEqual(matchedSids(playGot), want) {
		t.Fatalf("play Match sids = %v, want %v (unknown flag dropped)", matchedSids(playGot), want)
	}

	downSrc := normalizeDown(t, raw)
	downEntries := []player.Entry{{Code: "known", Status: player.StatusEnabled, Sort: 1}}
	downGot := player.Match(toPlayerSources(downSrc), player.Enabled(downEntries), false)
	if want := []int{1}; !reflect.DeepEqual(matchedSids(downGot), want) {
		t.Fatalf("down Match sids = %v, want %v (unknown flag dropped)", matchedSids(downGot), want)
	}
}

// TestSortCanonicalOrderThroughBothPaths verifies the canonical read order
// (sid asc, nid asc) is applied identically by the generic engine and the
// download facade to a gap-bearing, out-of-order source list.
func testSortCanonicalOrderThroughBothPaths(t *testing.T) {
	mk := func() []sources.Source {
		return []sources.Source{
			{SID: 5, URLs: []sources.URL{{NID: 3}, {NID: 1}, {NID: 2}}},
			{SID: 2, URLs: []sources.URL{{NID: 1}}},
			{SID: 9, URLs: []sources.URL{{NID: 2}, {NID: 1}}},
		}
	}

	play := mk()
	sources.Sort(play)
	if want := []int{2, 5, 9}; !reflect.DeepEqual(sids(play), want) {
		t.Fatalf("sources.Sort sids = %v, want %v", sids(play), want)
	}
	if want := []int{1, 2, 3}; !reflect.DeepEqual(nids(play, 1), want) {
		t.Fatalf("sources.Sort source 5 nids = %v, want %v", nids(play, 1), want)
	}

	down := mk()
	download.Sort(down)
	if want := []int{2, 5, 9}; !reflect.DeepEqual(sids(down), want) {
		t.Fatalf("download.Sort sids = %v, want %v", sids(down), want)
	}
	if want := []int{1, 2, 3}; !reflect.DeepEqual(nids(down, 1), want) {
		t.Fatalf("download.Sort source 5 nids = %v, want %v", nids(down, 1), want)
	}
}
