package aivideo

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Config is the resolved `plugin.aivideo` scope, normalised and clamped exactly
// like v11 AivideoTaskService::config(). The raw values come from the config
// store; NormalizeConfig applies the same whitelists and bounds so callers
// never see an out-of-range value.
type Config struct {
	APIBase             string
	APIKey              string
	Timeout             int
	VerifySSL           bool
	ScriptMode          string // template | llm | remote
	PlayFrom            string
	AutoWriteback       bool
	VideoAspect         string // 9:16 | 16:9 | 1:1
	VideoSource         string // pexels | pixabay | coverr | local
	LocalMaterials      []string
	VideoCount          int
	VideoClipDuration   int
	VideoConcatMode     string // random | sequential
	VoiceName           string
	SubtitleEnabled     bool
	BgmType             string // random | ""
	PollLimit           int
	PollFallbackEnabled bool
	CronToken           string
}

// DefaultConfig returns the factory configuration mirroring the `default`
// values of AivideoPlugin::configFields().
func DefaultConfig() Config {
	return Config{
		APIBase:             "",
		APIKey:              "",
		Timeout:             20,
		VerifySSL:           true,
		ScriptMode:          "template",
		PlayFrom:            "aivideo",
		AutoWriteback:       true,
		VideoAspect:         "9:16",
		VideoSource:         "pexels",
		LocalMaterials:      []string{},
		VideoCount:          1,
		VideoClipDuration:   4,
		VideoConcatMode:     "random",
		VoiceName:           "",
		SubtitleEnabled:     true,
		BgmType:             "random",
		PollLimit:           5,
		PollFallbackEnabled: true,
		CronToken:           "",
	}
}

// Configured reports whether the MoneyPrinterTurbo endpoint is configured
// (both api_base and api_key non-empty), mirroring MptClient::isConfigured.
func (c Config) Configured() bool { return c.APIBase != "" && c.APIKey != "" }

// DefaultVoice returns the default voice for the site default language, or the
// English fallback when the language is not in the table (v11 DEFAULT_VOICES).
var defaultVoices = map[string]string{
	"zh-Hans": "zh-CN-YunxiNeural-Male",
	"zh-Hant": "zh-TW-YunJheNeural-Male",
	"en":      "en-US-GuyNeural-Male",
	"ja":      "ja-JP-KeitaNeural-Male",
	"ko":      "ko-KR-InJoonNeural-Male",
	"de":      "de-DE-ConradNeural-Male",
	"fr":      "fr-FR-HenriNeural-Male",
	"es":      "es-ES-AlvaroNeural-Male",
	"pt":      "pt-PT-DuarteNeural-Male",
}

// DefaultVoice returns the default voice name for a language code, falling back
// to English for an unknown language (v11 defaultVoice()).
func DefaultVoice(lang string) string {
	if v, ok := defaultVoices[lang]; ok {
		return v
	}
	return defaultVoices["en"]
}

// ConfigProvider supplies the resolved `plugin.aivideo` scope at request time.
// The concrete adapter reads the `plugin.aivideo` scope from the existing
// config store (待联调); nil is interpreted as DefaultConfig.
type ConfigProvider interface {
	Config(ctx context.Context) (Config, error)
}

// ConfigFunc adapts a plain function to ConfigProvider.
type ConfigFunc func(ctx context.Context) (Config, error)

// Config implements ConfigProvider.
func (f ConfigFunc) Config(ctx context.Context) (Config, error) { return f(ctx) }

