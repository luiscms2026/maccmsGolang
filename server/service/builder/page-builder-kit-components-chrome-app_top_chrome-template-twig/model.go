package apptopchrome

import "strings"

// ModuleLabel is the resolved module label for the art (mid 2) / manga (mid 12)
// channel links (v11 mac_module_label). Lang is the optional i18n key emitted
// as the data-lang attribute when non-empty.
type ModuleLabel struct {
	Name string `json:"name,omitempty"`
	Lang string `json:"lang,omitempty"`
}

// Chip is one resolved channel chip (v11 mac_top_types / mac_type row). TypeURL
// is the integrator-resolved mac_url_type link.
type Chip struct {
	TypeID   int    `json:"type_id,omitempty"`
	TypeName string `json:"type_name,omitempty"`
	TypeURL  string `json:"type_url,omitempty"`
}

// User is the logged-in member context. A nil *User renders the guest login
// link; a non-nil *User renders the member dropdown. The avatar and menu URLs
// are integrator-resolved (mac_get_user_portrait / mac_url).
type User struct {
	// NickName is the display name (user_nick_name, falling back to user_name).
	NickName string `json:"nick_name,omitempty"`
	// GroupName is user.group.group_name (optional).
	GroupName string `json:"group_name,omitempty"`
	// AvatarSrc is the resolved avatar URL; empty renders the fallback avatar.
	AvatarSrc string `json:"avatar_src,omitempty"`
	// Menu URLs resolved by the integrator.
	UserURL   string `json:"user_url,omitempty"`
	FavsURL   string `json:"favs_url,omitempty"`
	PlaysURL  string `json:"plays_url,omitempty"`
	InfoURL   string `json:"info_url,omitempty"`
	LogoutURL string `json:"logout_url,omitempty"`
}

// Data is the fully-resolved render context for the app_top_chrome header.
type Data struct {
	// Logo is the resolved logo image URL (see ResolveLogo).
	Logo string
	// Brand is the resolved brand/site name (see BrandOf).
	Brand string
	// Tab is the active tab (home/short/art/manga/rank/mine); unknown values
	// render no highlighted channel, mirroring v11.
	Tab string
	// Path is maccms.path, the site root URL (defaults to "/" when empty).
	Path string
	// TemplateAssetPath is maccms.path_tpl, the template asset base URL; empty
	// produces relative "asset/img/..." icon URLs.
	TemplateAssetPath string

	// Nav URLs resolved by the integrator (mac_url equivalents).
	ShortURL  string // label/short
	ArtURL    string // art/index
	MangaURL  string // manga/index
	RankURL   string // label/rank
	SearchURL string // vod/search
	BuyURL    string // user/buy

	// ArtLabel / MangaLabel are the module labels for mid 2 / mid 12.
	ArtLabel   ModuleLabel
	MangaLabel ModuleLabel

	// Chips is the resolved channel chip strip (empty => no chip nav). ChipHome
	// is the recommend chip href (see ChipHomeFor).
	Chips    []Chip
	ChipHome string
	// ChipOnRank marks the rank chip active (v11 np2_chip_on == 'rank').
	ChipOnRank bool
	// ChipOnType is the numeric chip-on type id (0 = recommend active).
	ChipOnType int

	// EmbedSearch switches the search entry to an inline form; SearchWD is the
	// current keyword (param.wd).
	EmbedSearch bool
	SearchWD    string

	// User is the logged-in member; nil renders the guest login link.
	User *User
}

// WithChips reports whether the chip strip must render (v11 _with_chips).
func (d Data) WithChips() bool { return len(d.Chips) > 0 }

// HomeHref is the logo/home link (v11 maccms.path|default('/')).
func (d Data) HomeHref() string {
	if d.Path == "" {
		return "/"
	}
	return d.Path
}

// SearchIconSrc is the search entry icon URL (maccms.path_tpl ~
// asset/img/icons/search.webp).
func (d Data) SearchIconSrc() string {
	return d.TemplateAssetPath + "asset/img/icons/search.webp"
}

// GiftIconSrc is the gift action icon URL (maccms.path_tpl ~
// asset/img/icons/gift.webp).
func (d Data) GiftIconSrc() string {
	return d.TemplateAssetPath + "asset/img/icons/gift.webp"
}

