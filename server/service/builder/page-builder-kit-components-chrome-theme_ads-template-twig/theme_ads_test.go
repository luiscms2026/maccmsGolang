package themeads

import (
	"bytes"
	"strings"
	"testing"
)

func renderString(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// collapseWS squashes every run of whitespace to a single space and trims.
func collapseWS(s string) string { return strings.Join(strings.Fields(s), " ") }

func visibleAds() Ads {
	return Ads{
		All:  CodeSlot{Btn: true, Content: `<i id="all"></i>`},
		VodW: CodeSlot{Btn: true, Content: `<i id="vod_w"></i>`},
		ArtW: CodeSlot{Btn: true, Content: `<i id="art_w"></i>`},
		VodR: CodeSlot{Btn: true, Content: `<i id="vod_r"></i>`},
		ArtR: CodeSlot{Btn: true, Content: `<i id="art_r"></i>`},
	}
}

// --- slot dispatch / gating (negative cases) ---

func TestRenderEmptySlot(t *testing.T) {
	if got := renderString(t, Config{Visible: true, Ads: visibleAds()}); got != "" {
		t.Fatalf("empty slot must render nothing, got %q", got)
	}
}

func TestRenderUnknownSlot(t *testing.T) {
	if got := renderString(t, Config{Props: Props{Slot: "hero"}, Visible: true, Ads: visibleAds()}); got != "" {
		t.Fatalf("unknown slot must render nothing, got %q", got)
	}
}

func TestRenderNotVisible(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: false, Ads: visibleAds()})
	if got != "" {
		t.Fatalf("ads_visible=false must render nothing, got %q", got)
	}
}

func TestRenderGroupBtnOff(t *testing.T) {
	ads := visibleAds()
	ads.All.Btn = false
	if got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: true, Ads: ads}); got != "" {
		t.Fatalf("group btn=false must render nothing, got %q", got)
	}
}

func TestRenderEmptyPayload(t *testing.T) {
	ads := visibleAds()
	ads.All = CodeSlot{Btn: true} // no content, no pic
	if got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: true, Ads: ads}); got != "" {
		t.Fatalf("empty payload must render nothing, got %q", got)
	}
}

// --- code-or-pic slots ---

