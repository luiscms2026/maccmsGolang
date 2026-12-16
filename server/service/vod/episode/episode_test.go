package episode

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/player"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// TestD02 is the domain-02 entry for this slice. episodePage and buildSources
// are the A5 「前台播放/下载线路与集号」 display concerns, which carry no G
// number in domains/02-vod.md — they are recorded as a new item under N01.
// `go test -run '^TestD02$'` selects every case below, never a zero match.
func TestD02(t *testing.T) {
	t.Run("N01", func(t *testing.T) {
		t.Run("episode_page_locates_sid_and_nid", testEpisodePageLocatesSidAndNid)
		t.Run("episode_page_missing_sid_emits_empty_line", testEpisodePageMissingSid)
		t.Run("episode_page_missing_nid_keeps_urls_empties_identity", testEpisodePageMissingNid)
		t.Run("episode_page_down_has_no_player_js", testEpisodePageDownNoPlayerJS)
		t.Run("episode_page_prev_next_have_no_url_key", testEpisodePagePrevNextNoURLKey)
		t.Run("episode_page_composes_with_build_sources", testEpisodePageComposesWithBuildSources)
		t.Run("build_sources_play_enriches_player_fields", testBuildSourcesPlayEnrichment)
		t.Run("build_sources_down_enriches_downloader_fields", testBuildSourcesDownEnrichment)
		t.Run("build_sources_drops_unmatched_and_disabled", testBuildSourcesDropsUnmatched)
		t.Run("build_sources_i18n_show_name_fallback", testBuildSourcesI18nShowName)
		t.Run("build_sources_i18n_tip_overlay", testBuildSourcesI18nTip)
		t.Run("build_sources_blank_urls", testBuildSourcesBlankURLs)
		t.Run("build_sources_player_sort_ordering", testBuildSourcesPlayerSortOrdering)
		t.Run("build_sources_does_not_mutate_input", testBuildSourcesDoesNotMutateInput)
		t.Run("decode_options_preserves_tip_when_i18n_is_array", testDecodeOptionsPreservesTipWhenI18nIsArray)
	})
}

func norm(t *testing.T, raw string) []sources.Source {
	t.Helper()
	s, err := sources.NormalizeSourceList(json.RawMessage(raw), sources.PlayURLSchemes)
	if err != nil {
		t.Fatalf("NormalizeSourceList = %v, want nil", err)
	}
	return s
}

// jsonKeys marshals v and returns its top-level keys (nil value = absent).
func jsonKeys(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	return m
}

// testEpisodePageLocatesSidAndNid drives the happy path: sid 1 nid 2 is
// located, prev/next are the real adjacent episodes and player_js is the
// flag-derived script path.
func testEpisodePageLocatesSidAndNid(t *testing.T) {
	src := buildSourcesFor(t, `[
		{"sid":1,"flag":"dplayer","server":"srv","note":"高清","urls":[
			{"nid":1,"name":"第1集","url":"https://a/1"},
			{"nid":2,"name":"第2集","url":"https://a/2"},
			{"nid":4,"name":"第4集","url":"https://a/4"}]},
		{"sid":3,"flag":"ikan","urls":[{"nid":1,"name":"第1集","url":"https://b/1"}]}
	]`, []DictEntry{
		{Code: "dplayer", Status: player.StatusEnabled, Sort: 30, ShowName: "DPlayer"},
		{Code: "ikan", Status: player.StatusEnabled, Sort: 10, ShowName: "Ikan"},
	}, BuildParams{IsPlayer: true})

	page := EpisodePage(src, 1, 2, true)

	if page.Missing {
		t.Fatal("Missing = true, want false")
	}
	if page.Source.SID != 1 || page.Source.Flag != "dplayer" || page.Source.Server != "srv" || page.Source.Note != "高清" {
		t.Fatalf("Source = %+v, want sid=1 flag=dplayer server=srv note=高清", page.Source)
	}
	if page.Episode.NID != 2 || page.Episode.Name != "第2集" || page.Episode.URL != "https://a/2" {
		t.Fatalf("Episode = %+v, want nid=2 第2集 https://a/2", page.Episode)
	}
	if page.Prev == nil || page.Prev.NID != 1 || page.Prev.Name != "第1集" {
		t.Fatalf("Prev = %+v, want nid=1 第1集", page.Prev)
	}
	if page.Next == nil || page.Next.NID != 4 || page.Next.Name != "第4集" {
		t.Fatalf("Next = %+v, want nid=4 第4集", page.Next)
	}
	if page.PlayerJS == nil || *page.PlayerJS != "/player/dplayer.js" {
		t.Fatalf("PlayerJS = %v, want /player/dplayer.js", page.PlayerJS)
	}
}