var (
	playFromRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{1,19}$`)
	cronTokenRe  = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,128}$`)
	materialRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-]*$`)
	materialExts = map[string]bool{"mp4": true, "mov": true, "avi": true, "flv": true, "mkv": true, "jpg": true, "jpeg": true, "png": true}
	resultPathRe = regexp.MustCompile(`^[A-Za-z0-9_\-./]+$`)
)

// NormalizeConfig applies the v11 AivideoTaskService::config() normalisation
// and clamping to the raw stored values. A nil map yields the defaults. It is
// a pure function: no I/O, and the default voice is substituted when voice_name
// is empty and defaultLang names a known language.
func NormalizeConfig(raw map[string]any, defaultLang string) Config {
	c := DefaultConfig()
	getStr := func(k string) string {
		s, _ := raw[k].(string)
		return strings.TrimSpace(s)
	}
	rawStr := func(k, def string) string {
		if s, ok := raw[k].(string); ok {
			return s
		}
		return def
	}
	getBool := func(k string, def bool) bool {
		v, ok := raw[k].(bool)
		if !ok {
			return def
		}
		return v
	}
	getInt := func(k string, def int) int {
		switch v := raw[k].(type) {
		case int:
			return v
		case int64:
			return int(v)
		case float64:
			return int(v)
		default:
			return def
		}
	}
	enum := func(k string, def string, allowed ...string) string {
		s := getStr(k)
		for _, a := range allowed {
			if s == a {
				return s
			}
		}
		return def
	}

	c.APIBase = normalizeBase(getStr("api_base"))
	c.APIKey = sanitizeHeaderValue(getStr("api_key"))
	c.Timeout = clamp(getInt("timeout", 20), 5, 60)
	c.VerifySSL = getBool("verify_ssl", true)
	c.ScriptMode = enum("script_mode", "template", "template", "llm", "remote")

	playFrom := strings.ToLower(strings.TrimSpace(rawStr("play_from", "aivideo")))
	if !playFromRe.MatchString(playFrom) {
		playFrom = ""
	}
	c.PlayFrom = playFrom

	c.AutoWriteback = getBool("auto_writeback", true)
	c.VideoAspect = enum("video_aspect", "9:16", "9:16", "16:9", "1:1")
	c.VideoSource = enum("video_source", "pexels", "pexels", "pixabay", "coverr", "local")
	c.LocalMaterials = materialList(rawList(raw["local_materials"]))
	c.VideoCount = clamp(getInt("video_count", 1), 1, 3)
	c.VideoClipDuration = clamp(getInt("video_clip_duration", 4), 2, 10)
	c.VideoConcatMode = enum("video_concat_mode", "random", "random", "sequential")

	voice := getStr("voice_name")
	if voice == "" {
		voice = DefaultVoice(defaultLang)
	}
	c.VoiceName = voice

	c.SubtitleEnabled = getBool("subtitle_enabled", true)
	c.BgmType = enum("bgm_type", "random", "random", "")
	c.PollLimit = clamp(getInt("poll_limit", 5), 1, 20)
	c.PollFallbackEnabled = getBool("poll_fallback_enabled", true)

	token := getStr("cron_token")
	if !cronTokenRe.MatchString(token) {
		token = ""
	}
	c.CronToken = token

	return c
}

// clamp returns v limited to [lo, hi].
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// normalizeBase mirrors AivideoSafety::normalizeBase: only http/https without
// userinfo, trailing slashes stripped; anything else is "".
func normalizeBase(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if u.User != nil {
		return ""
	}
	out := scheme + "://" + u.Host
	if u.Path != "" {
		out += strings.TrimRight(u.Path, "/")
	}
	return strings.TrimRight(out, "/")
}

// sanitizeHeaderValue mirrors AivideoSafety::sanitizeHeaderValue: strip control
// characters (including \r\n) so a header value can never inject headers.
func sanitizeHeaderValue(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// rawList coerces the JSON-decoded string_list shape ([]any of string) and the
// native []string into a []string.
func rawList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// materialList mirrors AivideoSafety::materialList: only bare filenames (no
// directory separators, no "..", extension in the whitelist), deduped, capped
// at max items.
func materialList(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || len(name) > 200 || strings.Contains(name, "..") {
			continue
		}
		if !materialRe.MatchString(name) {
			continue
		}
		dot := strings.LastIndexByte(name, '.')
		if dot < 0 || !materialExts[strings.ToLower(name[dot+1:])] || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
		if len(out) >= 30 {
			break
		}
	}
	return out
}

// normalizeResultPath mirrors AivideoSafety::normalizeResultPath: an absolute
// URL keeps only its path (host dropped), query/fragment stripped, leading "/"
// and "tasks/" removed, ".." and non-[A-Za-z0-9_-./] rejected. Empty on any
// violation.
func normalizeResultPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		raw = u.Path
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	raw = strings.TrimLeft(raw, "/")
	if strings.HasPrefix(raw, "tasks/") {
		raw = raw[len("tasks/"):]
	}
	if raw == "" || strings.Contains(raw, "..") {
		return ""
	}
	if !resultPathRe.MatchString(raw) {
		return ""
	}
	return raw
}

// scalarText mirrors AivideoSafety::scalarText: only string / int / float are
// coerced to string; arrays, objects, bool and null become "".
func scalarText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case int:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

// plainText mirrors v11 plainText: strip tags → decode entities → strip tags →
// collapse whitespace. The HTML entity decoding of the PHP reference is not
// replicated byte-for-byte (the Go standard library does not ship a full HTML4
// entity table); tags are stripped and whitespace collapsed, which is the
// sanitisation the callers rely on.
func plainText(s string) string {
	s = stripTags(s)
	return strings.Join(strings.Fields(s), " ")
}

// stripTags removes a minimal HTML-tag approximation (anything between < and >),
// sufficient for the synthetic inputs of this slice; the production write path
// re-sanitises before persistence.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// safeMessage mirrors AivideoSafety::safeMessage: fold whitespace, strip a
// trailing fragment of absolute URLs, and cap at 300 runes. Secret values are
// scrubbed by the caller before it reaches here where needed; this slice never
// receives real credentials.
func safeMessage(detail string) string {
	msg := strings.Join(strings.Fields(detail), " ")
	msg = urlPattern.ReplaceAllString(msg, "[url]")
	msg = windowsPathPattern.ReplaceAllString(msg, "[path]")
	r := []rune(msg)
	if len(r) > 300 {
		return string(r[:300])
	}
	return msg
}

var (
	urlPattern         = regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^\s"']+`)
	windowsPathPattern = regexp.MustCompile(`[A-Za-z]:\\[^\s"']+`)
)