func TestRenderAllCodeWins(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: true, Ads: visibleAds()})
	for _, want := range []string{
		`<div class="pannel ads_all clearfix" data-component="theme_ads" data-slot="all">`,
		`<div class="ads ads_w"><i id="all"></i></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("all code render missing %q\nfull: %s", want, got)
		}
	}
}

func TestRenderCodeSlotPicFallback(t *testing.T) {
	ads := visibleAds()
	ads.VodW = CodeSlot{Btn: true, Pic: "uploads/vod_w.png", Link: "https://ad.example/"}
	got := renderString(t, Config{Props: Props{Slot: "vod_w"}, Visible: true, Ads: ads})
	for _, want := range []string{
		`<div class="pannel ads_box clearfix" data-component="theme_ads" data-slot="vod_w">`,
		`<a href="https://ad.example/" target="_blank" rel="nofollow noopener">`,
		`<img src="/uploads/vod_w.png" alt="" style="width:100%;height:auto;object-fit:cover;display:block;" loading="lazy">`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("vod_w pic fallback missing %q\nfull: %s", want, got)
		}
	}
}

func TestRenderCodeSlotWrappers(t *testing.T) {
	cases := []struct {
		slot  string
		wrap  string
		inner string
	}{
		{"art_w", `class="ads_art clearfix" style="margin: 0.2rem 0;"`, `class="ads ads_w"`},
		{"vod_r", `class="pannel clearfix"`, `class="ads right_ads"`},
		{"art_r", `class="ads_rbox hidden_xs hidden_mi"`, `class="ads right_ads"`},
	}
	for _, c := range cases {
		got := renderString(t, Config{Props: Props{Slot: c.slot}, Visible: true, Ads: visibleAds()})
		if !strings.Contains(got, c.wrap) || !strings.Contains(got, c.inner) {
			t.Fatalf("%s wrapper mismatch\nfull: %s", c.slot, got)
		}
		if !strings.Contains(got, `data-slot="`+c.slot+`"`) {
			t.Fatalf("%s missing data-slot\nfull: %s", c.slot, got)
		}
	}
}

// --- double ---

func TestRenderDouble(t *testing.T) {
	ads := Ads{Double: DoubleSlot{
		Btn: true, W: "52px", H: "52px",
		PicLeft: "uploads/l.png", PicRight: "uploads/r.png",
	}}
	got := renderString(t, Config{Props: Props{Slot: "double"}, Visible: true, Ads: ads})
	ordered := collapseWS(got)
	for _, want := range []string{
		`<div id="LeftDiv" class="hl_ads_double" data-component="theme_ads" data-slot="double" style="width: 52px;height: 52px;">`,
		`<a class="close_ads_lbtn" href="javascript:void(0)" aria-label="关闭" data-lang-aria-label="string_close">`,
		`<img src="/uploads/l.png" alt="" loading="lazy">`,
		`<div id="RightDiv" class="hl_ads_double" style="width: 52px;height: 52px;">`,
		`<a class="close_ads_rbtn" href="javascript:void(0)" aria-label="关闭" data-lang-aria-label="string_close">`,
		`<img src="/uploads/r.png" alt="" loading="lazy">`,
	} {
		if !strings.Contains(ordered, want) {
			t.Fatalf("double missing %q\nfull: %s", want, ordered)
		}
	}
	// Only LeftDiv carries data-component/data-slot.
	if strings.Count(got, `data-component="theme_ads"`) != 1 {
		t.Fatalf("double must carry data-component exactly once (LeftDiv), got:\n%s", got)
	}
}

func TestRenderDoubleSizeDefaultAndSidePriority(t *testing.T) {
	// empty w/h -> 100px/300px; side pic wins over common pic.
	ads := Ads{Double: DoubleSlot{
		Btn: true,
		Pic: "uploads/common.png", PicMobile: "uploads/common_m.png",
		PicRight: "uploads/right.png", LinkRight: "https://ad.example/right",
	}}
	got := renderString(t, Config{Props: Props{Slot: "double"}, Visible: true, Ads: ads})
	if !strings.Contains(got, `style="width: 100px;height: 300px;"`) {
		t.Fatalf("double size default mismatch: %s", got)
	}
	// left falls back to common pic, right uses its own pic + link.
	if !strings.Contains(got, `<img src="/uploads/common.png"`) {
		t.Fatalf("left must fall back to common pic: %s", got)
	}
	if !strings.Contains(got, `<a href="https://ad.example/right" target="_blank" rel="nofollow noopener"><img src="/uploads/right.png"`) {
		t.Fatalf("right must use side pic + side link: %s", got)
	}
}

func TestRenderDoubleContentWins(t *testing.T) {
	ads := Ads{Double: DoubleSlot{Btn: true, Content: `<i id="dl"></i>`, PicLeft: "uploads/l.png", PicRight: "uploads/r.png"}}
	got := renderString(t, Config{Props: Props{Slot: "double"}, Visible: true, Ads: ads})
	if strings.Count(got, `<i id="dl"></i>`) != 2 {
		t.Fatalf("double content must be emitted on both sides: %s", got)
	}
	if strings.Contains(got, "uploads/l.png") || strings.Contains(got, "uploads/r.png") {
		t.Fatalf("content wins over pictures: %s", got)
	}
}

// --- play ---

func TestRenderPlay(t *testing.T) {
	ads := Ads{Play: PlaySlot{
		Btn: true, Tbtn: true, Title: "剧集广告", Link: "https://ad.example/play",
		Pic: "uploads/play.png", PicMobile: "uploads/play_m.png",
	}}
	got := renderString(t, Config{Props: Props{Slot: "play"}, Visible: true, Ads: ads})
	for _, want := range []string{
		`<div class="pb-theme-ads-play" data-component="theme_ads" data-slot="play">`,
		`<a target="_blank" rel="nofollow" href="https://ad.example/play" title="剧集广告">`,
		`<span class="pb-theme-ads-play__tip" data-lang="string_ads_gg">广告</span>`,
		`<strong>剧集广告</strong>`,
		`<em data-lang="string_ads_sbkk">随便看看</em>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("play missing %q\nfull: %s", want, got)
		}
	}
	// PC/mobile dual picture.
	if !strings.Contains(got, `<picture>`) || !strings.Contains(got, `media="(max-width: 640px)"`) {
		t.Fatalf("play dual-pic must emit a <picture>: %s", got)
	}
}