// testEpisodePageMissingSid pins the v10 empty-line shape when the sid is out
// of range: the source keeps only the requested sid with empty identity and no
// urls, the episode is empty, and the page never 404s (Missing=true). The
// missing source must not carry the enrichment keys (show_name/tip/…).
func testEpisodePageMissingSid(t *testing.T) {
	src := buildSourcesFor(t, `[{"sid":1,"flag":"dplayer","urls":[{"nid":1,"name":"第1集","url":"https://a/1"}]}]`,
		[]DictEntry{{Code: "dplayer", Status: player.StatusEnabled, Sort: 1, ShowName: "DPlayer"}},
		BuildParams{IsPlayer: true})

	page := EpisodePage(src, 99, 3, true)

	if !page.Missing {
		t.Fatal("Missing = false, want true")
	}
	if page.Source.SID != 99 || page.Source.Flag != "" || page.Source.Server != "" || page.Source.Note != "" {
		t.Fatalf("Source = %+v, want sid=99 with empty identity", page.Source)
	}
	if len(page.Source.URLs) != 0 {
		t.Fatalf("Source.URLs = %v, want empty (sid missing)", page.Source.URLs)
	}
	if page.Episode.NID != 3 || page.Episode.Name != "" || page.Episode.URL != "" {
		t.Fatalf("Episode = %+v, want nid=3 empty", page.Episode)
	}
	if page.Prev == nil || page.Prev.NID != 2 || page.Prev.Name != "" {
		t.Fatalf("Prev = %+v, want nid=2 empty (nid>1)", page.Prev)
	}
	if page.Next != nil {
		t.Fatalf("Next = %+v, want nil", page.Next)
	}
	if page.PlayerJS == nil || *page.PlayerJS != "" {
		t.Fatalf("PlayerJS = %v, want empty string (present, empty)", page.PlayerJS)
	}
	keys := jsonKeys(t, page.Source)
	for _, absent := range []string{"show_name", "show_name_fallback", "tip", "target", "is_parse", "parse_url"} {
		if _, ok := keys[absent]; ok {
			t.Fatalf("missing source emitted %q, want absent (v11 literal {sid,flag,server,note,urls})", absent)
		}
	}
}

// testEpisodePageMissingNid pins the asymmetry of the missing branch: when the
// sid matches but the nid does not, the source's urls are KEPT while the
// flag/server/note identity is emptied (v11 episodePage's `$urls`).
func testEpisodePageMissingNid(t *testing.T) {
	src := buildSourcesFor(t, `[{"sid":1,"flag":"dplayer","server":"srv","urls":[
		{"nid":1,"name":"第1集","url":"https://a/1"},
		{"nid":2,"name":"第2集","url":"https://a/2"}]}]`,
		[]DictEntry{{Code: "dplayer", Status: player.StatusEnabled, Sort: 1, ShowName: "DPlayer"}},
		BuildParams{IsPlayer: true})

	page := EpisodePage(src, 1, 7, true)

	if !page.Missing {
		t.Fatal("Missing = false, want true")
	}
	if page.Source.SID != 1 || page.Source.Flag != "" || page.Source.Server != "" {
		t.Fatalf("Source identity = %+v, want sid=1 with empty flag/server", page.Source)
	}
	if len(page.Source.URLs) != 2 || page.Source.URLs[0].NID != 1 || page.Source.URLs[1].NID != 2 {
		t.Fatalf("Source.URLs = %+v, want the source's two real urls kept", page.Source.URLs)
	}
	if page.Episode.NID != 7 || page.Episode.URL != "" {
		t.Fatalf("Episode = %+v, want nid=7 empty", page.Episode)
	}
	if page.Prev == nil || page.Prev.NID != 6 || page.Prev.Name != "" {
		t.Fatalf("Prev = %+v, want nid=6 empty", page.Prev)
	}
	if page.Next != nil {
		t.Fatalf("Next = %+v, want nil", page.Next)
	}
}

