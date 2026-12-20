package actorlist

import (
	"strconv"
	"strings"
)

// TypeCover is the resolved category cover classification (v11
// TypeCover::forType / mac_type_cover).
type TypeCover struct {
	// Ratio is the ratio token ("16-9", "3-4", or a normalized custom "w-h").
	Ratio string
	// W / H are the parsed ratio sides.
	W int
	H int
	// Orient is "h" (landscape, w > h) or "v" (portrait, w <= h including 1-1).
	Orient string
}

// Cover orientations (v11 TypeCover::orientFromWh: w > h -> h, otherwise v).
const (
	OrientHorizontal = "h"
	OrientVertical   = "v"
)

// CoverResolver resolves the cover for a category type id (v11 mac_type_cover).
// It returns nil when the type has no configured cover (follow the component's
// own frame). A nil CoverResolver means "no cover data available": the section
// then uses the card/ratio props directly.
type CoverResolver func(typeID int) *TypeCover

// knownRatioTokens are the ratio tokens the pb_cover_classes/style macros
// recognise (macros.twig _known).
var knownRatioTokens = map[string][2]int{
	"16-9":  {16, 9},
	"4-3":   {4, 3},
	"3-4":   {3, 4},
	"2-3":   {2, 3},
	"9-16":  {9, 16},
	"69-40": {69, 40},
	"20-29": {20, 29},
	"1-1":   {1, 1},
}

// landscapeRatioPresets are the ratio tokens that always classify as landscape
// (macros.twig _landscape_presets).
var landscapeRatioPresets = map[string]bool{
	"16-9":  true,
	"4-3":   true,
	"69-40": true,
}

// coverProps is the subset of props the pb_cover_classes/style macros read.
type coverProps struct {
	Card   string
	Ratio  string
	RatioW int
	RatioH int
}

// coverPropsOf derives the cover props the section shell uses: the resolved
// category cover (mac_type_cover) overrides card/ratio when present, otherwise
// the component's card/ratio props are used (v11 _cover_props merge with
// ratio_w/ratio_h reset to 0).
func (p Props) coverPropsOf(cover *TypeCover) coverProps {
	if cover != nil {
		card := CardPosterV
		if cover.Orient == OrientHorizontal {
			card = CardPosterH
		}
		return coverProps{Card: card, Ratio: cover.Ratio}
	}
	return coverProps{Card: p.Card, Ratio: p.Ratio}
}

// coverClasses reproduces macros.twig pb_cover_classes.
func coverClasses(cp coverProps) string {
	card := cp.Card
	if card != CardPosterV && card != CardPosterH {
		card = CardPosterH
	}
	ratio := cp.Ratio
	rw, rh := cp.RatioW, cp.RatioH
	if rw < 1 || rh < 1 {
		if ratio != "" && ratio != DefaultRatio {
			if w, h, ok := parseRatioToken(ratio); ok {
				rw, rh = w, h
			}
		}
	}
	landscape := (card == CardPosterH && ratio == DefaultRatio) ||
		(rw > 0 && rh > 0 && rw > rh) ||
		landscapeRatioPresets[ratio]

	var b strings.Builder
	b.WriteString("pb-cover pb-cover--")
	b.WriteString(card)
	if ratio != "" && ratio != DefaultRatio {
		if _, ok := knownRatioTokens[ratio]; ok {
			b.WriteString(" pb-cover--ratio-")
			b.WriteString(ratio)
		}
	}
	if landscape {
		b.WriteString(" pb-cover--landscape")
	}
	return b.String()
}

// coverStyle reproduces macros.twig pb_cover_style: a custom (non-known) ratio
// produces an inline --pb-cover-ratio, known ratios rely on the class instead.
func coverStyle(cp coverProps) string {
	ratio := cp.Ratio
	rw, rh := cp.RatioW, cp.RatioH
	if rw < 1 || rh < 1 {
		if ratio != "" && ratio != DefaultRatio {
			if _, known := knownRatioTokens[ratio]; !known {
				if w, h, ok := parseRatioToken(ratio); ok {
					rw, rh = w, h
				}
			}
		}
	}
	if rw > 0 && rh > 0 {
		return "--pb-cover-ratio: " + strconv.Itoa(rw) + " / " + strconv.Itoa(rh)
	}
	return ""
}

// parseRatioToken parses a "w-h" token into two positive ints (macros.twig
// `_ratio|split('-')` with the parts numerically cast).
func parseRatioToken(ratio string) (int, int, bool) {
	parts := strings.Split(ratio, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	if w < 1 || h < 1 {
		return 0, 0, false
	}
	return w, h, true
}
