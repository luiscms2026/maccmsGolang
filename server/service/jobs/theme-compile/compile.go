package themecompile

import (
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
)

// TemplateFile is one theme template to compile: its pack-qualified name and
// its already-read content. v11 precompile builds a jobs list of [environment,
// pack + '/' + relative] pairs and lets the Twig environment load each by name;
// the Go equivalent carries the content inline so the compiler never performs
// I/O and the Source seam owns all enumeration/reading.
type TemplateFile struct {
	// Name is the pack-qualified template name, e.g. "default/html/vod/index"
	// or "@shared/twig/rss" (v11 `$pack . '/' . $relative`).
	Name string
	// Content is the template source text (Go template syntax in the rewrite,
	// not Twig).
	Content string
}

// Failure is one failed template's compile outcome (v11 `$failed[$name] =
// $e->getMessage()`).
type Failure struct {
	Name    string
	Message string
}

// Result is one compile pass outcome (v11 precompile's return shape
// `{compiled, failed}`).
type Result struct {
	// Compiled is the number of templates that passed both the contract
	// blacklist and the compile (whitelist FuncMap + parse).
	Compiled int
	// Failed lists every template that failed, sorted by Name so the command
	// output is deterministic regardless of Source order.
	Failed []Failure
}

// Compiler compiles theme template files against the ThemeGate equivalent — the
// contract blacklist (Twig-specific / dangerous constructs) plus a Go-template
// parse against the whitelist FuncMap. It reuses templatepkg.Gate, the same
// gate the online-edit save path applies, so a template that `theme:compile`
// rejects is exactly a template that SaveFile would refuse.
type Compiler struct {
	gate *templatepkg.Gate
}

// NewCompiler returns a Compiler with the whitelisted function set (v11
// ThemeExtension / PageBuilderMacTwigExtension names: theme, asset, url_*,
// theme_override_css, ad_*, front_langs, etc.).
func NewCompiler() *Compiler {
	return &Compiler{gate: templatepkg.NewGate()}
}

// Compile compiles every file and returns the compiled/failed counts. A file
// passes only when both the contract blacklist and the compile pass; a failure
// records the gate's rejection reasons (v11 precompile catches each Throwable
// and stores its message per template name).
func (c *Compiler) Compile(files []TemplateFile) Result {
	res := Result{Failed: make([]Failure, 0)}
	for _, f := range files {
		r := c.gate.Run(f.Content)
		if r.Passed {
			res.Compiled++
		} else {
			res.Failed = append(res.Failed, Failure{
				Name:    f.Name,
				Message: strings.Join(r.Errors, "; "),
			})
		}
	}
	sort.Slice(res.Failed, func(i, j int) bool { return res.Failed[i].Name < res.Failed[j].Name })
	return res
}