// testEpisodePageDownNoPlayerJS verifies the download page shape: withPlayerJs
// is false, so the player_js key is absent entirely (v11 WebDownHttpTest
// asserts array_key_exists('player_js') === false).
func testEpisodePageDownNoPlayerJS(t *testing.T) {
	src := buildSourcesFor(t, `[{"sid":1,"flag":"thunder","urls":[{"nid":1,"name":"全片","url":"https://d/1"}]}]`,
		[]DictEntry{{Code: "thunder", Status: player.StatusEnabled, Sort: 1, ShowName: "Thunder"}},
		BuildParams{IsPlayer: false})

	page := EpisodePage(src, 1, 1, false)

	if page.Missing {
		t.Fatal("Missing = true, want false")
	}
	if page.PlayerJS != nil {
		t.Fatalf("PlayerJS = %v, want nil (down page has no player_js key)", page.PlayerJS)
	}
	keys := jsonKeys(t, page)
	if _, ok := keys["player_js"]; ok {
		t.Fatalf("down Page emitted player_js, want absent")
	}
	if page.Source.Flag != "thunder" || page.Episode.URL != "https://d/1" {
		t.Fatalf("down page locate = %+v / %+v, want thunder / https://d/1", page.Source, page.Episode)
	}
}

// testEpisodePagePrevNextNoURLKey pins the prev/next shape: v11 writes only
// {nid, name}, never a url key.
func testEpisodePagePrevNextNoURLKey(t *testing.T) {
	src := buildSourcesFor(t, `[{"sid":1,"flag":"dplayer","urls":[
		{"nid":1,"name":"第1集","url":"https://a/1"},
		{"nid":2,"name":"第2集","url":"https://a/2"}]}]`,
		[]DictEntry{{Code: "dplayer", Status: player.StatusEnabled, Sort: 1, ShowName: "DPlayer"}},
		BuildParams{IsPlayer: true})

	page := EpisodePage(src, 1, 2, true)
	if page.Prev == nil || page.Next != nil {
		t.Fatalf("Prev=%+v Next=%+v, want prev set, next nil", page.Prev, page.Next)
	}
	prevKeys := jsonKeys(t, page.Prev)
	if _, ok := prevKeys["url"]; ok {
		t.Fatalf("prev emitted url key, want only {nid,name}")
	}
	if _, ok := prevKeys["nid"]; !ok {
		t.Fatalf("prev missing nid key: %v", prevKeys)
	}
	if _, ok := prevKeys["name"]; !ok {
		t.Fatalf("prev missing name key: %v", prevKeys)
	}
}

// testEpisodePageComposesWithBuildSources drives the v11 composition:
// buildSources filters disabled/unknown lines and enriches the survivors, then
// episodePage locates on that enriched result — a sid that was filtered out is
// reported missing, and a surviving sid carries its enrichment fields.
func testEpisodePageComposesWithBuildSources(t *testing.T) {
	raw := norm(t, `[
		{"sid":1,"flag":"on","server":"srv","urls":[{"nid":1,"name":"第1集","url":"https://a/1"}]},
		{"sid":2,"flag":"off","urls":[{"nid":1,"name":"第1集","url":"https://b/1"}]}
	]`)
	dict := []DictEntry{
		{Code: "on", Status: player.StatusEnabled, Sort: 1, ShowName: "On", Tip: "在线"},
		{Code: "off", Status: player.StatusDisabled, Sort: 2, ShowName: "Off"},
	}

	enriched := BuildSources(raw, dict, BuildParams{IsPlayer: true})

	if len(enriched) != 1 || enriched[0].SID != 1 {
		t.Fatalf("BuildSources = %+v, want only sid=1 (sid=2 disabled dropped)", enriched)
	}

	found := EpisodePage(enriched, 1, 1, true)
	if found.Missing {
		t.Fatalf("EpisodePage(sid=1) Missing=true, want false")
	}
	if found.Source.ShowName == nil || *found.Source.ShowName != "On" {
		t.Fatalf("found Source.ShowName = %v, want On (enrichment carried through)", found.Source.ShowName)
	}

	miss := EpisodePage(enriched, 2, 1, true)
	if !miss.Missing {
		t.Fatalf("EpisodePage(sid=2) Missing=false, want true (sid filtered by buildSources)")
	}
}