// --- banner1 ---

func TestRenderBanner1(t *testing.T) {
	cfg := Config{
		Props:   Props{Slot: "banner1"},
		Visible: true,
		Slots: Slots{Banner1: []SlotRow{
			{URL: "https://ad.example/a", Image: "uploads/b1.png", Note: "banner一", Height: "120px"},
			{URL: "https://ad.example/b", Image: "uploads/b2.png"}, // no note -> data-title
		}},
	}
	got := renderString(t, cfg)
	for _, want := range []string{
		`class="pannel ads_all clearfix pb-theme-ads-banner1" data-component="theme_ads" data-slot="banner1"`,
		`style="width:100%;max-width:var(--wrap, 1400px);margin:0 auto;"`,
		`href="https://ad.example/a" target="_blank" rel="nofollow" title="banner一"`,
		`<img src="/uploads/b1.png" alt="banner一" style="width:100%;height:120px;object-fit:cover;display:block;" loading="lazy">`,
		`href="https://ad.example/b" target="_blank" rel="nofollow" title="广告" data-title="string_ads_gg"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("banner1 missing %q\nfull: %s", want, got)
		}
	}
	if strings.Count(got, `data-component="theme_ads"`) != 2 {
		t.Fatalf("banner1 must render one container per row: %s", got)
	}
}

func TestRenderBanner1NotVisible(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "banner1"}, Visible: false,
		Slots: Slots{Banner1: []SlotRow{{URL: "https://ad.example/a", Image: "uploads/b1.png"}}}})
	if got != "" {
		t.Fatalf("banner1 not visible must render nothing, got %q", got)
	}
}

// --- icon1 ---

func TestRenderIcon1GridChannel(t *testing.T) {
	cfg := Config{Props: Props{Slot: "icon1"}, Visible: true,
		Slots: Slots{Icon1: []SlotRow{
			{URL: "https://ad.example/1", Image: "uploads/i1.png", Text: "图标一"},
			{URL: "https://ad.example/2", Image: "uploads/i2.png", Note: "图标二"},
		}}}
	got := renderString(t, cfg)
	if !strings.Contains(got, `class="ads_icon1_grid ads_icon1_grid--channel" data-component="theme_ads" data-slot="icon1"`) {
		t.Fatalf("icon1 default grid modifier mismatch: %s", got)
	}
	if !strings.Contains(got, `<span>图标一</span>`) || !strings.Contains(got, `<span>图标二</span>`) {
		t.Fatalf("icon1 labels (text ?: note) mismatch: %s", got)
	}
	if !strings.Contains(got, `rel="nofollow">`) || strings.Contains(got, `noopener`) {
		t.Fatalf("icon1 grid anchor rel mismatch: %s", got)
	}
}

func TestRenderIcon1GridVariantModifiers(t *testing.T) {
	rows := Slots{Icon1: []SlotRow{{URL: "https://ad.example/1", Image: "uploads/i1.png", Text: "x"}}}
	grid4 := renderString(t, Config{Props: Props{Slot: "icon1", Variant: "grid"}, Visible: true, Slots: rows})
	if !strings.Contains(grid4, `ads_icon1_grid--grid4`) {
		t.Fatalf("variant=grid modifier mismatch: %s", grid4)
	}
	inline := renderString(t, Config{Props: Props{Slot: "icon1", Variant: "inline"}, Visible: true, Slots: rows})
	if !strings.Contains(inline, `ads_icon1_grid--inline`) {
		t.Fatalf("variant=inline modifier mismatch: %s", inline)
	}
}

func TestRenderIcon1Marquee(t *testing.T) {
	cfg := Config{Props: Props{Slot: "icon1", Marquee: true}, Visible: true,
		Slots: Slots{Icon1: []SlotRow{
			{URL: "https://ad.example/1", Image: "uploads/i1.png", Text: "广告一"},
			{URL: "https://ad.example/2", Image: "uploads/i2.png", Text: "广告二"},
		}}}
	got := renderString(t, cfg)
	for _, want := range []string{
		`class="ads_icon1-marquee" data-component="theme_ads" data-slot="icon1" role="region" aria-label="推广" data-aria-label="ui_9a8e917dfa"`,
		`class="ads_icon1-marquee-viewport"`,
		`class="ads_icon1-marquee-track"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("icon1 marquee missing %q\nfull: %s", want, got)
		}
	}
	// Two copies, second aria-hidden with tabindex=-1.
	if strings.Count(got, `class="ads_icon1-marquee-group"`) != 2 {
		t.Fatalf("marquee must emit two groups: %s", got)
	}
	if strings.Count(got, `aria-hidden="true"`) != 1 {
		t.Fatalf("exactly one group must be aria-hidden: %s", got)
	}
	if !strings.Contains(got, `rel="nofollow noopener" tabindex="-1"`) {
		t.Fatalf("aria-hidden copy items must carry tabindex=-1: %s", got)
	}
}

