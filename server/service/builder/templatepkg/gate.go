package templatepkg

import (
	"regexp"
	"strings"
	"text/template"
)

// This file implements the ThemeGate equivalent for Go. The v11 gate
// (app/common/service/template/ThemeGate.php) runs a contract regex blacklist
// plus a Twig sandbox render (compile). The Go rewrite (confirmed.md B04 / D1b)
// uses Go html/template rather than Twig, so the "Twig sandbox render" is
// equivalently replaced by: (1) a Go-template parse against a whitelist FuncMap —
// an unregistered function fails at parse time exactly as an unregistered Twig
// filter/function fails under the Twig sandbox — and (2) an explicit rejection
// of Twig-specific constructs that Go would otherwise silently treat as literal
// text. PHP is never invoked (no subprocess, no PHP runtime).
//
// text/template (not html/template) is the parser: the gate's job is "valid
// syntax + only whitelisted functions"; html/template's contextual-escaping
// analysis is a render concern, not a gate concern.

// forbiddenPatterns are the contract regex blacklist. The first six reproduce
// v11 ThemeGate::FORBIDDEN_PATTERNS verbatim; the last two additionally reject
// any residual Twig tag ("{%" / "%}"), because Go templates have no such syntax
// and it must never be silently passed through as literal text.
var forbiddenPatterns = []struct {
	re    *regexp.Regexp
	label string
}{
	{regexp.MustCompile(`\{\%-?\s*use\b`), "forbidden_construct: {% use %}"},
	{regexp.MustCompile(`\|\s*sort\b`), "forbidden_construct: |sort"},
	{regexp.MustCompile(`\{\%-?\s*sandbox\b`), "forbidden_construct: {% sandbox %}"},
	{regexp.MustCompile(`template_from_string\s*\(`), "forbidden_construct: template_from_string()"},
	{regexp.MustCompile(`\bsource\s*\(`), "forbidden_construct: source()"},
	{regexp.MustCompile(`\bdump\s*\(`), "forbidden_construct: dump()"},
	{regexp.MustCompile(`\{\%`), "forbidden_construct: Twig tag '{%'"},
	{regexp.MustCompile(`\%\}`), "forbidden_construct: Twig tag '%}'"},
}

// gateTemplateName is the synthetic name the gate parses the edited file under.
const gateTemplateName = "__gate__"

// whitelistedFunctions are the Go equivalents of the v11 ThemeExtension /
// PageBuilderMacTwigExtension names registered by ThemeGateStubExtension. Every
// stub returns "" and performs no side effects (no DB, cache or config access),
// matching the v11 stub's "safe empty value" contract.
var whitelistedFunctions = []string{
	"theme", "asset", "mac_lazy_placeholder", "site_config", "site_host",
	"comment_config", "gbook_config",
	"url_vod", "url_art", "url_manga", "url_actor", "url_role", "url_topic",
	"url_website", "url_live", "url_play", "url_down", "url_manga_chapter",
	"url_type", "url_search",
	"theme_override_css", "mac_theme_override_css_href", "mac_pb_feed",
	"mac_theme_design", "home_sections",
	"ads_visible", "ad_slot_rows", "ad_interleave", "ad_slot_html",
	"ad_code_html", "ad_double_html", "ad_hero_html", "ad_hero_config",
	"ad_pic_html",
	"front_langs", "install_dir", "social_meta", "theme_lang",
	"theme_lang_meta", "pb_i18n_inline", "mac_type_cover",
}

// Gate validates a single edited template file with contract + compile (the two
// checks the online-edit scenario requires, v11 设计文档 3.2 节). It is safe for
// concurrent use.
type Gate struct {
	funcs template.FuncMap
}

// NewGate returns a Gate with the whitelisted function set.
func NewGate() *Gate {
	funcs := make(template.FuncMap, len(whitelistedFunctions))
	for _, name := range whitelistedFunctions {
		funcs[name] = func(...any) string { return "" }
	}
	return &Gate{funcs: funcs}
}

// Result is one Gate run's outcome. Errors are echoed verbatim to the API
// response message (v11 ThemeGateResult).
type Result struct {
	Passed bool
	Errors []string
}

func gateOK() Result { return Result{Passed: true} }

func gateFail(errors []string) Result { return Result{Passed: false, Errors: errors} }

// Run executes contract then compile (contract first, so a contract hit never
// also surfaces compile-stage noise, matching v11 ThemeGate::run).
func (g *Gate) Run(content string) Result {
	if r := g.CheckContract(content); !r.Passed {
		return r
	}
	return g.CheckCompile(content)
}

// CheckContract scans for the forbidden constructs. Hit = reject (never
// filter-and-save).
func (g *Gate) CheckContract(content string) Result {
	var errors []string
	for _, p := range forbiddenPatterns {
		if p.re.MatchString(content) {
			errors = append(errors, p.label)
		}
	}
	if len(errors) == 0 {
		return gateOK()
	}
	return gateFail(errors)
}

// CheckCompile parses the content against the whitelist FuncMap. An unregistered
// function fails at parse time ("function … not defined") and is reported as a
// sandbox violation; any other parse error is a syntax/compile error.
func (g *Gate) CheckCompile(content string) Result {
	_, err := template.New(gateTemplateName).Funcs(g.funcs).Parse(content)
	if err != nil {
		if strings.Contains(err.Error(), "not defined") {
			return gateFail([]string{"sandbox_violation: " + err.Error()})
		}
		return gateFail([]string{"compile_error: " + err.Error()})
	}
	return gateOK()
}