// testBuildSourcesPlayEnrichment drives the play dimension (dict=player): the
// show_name comes from the column, tip from the column, target/is_parse/
// parse_url are populated, and note/sid/urls are preserved in sid order.
func testBuildSourcesPlayEnrichment(t *testing.T) {
	src := norm(t, `[
		{"sid":2,"flag":"ikan","note":"备线","urls":[{"nid":1,"name":"第1集","url":"https://b/1"}]},
		{"sid":1,"flag":"dplayer","server":"srv","note":"高清","urls":[
			{"nid":1,"name":"第1集","url":"https://a/1"},
			{"nid":2,"name":"第2集","url":"https://a/2"}]}
	]`)

	dict := []DictEntry{
		{Code: "dplayer", Status: player.StatusEnabled, Sort: 30, ShowName: "DPlayer", Tip: "高清播放", Target: 1, IsParse: 1, ParseURL: "https://parse.example/"},
		{Code: "ikan", Status: player.StatusEnabled, Sort: 10, ShowName: "Ikan", Tip: "备用", Target: 0, IsParse: 0, ParseURL: ""},
	}

	got := BuildSources(src, dict, BuildParams{IsPlayer: true})

	if len(got) != 2 {
		t.Fatalf("BuildSources len = %d, want 2", len(got))
	}
	// playerSort off → sid asc: sid 1 (dplayer), sid 2 (ikan).
	if got[0].SID != 1 || got[0].Flag != "dplayer" {
		t.Fatalf("got[0] = %+v, want sid=1 dplayer", got[0])
	}
	if got[0].ShowName == nil || *got[0].ShowName != "DPlayer" || got[0].ShowNameFallback == nil || *got[0].ShowNameFallback {
		t.Fatalf("show_name = %v fallback=%v, want DPlayer false", got[0].ShowName, got[0].ShowNameFallback)
	}
	if got[0].Tip == nil || *got[0].Tip != "高清播放" {
		t.Fatalf("tip = %v, want 高清播放", got[0].Tip)
	}
	if got[0].Target == nil || *got[0].Target != 1 || got[0].IsParse == nil || *got[0].IsParse != 1 || got[0].ParseURL == nil || *got[0].ParseURL != "https://parse.example/" {
		t.Fatalf("player fields = %+v, want target=1 is_parse=1 parse_url set", got[0])
	}
	if got[0].Server != "srv" || got[0].Note != "高清" {
		t.Fatalf("server/note = %q/%q, want srv/高清", got[0].Server, got[0].Note)
	}
	if len(got[0].URLs) != 2 || got[0].URLs[1].URL != "https://a/2" {
		t.Fatalf("urls = %+v, want two non-blank urls", got[0].URLs)
	}
	if got[1].SID != 2 || got[1].Flag != "ikan" {
		t.Fatalf("got[1] = %+v, want sid=2 ikan", got[1])
	}
}

