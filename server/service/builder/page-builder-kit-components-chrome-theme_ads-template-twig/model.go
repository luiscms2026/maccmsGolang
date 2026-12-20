package themeads

// Props is the typed theme_ads props (component.json "props" plus the
// runtime-injected variant). The v11 template reads
// `props.slot|default(slot)` (empty-string fallback) and
// `props.marquee|default(marquee|default(false))`, so a plain string/bool is
// sufficient (an absent key and an explicit default value coincide).
type Props struct {
	// Slot is the ad slot to render. "" (the component.json default) or an
	// unknown value renders nothing.
	Slot string `json:"slot,omitempty"`
	// Marquee toggles the icon1 marquee layout (component.json default false).
	Marquee bool `json:"marquee,omitempty"`
	// Variant is the icon1 layout variant, bound by the page shell and not in
	// component.json: "" (channel grid), "inline", or "grid". Only consulted
	// when Slot == "icon1".
	Variant string `json:"variant,omitempty"`
}

// CodeSlot is one code-or-pic ad group (all/vod_w/vod_r/art_w/art_r). The
// rendered payload is Content when non-empty (raw third-party ad code),
// otherwise the Pic/PicMobile picture wrapped in the Link anchor.
type CodeSlot struct {
	Btn       bool   `json:"btn"`
	Content   string `json:"content"`
	Pic       string `json:"pic"`
	PicMobile string `json:"pic_mobile"`
	Link      string `json:"link"`
}

// DoubleSlot is the ads.double group (the 对联 floating rails). Content wins;
// otherwise the per-side Pic{Prefix}/Pic{Prefix}Mobile pair, falling back to
// the common Pic/PicMobile, wrapped in the per-side Link{Prefix} (falling back
// to Link).
type DoubleSlot struct {
	Btn            bool   `json:"btn"`
	W              string `json:"w"`
	H              string `json:"h"`
	Content        string `json:"content"`
	PicLeft        string `json:"pic_left"`
	PicLeftMobile  string `json:"pic_left_mobile"`
	PicRight       string `json:"pic_right"`
	PicRightMobile string `json:"pic_right_mobile"`
	Pic            string `json:"pic"`
	PicMobile      string `json:"pic_mobile"`
	LinkLeft       string `json:"link_left"`
	LinkRight      string `json:"link_right"`
	Link           string `json:"link"`
}

// PlaySlot is the ads.play group (the play-page ad with PC/mobile dual image).
type PlaySlot struct {
	Btn       bool   `json:"btn"`
	Tbtn      bool   `json:"tbtn"`
	Title     string `json:"title"`
	Link      string `json:"link"`
	Pic       string `json:"pic"`
	PicMobile string `json:"pic_mobile"`
}

// SearchVSlot is the ads.search_v group (the search-page list ad).
type SearchVSlot struct {
	Btn       bool   `json:"btn"`
	Tbtn      bool   `json:"tbtn"`
	Title     string `json:"title"`
	Sub       string `json:"sub"`
	Link      string `json:"link"`
	Pic       string `json:"pic"`
	PicMobile string `json:"pic_mobile"`
}

// SlotRow is one structured ad row of the already-filtered ad_slot_rows
// result (banner1/icon1/bottom/sitejs). The active/expiry/required-field
// filtering and order sorting are the bridge's job; Render only reads these
// fields.
type SlotRow struct {
	URL         string `json:"url"`
	Image       string `json:"image"`
	ImageMobile string `json:"image_mobile"`
	Note        string `json:"note"`
	Text        string `json:"text"`
	Height      string `json:"height"`
	Code        string `json:"code"`
}

// Ads mirrors theme('ads'): the per-slot groups the template reads. The
// global ads.btn tri-state is consumed by the bridge and surfaced as
// Config.Visible (ads_visible()), so it is not a field here.
type Ads struct {
	All     CodeSlot    `json:"all"`
	VodW    CodeSlot    `json:"vod_w"`
	VodR    CodeSlot    `json:"vod_r"`
	ArtW    CodeSlot    `json:"art_w"`
	ArtR    CodeSlot    `json:"art_r"`
	Double  DoubleSlot  `json:"double"`
	Play    PlaySlot    `json:"play"`
	SearchV SearchVSlot `json:"search_v"`
}

// Slots carries the already-filtered structured rows keyed by slot name
// (the ad_slot_rows results for banner1/icon1/bottom/sitejs).
type Slots struct {
	Banner1 []SlotRow `json:"banner1"`
	Icon1   []SlotRow `json:"icon1"`
	Bottom  []SlotRow `json:"bottom"`
	SiteJS  []SlotRow `json:"sitejs"`
}

// Config is the full render input for theme_ads: designer props plus the
// resolved bridge values (ads_visible, theme('ads'), ad_slot_rows).
type Config struct {
	Props   Props `json:"props"`
	Visible bool  `json:"visible"`
	Ads     Ads   `json:"ads"`
	Slots   Slots `json:"slots"`
}