// IsTabHome/Short/Art/Manga/Rank mirror the v11 `_tab == '…'` channel checks.
func (d Data) IsTabHome() bool  { return d.Tab == "home" }
func (d Data) IsTabShort() bool { return d.Tab == "short" }
func (d Data) IsTabArt() bool   { return d.Tab == "art" }
func (d Data) IsTabManga() bool { return d.Tab == "manga" }
func (d Data) IsTabRank() bool  { return d.Tab == "rank" }

// IsRecommendChipOn mirrors v11 `_chip_on == 0 and _tab != 'rank'` (the 'rank'
// string never equals 0 in PHP 8, hence the explicit !ChipOnRank guard).
func (d Data) IsRecommendChipOn() bool {
	return d.ChipOnType == 0 && !d.ChipOnRank && d.Tab != "rank"
}

// IsRankChipOn mirrors v11 `_chip_on == 'rank' or _tab == 'rank'`.
func (d Data) IsRankChipOn() bool {
	return d.ChipOnRank || d.Tab == "rank"
}

// IsChipOn mirrors v11 `_chip_on == t.type_id` for one chip.
func (d Data) IsChipOn(typeID int) bool {
	return !d.ChipOnRank && d.ChipOnType == typeID
}

// BrandOf mirrors the v11 brand derivation:
//
//	{% set _brand = maccms.site_name|default('NP2') %}
//	{% if ' - ' in _brand %}{% set _brand = _brand|split(' - ')|first %}{% endif %}
//
// Twig's `default` filter treats an empty string as empty (CoreExtension::
// testEmpty), so a blank site name falls back to "NP2". The brand is the text
// before the first " - " separator.
func BrandOf(siteName string) string {
	brand := strings.TrimSpace(siteName)
	if brand == "" {
		brand = "NP2"
	}
	if i := strings.Index(brand, " - "); i >= 0 {
		brand = brand[:i]
	}
	return brand
}

// DefaultTab mirrors `np2_tab|default(p.tab|default('home'))`: the twig-set
// np2Tab wins, then the props tab, then "home".
func DefaultTab(propsTab, np2Tab string) string {
	if v := strings.TrimSpace(np2Tab); v != "" {
		return v
	}
	if v := strings.TrimSpace(propsTab); v != "" {
		return v
	}
	return "home"
}

// ChipHomeFor mirrors the v11 chip-home chain: np2ChipHome when non-empty, else
// mac_url('manga/index') / mac_url('art/index') / maccms.path for the manga/art/
// other tabs respectively.
func ChipHomeFor(tab, path, artURL, mangaURL, np2ChipHome string) string {
	if v := strings.TrimSpace(np2ChipHome); v != "" {
		return v
	}
	switch strings.TrimSpace(tab) {
	case "manga":
		return mangaURL
	case "art":
		return artURL
	default:
		if path == "" {
			return "/"
		}
		return path
	}
}

// hasURLPrefix mirrors the v11 logo prefix check (`starts with 'http://' /
// 'https://' / '//' / '/'`).
func hasURLPrefix(raw string) bool {
	return strings.HasPrefix(raw, "http://") ||
		strings.HasPrefix(raw, "https://") ||
		strings.HasPrefix(raw, "//") ||
		strings.HasPrefix(raw, "/")
}

// ResolveLogo mirrors the v11 logo chain:
//
//	_logo_raw = (props.logo ?: theme logo), trimmed
//	empty  -> maccms.path_tpl ~ 'asset/img/logo.webp'
//	prefix -> raw as-is
//	else   -> mac_url_img(raw)
//
// mac_url_img is an integrator function; when imgURL is nil the non-prefixed
// raw value is returned unchanged and the integrator must wrap it.
func ResolveLogo(propsLogo, themeLogo, templateAssetPath string, imgURL func(string) string) string {
	raw := strings.TrimSpace(propsLogo)
	if raw == "" {
		raw = strings.TrimSpace(themeLogo)
	}
	if raw == "" {
		return templateAssetPath + "asset/img/logo.webp"
	}
	if hasURLPrefix(raw) {
		return raw
	}
	if imgURL != nil {
		return imgURL(raw)
	}
	return raw
}