// testBuildSourcesDownEnrichment drives the download dimension (dict=
// downloader): tip comes from options.tip (not the Tip column), and target/
// is_parse/parse_url are absent from the JSON (v11 does not write those three
// keys for the download dimension).
func testBuildSourcesDownEnrichment(t *testing.T) {
	src := norm(t, `[{"sid":1,"flag":"http","note":"HTTP","urls":[{"nid":1,"name":"全片","url":"https://d/1"}]}]`)

	dict := []DictEntry{
		{
			Code:     "http",
			Status:   player.StatusEnabled,
			Sort:     20,
			ShowName: "HTTP 下载",
			Tip:      "ignored-column",
			Target:   7, IsParse: 7, ParseURL: "ignored",
			Options: []byte(`{"tip":"下载提示"}`),
		},
	}

	got := BuildSources(src, dict, BuildParams{IsPlayer: false})

	if len(got) != 1 {
		t.Fatalf("BuildSources len = %d, want 1", len(got))
	}
	if got[0].ShowName == nil || *got[0].ShowName != "HTTP 下载" {
		t.Fatalf("show_name = %v, want HTTP 下载", got[0].ShowName)
	}
	if got[0].Tip == nil || *got[0].Tip != "下载提示" {
		t.Fatalf("tip = %v, want 下载提示 (from options.tip)", got[0].Tip)
	}
	if got[0].Target != nil || got[0].IsParse != nil || got[0].ParseURL != nil {
		t.Fatalf("down player-only fields = %+v, want nil (not emitted for downloader)", got[0])
	}
	keys := jsonKeys(t, got[0])
	for _, absent := range []string{"target", "is_parse", "parse_url"} {
		if _, ok := keys[absent]; ok {
			t.Fatalf("down EnrichedSource emitted %q, want absent", absent)
		}
	}
}

// testBuildSourcesDropsUnmatched pins the v11 `continue`: a line whose flag
// matches no enabled dictionary entry (unknown code, or a disabled entry) is
// dropped, leaving a display gap while the survivors keep their real sids.
func testBuildSourcesDropsUnmatched(t *testing.T) {
	src := norm(t, `[
		{"sid":1,"flag":"known","urls":[{"nid":1,"url":"https://a/1"}]},
		{"sid":3,"flag":"unknown","urls":[{"nid":1,"url":"https://b/1"}]},
		{"sid":5,"flag":"ghost","urls":[{"nid":1,"url":"https://c/1"}]}
	]`)

	dict := []DictEntry{
		{Code: "known", Status: player.StatusEnabled, Sort: 1, ShowName: "Known"},
		{Code: "ghost", Status: player.StatusDisabled, Sort: 5, ShowName: "Ghost"},
	}

	got := BuildSources(src, dict, BuildParams{IsPlayer: true})

	if len(got) != 1 || got[0].SID != 1 || got[0].Flag != "known" {
		t.Fatalf("BuildSources = %+v, want only sid=1 known (unknown+disabled dropped)", got)
	}
}

// testBuildSourcesI18nShowName pins the pick fallback semantics for a
// non-default language: a non-empty translation replaces the column name with
// fallback=false; a missing translation returns the default name with
// fallback=true; the default language always has fallback=false.
func testBuildSourcesI18nShowName(t *testing.T) {
	src := norm(t, `[
		{"sid":1,"flag":"a","urls":[{"nid":1,"url":"https://a/1"}]},
		{"sid":2,"flag":"b","urls":[{"nid":1,"url":"https://b/1"}]}
	]`)
	dict := []DictEntry{
		{Code: "a", Status: player.StatusEnabled, Sort: 1, ShowName: "PlayerA", Options: []byte(`{"i18n":{"en":{"show_name":"Player A EN"}}}`)},
		{Code: "b", Status: player.StatusEnabled, Sort: 2, ShowName: "PlayerB", Options: []byte(`{"i18n":{}}`)},
	}

	got := BuildSources(src, dict, BuildParams{IsPlayer: true, Lang: "en", DefaultLang: "zh-Hans"})

	if len(got) != 2 {
		t.Fatalf("BuildSources len = %d, want 2", len(got))
	}
	if got[0].ShowName == nil || *got[0].ShowName != "Player A EN" || got[0].ShowNameFallback == nil || *got[0].ShowNameFallback {
		t.Fatalf("a show_name = %v fallback=%v, want translated false", got[0].ShowName, got[0].ShowNameFallback)
	}
	if got[1].ShowName == nil || *got[1].ShowName != "PlayerB" || got[1].ShowNameFallback == nil || !*got[1].ShowNameFallback {
		t.Fatalf("b show_name = %v fallback=%v, want default true", got[1].ShowName, got[1].ShowNameFallback)
	}

	// Default language: no fallback flag even when a translation exists.
	gotDef := BuildSources(src, dict, BuildParams{IsPlayer: true, Lang: "zh-Hans", DefaultLang: "zh-Hans"})
	if gotDef[0].ShowName == nil || *gotDef[0].ShowName != "PlayerA" || gotDef[0].ShowNameFallback == nil || *gotDef[0].ShowNameFallback {
		t.Fatalf("default-lang show_name = %v fallback=%v, want PlayerA false", gotDef[0].ShowName, gotDef[0].ShowNameFallback)
	}
}