func TestRenderIcon1MarqueeAutoInline(t *testing.T) {
	rows := Slots{Icon1: []SlotRow{
		{URL: "https://ad.example/1", Image: "uploads/i1.png", Text: "1"},
		{URL: "https://ad.example/2", Image: "uploads/i2.png", Text: "2"},
		{URL: "https://ad.example/3", Image: "uploads/i3.png", Text: "3"},
		{URL: "https://ad.example/4", Image: "uploads/i4.png", Text: "4"},
		{URL: "https://ad.example/5", Image: "uploads/i5.png", Text: "5"},
	}}
	got := renderString(t, Config{Props: Props{Slot: "icon1", Variant: "inline"}, Visible: true, Slots: rows})
	if !strings.Contains(got, `ads_icon1-marquee--inline`) {
		t.Fatalf("inline with >4 rows must auto-marquee: %s", got)
	}
}

func TestRenderIcon1Empty(t *testing.T) {
	if got := renderString(t, Config{Props: Props{Slot: "icon1"}, Visible: true}); got != "" {
		t.Fatalf("icon1 with no rows must render nothing, got %q", got)
	}
}

// --- search_v ---

func TestRenderSearchVPic(t *testing.T) {
	ads := Ads{SearchV: SearchVSlot{
		Btn: true, Tbtn: true, Title: "搜索广告", Link: "https://ad.example/sv",
		Pic: "uploads/sv.png", PicMobile: "uploads/sv_m.png",
	}}
	got := renderString(t, Config{Props: Props{Slot: "search_v"}, Visible: true, Ads: ads})
	for _, want := range []string{
		`class="pb-search-v-ad" data-component="theme_ads" data-slot="search_v"`,
		`href="https://ad.example/sv" target="_blank" rel="nofollow noopener" title="搜索广告"`,
		`<picture>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("search_v pic missing %q\nfull: %s", want, got)
		}
	}
	// pic branch suppresses the title/sub spans.
	if strings.Contains(got, `pb-search-v-ad__title`) {
		t.Fatalf("search_v pic branch must not emit title span: %s", got)
	}
}

func TestRenderSearchVTitleFallback(t *testing.T) {
	ads := Ads{SearchV: SearchVSlot{Btn: true, Tbtn: true, Title: "纯文字", Sub: "副标题"}}
	got := renderString(t, Config{Props: Props{Slot: "search_v"}, Visible: true, Ads: ads})
	for _, want := range []string{
		`href="#" title="纯文字"`,
		`<span class="pb-search-v-ad__title"><em data-lang="string_ads_gg">广告</em>纯文字</span>`,
		`<span class="pb-search-v-ad__sub">副标题</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("search_v title fallback missing %q\nfull: %s", want, got)
		}
	}
}

// --- bottom / sitejs ---

