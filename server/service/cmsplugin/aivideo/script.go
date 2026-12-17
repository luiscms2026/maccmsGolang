package aivideo

import (
	"strings"
)

// TERM_MAP is the v11 AivideoScriptBuilder::TERM_MAP: category name → the
// English material-search terms handed to MoneyPrinterTurbo (the stock sites
// only understand English). This is business data, not i18n, and is transcribed
// verbatim.
var termMap = map[string][]string{
	"动作":  {"action fight scene", "car chase street", "explosion slow motion"},
	"武侠":  {"bamboo forest wind", "ancient chinese architecture", "sword silhouette"},
	"战争":  {"smoke battlefield", "soldiers marching", "ruined city war"},
	"犯罪":  {"dark alley night", "police car lights", "handcuffs close up"},
	"悬疑":  {"foggy road night", "abandoned building interior", "clock ticking close up"},
	"恐怖":  {"dark forest fog", "flickering light corridor", "old house door"},
	"惊悚":  {"running through corridor", "rain window night", "shadow figure wall"},
	"科幻":  {"futuristic city skyline", "space stars nebula", "neon technology abstract"},
	"奇幻":  {"magic particles glow", "mountain landscape mist", "castle silhouette sunset"},
	"爱情":  {"romantic couple sunset", "holding hands close up", "city cafe window"},
	"喜剧":  {"people laughing together", "bright colorful street", "party celebration confetti"},
	"剧情":  {"person looking window", "quiet street morning", "rain on glass"},
	"家庭":  {"family dinner table", "children playing park", "cozy living room"},
	"青春":  {"students campus walking", "bicycle road sunset", "basketball court"},
	"古装":  {"ancient chinese architecture", "traditional lantern night", "silk fabric close up"},
	"历史":  {"old map close up", "ancient ruins", "candle light manuscript"},
	"动画":  {"colorful abstract shapes", "clouds sky timelapse", "paper craft motion"},
	"动漫":  {"colorful abstract shapes", "city street anime style", "cherry blossom petals"},
	"纪录片": {"nature landscape aerial", "wildlife animals", "documentary interview setup"},
	"综艺":  {"stage lights concert", "audience clapping", "studio camera"},
	"音乐":  {"concert stage lights", "guitar close up", "recording studio"},
	"体育":  {"stadium crowd", "running track athlete", "football match"},
	"灾难":  {"storm clouds lightning", "flood water street", "earthquake rubble"},
	"冒险":  {"mountain hiking sunrise", "jungle river", "desert dunes"},
	"西部":  {"desert horse riding", "old west town", "dust road sunset"},
	"励志":  {"sunrise mountain top", "person training gym", "road ahead sunrise"},
	"伦理":  {"quiet room window light", "city night walking", "rain street reflection"},
	"短剧":  {"city street people", "office interior", "phone screen close up"},
}

// termAlias maps traditional/English category names to the TERM_MAP key (v11
// TERM_ALIAS).
var termAlias = map[string]string{
	"動作": "动作", "武俠": "武侠", "戰爭": "战争", "懸疑": "悬疑", "驚悚": "惊悚", "愛情": "爱情", "喜劇": "喜剧", "劇情": "剧情",
	"古裝": "古装", "歷史": "历史", "動畫": "动画", "動漫": "动漫", "紀錄片": "纪录片", "綜藝": "综艺", "音樂": "音乐", "體育": "体育",
	"災難": "灾难", "冒險": "冒险", "勵志": "励志", "倫理": "伦理", "短劇": "短剧",
	"action": "动作", "martial arts": "武侠", "wuxia": "武侠", "kungfu": "武侠", "war": "战争", "crime": "犯罪", "mystery": "悬疑",
	"suspense": "悬疑", "horror": "恐怖", "thriller": "惊悚", "sci-fi": "科幻", "scifi": "科幻", "science fiction": "科幻",
	"fantasy": "奇幻", "romance": "爱情", "comedy": "喜剧", "drama": "剧情", "family": "家庭", "youth": "青春", "costume": "古装",
	"history": "历史", "historical": "历史", "animation": "动画", "cartoon": "动画", "anime": "动漫", "documentary": "纪录片",
	"variety": "综艺", "reality": "综艺", "music": "音乐", "musical": "音乐", "sport": "体育", "sports": "体育", "disaster": "灾难",
	"adventure": "冒险", "western": "西部", "inspirational": "励志", "biography": "励志", "short drama": "短剧", "short": "短剧",
}