// testBuildSourcesI18nTip pins the tip translation overlay: only a non-default
// language with a non-empty translated tip overrides the column/options tip.
func testBuildSourcesI18nTip(t *testing.T) {
	src := norm(t, `[{"sid":1,"flag":"a","urls":[{"nid":1,"url":"https://a/1"}]}]`)
	dict := []DictEntry{
		{Code: "a", Status: player.StatusEnabled, Sort: 1, ShowName: "A", Tip: "原生提示", Options: []byte(`{"i18n":{"en":{"tip":"Translated tip"}}}`)},
	}

	// Non-default lang with translation → translated tip.
	got := BuildSources(src, dict, BuildParams{IsPlayer: true, Lang: "en", DefaultLang: "zh-Hans"})
	if got[0].Tip == nil || *got[0].Tip != "Translated tip" {
		t.Fatalf("tip = %v, want Translated tip", got[0].Tip)
	}

	// Default lang → column tip untouched.
	gotDef := BuildSources(src, dict, BuildParams{IsPlayer: true, Lang: "zh-Hans", DefaultLang: "zh-Hans"})
	if gotDef[0].Tip == nil || *gotDef[0].Tip != "原生提示" {
		t.Fatalf("default-lang tip = %v, want 原生提示", gotDef[0].Tip)
	}
}

// testBuildSourcesBlankURLs verifies the present() cleared-address view: every
// episode url is blanked while name/nid survive.
func testBuildSourcesBlankURLs(t *testing.T) {
	src := norm(t, `[{"sid":1,"flag":"a","urls":[
		{"nid":1,"name":"第1集","url":"https://a/1"},
		{"nid":2,"name":"第2集","url":"https://a/2"}]}]`)
	dict := []DictEntry{{Code: "a", Status: player.StatusEnabled, Sort: 1, ShowName: "A"}}

	got := BuildSources(src, dict, BuildParams{IsPlayer: true, BlankURLs: true})

	if len(got) != 1 || len(got[0].URLs) != 2 {
		t.Fatalf("BuildSources = %+v, want 1 source 2 urls", got)
	}
	if got[0].URLs[0].URL != "" || got[0].URLs[1].URL != "" {
		t.Fatalf("urls = %+v, want blanked", got[0].URLs)
	}
	if got[0].URLs[0].NID != 1 || got[0].URLs[0].Name != "第1集" {
		t.Fatalf("urls[0] = %+v, want nid=1 第1集 (name/nid kept)", got[0].URLs[0])
	}
}

// testBuildSourcesPlayerSortOrdering pins the v10 player_sort rule: with more
// than one survivor the lines are re-ordered by (dict sort asc, sid asc); with
// the switch off the sid-ascending order is kept.
func testBuildSourcesPlayerSortOrdering(t *testing.T) {
	src := norm(t, `[
		{"sid":1,"flag":"a","urls":[{"nid":1,"url":"https://a/1"}]},
		{"sid":2,"flag":"b","urls":[{"nid":1,"url":"https://b/1"}]},
		{"sid":3,"flag":"c","urls":[{"nid":1,"url":"https://c/1"}]}
	]`)
	dict := []DictEntry{
		{Code: "a", Status: player.StatusEnabled, Sort: 30, ShowName: "A"},
		{Code: "b", Status: player.StatusEnabled, Sort: 10, ShowName: "B"},
		{Code: "c", Status: player.StatusEnabled, Sort: 10, ShowName: "C"},
	}

	got := BuildSources(src, dict, BuildParams{IsPlayer: true, PlayerSort: true})
	if want := []int{2, 3, 1}; !reflect.DeepEqual(sidsOf(got), want) {
		t.Fatalf("player_sort sids = %v, want %v (sort asc, sid tie-break)", sidsOf(got), want)
	}

	gotOff := BuildSources(src, dict, BuildParams{IsPlayer: true, PlayerSort: false})
	if want := []int{1, 2, 3}; !reflect.DeepEqual(sidsOf(gotOff), want) {
		t.Fatalf("player_sort off sids = %v, want %v (sid asc)", sidsOf(gotOff), want)
	}
}