func TestRenderBottomCode(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "bottom"}, Visible: true,
		Slots: Slots{Bottom: []SlotRow{{Code: `<i id="bottom-code"></i>`}}}})
	for _, want := range []string{
		`<div id="bottom_ads" class="hl_bottom_ads" data-component="theme_ads" data-slot="bottom" style="min-height:1px;">`,
		`<a class="close_ads_btn" href="javascript:void(0)" aria-label="关闭" data-lang-aria-label="string_close">`,
		`<i id="bottom-code"></i>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("bottom code missing %q\nfull: %s", want, got)
		}
	}
}

func TestRenderBottomPicDeterministicFirst(t *testing.T) {
	rows := Slots{Bottom: []SlotRow{
		{URL: "https://ad.example/1", Image: "uploads/b1.png"},
		{URL: "https://ad.example/2", Image: "uploads/b2.png"},
	}}
	got := renderString(t, Config{Props: Props{Slot: "bottom"}, Visible: true, Slots: rows})
	if !strings.Contains(got, `src="/uploads/b1.png"`) {
		t.Fatalf("bottom must pick the first row deterministically: %s", got)
	}
	if strings.Contains(got, `src="/uploads/b2.png"`) {
		t.Fatalf("bottom must not emit the second row: %s", got)
	}
}

func TestRenderSiteJS(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "sitejs"}, Visible: true,
		Slots: Slots{SiteJS: []SlotRow{
			{Code: `<script id="s1"></script>`},
			{URL: "https://ad.example/2", Image: "uploads/s2.png"},
		}}})
	for _, want := range []string{
		`<script id="s1"></script>`,
		`<a href="https://ad.example/2" target="_blank" rel="nofollow noopener">`,
		`<img src="/uploads/s2.png"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("sitejs missing %q\nfull: %s", want, got)
		}
	}
	if strings.Contains(got, `data-component="theme_ads"`) {
		t.Fatalf("sitejs must have no wrapper container: %s", got)
	}
}

// --- security (escaping / scheme filtering) ---

func TestRenderRejectsDangerousHref(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "play"}, Visible: true,
		Ads: Ads{Play: PlaySlot{Btn: true, Title: "t", Link: "javascript:alert(1)"}}})
	if strings.Contains(got, "javascript:") {
		t.Fatalf("javascript: href must be filtered: %s", got)
	}
	if !strings.Contains(got, "ZgotmplZ") {
		t.Fatalf("expected the html/template filtered-URL sentinel: %s", got)
	}
}

func TestRenderRejectsDangerousImageSrc(t *testing.T) {
	// A javascript: image src is rejected, so the code slot has no payload.
	ads := visibleAds()
	ads.All = CodeSlot{Btn: true, Pic: "javascript:alert(1)"}
	if got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: true, Ads: ads}); got != "" {
		t.Fatalf("javascript: image src must yield no payload: %q", got)
	}
}

func TestRenderRejectsProtocolRelativeImageSrc(t *testing.T) {
	ads := visibleAds()
	ads.All = CodeSlot{Btn: true, Pic: "//evil.example/x.png"}
	if got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: true, Ads: ads}); got != "" {
		t.Fatalf("protocol-relative image src must yield no payload: %q", got)
	}
}

func TestRenderEscapesAttributeValues(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "play"}, Visible: true,
		Ads: Ads{Play: PlaySlot{Btn: true, Title: `a&b"c`, Link: "https://ad.example/x?a=1&b=2"}}})
	if !strings.Contains(got, "&amp;") {
		t.Fatalf("expected HTML-escaped ampersand: %s", got)
	}
	if strings.Contains(got, `a&b"c`) {
		t.Fatalf("raw & and quote must not survive: %s", got)
	}
}

func TestRenderNoInjectedTag(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "banner1"}, Visible: true,
		Slots: Slots{Banner1: []SlotRow{{URL: `"</a><script>alert(1)</script>`, Image: "uploads/b.png", Note: `<b>x</b>`}}}})
	if strings.Contains(got, "<script>") {
		t.Fatalf("injected <script> must not be emitted: %s", got)
	}
	if strings.Contains(got, `<b>x</b>`) {
		t.Fatalf("note must be escaped in alt/title: %s", got)
	}
}

func TestRenderNoTwigArtifacts(t *testing.T) {
	got := renderString(t, Config{Props: Props{Slot: "all"}, Visible: true, Ads: visibleAds()})
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?php", "ad_code_html(", "maccms.path_tpl", "theme('ads')"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("output must not contain %q: %s", forbidden, got)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{Props: Props{Slot: "icon1", Marquee: true}, Visible: true,
		Slots: Slots{Icon1: []SlotRow{{URL: "https://ad.example/1", Image: "uploads/i1.png", Text: "x"}}}}
	first := renderString(t, cfg)
	for i := 0; i < 3; i++ {
		if got := renderString(t, cfg); got != first {
			t.Fatalf("render is not deterministic: call %d differs", i+2)
		}
	}
}

// --- helpers ---

