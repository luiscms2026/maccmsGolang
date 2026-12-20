package voddetailtemplate

import (
	"strconv"
	"strings"
)

// This file reproduces page-builder-kit/shared/macros.twig pb_cover_classes /
// pb_cover_style, the same logic the v11 template applies to the merged props
// (card/ratio overridden by mac_type_cover when the category has a configured
// cover). It is self-contained (the other detail components keep their own
// copy; there is no shared cover package to import).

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

// coverPropsOf derives the cover props the wrapper uses: the category cover
// (mac_type_cover) overrides card/ratio when present, otherwise the component's
// card/ratio props are used (v11 `{% if _type_cover %}` merge).
func coverPropsOf(p Props, cover *TypeCover) coverProps {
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