// testBuildSourcesDoesNotMutateInput pins the deep-copy fix: BuildSources must
// restore the canonical order on a private copy, never re-order the caller's
// source or url slices.
func testBuildSourcesDoesNotMutateInput(t *testing.T) {
	src := norm(t, `[
		{"sid":2,"flag":"a","urls":[{"nid":2,"name":"第2集","url":"https://a/2"},{"nid":1,"name":"第1集","url":"https://a/1"}]},
		{"sid":1,"flag":"b","urls":[{"nid":1,"name":"第1集","url":"https://b/1"}]}
	]`)
	dict := []DictEntry{
		{Code: "a", Status: player.StatusEnabled, Sort: 1, ShowName: "A"},
		{Code: "b", Status: player.StatusEnabled, Sort: 2, ShowName: "B"},
	}

	BuildSources(src, dict, BuildParams{IsPlayer: true, PlayerSort: true})

	if src[0].SID != 2 || src[1].SID != 1 {
		t.Fatalf("caller source order mutated: %v, want [sid=2 sid=1]", sidsOfRaw(src))
	}
	if src[0].URLs[0].NID != 2 || src[0].URLs[1].NID != 1 {
		t.Fatalf("caller url order mutated: %v, want [nid=2 nid=1]", nidsOf(src[0].URLs))
	}
}

func sidsOf(src []EnrichedSource) []int {
	out := make([]int, len(src))
	for i, s := range src {
		out[i] = s.SID
	}
	return out
}

func sidsOfRaw(src []sources.Source) []int {
	out := make([]int, len(src))
	for i, s := range src {
		out[i] = s.SID
	}
	return out
}

func nidsOf(urls []sources.URL) []int {
	out := make([]int, len(urls))
	for i, u := range urls {
		out[i] = u.NID
	}
	return out
}

// buildSourcesFor normalizes raw JSON sources and runs BuildSources, returning
// the enriched lines EpisodePage consumes.
func buildSourcesFor(t *testing.T, raw string, dict []DictEntry, p BuildParams) []EnrichedSource {
	t.Helper()
	return BuildSources(norm(t, raw), dict, p)
}

// testDecodeOptionsPreservesTipWhenI18nIsArray pins the P1 fix: a legal stored
// shape whose `i18n` is an empty array must not discard `options.tip` (v11
// decodeOptions uses json_decode(..., true) and keeps tip).
func testDecodeOptionsPreservesTipWhenI18nIsArray(t *testing.T) {
	opts := DecodeOptions([]byte(`{"description":"","tip":"只有提示","i18n":[]}`))
	if opts.Tip != "只有提示" {
		t.Fatalf("Tip = %q, want 只有提示 (must survive i18n=[])", opts.Tip)
	}
	if len(opts.I18n) != 0 {
		t.Fatalf("I18n = %v, want empty (i18n=[] is no overlay)", opts.I18n)
	}

	// And the same options must enrich a downloader tip end-to-end.
	src := norm(t, `[{"sid":1,"flag":"http","urls":[{"nid":1,"name":"全片","url":"https://d/1"}]}]`)
	dict := []DictEntry{{Code: "http", Status: player.StatusEnabled, Sort: 1, ShowName: "HTTP", Options: []byte(`{"description":"","tip":"只有提示","i18n":[]}`)}}
	got := BuildSources(src, dict, BuildParams{IsPlayer: false})
	if got[0].Tip == nil || *got[0].Tip != "只有提示" {
		t.Fatalf("downloader tip = %v, want 只有提示 (end-to-end)", got[0].Tip)
	}
}
