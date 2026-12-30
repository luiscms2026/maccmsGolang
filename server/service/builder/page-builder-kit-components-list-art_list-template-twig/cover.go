package artlist

import "strconv"

// TypeCover is the resolved category cover classification (v11 mac_type_cover).
type TypeCover struct {
	Ratio  string
	W      int
	H      int
	Orient string
}

// Cover orientations.
const (
	OrientHorizontal = "h"
	OrientVertical   = "v"
)

// TypeLayout values (v11 TypeLayout).
const (
	LayoutCover = "cover"
	LayoutText  = "text"
)

// coverProps is the subset of props the pb_cover_classes/style macros read.
type coverProps struct {
	Card   string
	Ratio  string
	RatioW int
	RatioH int
}

// coverPropsOf derives the cover props: the subject's category cover overrides
// card/ratio when present, otherwise the component props (with the art_list
// base defaults poster-v / 3-4).
func coverPropsOf(cover *TypeCover, p Props) coverProps {
	if cover != nil {
		c := CardPosterV
		if cover.Orient == OrientHorizontal {
			c = CardPosterH
		}
		return coverProps{Card: c, Ratio: cover.Ratio}
	}
	return coverProps{Card: p.Card, Ratio: p.Ratio}
}

// coverClasses reproduces pb_cover_classes for art_list (poster-v default, 3-4
// default ratio; landscape modifier when card==poster-h or ratio is landscape).
func coverClasses(cp coverProps) string {
	card := cp.Card
	if card != CardPosterV && card != CardPosterH {
		card = CardPosterH
	}
	cls := "pb-cover pb-cover--" + card
	ratio := cp.Ratio
	if ratio == "" {
		ratio = DefaultRatio
	}
	if ratio != "default" {
		cls += " pb-cover--ratio-" + ratio
	}
	landscape := card == CardPosterH
	if ratio == "3-4" || ratio == "2-3" || ratio == "9-16" || ratio == "1-1" {
		landscape = false
	}
	if landscape {
		cls += " pb-cover--landscape"
	}
	return cls
}

// coverStyle reproduces pb_cover_style (custom non-known ratio → inline style).
func coverStyle(cp coverProps) string {
	ratio := cp.Ratio
	if ratio == "" {
		ratio = DefaultRatio
	}
	if w, h, ok := parseRatioToken(ratio); ok {
		return "--pb-cover-ratio: " + strconv.Itoa(w) + " / " + strconv.Itoa(h)
	}
	return ""
}

func parseRatioToken(ratio string) (int, int, bool) {
	parts := splitDash(ratio)
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w < 1 || h < 1 {
		return 0, 0, false
	}
	return w, h, true
}

func splitDash(s string) []string {
	out := []string{}
	cur := ""
	for _, r := range s {
		if r == '-' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	out = append(out, cur)
	return out
}