func TestRowHTMLPictureFallback(t *testing.T) {
	got := string(rowHTML("uploads/pc.png", "uploads/m.png", "", "alt", "", false))
	if !strings.Contains(got, `<picture><source media="(max-width: 640px)" srcset="/uploads/m.png">`) {
		t.Fatalf("differing PC/mobile must emit <picture>: %s", got)
	}
	if !strings.Contains(got, `<img src="/uploads/pc.png" alt="alt"`) {
		t.Fatalf("PC img missing: %s", got)
	}
}

func TestRowHTMLSingleImgWhenSame(t *testing.T) {
	got := string(rowHTML("https://a.example/x.png", "", "https://ad.example/", "广告", "", false))
	if strings.Contains(got, "<picture>") {
		t.Fatalf("single image must not emit <picture>: %s", got)
	}
	if !strings.Contains(got, `<img src="https://a.example/x.png" alt="广告"`) {
		t.Fatalf("absolute src kept verbatim: %s", got)
	}
	if !strings.Contains(got, `<a href="https://ad.example/" target="_blank" rel="nofollow noopener">`) {
		t.Fatalf("url must wrap image in anchor: %s", got)
	}
}

func TestRowHTMLFillContainerOmitsStyle(t *testing.T) {
	got := string(rowHTML("uploads/x.png", "", "", "", "", true))
	if strings.Contains(got, `style="width:100%`) {
		t.Fatalf("fillContainer must omit inline width/height: %s", got)
	}
	if !strings.Contains(got, `<img src="/uploads/x.png" alt="" loading="lazy">`) {
		t.Fatalf("fillContainer img mismatch: %s", got)
	}
}

func TestRowHTMLInvalidHeightFallsBack(t *testing.T) {
	got := string(rowHTML("uploads/x.png", "", "", "", `" onmouseover="x`, false))
	if !strings.Contains(got, `height:auto`) {
		t.Fatalf("invalid height must fall back to auto: %s", got)
	}
	if strings.Contains(got, "onmouseover") {
		t.Fatalf("height must never inject attributes: %s", got)
	}
}

func TestRowHTMLEmptyImage(t *testing.T) {
	if got := string(rowHTML("", "", "https://ad.example/", "", "", false)); got != "" {
		t.Fatalf("empty image must return empty: %q", got)
	}
}

// --- component identity / schema ---

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "theme_ads" {
		t.Fatalf("ID = %q, want theme_ads", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_theme_ads" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" {
		t.Fatalf("Category/Kind = %q/%q, want chrome/chrome", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (chrome block, not a palette block)")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if len(m.Context.PageTypes) != 7 {
		t.Fatalf("PageTypes = %v, want the 7 v11 pageTypes", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 1 || m.Context.Requires[0] != "maccms" {
		t.Fatalf("Requires = %v, want [maccms]", m.Context.Requires)
	}
}

func TestSchema(t *testing.T) {
	s := Schema()
	if s == nil {
		t.Fatalf("Schema() returned nil")
	}
	slot, ok := s["slot"]
	if !ok || slot.Type != "string" || slot.Trait != "theme_ads_slot" {
		t.Fatalf("slot schema = %+v", slot)
	}
	marquee, ok := s["marquee"]
	if !ok || marquee.Type != "boolean" || marquee.Trait != "theme_ads_marquee" {
		t.Fatalf("marquee schema = %+v", marquee)
	}
	if _, has := s["variant"]; has {
		t.Fatalf("variant is runtime-injected and must not be in the designer schema")
	}
	if len(s) != 2 {
		t.Fatalf("Schema has %d entries, want 2 (slot/marquee)", len(s))
	}
}

func TestKnownSlot(t *testing.T) {
	for _, s := range SlotNames {
		if !KnownSlot(s) {
			t.Fatalf("KnownSlot(%q) = false", s)
		}
	}
	for _, s := range []string{"", "hero", "artlist", "banner_swiper", "ALL"} {
		if KnownSlot(s) {
			t.Fatalf("KnownSlot(%q) = true, want false", s)
		}
	}
}

func TestSlotsCoverage(t *testing.T) {
	if len(SlotNames) != 12 {
		t.Fatalf("SlotNames has %d entries, want the 12 dispatch slots", len(SlotNames))
	}
}