// fallbackTerms is v11 Terms::$fallback: the generic material words when no
// category matches.
var fallbackTerms = []string{"cinematic city night", "crowd walking street", "dramatic clouds timelapse"}

// subject mirrors v11 ScriptBuilder::subject: "<name><sub>" when a subtitle is
// present, otherwise just "<name>".
func subject(v Vod) string {
	name := strings.TrimSpace(v.Name)
	if name == "" {
		return ""
	}
	if strings.TrimSpace(v.Sub) != "" {
		return name + strings.TrimSpace(v.Sub)
	}
	return name
}

// buildPreview builds the script preview for a mode (v11 preview). template
// builds a script from the vod's descriptive fields; remote leaves the script
// empty (the MPT server's own LLM writes it); llm falls back to template with a
// note because the AI driver is wired by a different task (待联调).
func buildPreview(v Vod, mode string) PreviewResult {
	switch mode {
	case "remote":
		return PreviewResult{
			Subject: subject(v),
			Script:  "",
			Terms:   []string{},
			VodName: strings.TrimSpace(v.Name),
		}
	case "llm":
		// The v11 llm path calls the shared AI content driver; that driver is a
		// separate task (D14 / AiJobService). Until wired, fall back to the
		// template exactly like v11's "LLM 失败回落模板" branch.
		r := byTemplate(v)
		r.Message = "llm not wired, template fallback"
		return r
	default:
		return byTemplate(v)
	}
}

// byTemplate builds the template-mode preview: a subject, a script assembled
// from the vod's non-empty descriptive fields, and the material terms (v11
// byTemplate). The exact i18n sentence templates (AivideoText tpl_*) are not
// transcribed — consistent with configfields — so the script carries the same
// fields in the same order but with neutral connectors.
func byTemplate(v Vod) PreviewResult {
	name := strings.TrimSpace(v.Name)
	scriptParts := make([]string, 0, 8)
	add := func(s string) {
		if s != "" {
			scriptParts = append(scriptParts, s)
		}
	}
	add(v.Year)
	add(v.Area)
	add(v.Class)
	add(name)
	add(v.Director)
	add(v.Actor)
	add(v.Blurb)
	add(v.Score)

	terms := pickTerms([]string{v.Class, v.Tag, v.Area}, 6)

	return PreviewResult{
		Subject: subject(v),
		Script:  strings.Join(scriptParts, " "),
		Terms:   terms,
		VodName: name,
	}
}

// pickTerms mirrors v11 Terms::pick: for each hint, first match the whole
// string, then each comma/slash/whitespace/pipe-separated part; fall back to
// the generic words when nothing matches. Capped at max.
func pickTerms(hints []string, max int) []string {
	out := make([]string, 0, max)
	for _, hint := range hints {
		hint = strings.TrimSpace(hint)
		if hint == "" {
			continue
		}
		collectTerms(hint, &out)
		for _, part := range strings.FieldsFunc(hint, func(r rune) bool {
			return r == ',' || r == '，' || r == '/' || r == '|' || r == ' ' || r == '\t' || r == '\n'
		}) {
			collectTerms(part, &out)
		}
		if len(out) >= max {
			break
		}
	}
	if len(out) == 0 {
		out = append(out, fallbackTerms...)
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func collectTerms(word string, out *[]string) {
	word = strings.TrimSpace(word)
	if word == "" {
		return
	}
	key, ok := termMap[word]
	if !ok {
		if alias, aok := termAlias[word]; aok {
			key, ok = termMap[alias]
		} else if alias, aok := termAlias[strings.ToLower(word)]; aok {
			key, ok = termMap[alias]
		}
	}
	for _, term := range key {
		if !containsStr(*out, term) {
			*out = append(*out, term)
		}
	}
}
